package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/dataplane"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestToggleHY2AppliesSingBoxConfigAndRollsBackOnCheckFailure(t *testing.T) {
	origCheck := singBoxCheckFn
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	t.Cleanup(func() {
		singBoxCheckFn = origCheck
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	provPath := filepath.Join(dir, "prov.json")
	t.Setenv("OWNLINE_SINGBOX_DIR", sbDir)
	t.Setenv("OWNLINE_PROVENANCE_PATH", provPath)

	secret, err := provenance.LoadMasterSecret(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(sbDir, 0o755)
	initCfg := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	_ = os.WriteFile(filepath.Join(sbDir, "config.json"), initCfg, 0o640)
	initManifest := provenance.SignProvenance("sv-local", provenance.ComputeConfigSHA256(initCfg), secret, 1700000000, "master")
	mb, _ := json.Marshal(initManifest)
	_ = os.WriteFile(provPath, mb, 0o600)

	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{
		Name: "sv", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		Local: true, Enabled: true, ProvenanceID: "sv-local",
	})

	srv := NewServer(dir)

	// Case 1: sing-box check fails -> nodes.json must be rolled back (no HY2 node left behind)
	singBoxCheckFn = func(context.Context, string, string) error { return errors.New("bad sing-box config") }
	restartSingBoxFn = func(context.Context, string) error { return nil }
	reqBody, _ := json.Marshal(map[string]any{"name": "sv", "enabled": true})
	req := httptest.NewRequest(http.MethodPost, "/api/hy2/toggle", bytes.NewReader(reqBody))
	req.Host = "127.0.0.1:8099"
	req.Header.Set("Origin", "http://127.0.0.1:8099")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on check failure, got %d: %s", rec.Code, rec.Body.String())
	}
	afterFail, _ := nm.List()
	if len(afterFail) != 1 {
		t.Fatalf("expected nodes.json rolled back to 1 node, got %d", len(afterFail))
	}

	// Case 2: check & restart succeed -> hy2.crt/hy2.key generated, config.json updated with hysteria2, provenance re-signed
	restarted := 0
	singBoxCheckFn = func(context.Context, string, string) error { return nil }
	restartSingBoxFn = func(context.Context, string) error { restarted++; return nil }
	req2 := httptest.NewRequest(http.MethodPost, "/api/hy2/toggle", bytes.NewReader(reqBody))
	req2.Host = "127.0.0.1:8099"
	req2.Header.Set("Origin", "http://127.0.0.1:8099")
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on toggle HY2, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if restarted != 1 {
		t.Fatalf("expected sing-box restarted once, got %d", restarted)
	}
	cfgAfter, _ := os.ReadFile(filepath.Join(sbDir, "config.json"))
	if !strings.Contains(string(cfgAfter), `"hysteria2"`) {
		t.Fatalf("expected hysteria2 inbound in config.json:\n%s", cfgAfter)
	}
	if _, err := os.Stat(filepath.Join(sbDir, "hy2.crt")); err != nil {
		t.Fatalf("expected hy2.crt generated: %v", err)
	}
	provRaw, _ := os.ReadFile(provPath)
	var newMan provenance.Manifest
	_ = json.Unmarshal(provRaw, &newMan)
	if ok, reason := provenance.VerifyProvenance(newMan, secret); !ok {
		t.Fatalf("expected valid re-signed provenance: %s", reason)
	}
	if newMan.ConfigSHA256 != provenance.ComputeConfigSHA256(cfgAfter) {
		t.Fatalf("provenance config_sha256 mismatch")
	}
}

