package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/miekg/dns"

	"github.com/kwitsch/OmadaSiteDns/internal/fakeomada"
)

var userLogin = []string{"OSD_SITE_USERNAME=" + fakeomada.Username, "OSD_SITE_PASSWORD=" + fakeomada.Password}

func environ(url string, more ...string) []string {
	return append([]string{"OSD_SITE_URL=" + url, "OSD_SITE_SITE=" + fakeomada.Site, "OSD_SITE_SKIPVERIFY=True"}, more...)
}

func startController(t *testing.T) (*fakeomada.Controller, *httptest.Server) {
	t.Helper()

	controller := fakeomada.New()
	server := httptest.NewTLSServer(controller)
	t.Cleanup(server.Close)

	return controller, server
}

// freeAddress returns a local address that is free for UDP and TCP.
func freeAddress(t *testing.T) string {
	t.Helper()

	for range 20 {
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}

		address := conn.LocalAddr().String()
		listener, err := net.Listen("tcp", address)
		conn.Close()

		if err == nil {
			listener.Close()

			return address
		}
	}

	t.Fatal("no free port")

	return ""
}

func TestService(t *testing.T) {
	for name, login := range map[string][]string{
		"API key": {"OSD_SITE_APIKEY=" + fakeomada.APIKey},
		"client":  {"OSD_SITE_CLIENTID=" + fakeomada.ClientID, "OSD_SITE_CLIENTSECRET=" + fakeomada.ClientSecret},
		"user":    userLogin,
	} {
		t.Run(name, func(t *testing.T) { testService(t, login) })
	}
}

func testService(t *testing.T, login []string) {
	t.Helper()

	controller, server := startController(t)
	address, metricsAddress := freeAddress(t), freeAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan int, 1)

	go func() {
		done <- run(ctx, append(environ(server.URL, "OSD_CRAWLER_CONVERTERS_1_REGEX=ü", "OSD_CRAWLER_CONVERTERS_1_SUBSTITUTE=ue",
			"OSD_CRAWLER_HOST_1_NAME=Laptop", "OSD_CRAWLER_HOST_1_IP=192.0.2.51", // the controller reports 192.0.2.10
			"OSD_CRAWLER_HOST_2_NAME=DNS Cluster", "OSD_CRAWLER_HOST_2_IP=192.0.2.53"), login...), fstest.MapFS{}, address, metricsAddress)
	}()

	answer := func(name string) string {
		response, err := dns.Exchange(new(dns.Msg).SetQuestion(name, dns.TypeA), address)
		if err != nil || len(response.Answer) == 0 {
			return ""
		}

		return response.Answer[0].String()
	}

	// The gateway is read last.
	for deadline := time.Now().Add(20 * time.Second); answer("router.home.") == "" && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}

	for name, ip := range map[string]string{
		"router.home.": "192.0.2.1", "buecherregal.home.": "192.0.2.11",
		"laptop.home.": "192.0.2.51", "dnscluster.home.": "192.0.2.53",
	} {
		if got, want := answer(name), name+"\t300\tIN\tA\t"+ip; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	// The endpoint is disabled by default.
	if conn, err := net.Dial("tcp", metricsAddress); err == nil {
		conn.Close()
		t.Error("the metrics are served")
	}

	stop()

	if code := <-done; code != exitOK {
		t.Errorf("exit code %d", code)
	}

	if controller.LoggedIn() {
		t.Error("the session is still open")
	}
}

func TestMetrics(t *testing.T) {
	_, server := startController(t)
	address, metricsAddress := freeAddress(t), freeAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan int, 1)

	go func() {
		done <- run(ctx, environ(server.URL, append(userLogin, "OSD_PROMETHEUS_ENABLE=true")...), fstest.MapFS{},
			address, metricsAddress)
	}()

	body := ""

	for deadline := time.Now().Add(20 * time.Second); body == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		response, err := http.Get("http://" + metricsAddress + "/metrics")
		if err != nil {
			continue
		}

		content, _ := io.ReadAll(response.Body)
		response.Body.Close()

		body = string(content)
	}

	if !strings.Contains(body, `omadasitedns_queries_last_hour{result="hit"} 0`) {
		t.Errorf("got %q", body)
	}

	stop()

	if code := <-done; code != exitOK {
		t.Errorf("exit code %d", code)
	}
}

