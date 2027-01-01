package cache

import (
	"net/netip"
	"testing"
)

func TestCache(t *testing.T) {
	c := New()
	first, second := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")

	if _, ok := c.Addr("host"); ok {
		t.Error("an empty cache has an address")
	}

	if _, ok := c.Name(first); ok {
		t.Error("an empty cache has a name")
	}

	c.Update(Host{Name: "host", Addr: first})
	c.Update(Host{Name: "host", Addr: second})
	c.Update(Host{Name: "other", Addr: first})

	if addr, _ := c.Addr("host"); addr != second {
		t.Errorf("host has %s", addr)
	}

	if name, _ := c.Name(first); name != "other" {
		t.Errorf("%s is %q", first, name)
	}

	if names, addrs := c.Len(); names != 2 || addrs != 2 {
		t.Errorf("%d names, %d addresses", names, addrs)
	}

	if name, _ := c.Name(second); name != "host" {
		t.Errorf("%s is %q", second, name)
	}
}

func TestUpdateRemovesOutdatedEntries(t *testing.T) {
	first, second := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")

	for name, test := range map[string]struct {
		rounds [][]Host
		addrs  map[string]netip.Addr
		names  map[netip.Addr]string
	}{
		"host moves": {
			rounds: [][]Host{{{"laptop", first}}, {{"laptop", second}}},
			addrs:  map[string]netip.Addr{"laptop": second},
			names:  map[netip.Addr]string{first: "", second: "laptop"},
		},
		"address of a disconnected host is reused": {
			rounds: [][]Host{{{"laptop", first}}, {{"phone", first}}},
			addrs:  map[string]netip.Addr{"laptop": {}, "phone": first},
			names:  map[netip.Addr]string{first: "phone"},
		},
		"hosts swap their addresses": {
			rounds: [][]Host{{{"laptop", first}, {"phone", second}}, {{"laptop", second}, {"phone", first}}},
			addrs:  map[string]netip.Addr{"laptop": second, "phone": first},
			names:  map[netip.Addr]string{first: "phone", second: "laptop"},
		},
		"disconnected host stays": {
			rounds: [][]Host{{{"laptop", first}}, {{"phone", second}}},
			addrs:  map[string]netip.Addr{"laptop": first, "phone": second},
			names:  map[netip.Addr]string{first: "laptop", second: "phone"},
		},
		"host with two addresses": {
			rounds: [][]Host{{{"router", first}, {"router", second}}, {{"router", first}, {"router", second}}},
			addrs:  map[string]netip.Addr{"router": second},
			names:  map[netip.Addr]string{first: "router", second: "router"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := New()
			for _, hosts := range test.rounds {
				c.Update(hosts...)
			}

			for host, want := range test.addrs {
				if got, ok := c.Addr(host); got != want || ok != want.IsValid() {
					t.Errorf("%s has %s (%t), want %s", host, got, ok, want)
				}
			}

			for addr, want := range test.names {
				if got, ok := c.Name(addr); got != want || ok != (want != "") {
					t.Errorf("%s is %q (%t), want %q", addr, got, ok, want)
				}
			}
		})
	}
}
