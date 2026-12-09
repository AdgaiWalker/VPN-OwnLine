package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
)

const Version = "v0.9.5"

func main() {
	listen := flag.String("listen", "127.0.0.1:8099", "listen address")
	dataDir := flag.String("data-dir", "", "data directory (defaults to LADDER_DATA or /opt/web-data)")
	showVersion := flag.Bool("version", false, "print version JSON and exit")
	flag.Parse()

	if *showVersion {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "version": Version, "binary": "ownlined"})
		return
	}

	dir := *dataDir
	if dir == "" {
		dir = os.Getenv("LADDER_DATA")
	}
	if dir == "" {
		dir = "/opt/web-data"
	}

	srv := &http.Server{
		Addr:              *listen,
		Handler:           httpapi.NewServer(dir),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		fmt.Fprintf(os.Stderr, "ownlined listen failed: %v\n", err)
		os.Exit(1)
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}
