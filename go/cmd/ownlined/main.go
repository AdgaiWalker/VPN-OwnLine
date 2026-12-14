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

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
)

const Version = "v0.9.8"

func runSelfCheck() (map[string]any, error) {
	if _, err := contracts.LoadOnboarding(); err != nil {
		return nil, fmt.Errorf("onboarding contract: %w", err)
	}
	if _, err := contracts.LoadErrors(); err != nil {
		return nil, fmt.Errorf("errors contract: %w", err)
	}
	if _, err := contracts.LoadAIDomains(); err != nil {
		return nil, fmt.Errorf("ai-domains contract: %w", err)
	}
	if _, err := contracts.LoadPasswordPolicy(); err != nil {
		return nil, fmt.Errorf("password-policy contract: %w", err)
	}
	deps, err := contracts.LoadDependencies()
	if err != nil {
		return nil, fmt.Errorf("dependencies contract: %w", err)
	}
	if len(deps.Components) < 2 {
		return nil, fmt.Errorf("dependencies contract incomplete")
	}
	return map[string]any{
		"ok":         true,
		"version":    Version,
		"binary":     "ownlined",
		"self_check": "ok",
	}, nil
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8099", "listen address")
	dataDir := flag.String("data-dir", "", "data directory (defaults to LADDER_DATA or /opt/web-data)")
	showVersion := flag.Bool("version", false, "print version JSON and exit")
	selfCheck := flag.Bool("self-check", false, "verify embedded contracts and exit")
	flag.Parse()

	if *showVersion {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "version": Version, "binary": "ownlined"})
		return
	}
	if *selfCheck {
		res, err := runSelfCheck()
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(res)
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