func TestApplyLocalSingBoxConfigSurvivesRequestContextCancellation(t *testing.T) {
	origCheck := singBoxCheckFn
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	t.Cleanup(func() {
		singBoxCheckFn = origCheck
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	provPath := filepath.Join(dir, "prov.json")
	t.Setenv("OWNLINE_SINGBOX_DIR", sbDir)
	t.Setenv("OWNLINE_PROVENANCE_PATH", provPath)

	secret, err := provenance.LoadMasterSecret(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(sbDir, 0o755)
	initCfg := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	_ = os.WriteFile(filepath.Join(sbDir, "config.json"), initCfg, 0o640)
	initManifest := provenance.SignProvenance("sv-local", provenance.ComputeConfigSHA256(initCfg), secret, 1700000000, "master")
	mb, _ := json.Marshal(initManifest)
	_ = os.WriteFile(provPath, mb, 0o600)

	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{
		Name: "sv", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		Local: true, Enabled: true, ProvenanceID: "sv-local",
	})
	srv := NewServer(dir)

	requestCtx, cancel := context.WithCancel(context.Background())
	singBoxCheckFn = func(ctx context.Context, _, _ string) error {
		return ctx.Err()
	}
	restartSingBoxFn = func(ctx context.Context, _ string) error {
		// Restarting sing-box drops the browser connection that requested this
		// change, which cancels the HTTP request context.
		cancel()
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	reqBody, _ := json.Marshal(map[string]any{"name": "sv", "enabled": true})
	req := httptest.NewRequest(http.MethodPost, "/api/hy2/toggle", bytes.NewReader(reqBody)).WithContext(requestCtx)
	req.Host = "127.0.0.1:8099"
	req.Header.Set("Origin", "http://127.0.0.1:8099")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 despite request cancellation during restart, got %d: %s", rec.Code, rec.Body.String())
	}
	after, _ := nm.List()
	enabled := false
	for _, n := range after {
		if n.Type == "hysteria2" && n.Enabled {
			enabled = true
		}
	}
	if !enabled {
		t.Fatalf("expected HY2 node to stay enabled after request drop, got %+v", after)
	}
}

func TestReconcileApplyDetectsDriftAndConvergesAndRepairRestarts(t *testing.T) {
	origCheck := singBoxCheckFn
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	t.Cleanup(func() {
		singBoxCheckFn = origCheck
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
	})
	singBoxCheckFn = func(context.Context, string, string) error { return nil }
	restarts := 0
	restartSingBoxFn = func(context.Context, string) error { restarts++; return nil }

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	t.Setenv("OWNLINE_SINGBOX_DIR", sbDir)
	t.Setenv("OWNLINE_PROVENANCE_PATH", filepath.Join(dir, "prov.json"))
	_ = os.MkdirAll(sbDir, 0o755)
	seedOwnedConfig(t, dir, sbDir, []byte(`{"inbounds":[]}`))

	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{
		Name: "sv", Host: "127.0.0.1", Port: port, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PrivateKey: "cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI",
		PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		Local: true, Enabled: true, Health: "port",
	})

	srv := NewServer(dir)

	// 1. dry_run=true -> must detect real drift
	call := func(path string, payload map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		req.Host = "127.0.0.1:8099"
		req.Header.Set("Origin", "http://127.0.0.1:8099")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	code, res := call("/api/reconcile/apply", map[string]any{"name": "sv", "dry_run": true})
	if code != 200 || res["status"] != "drifted" {
		t.Fatalf("expected drifted on dry_run, got code=%d res=%+v", code, res)
	}

	// 2. dry_run=false -> must converge and write real config.json
	code2, res2 := call("/api/reconcile/apply", map[string]any{"name": "sv", "dry_run": false})
	if code2 != 200 || res2["status"] != "converged" {
		t.Fatalf("expected converged, got code=%d res=%+v", code2, res2)
	}

	// 3. Subsequent dry_run=true -> must now report in_sync
	code3, res3 := call("/api/reconcile/apply", map[string]any{"name": "sv", "dry_run": true})
	if code3 != 200 || res3["status"] != "in_sync" {
		t.Fatalf("expected in_sync after convergence, got code=%d res=%+v", code3, res3)
	}

	// 4. Repair -> must restart sing-box and update node health from "port" -> "ok"
	code4, res4 := call("/api/repair", map[string]any{"name": "sv"})
	if code4 != 200 || res4["all_ok"] != true {
		t.Fatalf("expected repair ok, got code=%d res=%+v", code4, res4)
	}
	if restarts < 2 {
		t.Fatalf("expected sing-box restarted during reconcile + repair, got %d", restarts)
	}
	nAfter, _, _ := nm.Get("sv")
	if nAfter.Health != "ok" {
		t.Fatalf("expected node health updated to ok, got %q", nAfter.Health)
	}
}

func TestEditNodeISPSyncsSiblingsAppliesSingBoxAndReportsControllable(t *testing.T) {
	origCheck := singBoxCheckFn
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	origExitProbe := exitProbeFn
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	t.Cleanup(func() {
		singBoxCheckFn = origCheck
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
		exitProbeFn = origExitProbe
	})
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "", nil }

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	provPath := filepath.Join(dir, "prov.json")
	t.Setenv("OWNLINE_SINGBOX_DIR", sbDir)
	t.Setenv("OWNLINE_PROVENANCE_PATH", provPath)

	secret, err := provenance.LoadMasterSecret(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(sbDir, 0o755)
	initCfg := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	_ = os.WriteFile(filepath.Join(sbDir, "config.json"), initCfg, 0o640)
	initManifest := provenance.SignProvenance("sv-local", provenance.ComputeConfigSHA256(initCfg), secret, 1700000000, "master")
	mb, _ := json.Marshal(initManifest)
	_ = os.WriteFile(provPath, mb, 0o600)

	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{
		Name: "sv", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		Local: true, Enabled: true, ProvenanceID: "sv-local", ExitIP: "198.51.100.1",
		ISP: &core.ISPConfig{Type: "socks", Server: "198.51.100.1", ServerPort: 6000, Username: "old", Password: "old"},
	})
	_ = nm.Add(core.Node{
		Name: "sv-hy2", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "hysteria2",
		Password: "hy2pw", SNI: "www.bing.com",
		Local: true, Enabled: true, ProvenanceID: "sv-local", ExitIP: "198.51.100.1",
	})

	srv := NewServer(dir)
	post := func(payload map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/editnode", bytes.NewReader(b))
		req.Host = "127.0.0.1:8099"
		req.Header.Set("Origin", "http://127.0.0.1:8099")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Verify GET /api/nodes includes capability.controllable = true for local managed nodes.
	recNodes := httptest.NewRecorder()
	srv.ServeHTTP(recNodes, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
	var enriched []map[string]any
	_ = json.Unmarshal(recNodes.Body.Bytes(), &enriched)
	cap0, _ := enriched[0]["capability"].(map[string]any)
	if cap0["controllable"] != true || cap0["managed"] != true || cap0["local"] != true {
		t.Fatalf("expected capability controllable=true, got %+v", cap0)
	}

	// Case 1: sing-box check failure rolls back nodes.json.
	singBoxCheckFn = func(context.Context, string, string) error { return errors.New("invalid isp config") }
	restartSingBoxFn = func(context.Context, string) error { return nil }
	codeFail, _ := post(map[string]any{
		"name": "sv-hy2",
		"isp":  map[string]any{"type": "socks", "server": "203.0.113.88", "server_port": 7000, "username": "u", "password": "p"},
	})
	if codeFail != http.StatusInternalServerError {
		t.Fatalf("expected 500 on check failure, got %d", codeFail)
	}
	svAfterFail, _, _ := nm.Get("sv")
	if svAfterFail.ISP == nil || svAfterFail.ISP.Server != "198.51.100.1" {
		t.Fatalf("expected sv ISP rolled back to 198.51.100.1, got %+v", svAfterFail.ISP)
	}

	// Case 2: editing ISP on sibling sv-hy2 syncs both sv & sv-hy2, updates config.json, re-signs provenance, restarts sing-box.
	restarted := 0
	singBoxCheckFn = func(context.Context, string, string) error { return nil }
	restartSingBoxFn = func(context.Context, string) error { restarted++; return nil }
	codeOK, resOK := post(map[string]any{
		"name": "sv-hy2",
		"isp":  map[string]any{"type": "socks", "server": "203.0.113.88", "server_port": 7000, "username": "newu", "password": "newp"},
	})
	if codeOK != http.StatusOK || resOK["config_sync"] != "applied_local" {
		t.Fatalf("expected 200 applied_local, got %d %+v", codeOK, resOK)
	}
	if restarted != 1 {
		t.Fatalf("expected 1 sing-box restart, got %d", restarted)
	}
	svNow, _, _ := nm.Get("sv")
	hy2Now, _, _ := nm.Get("sv-hy2")
	if svNow.ISP == nil || svNow.ISP.Server != "203.0.113.88" || svNow.ExitIP != "203.0.113.88" {
		t.Fatalf("expected sibling sv synced to 203.0.113.88, got %+v", svNow)
	}
	if hy2Now.ISP == nil || hy2Now.ISP.Server != "203.0.113.88" || hy2Now.ExitIP != "203.0.113.88" {
		t.Fatalf("expected sv-hy2 updated to 203.0.113.88, got %+v", hy2Now)
	}
	cfgAfter, _ := os.ReadFile(filepath.Join(sbDir, "config.json"))
	if !strings.Contains(string(cfgAfter), `"203.0.113.88"`) || strings.Contains(string(cfgAfter), `"198.51.100.1"`) {
		t.Fatalf("expected config.json switched to 203.0.113.88:\n%s", cfgAfter)
	}

	// Case 3: clearing ISP removes it from both siblings and sing-box config.
	codeClear, resClear := post(map[string]any{"name": "sv", "isp": nil})
	if codeClear != http.StatusOK || resClear["config_sync"] != "applied_local" {
		t.Fatalf("expected 200 applied_local on clear isp, got %d %+v", codeClear, resClear)
	}
	svCleared, _, _ := nm.Get("sv")
	hy2Cleared, _, _ := nm.Get("sv-hy2")
	if svCleared.ISP != nil || svCleared.ExitIP != "" || hy2Cleared.ISP != nil || hy2Cleared.ExitIP != "" {
		t.Fatalf("expected both siblings ISP & ExitIP cleared, got sv=%+v hy2=%+v", svCleared, hy2Cleared)
	}
	cfgCleared, _ := os.ReadFile(filepath.Join(sbDir, "config.json"))
	if strings.Contains(string(cfgCleared), `"203.0.113.88"`) {
		t.Fatalf("expected old ISP removed from config.json:\n%s", cfgCleared)
	}
}

func seedOwnedConfig(t *testing.T, dir, sbDir string, config []byte) {
	t.Helper()
	secret, err := provenance.LoadMasterSecret(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	m := provenance.SignProvenance("test-owner", provenance.ComputeConfigSHA256(config), secret, 1700000000, "test")
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AtomicWriteFile(filepath.Join(sbDir, "config.json"), config, 0640); err != nil {
		t.Fatal(err)
	}
	if err := store.AtomicWriteFile(filepath.Join(dir, "prov.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestApplySingBoxWithTxnDeletesNewManifestOnRestartFailureAndPreservesModes(t *testing.T) {
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	t.Cleanup(func() {
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(sbDir, "config.json")
	provPath := filepath.Join(sbDir, "prov.json")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	desiredCfg := []byte(`{"inbounds":[{"type":"vless"},{"type":"hysteria2"}]}`)
	dualManifest := []byte(`{"config_sha256":"new","prev_config_sha256":"old"}` + "\n")
	finalManifest := []byte(`{"config_sha256":"new"}` + "\n")
	if err := os.WriteFile(livePath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}

	restarts := 0
	restartSingBoxFn = func(context.Context, string) error {
		restarts++
		if restarts == 1 {
			return errors.New("simulated restart failure")
		}
		return nil
	}

	err := applySingBoxWithTxn(context.Background(), dir, livePath, provPath, prevCfg, nil, false, desiredCfg, dualManifest, finalManifest)
	if err == nil {
		t.Fatal("expected error when restart fails")
	}
	if restarts != 2 {
		t.Fatalf("expected initial restart + rollback restart (2 calls), got %d", restarts)
	}
	gotCfg, err := os.ReadFile(livePath)
	if err != nil || !bytes.Equal(gotCfg, prevCfg) {
		t.Fatalf("expected live config rolled back to prevCfg, got %q err=%v", string(gotCfg), err)
	}
	if fi, err := os.Stat(livePath); err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("expected config.json mode 0640, got err=%v mode=%v", err, fi.Mode().Perm())
	}
	if _, err := os.Stat(provPath); !os.IsNotExist(err) {
		t.Fatalf("expected newly created manifest deleted on rollback, got err=%v", err)
	}

	// Verify success path writes 0640 config and 0600 manifest.
	restartSingBoxFn = func(context.Context, string) error { return nil }
	if err := applySingBoxWithTxn(context.Background(), dir, livePath, provPath, prevCfg, nil, false, desiredCfg, dualManifest, finalManifest); err != nil {
		t.Fatalf("expected success on retry, got %v", err)
	}
	if fi, err := os.Stat(provPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected manifest mode 0600, got err=%v mode=%v", err, fi.Mode().Perm())
	}
	if fi, err := os.Stat(livePath); err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("expected config.json mode 0640, got err=%v mode=%v", err, fi.Mode().Perm())
	}

	// Verify lock path resolution matches /run/ownline-service.lock or <dataDir>/.ownline-service.lock.
	lockPath := resolveServiceLockPath(sbDir)
	if lockPath != sharedServiceLockPath && lockPath != filepath.Join(sbDir, ".ownline-service.lock") {
		t.Fatalf("unexpected service lock path: %q", lockPath)
	}
}

func TestApplySingBoxVerifyActiveFailureRollsBackBeforeNarrowing(t *testing.T) {
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	t.Cleanup(func() {
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(sbDir, "config.json")
	provPath := filepath.Join(sbDir, "prov.json")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	prevProv := []byte(`{"config_sha256":"old"}` + "\n")
	desiredCfg := []byte(`{"inbounds":[{"type":"hysteria2"}]}`)
	dualManifest := []byte(`{"config_sha256":"new","prev_config_sha256":"old"}` + "\n")
	finalManifest := []byte(`{"config_sha256":"new"}` + "\n")
	if err := os.WriteFile(livePath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, prevProv, 0o600); err != nil {
		t.Fatal(err)
	}

	restarts := 0
	restartSingBoxFn = func(context.Context, string) error { restarts++; return nil }
	errInactive := errors.New("unit exited immediately")
	verifyCalls := 0
	verifySingBoxActiveFn = func(context.Context, string, []byte) error {
		verifyCalls++
		if verifyCalls == 1 {
			return errInactive
		}
		return nil
	}

	err := applySingBoxWithTxn(context.Background(), dir, livePath, provPath, prevCfg, prevProv, true, desiredCfg, dualManifest, finalManifest)
	if !errors.Is(err, errInactive) {
		t.Fatalf("expected errInactive, got %v", err)
	}
	if errors.Is(err, errStateReconcileRequired) {
		t.Fatalf("did not expect errStateReconcileRequired when rollback verify succeeds, got %v", err)
	}
	if restarts != 2 {
		t.Fatalf("expected initial restart + rollback restart (2), got %d", restarts)
	}
	gotCfg, _ := os.ReadFile(livePath)
	gotProv, _ := os.ReadFile(provPath)
	if !bytes.Equal(gotCfg, prevCfg) || !bytes.Equal(gotProv, prevProv) {
		t.Fatalf("expected config and manifest rolled back, got cfg=%q prov=%q", string(gotCfg), string(gotProv))
	}

	// Branch B: both initial and rollback verify fail -> state_reconcile_required.
	restarts = 0
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return errInactive }
	err = applySingBoxWithTxn(context.Background(), dir, livePath, provPath, prevCfg, prevProv, true, desiredCfg, dualManifest, finalManifest)
	if !errors.Is(err, errInactive) || !errors.Is(err, errStateReconcileRequired) {
		t.Fatalf("expected errInactive + errStateReconcileRequired when rollback verify also fails, got %v", err)
	}
	if restarts != 2 {
		t.Fatalf("expected 2 restarts in branch B, got %d", restarts)
	}
}

func TestApplySingBoxConfigRestoreFailureSkipsSecondRestartAndRequiresReconcile(t *testing.T) {
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	origChown := chownSingBoxFileFn
	t.Cleanup(func() {
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
		chownSingBoxFileFn = origChown
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(sbDir, "config.json")
	provPath := filepath.Join(sbDir, "prov.json")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	prevProv := []byte(`{"config_sha256":"old"}` + "\n")
	desiredCfg := []byte(`{"inbounds":[{"type":"hysteria2"}]}`)
	dualManifest := []byte(`{"config_sha256":"new","prev_config_sha256":"old"}` + "\n")
	finalManifest := []byte(`{"config_sha256":"new"}` + "\n")
	if err := os.WriteFile(livePath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, prevProv, 0o600); err != nil {
		t.Fatal(err)
	}

	chownCalls := 0
	errRestoreChown := errors.New("simulated restore chown error")
	chownSingBoxFileFn = func(string) error {
		chownCalls++
		if chownCalls >= 2 {
			return errRestoreChown
		}
		return nil
	}
	restarts := 0
	errRestart := errors.New("simulated restart boom")
	restartSingBoxFn = func(context.Context, string) error {
		restarts++
		return errRestart
	}
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }

	err := applySingBoxWithTxn(context.Background(), dir, livePath, provPath, prevCfg, prevProv, true, desiredCfg, dualManifest, finalManifest)
	if !errors.Is(err, errStateReconcileRequired) || !errors.Is(err, errRestart) || !errors.Is(err, errRestoreChown) {
		t.Fatalf("expected joined errStateReconcileRequired + restart + restore err, got %v", err)
	}
	if restarts != 1 {
		t.Fatalf("must skip recovery restart when config restore fails (expected 1 restart), got %d", restarts)
	}
	gotProv, _ := os.ReadFile(provPath)
	if !bytes.Equal(gotProv, dualManifest) {
		t.Fatalf("expected dualManifest preserved on restore failure, got %q", string(gotProv))
	}
}

func TestApplySingBoxChownFailureAbortsBeforeReplacingConfig(t *testing.T) {
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	origChown := chownSingBoxFileFn
	t.Cleanup(func() {
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
		chownSingBoxFileFn = origChown
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(sbDir, "config.json")
	provPath := filepath.Join(sbDir, "prov.json")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	prevProv := []byte(`{"config_sha256":"old"}` + "\n")
	desiredCfg := []byte(`{"inbounds":[{"type":"hysteria2"}]}`)
	dualManifest := []byte(`{"config_sha256":"new","prev_config_sha256":"old"}` + "\n")
	finalManifest := []byte(`{"config_sha256":"new"}` + "\n")
	if err := os.WriteFile(livePath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, prevProv, 0o600); err != nil {
		t.Fatal(err)
	}

	errChown := errors.New("lookup group sing-box failed")
	chownSingBoxFileFn = func(string) error { return errChown }
	restartSingBoxFn = func(context.Context, string) error { t.Fatal("restart must not run"); return nil }
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }

	err := applySingBoxWithTxn(context.Background(), dir, livePath, provPath, prevCfg, prevProv, true, desiredCfg, dualManifest, finalManifest)
	if !errors.Is(err, errChown) {
		t.Fatalf("expected errChown, got %v", err)
	}
	gotCfg, _ := os.ReadFile(livePath)
	if !bytes.Equal(gotCfg, prevCfg) {
		t.Fatalf("expected original config untouched, got %q", string(gotCfg))
	}
}

func TestApplyLocalSingBoxHY2RollbackRemovesNewCertAndKeyOnCheckFailure(t *testing.T) {
	origCheck := singBoxCheckFn
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	t.Cleanup(func() {
		singBoxCheckFn = origCheck
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	provPath := filepath.Join(dir, "prov.json")
	t.Setenv("OWNLINE_SINGBOX_DIR", sbDir)
	t.Setenv("OWNLINE_PROVENANCE_PATH", provPath)

	secret, err := provenance.LoadMasterSecret(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(sbDir, 0o755)
	initCfg := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	_ = os.WriteFile(filepath.Join(sbDir, "config.json"), initCfg, 0o640)
	initManifest := provenance.SignProvenance("sv-local", provenance.ComputeConfigSHA256(initCfg), secret, 1700000000, "master")
	mb, _ := json.Marshal(initManifest)
	_ = os.WriteFile(provPath, mb, 0o600)

	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{
		Name: "sv", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		Local: true, Enabled: true, ProvenanceID: "sv-local",
	})
	_ = nm.Add(core.Node{
		Name: "sv-hy2", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "hysteria2",
		Password: "hy2pw", SNI: "www.bing.com", Local: true, Enabled: true, ProvenanceID: "sv-local",
	})
	srv := NewServer(dir)
	singBoxCheckFn = func(context.Context, string, string) error { return errors.New("check failed") }
	restartSingBoxFn = func(context.Context, string) error { return nil }

	if err := srv.applyLocalSingBoxConfig(context.Background()); err == nil {
		t.Fatal("expected apply error when check fails")
	}
	for _, fn := range []string{"hy2.crt", "hy2.key"} {
		if _, err := os.Stat(filepath.Join(sbDir, fn)); !os.IsNotExist(err) {
			t.Fatalf("expected newly created %s removed on rollback, err=%v", fn, err)
		}
	}
}

func TestApplySingBoxHY2PreservedOnConfigRestoreFailure(t *testing.T) {
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	origChown := chownSingBoxFileFn
	t.Cleanup(func() {
		restartSingBoxFn = origRestart
		verifySingBoxActiveFn = origVerify
		chownSingBoxFileFn = origChown
	})

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(sbDir, "config.json")
	provPath := filepath.Join(sbDir, "prov.json")
	crtPath := filepath.Join(sbDir, "hy2.crt")
	keyPath := filepath.Join(sbDir, "hy2.key")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	prevProv := []byte(`{"config_sha256":"old"}` + "\n")
	desiredCfg := []byte(`{"inbounds":[{"type":"hysteria2"}]}`)
	dualManifest := []byte(`{"config_sha256":"new","prev_config_sha256":"old"}` + "\n")
	finalManifest := []byte(`{"config_sha256":"new"}` + "\n")
	if err := os.WriteFile(livePath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, prevProv, 0o600); err != nil {
		t.Fatal(err)
	}

	// chown calls: 1 = hy2.key write, 2 = config.json write, 3 = config.json restore (fail)
	chownCalls := 0
	chownSingBoxFileFn = func(string) error {
		chownCalls++
		if chownCalls >= 3 {
			return errors.New("restore chown failed")
		}
		return nil
	}
	restarts := 0
	restartSingBoxFn = func(context.Context, string) error {
		restarts++
		return errors.New("restart failed")
	}
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }

	hy2 := &hy2TLSPair{crtPath: crtPath, keyPath: keyPath, certPEM: []byte("CERT"), keyPEM: []byte("KEY")}
	err := applySingBoxWithTxnHY2(context.Background(), dir, livePath, provPath, prevCfg, prevProv, true, desiredCfg, dualManifest, finalManifest, hy2)
	if !errors.Is(err, errStateReconcileRequired) {
		t.Fatalf("expected errStateReconcileRequired, got %v", err)
	}
	if restarts != 1 {
		t.Fatalf("expected 1 restart when config restore fails, got %d", restarts)
	}
	// New config remains on disk, so matching HY2 cert/key must remain present.
	if b, err := os.ReadFile(crtPath); err != nil || string(b) != "CERT" {
		t.Fatalf("expected hy2.crt preserved for unrecovered config, got %q err=%v", string(b), err)
	}
	if b, err := os.ReadFile(keyPath); err != nil || string(b) != "KEY" {
		t.Fatalf("expected hy2.key preserved for unrecovered config, got %q err=%v", string(b), err)
	}
}

func TestWithServiceLockCtxSerializesConcurrentCallers(t *testing.T) {
	dir := t.TempDir()
	releaseFirst := make(chan struct{})
	firstLocked := make(chan struct{})
	errCh := make(chan error, 1)

	go func() {
		errCh <- withServiceLockCtx(context.Background(), dir, func() error {
			close(firstLocked)
			<-releaseFirst
			return nil
		})
	}()
	<-firstLocked

	// Deterministic contention check: a second caller with a short deadline must
	// actually wait on the held lock and fail with context.DeadlineExceeded.
	waitCtx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	err := withServiceLockCtx(waitCtx, dir, func() error {
		t.Fatal("second caller bypassed held service lock")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while lock held, got %v", err)
	}

	close(releaseFirst)
	if err := <-errCh; err != nil {
		t.Fatalf("first lock caller failed: %v", err)
	}

	enteredThird := false
	if err := withServiceLockCtx(context.Background(), dir, func() error {
		enteredThird = true
		return nil
	}); err != nil || !enteredThird {
		t.Fatalf("expected lock acquirable after release, entered=%v err=%v", enteredThird, err)
	}
}

func TestHandlePostRepairReportsLockFailureDetail(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	if err := srv.nodes.Add(core.Node{
		Name: "local-1", Host: "127.0.0.1", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		Local: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	locked := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- withServiceLockCtx(context.Background(), dir, func() error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Errorf("holder failed: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/repair", strings.NewReader(`{"name":"local-1"}`)).WithContext(ctx)
	req.Host = "127.0.0.1:8099"
	req.Header.Set("Origin", "http://127.0.0.1:8099")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 repair response, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode repair response: %v", err)
	}
	if len(payload.Results) != 1 {
		t.Fatalf("expected 1 repair result, got %+v", payload.Results)
	}
	r := payload.Results[0]
	if r["ok"] != false || r["after"] != "lock_failed" || r["requires_manual"] != true || strings.TrimSpace(r["detail"].(string)) == "" {
		t.Fatalf("unexpected repair lock_failed result: %+v", r)
	}
}

func TestApplySingBoxHY2KeyFailureRollsBackCertAndReportsErrors(t *testing.T) {
	origChown := chownSingBoxFileFn
	t.Cleanup(func() { chownSingBoxFileFn = origChown })

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(sbDir, "config.json")
	provPath := filepath.Join(sbDir, "prov.json")
	crtPath := filepath.Join(sbDir, "hy2.crt")
	keyPath := filepath.Join(sbDir, "hy2.key")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	prevProv := []byte(`{"config_sha256":"old"}` + "\n")
	if err := os.WriteFile(livePath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, prevProv, 0o600); err != nil {
		t.Fatal(err)
	}
	errKeyChown := errors.New("hy2.key chown failed")
	chownSingBoxFileFn = func(string) error { return errKeyChown }

	hy2 := &hy2TLSPair{crtPath: crtPath, keyPath: keyPath, certPEM: []byte("CERT"), keyPEM: []byte("KEY")}
	err := applySingBoxWithTxnHY2(context.Background(), dir, livePath, provPath, prevCfg, prevProv, true, prevCfg, prevProv, prevProv, hy2)
	if !errors.Is(err, errKeyChown) {
		t.Fatalf("expected errKeyChown, got %v", err)
	}
	if _, serr := os.Stat(crtPath); !os.IsNotExist(serr) {
		t.Fatalf("expected hy2.crt rolled back on hy2.key write failure, err=%v", serr)
	}
	if _, serr := os.Stat(keyPath); !os.IsNotExist(serr) {
		t.Fatalf("expected hy2.key absent on write failure, err=%v", serr)
	}
}

func TestParseExpectedEndpointsCoversTCPAndUDP(t *testing.T) {
	cfg := []byte(`{"inbounds":[
		{"type":"vless","listen":"0.0.0.0","listen_port":443},
		{"type":"hysteria2","listen":"::","listen_port":8443},
		{"type":"shadowsocks","network":"udp","listen":"127.0.0.1","listen_port":9000},
		{"type":"mixed","listen":"[::1]","listen_port":1080}
	]}`)
	got := dataplane.ParseExpectedEndpoints(cfg)
	want := []dataplane.ExpectedEndpoint{
		{Proto: "tcp", Listen: "0.0.0.0", Port: 443},
		{Proto: "udp", Listen: "::", Port: 8443},
		{Proto: "udp", Listen: "127.0.0.1", Port: 9000},
		{Proto: "tcp", Listen: "::1", Port: 1080},
	}
	if len(got) != len(want) {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("endpoint %d: want %+v, got %+v", i, want[i], got[i])
		}
	}
}

func TestVerifyPIDOwnsEndpointsTCPUDPAndWrongPID(t *testing.T) {
	procRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procRoot, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	// TCP 443 (0x01BB) wildcard LISTEN owned by pid 100 (inode 1001) & pid 200 (inode 9999);
	// TCP 1080 (0x0438) bound to 10.0.0.2 (0200000A) owned by pid 100 (inode 1003).
	tcpTable := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 1001 1 0 100 0",
		"   1: 00000000:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 9999 1 0 100 0",
		"   2: 0200000A:0438 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 1003 1 0 100 0",
	}, "\n") + "\n"
	// UDP 8443 = 0x20FB, state 07; inode 1002 owned by pid 100 (uid 998).
	udpTable := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000:20FB 00000000:0000 07 00000000:00000000 00:00000000 00000000   998        0 1002 2 0 0",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(procRoot, "net", "tcp"), []byte(tcpTable), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(procRoot, "net", "udp"), []byte(udpTable), 0o600); err != nil {
		t.Fatal(err)
	}
	for pid, inodes := range map[string][]string{
		"100": {"1001", "1002", "1003"},
		"200": {"9999"},
		"300": {},
	} {
		fdDir := filepath.Join(procRoot, pid, "fd")
		if err := os.MkdirAll(fdDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i, inode := range inodes {
			if err := os.Symlink("socket:["+inode+"]", filepath.Join(fdDir, string(rune('0'+i)))); err != nil {
				t.Fatal(err)
			}
		}
	}

	okDial := func(string) error { return nil }
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "tcp", Port: 443}, {Proto: "udp", Port: 8443}}, okDial); err != nil {
		t.Fatalf("expected pid 100 to own tcp:443 and udp:8443, got %v", err)
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "udp", Port: 8443}}, okDial); err != nil {
		t.Fatalf("expected pid 100 to pass HY2-only udp:8443, got %v", err)
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "tcp", Listen: "127.0.0.1", Port: 1080}}, okDial); err == nil {
		t.Fatal("expected bind IP mismatch (10.0.0.2 vs 127.0.0.1) to fail")
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 300, []dataplane.ExpectedEndpoint{{Proto: "tcp", Port: 443}}, okDial); err == nil {
		t.Fatal("expected pid 300 without tcp:443 socket to fail even when another PID listens on 443")
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 200, []dataplane.ExpectedEndpoint{{Proto: "udp", Port: 8443}}, okDial); err == nil {
		t.Fatal("expected pid 200 without udp:8443 socket to fail for HY2-only config")
	}
}

func TestVerifyPIDOwnsEndpointsWildcardRejectsLoopbackOnly(t *testing.T) {
	procRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procRoot, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	fdDir := filepath.Join(procRoot, "100", "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// PID 100 binds ONLY loopback 127.0.0.1 (0100007F) on TCP 443 & UDP 8443;
	// PID 200 binds IPv6 wildcard :: on UDP 8443 (inode 2002);
	// PID 300 binds ONLY IPv6 loopback ::1 on UDP 8443 (inode 3002).
	for name, target := range map[string]string{"0": "socket:[1001]", "1": "socket:[1002]"} {
		if err := os.Symlink(target, filepath.Join(fdDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	fdDir2 := filepath.Join(procRoot, "200", "fd")
	if err := os.MkdirAll(fdDir2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[2002]", filepath.Join(fdDir2, "0")); err != nil {
		t.Fatal(err)
	}
	fdDir3 := filepath.Join(procRoot, "300", "fd")
	if err := os.MkdirAll(fdDir3, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[3002]", filepath.Join(fdDir3, "0")); err != nil {
		t.Fatal(err)
	}
	tcpTable := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 0100007F:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 1001 1 0 100 0",
	}, "\n") + "\n"
	udpTable := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 0100007F:20FB 00000000:0000 07 00000000:00000000 00:00000000 00000000   998        0 1002 2 0 0",
	}, "\n") + "\n"
	udp6Table := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000000000000000000000000000:20FB 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000   998        0 2002 2 0 0",
		"   1: 00000000000000000000000001000000:20FB 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000   998        0 3002 2 0 0",
	}, "\n") + "\n"
	for name, body := range map[string]string{"tcp": tcpTable, "udp": udpTable, "udp6": udp6Table} {
		if err := os.WriteFile(filepath.Join(procRoot, "net", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	okDial := func(string) error { return nil }
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "tcp", Listen: "0.0.0.0", Port: 443}}, okDial); err == nil {
		t.Fatal("wildcard 0.0.0.0 must reject loopback-only 127.0.0.1:443/TCP")
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "udp", Listen: "::", Port: 8443}}, okDial); err == nil {
		t.Fatal("wildcard :: must reject loopback-only 127.0.0.1:8443/UDP")
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 300, []dataplane.ExpectedEndpoint{{Proto: "udp", Listen: "::", Port: 8443}}, okDial); err == nil {
		t.Fatal("wildcard :: must reject IPv6 loopback-only [::1]:8443/UDP")
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 200, []dataplane.ExpectedEndpoint{{Proto: "udp", Listen: "::", Port: 8443}}, okDial); err != nil {
		t.Fatalf("wildcard :: must accept [::]:8443/UDP, got %v", err)
	}
	// UID fallback must dial [::1] when 127.0.0.1 fails for :: TCP listeners.
	if os.Geteuid() != 0 {
		fdDir4 := filepath.Join(procRoot, "400", "fd")
		if err := os.MkdirAll(fdDir4, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(fdDir4, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(fdDir4, 0o755) })
		if err := os.WriteFile(filepath.Join(procRoot, "400", "status"), []byte("Name:\tsing-box\nUid:\t998\t998\t998\t998\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		tcp6Table := strings.Join([]string{
			"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
			"   0: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 4001 1 0 100 0",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(procRoot, "net", "tcp6"), []byte(tcp6Table), 0o600); err != nil {
			t.Fatal(err)
		}
		var dialed []string
		ipv6OnlyDial := func(addr string) error {
			dialed = append(dialed, addr)
			if addr == "[::1]:443" {
				return nil
			}
			return errors.New("ipv4 refused")
		}
		if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 400, []dataplane.ExpectedEndpoint{{Proto: "tcp", Listen: "::", Port: 443}}, ipv6OnlyDial); err != nil {
			t.Fatalf("expected :: UID fallback to succeed on [::1]:443, got %v (dialed=%v)", err, dialed)
		}
		if len(dialed) != 2 || dialed[0] != "127.0.0.1:443" || dialed[1] != "[::1]:443" {
			t.Fatalf("expected dial sequence [127.0.0.1:443 [::1]:443], got %v", dialed)
		}
	}
}

