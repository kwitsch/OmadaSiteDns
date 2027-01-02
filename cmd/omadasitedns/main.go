// Command omadasitedns is a DNS server for the hosts of an Omada site.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no time zones for TZ

	"github.com/kwitsch/omadaclient"
	"github.com/miekg/dns"

	"github.com/kwitsch/OmadaSiteDns/internal/cache"
	"github.com/kwitsch/OmadaSiteDns/internal/config"
	"github.com/kwitsch/OmadaSiteDns/internal/crawler"
	"github.com/kwitsch/OmadaSiteDns/internal/metrics"
	"github.com/kwitsch/OmadaSiteDns/internal/querylog"
	"github.com/kwitsch/OmadaSiteDns/internal/server"
)

const (
	address        = ":53"
	metricsAddress = ":4000"
	healthAddress  = "127.0.0.1:53"
	secretsDir     = "/run/secrets"

	// healthName is in a reserved domain and is only used to see whether the server answers.
	healthName = "healthcheck.invalid."

	// stopTimeout is how long a request to the controller can delay the end of the service.
	stopTimeout = 5 * time.Second

	// healthTimeout is how long the healthcheck waits for each enabled protocol.
	healthTimeout = 2 * time.Second
)

// Exit codes.
const (
	exitOK = iota
	exitConfig
	exitController
	exitCrawler
	exitServer
	exitHealth
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(context.Background(), os.Environ(), os.DirFS(secretsDir), healthAddress))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := waitForEnd(ctx, func() int { return run(ctx, os.Environ(), os.DirFS(secretsDir), address, metricsAddress) })

	stop()
	os.Exit(code)
}

// waitForEnd returns the result of service. After the end of ctx it waits only for stopTimeout,
// because a request to the controller cannot be canceled.
func waitForEnd(ctx context.Context, service func() int) int {
	done := make(chan int, 1)

	go func() { done <- service() }()

	select {
	case code := <-done:
		return code
	case <-ctx.Done():
	}

	select {
	case code := <-done:
		return code
	case <-time.After(stopTimeout):
		slog.Warn("stopped without waiting for the controller or the query log")

		return exitOK
	}
}

// healthcheck checks that the configured DNS server answers on address and returns the exit code.
func healthcheck(ctx context.Context, environ []string, secrets fs.FS, address string) int {
	cfg, err := config.Load(environ, secrets)
	if err != nil {
		slog.Error("invalid configuration", "error", err)

		return exitConfig
	}

	if err := checkServer(ctx, address, cfg.Server); err != nil {
		slog.Error("healthcheck failed", "error", err)

		return exitHealth
	}

	return exitOK
}

// checkServer asks every enabled protocol for a name that need not exist.
func checkServer(ctx context.Context, address string, cfg config.Server) error {
	var errs []error

	for _, transport := range []struct {
		network string
		enabled bool
	}{{"udp", cfg.UDP}, {"tcp", cfg.TCP}} {
		if !transport.enabled {
			continue
		}

		queryCtx, cancel := context.WithTimeout(ctx, healthTimeout)
		client := &dns.Client{Net: transport.network}
		response, _, err := client.ExchangeContext(queryCtx, new(dns.Msg).SetQuestion(healthName, dns.TypeA), address)
		cancel()

		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", transport.network, err))

			continue
		}

		if !response.Response {
			errs = append(errs, fmt.Errorf("%s: not a DNS response", transport.network))
		}
	}

	return errors.Join(errs...)
}

// run serves the site until ctx is done and returns the exit code.
func run(ctx context.Context, environ []string, secrets fs.FS, address, metricsAddress string) int {
	cfg, err := config.Load(environ, secrets)
	if err != nil {
		slog.Error("invalid configuration", "error", err)

		return exitConfig
	}

	if cfg.Verbose > 0 {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	api, err := connect(cfg.Site, cfg.Verbose > 1)
	if err != nil {
		slog.Error("connect to controller", "error", err)

		return exitController
	}

	hosts := cache.New()

	crawl, err := crawler.New(api, hosts, cfg.Crawler)
	if err != nil {
		slog.Error("invalid configuration", "error", err)

		return exitConfig
	}

	queries := querylog.New(cfg.Logger, os.Getenv("HOSTNAME"), hosts)
	defer queries.Close()

	counters := metrics.New(hosts)

	if cfg.Prometheus.Enable {
		stop, err := counters.Start(ctx, metricsAddress)
		if err != nil {
			slog.Error("server failed", "error", err)

			return exitServer
		}
		defer stop()
	}

	dnsServer, err := server.Listen(ctx, address, cfg.Server, hosts, queries, counters)
	if err != nil {
		slog.Error("server failed", "error", err)

		return exitServer
	}

	return serve(ctx, dnsServer, crawl)
}

// connect returns a client for the Open API, or for the web API if the login is a user name.
func connect(site config.Site, verbose bool) (crawler.API, error) {
	if site.OpenAPI() {
		return omadaclient.NewOpenAPIClient(site.URL, site.Site, omadaclient.OpenAPICredentials{
			APIKey: site.APIKey, ClientID: site.ClientID, ClientSecret: site.ClientSecret,
		}, site.SkipVerify, verbose)
	}

	return omadaclient.NewSiteClient(site.URL, site.Site, site.Username, site.Password, site.SkipVerify, verbose)
}

// serve runs both parts until ctx is done or one of them fails.
func serve(ctx context.Context, dnsServer *server.Server, crawl *crawler.Crawler) int {
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	served, crawled := make(chan error, 1), make(chan error, 1)

	go func() { served <- dnsServer.Serve(ctx) }()
	go func() { crawled <- crawl.Run(ctx) }()

	var err error

	// The other part ends as well: the crawler closes the session on the controller, the server its ports.
	select {
	case err = <-served:
		stop()

		if crawlErr := <-crawled; crawlErr != nil {
			slog.Warn("crawler failed", "error", crawlErr)
		}

		if err != nil {
			slog.Error("server failed", "error", err)

			return exitServer
		}
	case err = <-crawled:
		stop()

		if serveErr := <-served; serveErr != nil {
			slog.Warn("server failed", "error", serveErr)
		}

		if err != nil {
			slog.Error("crawler failed", "error", err)

			return exitCrawler
		}
	}

	return exitOK
}
