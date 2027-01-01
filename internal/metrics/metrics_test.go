package metrics

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
)

const empty = `# HELP omadasitedns_cache_entries Known hosts by the record type they answer.
# TYPE omadasitedns_cache_entries gauge
omadasitedns_cache_entries{type="A"} 0
omadasitedns_cache_entries{type="PTR"} 0
# HELP omadasitedns_queries_total Queries answered since the start. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_total counter
omadasitedns_queries_total{result="hit"} 0
omadasitedns_queries_total{result="miss"} 0
# HELP omadasitedns_queries_last_hour Queries answered in the last 60 minutes. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_last_hour gauge
omadasitedns_queries_last_hour{result="hit"} 0
omadasitedns_queries_last_hour{result="miss"} 0
# HELP omadasitedns_queries_last_24_hours Queries answered in the last 24 hours. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_last_24_hours gauge
omadasitedns_queries_last_24_hours{result="hit"} 0
omadasitedns_queries_last_24_hours{result="miss"} 0
`

const filled = `# HELP omadasitedns_cache_entries Known hosts by the record type they answer.
# TYPE omadasitedns_cache_entries gauge
omadasitedns_cache_entries{type="A"} 1
omadasitedns_cache_entries{type="PTR"} 2
# HELP omadasitedns_queries_total Queries answered since the start. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_total counter
omadasitedns_queries_total{result="hit"} 2
omadasitedns_queries_total{result="miss"} 1
# HELP omadasitedns_queries_last_hour Queries answered in the last 60 minutes. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_last_hour gauge
omadasitedns_queries_last_hour{result="hit"} 2
omadasitedns_queries_last_hour{result="miss"} 1
# HELP omadasitedns_queries_last_24_hours Queries answered in the last 24 hours. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_last_24_hours gauge
omadasitedns_queries_last_24_hours{result="hit"} 2
omadasitedns_queries_last_24_hours{result="miss"} 1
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

	// A gateway in two networks with the same domain.
	hosts.Update(
		cache.Host{Name: "router.home", Addr: netip.MustParseAddr("192.0.2.1")},
		cache.Host{Name: "router.home", Addr: netip.MustParseAddr("198.51.100.1")},
	)
	m.CountQuery(true)
	m.CountQuery(true)
	m.CountQuery(false)

	if got := get(); got != filled {
		t.Errorf("got %s", got)
	}
}

func TestWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(cache.New())

		check := func(wantHour, wantDay counts) {
			t.Helper()

			if _, hour, day := m.queries(); hour != wantHour || day != wantDay {
				t.Errorf("after %s: %+v and %+v, want %+v and %+v", time.Since(m.start), hour, day, wantHour, wantDay)
			}
		}

		m.CountQuery(true)
		time.Sleep(30 * time.Minute)
		m.CountQuery(true)
		m.CountQuery(false)
		check(counts{2, 1}, counts{2, 1})

		time.Sleep(30*time.Minute - time.Second)
		check(counts{2, 1}, counts{2, 1})

		time.Sleep(time.Second) // the first query is one hour old
		check(counts{1, 1}, counts{2, 1})

		time.Sleep(23*time.Hour - time.Second)
		check(counts{}, counts{2, 1})

		time.Sleep(time.Second) // the first query is 24 hours old
		check(counts{}, counts{1, 1})

		m.CountQuery(false) // uses the place of the first query again
		check(counts{0, 1}, counts{1, 2})

		time.Sleep(30 * time.Minute)
		check(counts{0, 1}, counts{0, 1})

		time.Sleep(48 * time.Hour)
		check(counts{}, counts{})

		if total, _, _ := m.queries(); total != (counts{2, 2}) {
			t.Errorf("total %+v", total)
		}
	})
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