func TestVerifyPIDOwnsEndpointsDefaultAdminPermFallbackUsesUIDAndDial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 0000 permission fallback test requires non-root")
	}
	procRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procRoot, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	fdDir := filepath.Join(procRoot, "100", "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(fdDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(fdDir, 0o755) })

	if err := os.WriteFile(filepath.Join(procRoot, "100", "status"), []byte("Name:\tsing-box\nUid:\t998\t998\t998\t998\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// TCP 443 owned by uid 998, TCP 8080 (0x1F90) owned by uid 0.
	tcpTable := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00:00000000   998        0 1001 1 0 100 0",
		"   1: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00:00000000     0        0 1004 1 0 100 0",
	}, "\n") + "\n"
	udpTable := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000:20FB 00000000:0000 07 00000000:00000000 00:00000000 00:00000000   998        0 1002 2 0 0",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(procRoot, "net", "tcp"), []byte(tcpTable), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(procRoot, "net", "udp"), []byte(udpTable), 0o600); err != nil {
		t.Fatal(err)
	}

	okDial := func(string) error { return nil }
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "tcp", Port: 443}, {Proto: "udp", Port: 8443}}, okDial); err != nil {
		t.Fatalf("expected UID fallback to accept healthy uid=998 tcp:443 + udp:8443, got %v", err)
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "tcp", Port: 8080}}, okDial); err == nil {
		t.Fatal("expected UID fallback to reject tcp:8080 owned by uid 0 even if dial succeeds")
	}
	if err := dataplane.VerifyPIDOwnsEndpoints(procRoot, 100, []dataplane.ExpectedEndpoint{{Proto: "tcp", Port: 443}}, func(string) error { return errors.New("refused") }); err == nil {
		t.Fatal("expected UID fallback to reject tcp:443 when dial fails")
	}
}

