package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/installer"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/scheduler"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/upgrader"
)

var Version = contracts.Version

func defaultDataDir(flagVal string) string {
	if strings.TrimSpace(flagVal) != "" {
		return strings.TrimSpace(flagVal)
	}
	if v := strings.TrimSpace(os.Getenv("LADDER_DATA")); v != "" {
		return v
	}
	return "/opt/web-data"
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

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
	if len(assets.DeployPayloadTarGz()) == 0 {
		return nil, fmt.Errorf("embedded web payload missing")
	}
	return map[string]any{
		"ok":           true,
		"version":      Version,
		"binary":       "ownlined",
		"self_check":   "ok",
		"embedded_web": true,
	}, nil
}

func runSeed(args []string) int {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	pubIP := fs.String("pub-ip", "", "public IP")
	domain := fs.String("domain", "", "panel domain")
	subToken := fs.String("sub-token", "", "optional initial subscription token")
	subPort := fs.Int("sub-port", 8443, "subscription port")
	reqInit := fs.Bool("require-initial-password", false, "create .initial-password-required marker")
	readToken := fs.Bool("read-token", false, "print existing sub_token from settings.json and exit")
	full := fs.Bool("full", false, "idempotently generate local exit sing-box config, nodes.json, and HMAC provenance")
	singBoxBin := fs.String("singbox-bin", "/opt/sing-box/sing-box", "sing-box binary path")
	singBoxDir := fs.String("singbox-dir", "/opt/sing-box", "sing-box config directory")
	provPath := fs.String("provenance-path", "/etc/sing-box/.evergreen-provenance.json", "provenance manifest path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir := defaultDataDir(*dataDir)
	ss := core.NewSettingsStore(dir)
	if *readToken {
		m, err := ss.LoadSettings()
		if err == nil {
			if tok, ok := m["sub_token"].(string); ok {
				fmt.Println(strings.TrimSpace(tok))
			}
		}
		return 0
	}
	sec, err := provenance.LoadMasterSecret(dir, true)
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	nm := core.NewNodeManager(dir)
	if *full {
		ip := strings.TrimSpace(*pubIP)
		if ip == "" {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "--pub-ip required for --full"})
			return 1
		}
		cfgPath := filepath.Join(*singBoxDir, "config.json")
		nodesPath := nm.NodesPath()
		_, cfgErr := os.Stat(cfgPath)
		_, nodesErr := os.Stat(nodesPath)
		if cfgErr == nil && nodesErr == nil {
			rawCfg, rerr := os.ReadFile(cfgPath)
			rawMan, merr := os.ReadFile(*provPath)
			if rerr != nil || merr != nil {
				_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "existing config or provenance unreadable"})
				return 1
			}
			var man provenance.Manifest
			if err := json.Unmarshal(rawMan, &man); err != nil {
				_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "invalid existing provenance manifest"})
				return 1
			}
			ok, reason := provenance.VerifyProvenance(man, sec)
			if !ok || man.NodeID != ip || man.ConfigSHA256 != provenance.ComputeConfigSHA256(rawCfg) {
				_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "existing provenance mismatch: " + reason})
				return 1
			}
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "preserved": true})
			return 0
		}
		uidOut, err := exec.Command(*singBoxBin, "generate", "uuid").Output()
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "sing-box generate uuid failed"})
			return 1
		}
		kpOut, err := exec.Command(*singBoxBin, "generate", "reality-keypair").Output()
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "sing-box generate reality-keypair failed"})
			return 1
		}
		var privKey, pubKey string
		for _, ln := range strings.Split(string(kpOut), "\n") {
			if k, v, ok := strings.Cut(ln, ":"); ok {
				switch strings.TrimSpace(k) {
				case "PrivateKey":
					privKey = strings.TrimSpace(v)
				case "PublicKey":
					pubKey = strings.TrimSpace(v)
				}
			}
		}
		if privKey == "" || pubKey == "" {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "empty reality keypair"})
			return 1
		}
		certPEM, keyPEM, err := core.GenerateSelfSignedCertPEM("www.apple.com")
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		_ = os.MkdirAll(*singBoxDir, 0o755)
		crtPath := filepath.Join(*singBoxDir, "hy2.crt")
		keyPath := filepath.Join(*singBoxDir, "hy2.key")
		if err := store.AtomicWriteFile(crtPath, certPEM, 0o644); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		if err := store.AtomicWriteFile(keyPath, keyPEM, 0o600); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		uid := strings.TrimSpace(string(uidOut))
		sid, pw, obfs := randomHex(4), randomHex(16), randomHex(16)
		vless := core.Node{
			Name: "主控-出口", Host: ip, Port: 443, SNI: "www.apple.com", Role: "exit", Type: "vless",
			Source: "builtin", Local: true, Enabled: true, QuotaControlManaged: true, Health: "unknown",
			UUID: uid, PrivateKey: privKey, PublicKey: pubKey, ShortID: sid, ProvenanceID: ip,
		}
		hy2 := core.Node{
			Name: "主控-出口-HY2", Host: ip, Port: 443, SNI: "www.apple.com", Role: "exit", Type: "hysteria2",
			Source: "builtin", Local: true, Enabled: true, QuotaControlManaged: true, Health: "unknown",
			Password: pw, ObfsPassword: obfs, CertPath: crtPath, KeyPath: keyPath, ProvenanceID: ip,
		}
		cfgBytes, err := render.RenderSingBoxConfig([]core.Node{vless, hy2}, render.SingBoxOptions{})
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		staged := cfgPath + ".staged.json"
		if err := store.AtomicWriteFile(staged, cfgBytes, 0o600); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		if out, err := exec.Command(*singBoxBin, "check", "-c", staged).CombinedOutput(); err != nil {
			_ = os.Remove(staged)
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "sing-box check failed: " + strings.TrimSpace(string(out))})
			return 1
		}
		if err := os.Rename(staged, cfgPath); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		vless.PrivateKey = ""
		if err := nm.SaveAll([]core.Node{vless, hy2}); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		man := provenance.SignProvenance(ip, provenance.ComputeConfigSHA256(cfgBytes), sec, time.Now().Unix(), "ownlined")
		manBytes, _ := json.MarshalIndent(man, "", "  ")
		_ = os.MkdirAll(filepath.Dir(*provPath), 0o755)
		if err := store.AtomicWriteFile(*provPath, manBytes, 0o600); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
	}
	res, err := ss.Seed(nm, core.SeedOptions{
		PubIP:           strings.TrimSpace(*pubIP),
		Domain:          strings.TrimSpace(*domain),
		SubToken:        strings.TrimSpace(*subToken),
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
	touchInitialPw := fs.Bool("touch-initial-pw", false, "atomically create .initial-password-required (0600)")
	fsyncFile := fs.String("fsync-file", "", "fsync an existing file")
	fsyncDir := fs.String("fsync-dir", "", "fsync an existing directory")
	dataDir := fs.String("data-dir", "", "data directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*fsyncFile) != "" {
		f, err := os.Open(strings.TrimSpace(*fsyncFile))
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		err = f.Sync()
		_ = f.Close()
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "fsync_file": strings.TrimSpace(*fsyncFile)})
		return 0
	}
	if strings.TrimSpace(*fsyncDir) != "" {
		d, err := os.Open(strings.TrimSpace(*fsyncDir))
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		err = d.Sync()
		_ = d.Close()
		if err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "fsync_dir": strings.TrimSpace(*fsyncDir)})
		return 0
	}
	if *touchInitialPw {
		dir := defaultDataDir(*dataDir)
		_ = os.MkdirAll(dir, 0o700)
		marker := filepath.Join(dir, ".initial-password-required")
		if err := store.AtomicWriteFile(marker, []byte("1\n"), 0o600); err != nil {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
			return 1
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "path": marker})
		return 0
	}
	if strings.TrimSpace(*targetFile) == "" {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": "--write-file or --touch-initial-pw required"})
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

func runUpgrade(args []string) int {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	prepareVer := fs.String("prepare", "", "target release version or latest")
	recoverFlag := fs.Bool("recover", false, "run 20s recovery check and rollback if unhealthy")
	webDir := fs.String("web-dir", "/opt/web", "web install directory")
	dataDir := fs.String("data-dir", "", "data directory")
	statusFile := fs.String("status-file", "", "optional JSON status output file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	opts := upgrader.UpgradeOptions{
		TargetVersion: *prepareVer,
		WebDir:        *webDir,
		DataDir:       defaultDataDir(*dataDir),
		StatusFile:    *statusFile,
	}
	var res upgrader.UpgradeResult
	var err error
	if *recoverFlag {
		res, err = upgrader.RecoverRelease(context.Background(), opts)
	} else {
		res, err = upgrader.UpgradeRelease(context.Background(), opts)
	}
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error(), "result": res})
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(res)
	return 0
}

