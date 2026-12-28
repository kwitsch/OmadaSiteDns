package domains

import (
	"net/netip"
	"testing"
)

func check(t *testing.T, s *Store, want map[string]string) {
	t.Helper()

	for ip, domain := range want {
		got, ok := s.Domain(netip.MustParseAddr(ip))
		if !ok {
			got = "none"
		}

		if got != domain {
			t.Errorf("%s: got %q, want %q", ip, got, domain)
		}
	}
}

func TestDomain(t *testing.T) {
	s := New(map[string]string{"GUEST": "Visitors."})
	s.Set([]Network{
		{Name: "wide", Subnet: "192.0.2.1/24", Domain: "Wide"},
		{Name: "narrow", Subnet: "192.0.2.65/28", Domain: "narrow"},
		{Name: "guest", Subnet: "198.51.100.1/24", Domain: "guest"},
		{Name: "bare", Subnet: "203.0.113.1/25"},
		{Name: "vlan"},
		{Name: "broken", Subnet: "x"},
	})
	check(t, s, map[string]string{
		"192.0.2.9":     "wide",
		"192.0.2.70":    "narrow", // overlapping: the smallest network wins
		"198.51.100.7":  "visitors",
		"203.0.113.5":   "",
		"203.0.113.200": "none",
	})
}

// The new name of a network replaces the old one instead of competing with it.
func TestRenamedNetwork(t *testing.T) {
	s := New(nil)
	s.Set([]Network{{Name: "old", Subnet: "192.0.2.1/24", Domain: "old"}})
	s.Set([]Network{{Name: "new", Subnet: "192.0.2.1/24", Domain: "new"}})

	for range 20 {
		check(t, s, map[string]string{"192.0.2.9": "new"})
	}
}