func TestVerifySingBoxReadyFailsWhenListenerLostBeforeRecheck(t *testing.T) {
	procRoot := t.TempDir()
	netDir := filepath.Join(procRoot, "net")
	fdDir := filepath.Join(procRoot, "100", "fd")
	if err := os.MkdirAll(netDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[1001]", filepath.Join(fdDir, "0")); err != nil {
		t.Fatal(err)
	}
	tcpPath := filepath.Join(netDir, "tcp")
	tcpWithSocket := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 00000000:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 1001 1 0 100 0\n"
	tcpEmpty := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	if err := os.WriteFile(tcpPath, []byte(tcpWithSocket), 0o600); err != nil {
		t.Fatal(err)
	}

	calls := 0
	query := func(context.Context) (string, string, int, error) {
		calls++
		if calls >= 2 {
			// Simulate the same PID dropping its listener right before stability re-check.
			_ = os.WriteFile(tcpPath, []byte(tcpEmpty), 0o600)
		}
		return "active", "running", 100, nil
	}
	cfg := []byte(`{"inbounds":[{"type":"vless","listen":"0.0.0.0","listen_port":443}]}`)
	err := dataplane.VerifySingBoxReady(context.Background(), procRoot, cfg, 10*time.Millisecond, query, func(string) error { return nil })
	if calls < 2 {
		t.Fatalf("expected stability re-check call (calls >= 2), got %d", calls)
	}
	if err == nil || (!strings.Contains(err.Error(), "stability re-check") && !strings.Contains(err.Error(), "does not own tcp port 443")) {
		t.Fatalf("expected failure when listener lost before stability re-check, got %v", err)
	}
}

