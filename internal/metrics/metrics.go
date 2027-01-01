// Package metrics counts the answered queries and serves the optional Prometheus endpoint.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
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
`
)

// Metrics holds the counters. It is safe for concurrent use.
type Metrics struct {
	cache        *cache.Cache
	hits, misses atomic.Uint64
}

// New returns Metrics that report the size of c.
func New(c *cache.Cache) *Metrics {
	return &Metrics{cache: c}
}

// CountQuery counts an answered query. It is a hit if the name or address is known.
func (m *Metrics) CountQuery(hit bool) {
	if hit {
		m.hits.Add(1)
	} else {
		m.misses.Add(1)
	}
}

// ServeHTTP writes all metrics.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	names, addrs := m.cache.Len()

	w.Header().Set("Content-Type", contentType)

	if _, err := fmt.Fprintf(w, format, names, addrs, m.hits.Load(), m.misses.Load()); err != nil {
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
