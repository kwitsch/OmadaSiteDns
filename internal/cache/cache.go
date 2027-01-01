// Package cache holds the known hosts.
package cache

import (
	"net/netip"
	"sync"
)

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

// Update stores a host. A host that is not updated any more keeps its last address.
func (c *Cache) Update(name string, addr netip.Addr) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.addrs[name] = addr
	c.names[addr] = name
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

// Len returns the number of known names and of known addresses. They differ when a host
// changed its address or an address has more than one name.
func (c *Cache) Len() (names, addrs int) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return len(c.addrs), len(c.names)
}
