package metrics

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
)

const empty = `# HELP omadasitedns_cache_entries Known hosts by the record type they answer.
# TYPE omadasitedns_cache_entries gauge
omadasitedns_cache_entries{type="A"} 0
omadasitedns_cache_entries{type="PTR"} 0
# HELP omadasitedns_queries_total Answered queries. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_total counter
omadasitedns_queries_total{result="hit"} 0
omadasitedns_queries_total{result="miss"} 0
`

const filled = `# HELP omadasitedns_cache_entries Known hosts by the record type they answer.
# TYPE omadasitedns_cache_entries gauge
omadasitedns_cache_entries{type="A"} 1
omadasitedns_cache_entries{type="PTR"} 2
# HELP omadasitedns_queries_total Answered queries. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_total counter
omadasitedns_queries_total{result="hit"} 2
omadasitedns_queries_total{result="miss"} 1
`

func TestOutput(t *testing.T) {
	hosts := cache.New()
	m := New(hosts)

	get := func() string {
		recorder := httptest.NewRecorder()
		m.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))

		if got := recorder.Header().Get("Content-Type"); got != "text/plain; version=0.0.4; charset=utf-8" {
			t.Errorf("content type %q", got)
		}

		return recorder.Body.String()
	}

	if got := get(); got != empty {
		t.Errorf("got %s", got)
	}

	// The host changed its address.
	hosts.Update("nas.home", netip.MustParseAddr("192.0.2.7"))
	hosts.Update("nas.home", netip.MustParseAddr("192.0.2.8"))
	m.CountQuery(true)
	m.CountQuery(true)
	m.CountQuery(false)

	if got := get(); got != filled {
		t.Errorf("got %s", got)
	}
}

func TestEndpoint(t *testing.T) {
	// A free port. Nothing else in this test opens one.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	address := listener.Addr().String()
	m := New(cache.New())

	if _, err := m.Start(t.Context(), address); err == nil {
		t.Error("no error for a port in use")
	}

	listener.Close()

	stop, err := m.Start(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		method, path string
		status       int
		body         string
	}{
		{http.MethodGet, "/metrics", http.StatusOK, empty},
		{http.MethodPost, "/metrics", http.StatusMethodNotAllowed, "Method Not Allowed\n"},
		{http.MethodGet, "/", http.StatusNotFound, "404 page not found\n"},
	} {
		request, err := http.NewRequest(test.method, "http://"+address+test.path, nil)
		if err != nil {
			t.Fatal(err)
		}

		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}

		body, err := io.ReadAll(response.Body)
		response.Body.Close()

		if err != nil || response.StatusCode != test.status || string(body) != test.body {
			t.Errorf("%s %s: %d %q, error %v", test.method, test.path, response.StatusCode, body, err)
		}
	}

	stop()

	if conn, err := net.Dial("tcp", address); err == nil {
		conn.Close()
		t.Error("the port is still open")
	}
}
