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

	c.Update("host", first)
	c.Update("host", second)
	c.Update("other", first)

	if addr, _ := c.Addr("host"); addr != second {
		t.Errorf("host has %s", addr)
	}

	if name, _ := c.Name(first); name != "other" {
		t.Errorf("%s is %q", first, name)
	}

	if name, _ := c.Name(second); name != "host" {
		t.Errorf("%s is %q", second, name)
	}
}