func TestHealthcheck(t *testing.T) {
	for name, more := range map[string][]string{
		"both protocols": {},
		"UDP only":       {"OSD_SERVER_UDP=true", "OSD_SERVER_TCP=false"},
		"TCP only":       {"OSD_SERVER_UDP=false", "OSD_SERVER_TCP=true"},
	} {
		t.Run(name, func(t *testing.T) { testHealthcheck(t, more) })
	}
}

func testHealthcheck(t *testing.T, more []string) {
	t.Helper()

	_, server := startController(t)
	address, metricsAddress := freeAddress(t), freeAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan int, 1)
	settings := append(append([]string{}, userLogin...), more...)
	env := environ(server.URL, settings...)

	go func() { done <- run(ctx, env, fstest.MapFS{}, address, metricsAddress) }()

	for deadline := time.Now().Add(20 * time.Second); healthcheck(t.Context(), env, fstest.MapFS{}, address) != exitOK; {
		if time.Now().After(deadline) {
			t.Fatal("service did not become healthy")
		}

		time.Sleep(10 * time.Millisecond)
	}

	if code := healthcheck(t.Context(), env, fstest.MapFS{}, freeAddress(t)); code != exitHealth {
		t.Errorf("closed address: exit code %d", code)
	}

	if code := healthcheck(t.Context(), nil, fstest.MapFS{}, address); code != exitConfig {
		t.Errorf("without settings: exit code %d", code)
	}

	stop()

	if code := <-done; code != exitOK {
		t.Errorf("exit code %d", code)
	}
}

func TestExitCodes(t *testing.T) {
	controller, server := startController(t)
	address, metricsAddress := freeAddress(t), freeAddress(t)

	if code := run(t.Context(), nil, fstest.MapFS{}, address, metricsAddress); code != exitConfig {
		t.Errorf("without settings: %d", code)
	}

	if code := run(t.Context(), environ(server.URL, append(userLogin, "OSD_SITE_SKIPVERIFY=false")...), fstest.MapFS{}, address, metricsAddress); code != exitController {
		t.Errorf("unverified certificate: %d", code)
	}

	if code := run(t.Context(), environ(server.URL, userLogin...), fstest.MapFS{}, "192.0.2.1:53", metricsAddress); code != exitServer {
		t.Errorf("address of another host: %d", code)
	}

	if code := run(t.Context(), environ(server.URL, append(userLogin, "OSD_PROMETHEUS_ENABLE=true")...), fstest.MapFS{},
		address, "192.0.2.1:4000"); code != exitServer {
		t.Errorf("metrics address of another host: %d", code)
	}

	if code := run(t.Context(), environ(server.URL, "OSD_SITE_APIKEY=wrong"), fstest.MapFS{}, address, metricsAddress); code != exitController {
		t.Errorf("wrong API key: %d", code)
	}

	// With a user, an empty site name needs no login, so the first failing request is one of the crawler.
	controller.Down.Store(true)

	noSite := slices.DeleteFunc(environ(server.URL, userLogin...), func(v string) bool { return strings.HasPrefix(v, "OSD_SITE_SITE=") })
	if code := run(t.Context(), noSite, fstest.MapFS{}, address, metricsAddress); code != exitCrawler {
		t.Errorf("controller fails: %d", code)
	}
}

// A controller that does not answer must not keep the container from stopping.
func TestStopDoesNotWaitForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		release := make(chan struct{})

		time.AfterFunc(time.Minute, stop)

		start := time.Now()

		if code := waitForEnd(ctx, func() int {
			<-release

			return exitCrawler
		}); code != exitOK {
			t.Errorf("exit code %d", code)
		}

		if waited := time.Since(start); waited != time.Minute+stopTimeout {
			t.Errorf("waited %s", waited)
		}

		close(release)
	})
}