func runUpgradeKernel(args []string) int {
	fs := flag.NewFlagSet("upgrade-kernel", flag.ContinueOnError)
	comp := fs.String("component", "", "component to upgrade: sing-box or caddy")
	dryRun := fs.Bool("dry-run", false, "validate candidate binary without mutating live service")
	dataDir := fs.String("data-dir", "", "data directory")
	statusFile := fs.String("status-file", "", "optional JSON status output file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	res, err := upgrader.UpgradeKernel(context.Background(), upgrader.KernelOptions{
		Component:  *comp,
		DryRun:     *dryRun,
		DataDir:    defaultDataDir(*dataDir),
		StatusFile: *statusFile,
	})
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(res)
	return 0
}

func runUninstall(args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	purge := fs.Bool("purge", false, "remove config and data directories")
	dryRun := fs.Bool("dry-run", false, "verify ownership without mutating services")
	rootDir := fs.String("root", "/", "filesystem root")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	res, err := upgrader.Uninstall(context.Background(), upgrader.UninstallOptions{
		Root:   *rootDir,
		Purge:  *purge,
		DryRun: *dryRun,
	})
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(res)
	return 0
}

func runVerifyStartSingBox(args []string) int {
	fs := flag.NewFlagSet("verify-start-singbox", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	quotaFlag := fs.String("quota-flag", "/var/lib/ownline/quota-paused", "quota pause flag path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if _, err := os.Stat(*quotaFlag); err == nil {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "skipped": "quota_paused"})
		return 0
	}
	if err := provenance.VerifyLocalAndRunSystemctl(context.Background(), defaultDataDir(*dataDir), "start", "sing-box"); err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "started": "sing-box"})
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
	relay := core.Node{
		Name: "compat-relay", Host: "203.0.113.20", Port: 18444, Role: "relay", Type: "vless", Enabled: true,
		UUID: "22222222-2222-4222-8222-222222222222", PrivateKey: "cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI",
		PublicKey: "cHVibGljLWtleS1mb3ItdGVzdC0xMjM0NTY3ODkwMTI", ShortID: "ef123456", SNI: "www.apple.com",
		Landing: &core.LandingTarget{
			Host: "203.0.113.10", Port: 1443, UUID: "11111111-1111-4111-8111-111111111111",
			PBK: "cHVibGljLWtleS1mb3ItdGVzdC0xMjM0NTY3ODkwMTI", SID: "abcd1234", SNI: "www.apple.com",
		},
	}
	warp := vless
	warp.WARPEnabled = true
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
		{"go-relay-chain.json", []core.Node{relay}, render.SingBoxOptions{}},
		{"go-warp-proxy.json", []core.Node{warp}, render.SingBoxOptions{}},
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

	bcryptHash := "$2a$14$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	if err := os.WriteFile(filepath.Join(outDir, "Caddyfile.ip-internal-tls"), []byte(httpapi.RenderCanonicalCaddyfile("198.51.100.1", bcryptHash, "compattest", true)), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "Caddyfile.custom-domain"), []byte(httpapi.RenderCanonicalCaddyfile("panel.example.com", bcryptHash, "compattest", false)), 0o600); err != nil {
		return err
	}
	clashYAML, err := render.RenderClashYAML([]core.Node{vless, hy2, relay})
	if err != nil {
		return fmt.Errorf("go-clash.yaml: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "go-clash.yaml"), clashYAML, 0o600); err != nil {
		return err
	}
	srConf, err := render.RenderShadowrocketConf([]core.Node{vless, hy2, relay})
	if err != nil {
		return fmt.Errorf("go-shadowrocket.conf: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "go-shadowrocket.conf"), srConf, 0o600); err != nil {
		return err
	}
	return nil
}

func runInstall(args []string) int {
	cfg, err := installer.ParseArgs(args, os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[err] %v\n", err)
		var ee *installer.ExitError
		if errors.As(err, &ee) && ee.Code > 0 {
			return ee.Code
		}
		return 1
	}
	if err := installer.Run(context.Background(), cfg, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "[err] %v\n", err)
		var ee *installer.ExitError
		if errors.As(err, &ee) && ee.Code > 0 {
			return ee.Code
		}
		return 1
	}
	return 0
}

