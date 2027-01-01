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
# HELP omadasitedns_queries_total Queries answered since the start. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_total counter
omadasitedns_queries_total{result="hit"} %d
omadasitedns_queries_total{result="miss"} %d
# HELP omadasitedns_queries_last_hour Queries answered in the last 60 minutes. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_last_hour gauge
omadasitedns_queries_last_hour{result="hit"} %d
omadasitedns_queries_last_hour{result="miss"} %d
# HELP omadasitedns_queries_last_24_hours Queries answered in the last 24 hours. A hit is a known name or address, a miss is not.
# TYPE omadasitedns_queries_last_24_hours gauge
omadasitedns_queries_last_24_hours{result="hit"} %d
omadasitedns_queries_last_24_hours{result="miss"} %d
`
)

// Lengths of the windows in minutes.
const (
	hour = 60
	day  = 24 * hour
)

type counts struct{ hits, misses uint64 }

func (c *counts) count(hit bool) {
	if hit {
		c.hits++
	} else {
		c.misses++
	}
}

func (c *counts) add(other counts) {
	c.hits += other.hits
	c.misses += other.misses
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
	minutes [day]minute // a minute is at its number modulo day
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

	current := &m.minutes[now%day]
	if current.number != now {
		*current = minute{number: now}
	}

	current.count(hit)
	m.total.count(hit)
}

// queries returns the queries since the start, of the last hour and of the last 24 hours.
func (m *Metrics) queries() (total, lastHour, lastDay counts) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.minute()

	for _, past := range &m.minutes {
		if past.number > now-hour {
			lastHour.add(past.counts)
		}

		if past.number > now-day {
			lastDay.add(past.counts)
		}
	}

	return m.total, lastHour, lastDay
}

// minute returns the number of the current minute. It does not depend on changes of the system time.
func (m *Metrics) minute() int64 {
	return int64(time.Since(m.start) / time.Minute)
}

// ServeHTTP writes all metrics.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	names, addrs := m.cache.Len()
	total, lastHour, lastDay := m.queries()

	w.Header().Set("Content-Type", contentType)

	if _, err := fmt.Fprintf(w, format, names, addrs, total.hits, total.misses,
		lastHour.hits, lastHour.misses, lastDay.hits, lastDay.misses); err != nil {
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
