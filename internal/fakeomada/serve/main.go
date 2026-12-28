// Command serve runs the fake controller with a self-signed certificate: serve <address>
package main

import (
	"context"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"os/signal"
	"syscall"

	"github.com/kwitsch/OmadaSiteDns/internal/fakeomada"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fake controller failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", os.Args[1])
	if err != nil {
		return err
	}

	server := httptest.NewUnstartedServer(fakeomada.New())
	_ = server.Listener.Close()
	server.Listener = listener
	server.StartTLS()
	slog.Info("fake controller started", "address", listener.Addr())

	<-ctx.Done()
	server.Close()

	return nil
}
