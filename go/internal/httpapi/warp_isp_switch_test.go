package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestISPSwitchClearsWARPAndClearingISPFallsBackDirect(t *testing.T) {
	dir := t.TempDir()
	sbDir := filepath.Join(dir, "sing-box")
	t.Setenv("OWNLINE_SINGBOX_DIR", sbDir)
	t.Setenv("OWNLINE_PROVENANCE_PATH", filepath.Join(dir, "prov.json"))

	originalCheck, originalRestart, originalVerify, originalExitProbe := singBoxCheckFn, restartSingBoxFn, verifySingBoxActiveFn, exitProbeFn
	t.Cleanup(func() {
		singBoxCheckFn, restartSingBoxFn, verifySingBoxActiveFn, exitProbeFn = originalCheck, originalRestart, originalVerify, originalExitProbe
	})
	singBoxCheckFn = func(context.Context, string, string) error { return nil }
	restartSingBoxFn = func(context.Context, string) error { return nil }
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "168.158.184.163", []string{"ok"} }

	srv := NewServer(dir)
	if err := srv.nodes.Add(core.Node{
		Name: "local", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless",
		Local: true, Enabled: true, UUID: "11111111-1111-4111-8111-111111111111",
		PublicKey: "sample", ShortID: "abcd1234",
		WARPEnabled: true, WARP: map[string]any{"enabled": true, "server_port": 40000},
	}); err != nil {
		t.Fatal(err)
	}
	initial, _, err := srv.renderDesiredLocalSingBoxConfig()
	if err != nil {
		t.Fatal(err)
	}
	seedOwnedConfig(t, dir, sbDir, initial)

	code, out := postJSON(srv, "/api/editnode", `{"name":"local","isp":{"type":"socks","server":"203.0.113.50","server_port":6174}}`)
	if code != http.StatusOK || out["config_sync"] != "applied_local" {
		t.Fatalf("setting ISP failed: %d %+v", code, out)
	}
	n, found, _ := srv.nodes.Get("local")
	if !found || n.WARPEnabled || n.WARP["enabled"] != false {
		t.Fatalf("setting ISP must clear stale WARP state: %+v", n)
	}
	cfg, _ := os.ReadFile(filepath.Join(sbDir, "config.json"))
	var parsed struct{ Route struct{ Final string } }
	_ = json.Unmarshal(cfg, &parsed)
	if parsed.Route.Final != "isp-out" {
		t.Fatalf("ISP should be active after clearing WARP, got final=%q", parsed.Route.Final)
	}

	code, out = postJSON(srv, "/api/editnode", `{"name":"local","isp":null}`)
	if code != http.StatusOK || out["config_sync"] != "applied_local" {
		t.Fatalf("clearing ISP failed: %d %+v", code, out)
	}
	n, found, _ = srv.nodes.Get("local")
	if !found || n.WARPEnabled {
		t.Fatalf("clearing ISP must not revive stale WARP: %+v", n)
	}
	cfg, _ = os.ReadFile(filepath.Join(sbDir, "config.json"))
	parsed = struct{ Route struct{ Final string } }{}
	_ = json.Unmarshal(cfg, &parsed)
	if parsed.Route.Final != "direct" {
		t.Fatalf("clearing ISP should fall back to direct, got final=%q", parsed.Route.Final)
	}
}
