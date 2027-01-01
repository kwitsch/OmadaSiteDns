// Package metrics counts the answered queries and serves the optional Prometheus endpoint.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
)

const (
	path            = "/metrics"
	requestTimeout  = 10 * time.Second
	shutdownTimeout = 2 * time.Second

	contentType = "text/plain; version=0.0.4; charset=utf-8"
	// The text format of Prometheus. Names and labels are used in dashboards. Do not change them.
	format = `# HELP omadasitedns_cache_entries Known hosts by the record type they answer.
# TYPE omadasitedns_cache_entries gauge
omadasitedns_cache_entries{type="A"} %d
omadasitedns_cache_entries{type="PTR"} %d
# HELP omadasitedns_queries_total Answered queries. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_total counter
omadasitedns_queries_total{result="hit"} %d
omadasitedns_queries_total{result="miss"} %d
# HELP omadasitedns_queries_last_hour Queries answered in the last 60 minutes, with a resolution of one minute.
# TYPE omadasitedns_queries_last_hour gauge
omadasitedns_queries_last_hour{result="hit"} %d
omadasitedns_queries_last_hour{result="miss"} %d
`
)

// window is the number of minutes in the values for the last hour.
const window = 60

type counts struct{ hits, misses uint64 }

func (c *counts) add(hit bool) {
	if hit {
		c.hits++
	} else {
		c.misses++
	}
}

// minute holds the queries of one minute, numbered from the start of the service.
type minute struct {
	number int64
	counts
}

// Metrics holds the counters. It is safe for concurrent use.
type Metrics struct {
	cache *cache.Cache
	start time.Time

	mu      sync.Mutex
	total   counts
	minutes [window]minute // a minute is at its number modulo window
}

// New returns Metrics that report the size of c.
func New(c *cache.Cache) *Metrics {
	return &Metrics{cache: c, start: time.Now()}
}

// CountQuery counts an answered query. It is a hit if the name or address is known.
func (m *Metrics) CountQuery(hit bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.minute()

	current := &m.minutes[now%window]
	if current.number != now {
		*current = minute{number: now}
	}

	current.add(hit)
	m.total.add(hit)
}

// queries returns the queries since the start and those of the last hour.
func (m *Metrics) queries() (total, lastHour counts) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.minute()

	for _, past := range m.minutes {
		if past.number > now-window {
			lastHour.hits += past.hits
			lastHour.misses += past.misses
		}
	}

	return m.total, lastHour
}

// minute returns the number of the current minute. It does not depend on changes of the system time.
func (m *Metrics) minute() int64 {
	return int64(time.Since(m.start) / time.Minute)
}

// ServeHTTP writes all metrics.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	names, addrs := m.cache.Len()
	total, lastHour := m.queries()

	w.Header().Set("Content-Type", contentType)

	if _, err := fmt.Fprintf(w, format, names, addrs, total.hits, total.misses,
		lastHour.hits, lastHour.misses); err != nil {
		slog.Debug("metrics not sent", "error", err)
	}
}

// Start serves the metrics at address until stop is called. A later failure of the endpoint
// is only logged, because the DNS server does not depend on it.
func (m *Metrics) Start(ctx context.Context, address string) (stop func(), err error) {
	var listen net.ListenConfig

	listener, err := listen.Listen(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("start metrics endpoint: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET "+path, m)

	server := &http.Server{Handler: mux, ReadTimeout: requestTimeout, WriteTimeout: requestTimeout}
	done := make(chan struct{})

	go func() {
		defer close(done)

		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics endpoint failed", "error", err)
		}
	}()

	slog.Info("metrics endpoint started", "address", listener.Addr().String(), "path", path)

	return func() {
		timeout, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()

		if err := server.Shutdown(timeout); err != nil {
			slog.Debug("stop metrics endpoint", "error", err)

			_ = server.Close()
		}

		<-done
	}, nil
}
