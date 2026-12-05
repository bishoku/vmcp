// composite-worker runs only the private mutual-TLS worker service. It does
// not read gateway configuration, database credentials or upstream secrets.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bishoku/vmcp/core/internal/wasmworker"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	id, err := workerwire.LoadIdentity(os.Getenv("VMCP_WORKER_CERT"), os.Getenv("VMCP_WORKER_KEY"), os.Getenv("VMCP_WORKER_CA"), os.Getenv("VMCP_GATEWAY_DNS"))
	if err != nil {
		return err
	}
	addr := os.Getenv("VMCP_WORKER_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8443"
	}
	srv, err := workerwire.NewServer(addr, id, wasmworker.New())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServeTLS("", "") }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(drain); err != nil {
			_ = srv.Close()
			return err
		}
		return nil
	}
}
