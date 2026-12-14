package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/scheduler"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const Version = "v1.0.0"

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

func runSeed(args []string) int {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	pubIP := fs.String("pub-ip", "", "public IP")
	domain := fs.String("domain", "", "panel domain")
	subPort := fs.Int("sub-port", 8443, "subscription port")
	reqInit := fs.Bool("require-initial-password", false, "create .initial-password-required marker")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir := *dataDir
	if dir == "" {
		dir = os.Getenv("LADDER_DATA")
	}
	if dir == "" {
		dir = "/opt/web-data"
	}
	if _, err := provenance.LoadMasterSecret(dir, true); err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	ss := core.NewSettingsStore(dir)
	nm := core.NewNodeManager(dir)
	res, err := ss.Seed(nm, core.SeedOptions{
		PubIP:           strings.TrimSpace(*pubIP),
		Domain:          strings.TrimSpace(*domain),
		SubPort:         *subPort,
		RequireInitPass: *reqInit,
	})
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(res)
	return 0
}

func runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	targetFile := fs.String("write-file", "", "atomic file path to write from stdin")
	modeVal := fs.Uint("mode", 0o640, "file mode (octal)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*targetFile) == "" {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "--write-file required"})
		return 1
	}
	data, err := os.ReadFile("/dev/stdin")
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	abs, err := filepath.Abs(*targetFile)
	if err != nil {
		return 1
	}
	if err := store.AtomicWriteFile(abs, data, os.FileMode(*modeVal)); err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "path": abs, "bytes": len(data)})
	return 0
}

func runRenderCompat(outDir string) error {
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return err
	}
	certPEM, keyPEM, err := core.GenerateSelfSignedCertPEM("www.apple.com")
	if err != nil {
		return err
	}
	crtPath := filepath.Join(outDir, "hy2.crt")
	keyPath := filepath.Join(outDir, "hy2.key")
	if err := os.WriteFile(crtPath, certPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return err
	}
	vless := core.Node{
		Name: "compat-vless", Host: "203.0.113.10", Port: 1443, Role: "exit", Type: "vless", Enabled: true,
		UUID: "11111111-1111-4111-8111-111111111111", PrivateKey: "cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI",
		PublicKey: "cHVibGljLWtleS1mb3ItdGVzdC0xMjM0NTY3ODkwMTI", ShortID: "abcd1234", SNI: "www.apple.com",
	}
	hy2 := core.Node{
		Name: "compat-hy2", Host: "203.0.113.10", Port: 18443, Role: "exit", Type: "hysteria2", Enabled: true,
		Password: "hy2-compat-password", ObfsPassword: "hy2-compat-obfs", SNI: "www.apple.com",
		CertPath: crtPath, KeyPath: keyPath,
	}
	ispSocks := &core.ISPConfig{Type: "socks", Server: "127.0.0.1", ServerPort: 11080, Username: "u", Password: "p"}
	ispHTTP := &core.ISPConfig{Type: "http", Server: "127.0.0.1", ServerPort: 13128, Username: "u", Password: "p"}
	cases := []struct {
		name  string
		nodes []core.Node
		opts  render.SingBoxOptions
	}{
		{"go-direct-vless.json", []core.Node{vless}, render.SingBoxOptions{}},
		{"go-vless-hy2.json", []core.Node{vless, hy2}, render.SingBoxOptions{}},
		{"go-isp-socks-fail-closed.json", []core.Node{vless}, render.SingBoxOptions{ISP: ispSocks, FailClosedISP: true}},
		{"go-isp-http-fail-closed.json", []core.Node{vless}, render.SingBoxOptions{ISP: ispHTTP, FailClosedISP: true}},
		{"go-isp-ai-only.json", []core.Node{vless}, render.SingBoxOptions{ISP: ispSocks, AIOnlyISP: true}},
	}
	for _, tc := range cases {
		cfg, err := render.RenderSingBoxConfig(tc.nodes, tc.opts)
		if err != nil {
			return fmt.Errorf("%s: %w", tc.name, err)
		}
		if err := os.WriteFile(filepath.Join(outDir, tc.name), cfg, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "seed":
			os.Exit(runSeed(os.Args[2:]))
		case "init":
			os.Exit(runInit(os.Args[2:]))
		}
	}

	listen := flag.String("listen", "127.0.0.1:8099", "listen address")
	dataDir := flag.String("data-dir", "", "data directory (defaults to LADDER_DATA or /opt/web-data)")
	showVersion := flag.Bool("version", false, "print version JSON and exit")
	selfCheck := flag.Bool("self-check", false, "verify embedded contracts and exit")
	renderCompatDir := flag.String("render-compat-dir", "", "render Go sing-box compat configs into dir and exit")
	noScheduler := flag.Bool("no-scheduler", false, "disable built-in periodic schedulers")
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
	if strings.TrimSpace(*renderCompatDir) != "" {
		if err := runRenderCompat(strings.TrimSpace(*renderCompatDir)); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "dir": strings.TrimSpace(*renderCompatDir)})
		return
	}

	dir := *dataDir
	if dir == "" {
		dir = os.Getenv("LADDER_DATA")
	}
	if dir == "" {
		dir = "/opt/web-data"
	}

	schedCtx, schedCancel := context.WithCancel(context.Background())
	var sched *scheduler.Scheduler
	if !*noScheduler && os.Getenv("OWNLINE_NO_SCHEDULER") != "1" {
		sched = scheduler.New(scheduler.Options{DataDir: dir})
		sched.Start(schedCtx)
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
		schedCancel()
		if sched != nil {
			sched.Wait()
		}
		fmt.Fprintf(os.Stderr, "ownlined listen failed: %v\n", err)
		os.Exit(1)
	case <-sigCh:
		schedCancel()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		if sched != nil {
			sched.Wait()
		}
	}
}
