// Package querylog writes the answered queries to InfluxDB.
package querylog

import (
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"time"

	influxdb2 "github.com/influxdata/influxdb-client-go/v2"
	"github.com/miekg/dns"
	"golang.org/x/net/publicsuffix"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
	"github.com/kwitsch/OmadaSiteDns/internal/config"
)

const (
	// application is a value in existing databases. Do not change it.
	application = "omadaclient"
	queueSize   = 1000
)

// Entry is an answered query.
type Entry struct {
	Client   netip.Addr
	Request  *dns.Msg
	Response *dns.Msg
	Start    time.Time
	Duration time.Duration
}

// Logger writes entries in the background. A nil Logger drops them.
type Logger struct {
	cache       *cache.Cache
	measurement string
	client      influxdb2.Client
	queue       chan Entry
	stop        chan struct{}
	workers     sync.WaitGroup
}

// New starts a Logger that writes to the measurement. It returns nil if the query log is disabled.
func New(cfg config.Logger, measurement string, c *cache.Cache) *Logger {
	if !cfg.Enabled() {
		return nil
	}

	l := &Logger{
		cache:       c,
		measurement: measurement,
		client:      influxdb2.NewClient(cfg.URL, cfg.Token),
		queue:       make(chan Entry, queueSize),
		stop:        make(chan struct{}),
	}

	api := l.client.WriteAPI(cfg.Org, cfg.Bucket)
	failures := api.Errors()
	write := func(e Entry) {
		api.WritePoint(influxdb2.NewPoint(l.measurement, nil, l.fields(e), e.Start))
	}

	l.workers.Go(func() {
		for err := range failures { // ends when the client is closed
			slog.Error("write query log", "error", err)
		}
	})
	l.workers.Go(func() {
		defer l.client.Close()

		for {
			select {
			case e := <-l.queue:
				write(e)
			case <-l.stop:
				for {
					select {
					case e := <-l.queue:
						write(e)
					default:
						return
					}
				}
			}
		}
	})

	return l
}

// Log adds an entry. It never blocks: when the database is too slow, entries are dropped.
func (l *Logger) Log(e Entry) {
	if l == nil {
		return
	}

	select {
	case l.queue <- e:
	default:
		slog.Warn("query log is full, entry dropped")
	}
}

// Close writes the remaining entries.
func (l *Logger) Close() {
	if l == nil {
		return
	}

	close(l.stop)
	l.workers.Wait()
}

func (l *Logger) fields(e Entry) map[string]any {
	reason, responseType := "Resolved", "RESOLVED"
	if e.Response.Rcode == dns.RcodeNameError {
		reason, responseType = "Unknown", "UNKNOWN"
	}

	client := e.Client.String()

	clientName, ok := l.cache.Name(e.Client)
	if !ok {
		clientName = client
	}

	question := e.Request.Question[0]
	name := strings.TrimSuffix(strings.ToLower(question.Name), ".")
	registered, _ := publicsuffix.EffectiveTLDPlusOne(name) // empty for names without one

	return map[string]any{
		"ClientIP":      client,
		"ClientName":    clientName,
		"DurationMs":    e.Duration.Milliseconds(),
		"Reason":        reason,
		"ResponseType":  responseType,
		"QuestionType":  dns.TypeToString[question.Qtype],
		"QuestionName":  name,
		"EffectiveTLDP": registered,
		"Answer":        answerText(e.Response.Answer),
		"ResponseCode":  dns.RcodeToString[e.Response.Rcode],
		"Application":   application,
	}
}

func answerText(answer []dns.RR) string {
	texts := make([]string, len(answer))

	for i, record := range answer {
		switch r := record.(type) {
		case *dns.A:
			texts[i] = fmt.Sprintf("A (%s)", r.A)
		case *dns.PTR:
			texts[i] = fmt.Sprintf("PTR (%s)", r.Ptr)
		default:
			texts[i] = record.String()
		}
	}

	return strings.Join(texts, ", ")
}
