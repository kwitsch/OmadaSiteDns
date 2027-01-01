// Package server answers DNS queries from the cache.
package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/miekg/dns"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
	"github.com/kwitsch/OmadaSiteDns/internal/config"
	"github.com/kwitsch/OmadaSiteDns/internal/metrics"
	"github.com/kwitsch/OmadaSiteDns/internal/querylog"
)

const (
	reverseZone     = ".in-addr.arpa"
	maxUDPSize      = 65535
	shutdownTimeout = 2 * time.Second
)

// Server is a DNS server for the hosts in the cache.
type Server struct {
	cache   *cache.Cache
	ttl     uint32
	log     *querylog.Logger
	metrics *metrics.Metrics
	udp     net.PacketConn
	tcp     net.Listener
}

// Listen opens the enabled ports at address. Serve has to be called afterwards.
func Listen(ctx context.Context, address string, cfg config.Server, c *cache.Cache, log *querylog.Logger,
	m *metrics.Metrics,
) (*Server, error) {
	s := &Server{cache: c, ttl: uint32(cfg.TTL / time.Second), log: log, metrics: m} //nolint:gosec // config limits the TTL

	var (
		listen net.ListenConfig
		err    error
	)

	if cfg.UDP {
		if s.udp, err = listen.ListenPacket(ctx, "udp", address); err != nil {
			return nil, fmt.Errorf("start UDP server: %w", err)
		}
	}

	if cfg.TCP {
		if s.tcp, err = listen.Listen(ctx, "tcp", address); err != nil {
			if s.udp != nil {
				_ = s.udp.Close()
			}

			return nil, fmt.Errorf("start TCP server: %w", err)
		}
	}

	return s, nil
}

// Serve answers queries until ctx is done or a server fails.
func (s *Server) Serve(ctx context.Context) error {
	var servers []*dns.Server
	if s.udp != nil {
		servers = append(servers, &dns.Server{PacketConn: s.udp, UDPSize: maxUDPSize})
	}

	if s.tcp != nil {
		servers = append(servers, &dns.Server{Listener: s.tcp})
	}

	stopped := make(chan error, len(servers))

	for _, server := range servers {
		started := make(chan struct{})
		server.Handler = s
		server.NotifyStartedFunc = func() { close(started) }

		go func() { stopped <- server.ActivateAndServe() }()

		select {
		case <-started: // a server can only be shut down after that
		case err := <-stopped:
			return err
		}
	}

	slog.Info("DNS server started", "udp", s.udp != nil, "tcp", s.tcp != nil)

	var err error

	select {
	case <-ctx.Done():
	case err = <-stopped:
	}

	timeout, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()

	for _, server := range servers {
		if err := server.ShutdownContext(timeout); err != nil {
			slog.Debug("stop DNS server", "error", err)
		}
	}

	return err
}

// ServeDNS answers one query.
func (s *Server) ServeDNS(w dns.ResponseWriter, request *dns.Msg) {
	start := time.Now()
	response := s.answer(request)
	duration := time.Since(start)

	if err := w.WriteMsg(response); err != nil {
		slog.Warn("answer not sent", "error", err)
	}

	s.metrics.CountQuery(response.Rcode != dns.RcodeNameError)

	client := clientAddr(w.RemoteAddr())
	question := request.Question[0]
	slog.Debug("query", "client", client, "name", question.Name, "type", dns.TypeToString[question.Qtype],
		"result", dns.RcodeToString[response.Rcode], "answers", len(response.Answer))
	s.log.Log(querylog.Entry{Client: client, Request: request, Response: response, Start: start, Duration: duration})
}

func (s *Server) answer(request *dns.Msg) *dns.Msg {
	response := new(dns.Msg).SetReply(request)
	question := request.Question[0] // the DNS library rejects requests without exactly one question
	name := strings.TrimSuffix(strings.ToLower(question.Name), ".")
	header := dns.RR_Header{Name: question.Name, Rrtype: question.Qtype, Class: dns.ClassINET, Ttl: s.ttl}

	if addr, ok := s.cache.Addr(name); ok {
		// A name with an address but without the requested type is an empty answer. NXDOMAIN
		// would tell the client that the name does not exist at all.
		if question.Qtype == dns.TypeA {
			response.Answer = []dns.RR{&dns.A{Hdr: header, A: addr.AsSlice()}}
		}

		return response
	}

	if addr, ok := reverseAddr(name); ok {
		if host, ok := s.cache.Name(addr); ok {
			if question.Qtype == dns.TypePTR {
				response.Answer = []dns.RR{&dns.PTR{Hdr: header, Ptr: dns.Fqdn(host)}}
			}

			return response
		}
	}

	return response.SetRcode(request, dns.RcodeNameError)
}

// reverseAddr returns the address of a name such as 1.2.0.192.in-addr.arpa.
func reverseAddr(name string) (netip.Addr, bool) {
	reversed, ok := strings.CutSuffix(name, reverseZone)
	if !ok {
		return netip.Addr{}, false
	}

	addr, err := netip.ParseAddr(reversed)
	if err != nil || !addr.Is4() {
		return netip.Addr{}, false
	}

	b := addr.As4()

	return netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]}), true
}

func clientAddr(addr net.Addr) netip.Addr {
	if a, ok := addr.(interface{ AddrPort() netip.AddrPort }); ok {
		return a.AddrPort().Addr().Unmap()
	}

	return netip.IPv4Unspecified()
}
