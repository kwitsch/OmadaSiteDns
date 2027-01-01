// Package cache holds the known hosts.
package cache

import (
	"maps"
	"net/netip"
	"sync"
)

// Host is a name with its address.
type Host struct {
	Name string
	Addr netip.Addr
}

// Cache maps names to addresses and back. It is safe for concurrent use.
type Cache struct {
	mu    sync.RWMutex
	addrs map[string]netip.Addr
	names map[netip.Addr]string
}

// New returns an empty Cache.
func New() *Cache {
	return &Cache{
		addrs: make(map[string]netip.Addr),
		names: make(map[netip.Addr]string),
	}
}

// Update stores the hosts of one round. A name can have more than one address: all of them lead to the name,
// and the name leads to the last one. Pass all hosts of a round at once, because what an earlier round stored
// for the same names and addresses is removed. A host that is not updated any more keeps its last address
// until another host gets it.
func (c *Cache) Update(hosts ...Host) {
	c.mu.Lock()
	defer c.mu.Unlock()

	names := make(map[string]bool, len(hosts))
	addrs := make(map[netip.Addr]bool, len(hosts))

	for _, h := range hosts {
		names[h.Name] = true
		addrs[h.Addr] = true
	}

	maps.DeleteFunc(c.addrs, func(name string, addr netip.Addr) bool { return names[name] || addrs[addr] })
	maps.DeleteFunc(c.names, func(addr netip.Addr, name string) bool { return names[name] || addrs[addr] })

	for _, h := range hosts {
		c.addrs[h.Name] = h.Addr
		c.names[h.Addr] = h.Name
	}
}

// Addr returns the address of a name.
func (c *Cache) Addr(name string) (netip.Addr, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	addr, ok := c.addrs[name]

	return addr, ok
}

// Name returns the name of an address.
func (c *Cache) Name(addr netip.Addr) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	name, ok := c.names[addr]

	return name, ok
}

// Len returns the number of known names and of known addresses. They differ when a name
// has more than one address or an address has more than one name.
func (c *Cache) Len() (names, addrs int) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return len(c.addrs), len(c.names)
}
