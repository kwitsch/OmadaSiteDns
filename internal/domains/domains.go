// Package domains finds the domain of an address by the network it belongs to.
package domains

import (
	"log/slog"
	"net/netip"
	"strings"

	"github.com/kwitsch/OmadaSiteDns/internal/hostname"
)

// Network is a network of the site. Subnet is the address of its gateway with the prefix length.
type Network struct {
	Name   string
	Subnet string
	Domain string
}

// Store holds the networks of the site. It is not safe for concurrent use.
type Store struct {
	overrides map[string]string
	networks  []network
}

type network struct {
	prefix netip.Prefix
	domain string
}

// New returns a Store without networks. The overrides map the names of networks to the domains they get.
func New(overrides map[string]string) *Store {
	s := &Store{overrides: make(map[string]string, len(overrides))}
	for name, domain := range overrides {
		s.overrides[strings.ToLower(name)] = domain
	}

	return s
}

// Set replaces all networks.
func (s *Store) Set(networks []Network) {
	s.networks = nil

	for _, n := range networks {
		// A network without a gateway, for example a pure VLAN, has no subnet.
		if n.Subnet == "" {
			continue
		}

		prefix, err := netip.ParsePrefix(n.Subnet)
		if err != nil {
			slog.Warn("network ignored", "network", n.Name, "error", err)

			continue
		}

		domain, ok := s.overrides[strings.ToLower(n.Name)]
		if !ok {
			domain = n.Domain
		}

		domain = hostname.NormalizeDomain(domain)
		slog.Debug("network", "name", n.Name, "subnet", prefix.Masked(), "domain", domain)
		s.networks = append(s.networks, network{prefix: prefix.Masked(), domain: domain})
	}
}

// Domain returns the domain of the smallest network with addr. It is empty for a network without a domain.
func (s *Store) Domain(addr netip.Addr) (domain string, ok bool) {
	bits := -1

	for _, n := range s.networks {
		if n.prefix.Contains(addr) && n.prefix.Bits() > bits {
			domain, bits = n.domain, n.prefix.Bits()
		}
	}

	return domain, bits >= 0
}