func TestApplySingBoxWriteConfigFailureWithHY2RollbackFailureRequiresReconcile(t *testing.T) {
	origChown := chownSingBoxFileFn
	t.Cleanup(func() { chownSingBoxFileFn = origChown })

	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(sbDir, "config.json")
	provPath := filepath.Join(sbDir, "prov.json")
	crtPath := filepath.Join(sbDir, "hy2.crt")
	keyPath := filepath.Join(sbDir, "hy2.key")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	prevProv := []byte(`{"config_sha256":"old"}` + "\n")
	if err := os.WriteFile(livePath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, prevProv, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(crtPath, []byte("OLD_CRT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte("OLD_KEY"), 0o640); err != nil {
		t.Fatal(err)
	}

	errWriteCfg := errors.New("write_config chown boom")
	errUndoKey := errors.New("hy2.key rollback chown boom")
	calls := 0
	chownSingBoxFileFn = func(string) error {
		calls++
		switch calls {
		case 1:
			return nil // write_hy2_key succeeds
		case 2:
			return errWriteCfg // write_config fails
		default:
			return errUndoKey // write_hy2_key rollback fails
		}
	}

	hy2 := &hy2TLSPair{crtPath: crtPath, keyPath: keyPath, certPEM: []byte("NEW_CRT"), keyPEM: []byte("NEW_KEY")}
	err := applySingBoxWithTxnHY2(context.Background(), dir, livePath, provPath, prevCfg, prevProv, true, prevCfg, prevProv, prevProv, hy2)
	if !errors.Is(err, errStateReconcileRequired) || !errors.Is(err, errWriteCfg) || !errors.Is(err, errUndoKey) {
		t.Fatalf("expected errStateReconcileRequired + writeCfg + undoKey, got %v", err)
	}
}

func TestDefaultVerifySingBoxActiveSkipsWhenQuotaPaused(t *testing.T) {
	orig := guard.QuotaPausedPath
	t.Cleanup(func() { guard.QuotaPausedPath = orig })

	sentinel := filepath.Join(t.TempDir(), "quota-paused")
	if err := os.WriteFile(sentinel, []byte("paused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	guard.QuotaPausedPath = sentinel
	t.Setenv("LADDER_SKIP_SYSTEMCTL", "")

	cfg := []byte(`{"inbounds":[{"type":"vless","listen":"127.0.0.1","listen_port":19999}]}`)
	if err := defaultVerifySingBoxActive(context.Background(), t.TempDir(), cfg); err != nil {
		t.Fatalf("expected quota-paused verify to return nil, got %v", err)
	}
}
