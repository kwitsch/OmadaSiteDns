// Package crawler reads the hosts of the site from the controller.
package crawler

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"time"

	"github.com/kwitsch/omadaclient/model"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
	"github.com/kwitsch/OmadaSiteDns/internal/config"
	"github.com/kwitsch/OmadaSiteDns/internal/domains"
	"github.com/kwitsch/OmadaSiteDns/internal/hostname"
)

// API is the part of omadaclient.OpenAPIClient and omadaclient.SiteClient that the crawler uses.
type API interface {
	GetNetworks() (*[]model.Network, error)
	GetClients(detailed bool) (*[]model.Client, error)
	GetDevices(detailed bool) (*[]model.Device, error)
	GetDeviceDetails(device *model.Device) error
	Close()
}

// Crawler fills the cache with the clients and the gateway of the site.
type Crawler struct {
	api       API
	cache     *cache.Cache
	cfg       config.Crawler
	domains   *domains.Store
	converter *hostname.Converter
	fixed     map[string]netip.Addr // hosts with a fixed address by their names, set by addFixed
}

// New returns a Crawler that stores the hosts in c.
func New(api API, c *cache.Cache, cfg config.Crawler) (*Crawler, error) {
	rules := make(map[int]hostname.Rule, len(cfg.Converters))
	for n, converter := range cfg.Converters {
		rules[n] = hostname.Rule(converter)
	}

	converter, err := hostname.NewConverter(rules)
	if err != nil {
		return nil, err
	}

	overrides := make(map[string]string, len(cfg.Network))
	for _, network := range cfg.Network {
		overrides[network.Name] = network.Domain
	}

	return &Crawler{api: api, cache: c, cfg: cfg, domains: domains.New(overrides), converter: converter}, nil
}

// Run reads networks and hosts at once and then at their intervals until ctx is done.
// Only a failure of the first round is returned. A later one is logged, and the known hosts stay.
func (c *Crawler) Run(ctx context.Context) error {
	if err := c.fetchNetworks(); err != nil {
		return err
	}

	if err := c.fetchHosts(); err != nil {
		return err
	}

	hosts := time.NewTicker(c.cfg.HostInterval)
	defer hosts.Stop()

	networks := time.NewTicker(c.cfg.NetworkInterval)
	defer networks.Stop()

	for {
		var err error

		select {
		case <-ctx.Done():
			return nil
		case <-networks.C:
			err = c.fetchNetworks()
		case <-hosts.C:
			err = c.fetchHosts()
		}

		if err != nil {
			slog.Error("update failed, the known hosts are kept", "error", err)
		}
	}
}

func (c *Crawler) fetchNetworks() error {
	defer c.api.Close()

	list, err := c.api.GetNetworks()
	if err != nil {
		return fmt.Errorf("read networks: %w", err)
	}

	networks := make([]domains.Network, len(*list))
	for i, n := range *list {
		networks[i] = domains.Network{Name: n.Name, Subnet: n.GatewaySubnet, Domain: n.Domain}
	}

	c.domains.Set(networks)
	slog.Info("networks read", "count", len(networks))

	return nil
}

func (c *Crawler) fetchHosts() error {
	defer c.api.Close()

	clients, err := c.api.GetClients(false)
	if err != nil {
		return fmt.Errorf("read clients: %w", err)
	}

	hosts := c.addFixed(nil)

	for _, client := range *clients {
		hosts = c.add(hosts, client.Name, client.IP)
	}

	hosts, err = c.fetchGateway(hosts)

	// The clients are stored even if the gateway cannot be read.
	c.cache.Update(hosts...)

	if err != nil {
		return err
	}

	slog.Info("hosts read", "clients", len(*clients))

	return nil
}

// fetchGateway adds the gateway with its address in every network to hosts. With an error it returns hosts unchanged.
func (c *Crawler) fetchGateway(hosts []cache.Host) ([]cache.Host, error) {
	devices, err := c.api.GetDevices(false)
	if err != nil {
		return hosts, fmt.Errorf("read devices: %w", err)
	}

	for _, device := range *devices {
		if device.Type != "gateway" {
			continue
		}

		// Only the gateway needs its details, so GetDevices does not read them for every device.
		if err := c.api.GetDeviceDetails(&device); err != nil {
			return hosts, fmt.Errorf("read gateway: %w", err)
		}

		for _, lan := range device.LanClientStats {
			hosts = c.add(hosts, device.Name, lan.IP)
		}

		return hosts, nil
	}

	return hosts, nil
}

// addFixed adds the configured hosts to hosts. Their domains can change with the networks.
func (c *Crawler) addFixed(hosts []cache.Host) []cache.Host {
	c.fixed = make(map[string]netip.Addr, len(c.cfg.Host))

	for _, n := range slices.Sorted(maps.Keys(c.cfg.Host)) {
		h := c.cfg.Host[n]

		host, addr, ok := c.resolve(h.Name, h.IP)
		if !ok {
			slog.Warn("fixed host ignored, it needs a usable name and an address in a network", "name", h.Name, "ip", h.IP)

			continue
		}

		c.fixed[host] = addr
		hosts = append(hosts, cache.Host{Name: host, Addr: addr})
	}

	return hosts
}

// add adds a host that the controller reports to hosts, unless its name or its address belongs to a fixed host.
func (c *Crawler) add(hosts []cache.Host, name, ip string) []cache.Host {
	host, addr, ok := c.resolve(name, ip)
	if !ok {
		return hosts
	}

	for fixedHost, fixedAddr := range c.fixed {
		if host == fixedHost || addr == fixedAddr {
			slog.Debug("the fixed host takes precedence", "name", host, "ip", addr, "fixed", fixedHost, "address", fixedAddr)

			return hosts
		}
	}

	return append(hosts, cache.Host{Name: host, Addr: addr})
}

// resolve returns the host name for the name and the address of a device.
func (c *Crawler) resolve(name, ip string) (host string, addr netip.Addr, ok bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() {
		slog.Debug("host without an IPv4 address", "name", name, "ip", ip)

		return "", addr, false
	}

	domain, ok := c.domains.Domain(addr)
	if !ok {
		slog.Debug("no network for host", "name", name, "ip", ip)

		return "", addr, false
	}

	host = c.converter.Convert(name)
	if domain != "" {
		host += "." + domain
	}

	if !hostname.Valid(host) {
		slog.Warn("invalid host name", "name", name, "converted", host)

		return "", addr, false
	}

	slog.Debug("host", "name", host, "ip", ip)

	return host, addr, true
}
