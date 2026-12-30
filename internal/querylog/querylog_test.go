package querylog

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
	"github.com/kwitsch/OmadaSiteDns/internal/config"
)

func entry(t *testing.T, rcode int, answer ...string) Entry {
	t.Helper()

	request := new(dns.Msg).SetQuestion("NAS.example.com.", dns.TypeA)
	response := new(dns.Msg).SetRcode(request, rcode)

	for _, text := range answer {
		record, err := dns.NewRR(text)
		if err != nil {
			t.Fatal(err)
		}

		response.Answer = append(response.Answer, record)
	}

	return Entry{
		Client:   netip.MustParseAddr("192.0.2.5"),
		Request:  request,
		Response: response,
		Start:    time.Unix(100, 0),
		Duration: 1500 * time.Microsecond,
	}
}

func TestFields(t *testing.T) {
	l := &Logger{cache: cache.New()}

	got := l.fields(entry(t, dns.RcodeSuccess,
		"nas.example.com. A 192.0.2.7", "7.2.0.192.in-addr.arpa. PTR nas.example.com.", "a. 5 IN TXT x"))
	want := map[string]any{
		"ClientIP": "192.0.2.5", "ClientName": "192.0.2.5", "DurationMs": int64(1),
		"Reason": "Resolved", "ResponseType": "RESOLVED", "ResponseCode": "NOERROR",
		"QuestionType": "A", "QuestionName": "nas.example.com", "EffectiveTLDP": "example.com",
		"Answer":      "A (192.0.2.7), PTR (nas.example.com.), a.\t5\tIN\tTXT\t\"x\"",
		"Application": "omadaclient",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	l.cache.Update(cache.Host{Name: "laptop.home", Addr: netip.MustParseAddr("192.0.2.5")})

	got = l.fields(entry(t, dns.RcodeNameError))
	if got["ClientName"] != "laptop.home" || got["Reason"] != "Unknown" || got["ResponseType"] != "UNKNOWN" ||
		got["ResponseCode"] != "NXDOMAIN" || got["Answer"] != "" {
		t.Errorf("got %v", got)
	}
}

func TestCloseWritesTheRemainingEntries(t *testing.T) {
	lines := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		lines <- r.URL.Path + " " + r.FormValue("org") + " " + r.FormValue("bucket") + " " +
			r.Header.Get("Authorization") + " " + string(body)

		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	l := New(config.Logger{URL: server.URL, Token: "t", Org: "o", Bucket: "b"}, "dns", cache.New())
	for range 3 {
		l.Log(entry(t, dns.RcodeSuccess))
	}

	l.Close()
	close(lines)

	var got strings.Builder
	for line := range lines {
		got.WriteString(line)
	}

	if !strings.HasPrefix(got.String(), "/api/v2/write o b Token t dns ") || strings.Count(got.String(), "QuestionName=") != 3 {
		t.Errorf("got %q", got.String())
	}
}

// A database that does not answer must not delay the DNS server.
func TestLogNeverBlocks(t *testing.T) {
	l := &Logger{cache: cache.New(), queue: make(chan Entry, 1)}
	done := make(chan struct{})

	go func() {
		defer close(done)

		for range 3 {
			l.Log(Entry{})
		}
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("Log blocks")
	}
}

func TestDisabled(t *testing.T) {
	l := New(config.Logger{}, "dns", cache.New())
	l.Log(Entry{})
	l.Close()

	if l != nil {
		t.Error("a logger without a URL is active")
	}
}
