package crawler

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kwitsch/omadaclient/model"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
	"github.com/kwitsch/OmadaSiteDns/internal/config"
)

var errDown = errors.New("controller is down")

type fakeAPI struct {
	networks []model.Network
	clients  []model.Client
	devices  []model.Device
	details  map[string][]model.DeviceLanClientStat

	mu            sync.Mutex // guards everything: the tests change the data while the crawler runs
	down          bool
	detailsDown   bool
	open          bool
	networkReads  int
	clientReads   int
	detailRequest []string
}

func (f *fakeAPI) use() error {
	f.open = true

	if f.down {
		return errDown
	}

	return nil
}

func (f *fakeAPI) GetNetworks() (*[]model.Network, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.networkReads++

	list := f.networks

	return &list, f.use()
}

func (f *fakeAPI) GetClients(bool) (*[]model.Client, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.clientReads++

	list := f.clients

	return &list, f.use()
}

func (f *fakeAPI) GetDevices(bool) (*[]model.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	list := f.devices

	return &list, f.use()
}

func (f *fakeAPI) GetDeviceDetails(d *model.Device) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.detailRequest = append(f.detailRequest, d.Mac)

	if f.detailsDown {
		return errDown
	}

	d.LanClientStats = f.details[d.Mac]

	return f.use()
}

func (f *fakeAPI) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.open = false
}

// change runs a function that reads or changes the data.
func (f *fakeAPI) change(update func()) {
	f.mu.Lock()
	defer f.mu.Unlock()

	update()
}

func newAPI() *fakeAPI {
	return &fakeAPI{
		networks: []model.Network{
			{Name: "LAN", GatewaySubnet: "192.0.2.1/24", Domain: "home"},
			{Name: "IoT", GatewaySubnet: "198.51.100.1/24"},
			{Name: "VLAN only"},
		},
		clients: []model.Client{
			{Name: "Küche TV", IP: "192.0.2.10"},
			{Name: "Sensor", IP: "198.51.100.10"},
			{Name: "Stranger", IP: "203.0.113.1"},
			{Name: "Offline"},
			{Name: "!!!", IP: "192.0.2.11"},
		},
		devices: []model.Device{
			{Type: "olt", Mac: "A", Name: "unknown type"},
			{Type: "gateway", Mac: "B", Name: "Router"},
		},
		details: map[string][]model.DeviceLanClientStat{"B": {{IP: "192.0.2.1"}, {IP: "198.51.100.1"}, {}}},
	}
}

