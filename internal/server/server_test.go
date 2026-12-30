package server

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
	"github.com/kwitsch/OmadaSiteDns/internal/config"
)

// start runs a server on a free local port and returns its addresses.
func start(t *testing.T, cfg config.Server) (udp, tcp string) {
	t.Helper()

	hosts := cache.New()
	hosts.Update(cache.Host{Name: "nas.home", Addr: netip.MustParseAddr("192.0.2.7")})

	s, err := Listen(t.Context(), "127.0.0.1:0", cfg, hosts, nil)
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- s.Serve(ctx) }()

	t.Cleanup(func() {
		stop()

		if err := <-done; err != nil {
			t.Errorf("server ended with %v", err)
		}
	})

	if s.udp != nil {
		udp = s.udp.LocalAddr().String()
	}

	if s.tcp != nil {
		tcp = s.tcp.Addr().String()
	}

	return udp, tcp
}

func TestAnswers(t *testing.T) {
	udp, tcp := start(t, config.Server{TTL: 5 * time.Minute, UDP: true, TCP: true})

	const (
		name    = "NAS.home."
		reverse = "7.2.0.192.in-addr.arpa."
	)

	for _, test := range []struct {
		name  string
		qtype uint16
		rcode int
		want  string
	}{
		{name, dns.TypeA, dns.RcodeSuccess, "NAS.home.\t300\tIN\tA\t192.0.2.7"},
		{reverse, dns.TypePTR, dns.RcodeSuccess, reverse + "\t300\tIN\tPTR\tnas.home."},
		// the name exists, only not with this type
		{name, dns.TypeAAAA, dns.RcodeSuccess, ""},
		{reverse, dns.TypeA, dns.RcodeSuccess, ""},
		{"other.home.", dns.TypeA, dns.RcodeNameError, ""},
		{"other.home.", dns.TypeAAAA, dns.RcodeNameError, ""},
		{"8.2.0.192.in-addr.arpa.", dns.TypePTR, dns.RcodeNameError, ""},
		{"2.0.192.in-addr.arpa.", dns.TypePTR, dns.RcodeNameError, ""},
		{"7.2.0.192.", dns.TypePTR, dns.RcodeNameError, ""},
	} {
		for network, address := range map[string]string{"udp": udp, "tcp": tcp} {
			client := &dns.Client{Net: network}

			response, _, err := client.Exchange(new(dns.Msg).SetQuestion(test.name, test.qtype), address)
			if err != nil {
				t.Fatal(err)
			}

			got := ""
			var gotSb86 strings.Builder
			for _, record := range response.Answer {
				gotSb86.WriteString(record.String())
			}
			got += gotSb86.String()

			if response.Rcode != test.rcode || got != test.want {
				t.Errorf("%s %s %s: %s %q", network, test.name, dns.TypeToString[test.qtype], dns.RcodeToString[response.Rcode], got)
			}
		}
	}
}

func TestOneProtocol(t *testing.T) {
	if udp, tcp := start(t, config.Server{UDP: true}); udp == "" || tcp != "" {
		t.Errorf("UDP %q, TCP %q", udp, tcp)
	}

	if udp, tcp := start(t, config.Server{TCP: true}); udp != "" || tcp == "" {
		t.Errorf("UDP %q, TCP %q", udp, tcp)
	}
}

func TestPortInUse(t *testing.T) {
	udp, tcp := start(t, config.Server{UDP: true, TCP: true})

	if _, err := Listen(t.Context(), udp, config.Server{UDP: true}, cache.New(), nil); err == nil {
		t.Error("no error for UDP")
	}

	if _, err := Listen(t.Context(), tcp, config.Server{UDP: true, TCP: true}, cache.New(), nil); err == nil {
		t.Error("no error for TCP")
	}
}

func TestFailureIsReported(t *testing.T) {
	s, err := Listen(t.Context(), "127.0.0.1:0", config.Server{UDP: true, TCP: true}, cache.New(), nil)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- s.Serve(t.Context()) }()

	s.tcp.Close()

	if err := <-done; err == nil {
		t.Error("no error")
	}
}

func TestClientAddr(t *testing.T) {
	for _, test := range []struct {
		addr net.Addr
		want string
	}{
		{&net.UDPAddr{IP: net.ParseIP("::ffff:192.0.2.1")}, "192.0.2.1"},
		{&net.TCPAddr{IP: net.ParseIP("2001:db8::1")}, "2001:db8::1"},
		{&net.UnixAddr{}, "0.0.0.0"},
	} {
		if got := clientAddr(test.addr).String(); got != test.want {
			t.Errorf("got %s, want %s", got, test.want)
		}
	}
}