func runExportLegacy(args []string) int {
	fs := flag.NewFlagSet("export-legacy", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	keepFleetState := fs.Bool("keep-fleet-state", false, "keep fleet_state.json instead of archiving it for rollback")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir := defaultDataDir(*dataDir)
	fsStore := core.NewFleetStateStore(dir)
	if err := fsStore.ExportLegacyFiles(!*keepFleetState); err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"ok":               true,
		"data_dir":         dir,
		"keep_fleet_state": *keepFleetState,
	})
	return 0
}

func runAgent(args []string) int {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	cfgPath := fs.String("config", nodeagent.DefaultConfigPath, "agent config JSON path (0600)")
	once := fs.Bool("once", false, "run a single heartbeat tick and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := nodeagent.LoadConfig(*cfgPath)
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	ag, err := nodeagent.New(cfg, Version)
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if *once {
		res := ag.TickOnce(ctx)
		_ = json.NewEncoder(os.Stdout).Encode(res)
		if !res.OK {
			return 1
		}
		return 0
	}
	if err := ag.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"ok": false, "error": err.Error()})
		return 1
	}
	return 0
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agent":
			os.Exit(runAgent(os.Args[2:]))
		case "install":
			os.Exit(runInstall(os.Args[2:]))
		case "seed":
			os.Exit(runSeed(os.Args[2:]))
		case "init":
			os.Exit(runInit(os.Args[2:]))
		case "upgrade":
			os.Exit(runUpgrade(os.Args[2:]))
		case "upgrade-kernel":
			os.Exit(runUpgradeKernel(os.Args[2:]))
		case "uninstall":
			os.Exit(runUninstall(os.Args[2:]))
		case "verify-start-singbox":
			os.Exit(runVerifyStartSingBox(os.Args[2:]))
		case "export-legacy":
			os.Exit(runExportLegacy(os.Args[2:]))
		}
	}

	listen := flag.String("listen", "127.0.0.1:8099", "listen address")
	dataDir := flag.String("data-dir", "", "data directory (defaults to LADDER_DATA or /opt/web-data)")
	webDir := flag.String("web-dir", "/opt/web", "static web root to auto-sync embedded UI assets")
	showVersion := flag.Bool("version", false, "print version JSON and exit")
	selfCheck := flag.Bool("self-check", false, "verify embedded contracts and exit")
	renderCompatDir := flag.String("render-compat-dir", "", "render Go sing-box/caddy/sub compat configs into dir and exit")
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

	dir := defaultDataDir(*dataDir)

	if strings.TrimSpace(*webDir) != "" {
		if _, err := upgrader.SyncEmbeddedWeb(strings.TrimSpace(*webDir), assets.DeployPayloadTarGz()); err != nil {
			fmt.Fprintf(os.Stderr, "ownlined web self-sync warning: %v\n", err)
		}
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