func newCrawler(t *testing.T, api API) (*Crawler, *cache.Cache) {
	t.Helper()

	hosts := cache.New()

	c, err := New(api, hosts, config.Crawler{
		HostInterval:    time.Minute,
		NetworkInterval: time.Minute,
		Converters:      map[int]config.Converter{1: {Regex: "ü", Substitute: "ue"}},
		Network:         map[int]config.Network{1: {Name: "iot", Domain: "Things"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	return c, hosts
}

func addr(hosts *cache.Cache, name string) string {
	a, ok := hosts.Addr(name)
	if !ok {
		return ""
	}

	return a.String()
}

func TestFirstRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newAPI()
		c, hosts := newCrawler(t, api)
		ctx, stop := context.WithCancel(t.Context())

		done := make(chan error, 1)
		go func() { done <- c.Run(ctx) }()

		synctest.Wait()

		for name, want := range map[string]string{
			"kuechetv.home": "192.0.2.10",
			"sensor.things": "198.51.100.10",
			"router.home":   "192.0.2.1",
			"router.things": "198.51.100.1",
			"stranger":      "",
			".home":         "",
		} {
			if got := addr(hosts, name); got != want {
				t.Errorf("%s: got %q, want %q", name, got, want)
			}
		}

		if name, ok := hosts.Name(netip.MustParseAddr("192.0.2.11")); ok {
			t.Errorf("a client without a usable name is stored as %q", name)
		}

		if len(api.detailRequest) != 1 || api.detailRequest[0] != "B" {
			t.Errorf("details requested for %v", api.detailRequest)
		}

		if api.open {
			t.Error("the session is still open")
		}

		stop()

		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

// Two hosts share a floating address, and the controller reports either address for the one that has it.
func TestFixedHosts(t *testing.T) {
	api := newAPI()
	cfg := config.Crawler{Host: map[int]config.Host{
		1: {Name: "DNS Node 1", IP: "192.0.2.51"},
		2: {Name: "DNS Node 2", IP: "192.0.2.52"},
		3: {Name: "DNS", IP: "192.0.2.53"},
	}}
	hosts := cache.New()

	c, err := New(api, hosts, cfg)
	if err != nil {
		t.Fatal(err)
	}

	if err := c.fetchNetworks(); err != nil {
		t.Fatal(err)
	}

	for round, clients := range [][]model.Client{
		{{Name: "DNS Node 1", IP: "192.0.2.53"}, {Name: "DNS Node 2", IP: "192.0.2.52"}},
		{{Name: "DNS Node 1", IP: "192.0.2.51"}, {Name: "DNS Node 2", IP: "192.0.2.53"}},
		{{Name: "DNS Node 1", IP: "192.0.2.99"}, {Name: "Other", IP: "192.0.2.51"}},
		{{Name: "DNS Node 1", IP: "198.51.100.51"}}, // the same name in another network is another host
	} {
		api.clients = clients

		if err := c.fetchHosts(); err != nil {
			t.Fatal(err)
		}

		for name, want := range map[string]string{
			"dnsnode1.home": "192.0.2.51", "dnsnode2.home": "192.0.2.52", "dns.home": "192.0.2.53",
		} {
			if got := addr(hosts, name); got != want {
				t.Errorf("round %d: %s is %q, want %q", round, name, got, want)
			}

			if got, _ := hosts.Name(netip.MustParseAddr(want)); got != name {
				t.Errorf("round %d: %s is %q, want %q", round, want, got, name)
			}
		}
	}

	if _, ok := hosts.Name(netip.MustParseAddr("192.0.2.99")); ok {
		t.Error("a second address of a fixed host is served")
	}

	if got := addr(hosts, "dnsnode1"); got != "198.51.100.51" {
		t.Errorf("host in another network: %q", got)
	}
}

// The gateway has the same host name in both networks. A failure to read it must not hold back the clients.
func TestHostsMove(t *testing.T) {
	api := newAPI()
	hosts := cache.New()

	c, err := New(api, hosts, config.Crawler{Network: map[int]config.Network{1: {Name: "IoT", Domain: "home"}}})
	if err != nil {
		t.Fatal(err)
	}

	if err := c.fetchNetworks(); err != nil {
		t.Fatal(err)
	}

	check := func(names map[string]string) {
		t.Helper()

		for ip, want := range names {
			if got, _ := hosts.Name(netip.MustParseAddr(ip)); got != want {
				t.Errorf("%s is %q, want %q", ip, got, want)
			}
		}
	}

	api.clients = []model.Client{{Name: "Laptop", IP: "192.0.2.10"}, {Name: "Phone", IP: "192.0.2.11"}}

	for range 2 {
		if err := c.fetchHosts(); err != nil {
			t.Fatal(err)
		}

		check(map[string]string{
			"192.0.2.1": "router.home", "198.51.100.1": "router.home", "192.0.2.10": "laptop.home", "192.0.2.11": "phone.home",
		})
	}

	api.clients = []model.Client{{Name: "Laptop", IP: "192.0.2.11"}}
	api.detailsDown = true

	if err := c.fetchHosts(); !errors.Is(err, errDown) {
		t.Errorf("error %v", err)
	}

	check(map[string]string{
		"192.0.2.1": "router.home", "198.51.100.1": "router.home", "192.0.2.10": "", "192.0.2.11": "laptop.home",
	})

	if got := addr(hosts, "phone.home"); got != "" {
		t.Errorf("phone.home still has %s, which laptop.home got", got)
	}
}

func TestFirstRoundFails(t *testing.T) {
	api := newAPI()
	api.down = true
	c, _ := newCrawler(t, api)

	if err := c.Run(t.Context()); !errors.Is(err, errDown) {
		t.Errorf("error %v", err)
	}

	if api.open {
		t.Error("the session is still open")
	}
}

// Both intervals are equal: reading the networks must not delay the hosts.
func TestUpdatesAndOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newAPI()
		c, hosts := newCrawler(t, api)
		ctx, stop := context.WithCancel(t.Context())

		done := make(chan error, 1)
		go func() { done <- c.Run(ctx) }()

		time.Sleep(10*time.Minute + time.Second)

		api.change(func() {
			if api.networkReads != 11 || api.clientReads != 11 {
				t.Errorf("%d reads of the networks, %d of the clients", api.networkReads, api.clientReads)
			}

			api.down = true
		})

		time.Sleep(10 * time.Minute)

		if got := addr(hosts, "sensor.things"); got != "198.51.100.10" {
			t.Errorf("a host is lost after an outage: %q", got)
		}

		api.change(func() {
			api.down = false
			api.clients = []model.Client{{Name: "Sensor", IP: "198.51.100.99"}}
		})

		time.Sleep(time.Minute)

		if got := addr(hosts, "sensor.things"); got != "198.51.100.99" {
			t.Errorf("no update after an outage: %q", got)
		}

		stop()

		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestInvalidRegex(t *testing.T) {
	cfg := config.Crawler{Converters: map[int]config.Converter{1: {Regex: "("}}}
	if _, err := New(newAPI(), cache.New(), cfg); err == nil {
		t.Error("no error")
	}
}
