package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestRegressionPingLostUpdate(t *testing.T) {
	s := NewServer(t.TempDir())
	if err := s.nodes.Add(core.Node{Name: "original", Host: "example.invalid", Local: true, Enabled: true, ISP: &core.ISPConfig{Server: "example.invalid"}}); err != nil {
		t.Fatal(err)
	}
	old := exitProbeFn
	defer func() { exitProbeFn = old }()
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) {
		if err := s.nodes.Add(core.Node{Name: "new", Host: "new.invalid"}); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.nodes.Get("new"); err != nil || !ok {
			t.Fatal("add failed")
		}
		return "192.0.2.20", nil
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "/api/ping", nil))
	if _, ok, err := s.nodes.Get("new"); w.Code != 200 || err != nil || !ok {
		t.Errorf("ping HTTP %d, new entry present=%v, err=%v", w.Code, ok, err)
	}
}

func TestRegressionMalformedNodeList(t *testing.T) {
	nm := core.NewNodeManager(t.TempDir())
	if err := os.WriteFile(nm.NodesPath(), []byte(`[{"name":"good","host":"good.invalid","port":443},{"name":"old","host":"old.invalid","port":"443"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	initial, err := os.ReadFile(nm.NodesPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nm.List(); err == nil {
		t.Fatal("invalid node list accepted")
	}
	if err := nm.Add(core.Node{Name: "new", Host: "new.invalid"}); err == nil {
		t.Fatal("invalid file overwritten")
	}
	after, err := os.ReadFile(nm.NodesPath())
	if err != nil || !bytes.Equal(initial, after) {
		t.Fatal("failed update changed original file")
	}
}

func TestRegressionRoutingState(t *testing.T) {
	d := t.TempDir()
	t.Setenv("OWNLINE_SINGBOX_DIR", filepath.Join(d, "sing-box"))
	s := NewServer(d)
	for _, n := range []core.Node{{Name: "r", Host: "192.0.2.1", Role: "relay", Type: "vless", Port: 443, Local: true, Enabled: true, UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "sample", ShortID: "abcd1234"}, {Name: "e", Host: "192.0.2.2", Role: "exit", Type: "vless", Port: 443, Enabled: true, UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "sample", ShortID: "abcd1234"}} {
		if err := s.nodes.Add(n); err != nil {
			t.Fatal(err)
		}
	}
	a, _, err := s.renderDesiredLocalSingBoxConfig()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.nodes.BindRelay("r", "e", ""); err != nil {
		t.Fatal(err)
	}
	b, _, err := s.renderDesiredLocalSingBoxConfig()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.nodes.ToggleWARP("r", true); err == nil {
		t.Fatal("conflicting exits accepted")
	}
	if !bytes.Contains(b, []byte(`"final": "relay-out"`)) || !bytes.Contains(b, []byte("192.0.2.2")) {
		t.Fatal("missing relay target")
	}
	if _, err := s.nodes.UnbindRelay("r"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.nodes.ToggleWARP("r", true); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.renderDesiredLocalSingBoxConfig()
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct{ Route struct{ Final string } }
	if err := json.Unmarshal(c, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Route.Final != "warp-out" || bytes.Equal(a, b) || bytes.Equal(b, c) {
		t.Errorf("same after relay bind=%v, same after WARP=%v, final=%s", bytes.Equal(a, b), bytes.Equal(b, c), cfg.Route.Final)
	}
}

func TestRegressionRoutingHTTP(t *testing.T) {
	d := t.TempDir()
	sb := filepath.Join(d, "sing-box")
	t.Setenv("OWNLINE_SINGBOX_DIR", sb)
	t.Setenv("OWNLINE_PROVENANCE_PATH", filepath.Join(d, "prov.json"))
	s := NewServer(d)
	for _, n := range []core.Node{{Name: "r", Host: "192.0.2.1", Role: "relay", Type: "vless", Port: 443, Local: true, Enabled: true, UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "sample", ShortID: "abcd1234"}, {Name: "e", Host: "192.0.2.2", Role: "exit", Type: "vless", Port: 443, Enabled: true, UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "sample", ShortID: "abcd1234"}} {
		if err := s.nodes.Add(n); err != nil {
			t.Fatal(err)
		}
	}
	a, _, err := s.renderDesiredLocalSingBoxConfig()
	if err != nil {
		t.Fatal(err)
	}
	seedOwnedConfig(t, d, sb, a)
	oldVerify := verifyWARPFn
	defer func() { verifyWARPFn = oldVerify }()
	verifyWARPFn = func(context.Context, int) error { return nil }
	oc, or, ov := singBoxCheckFn, restartSingBoxFn, verifySingBoxActiveFn
	defer func() { singBoxCheckFn, restartSingBoxFn, verifySingBoxActiveFn = oc, or, ov }()
	singBoxCheckFn = func(context.Context, string, string) error { return nil }
	restartSingBoxFn = func(context.Context, string) error { return nil }
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	for _, tc := range []struct {
		path, body, final string
		code              int
	}{
		{"/api/relay/bind", `{"name":"r","target":"e"}`, "relay-out", 200},
		{"/api/warp/toggle", `{"name":"r","enabled":true}`, "relay-out", 400},
		{"/relay/unbind", `{"name":"r"}`, "direct", 200},
		{"/node/warp/toggle", `{"name":"r","enabled":true}`, "warp-out", 200},
	} {
		code, out := postJSON(s, tc.path, tc.body)
		if code != tc.code || (code == 200 && out["config_sync"] != "applied_local") {
			t.Fatalf("%s HTTP %d %v", tc.path, code, out["error"])
		}
		cfg, err := os.ReadFile(filepath.Join(sb, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		var rendered struct{ Route struct{ Final string } }
		if err := json.Unmarshal(cfg, &rendered); err != nil || rendered.Route.Final != tc.final {
			t.Fatalf("%s: unexpected final %v", tc.path, rendered.Route.Final)
		}
	}
}

func TestApplyWithoutProvenanceLeavesNodesAndLiveConfigUntouched(t *testing.T) {
	d := t.TempDir()
	sb := filepath.Join(d, "sing-box")
	t.Setenv("OWNLINE_SINGBOX_DIR", sb)
	t.Setenv("OWNLINE_PROVENANCE_PATH", filepath.Join(d, "missing.json"))
	s := NewServer(d)
	if err := s.nodes.AddBatch([]core.Node{
		{Name: "local", Host: "192.0.2.1", Local: true, Enabled: true, Role: "exit", Port: 443},
		{Name: "exit", Host: "192.0.2.2", Enabled: true, Role: "exit", Port: 443, PublicKey: "example", UUID: "example"},
	}); err != nil {
		t.Fatal(err)
	}
	code, body := postJSON(s, "/api/relay/bind", `{"name":"local","target":"exit"}`)
	if code != 500 || body["ok"] != false {
		t.Fatalf("expected refusal, got HTTP %d", code)
	}
	n, found, err := s.nodes.Get("local")
	if err != nil || !found || n.Landing != nil || n.Role != "exit" {
		t.Fatal("node mutation survived refused configuration")
	}
	if _, err := os.Stat(filepath.Join(sb, "config.json")); !os.IsNotExist(err) {
		t.Fatal("unsigned config written")
	}
}

func TestWARPVerificationIsExact(t *testing.T) {
	for input, want := range map[string]bool{"warp=on\n": true, "ip=test\r\nwarp=plus\r\n": true, "warp=off": false, "notwarp=on": false, "warp=onward": false} {
		if warpConnected(input) != want {
			t.Fatalf("unexpected WARP trace classification: %q", input)
		}
	}
}

func TestEditNodeCompanionRenameCollisionRollsBackCredentialsAtomically(t *testing.T) {
	d := t.TempDir()
	s := NewServer(d)
	origUUID := "11111111-1111-4111-8111-111111111111"
	origSID := "aabbccdd"
	origPass := "orig-hy2-pass"
	if err := s.nodes.AddBatch([]core.Node{
		{Name: "alpha", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless", Local: false, Enabled: true, UUID: origUUID, ShortID: origSID, PublicKey: "pbk-sample"},
		{Name: "alpha-HY2", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "hysteria2", Local: false, Enabled: true, Password: origPass},
		{Name: "beta-HY2", Host: "198.51.100.11", Port: 443, Role: "exit", Type: "hysteria2", Local: false, Enabled: true, Password: "other-hy2-pass"},
	}); err != nil {
		t.Fatal(err)
	}
	code, body := postJSON(s, "/api/editnode", `{"name":"alpha","new_name":"beta","newkey":true}`)
	if code != 409 || body["ok"] != false {
		t.Fatalf("expected 409 on companion rename collision, got HTTP %d body=%v", code, body)
	}
	alpha, found, err := s.nodes.Get("alpha")
	if err != nil || !found {
		t.Fatalf("primary node alpha missing after rollback: found=%v err=%v", found, err)
	}
	if alpha.UUID != origUUID || alpha.ShortID != origSID {
		t.Fatalf("primary node credentials mutated on failed companion rename: uuid=%s sid=%s", alpha.UUID, alpha.ShortID)
	}
	comp, found, err := s.nodes.Get("alpha-HY2")
	if err != nil || !found || comp.Password != origPass {
		t.Fatalf("companion node alpha-HY2 altered after rollback: found=%v err=%v pass=%s", found, err, comp.Password)
	}
}

func TestEditNodeRejectsRelayToRelayTopologyViolation(t *testing.T) {
	s := NewServer(t.TempDir())
	if err := s.nodes.AddBatch([]core.Node{
		{Name: "r", Host: "198.51.100.1", Port: 443, Role: "relay", Type: "vless", Local: true, Enabled: true, UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "pbk", ShortID: "aabbccdd"},
		{Name: "e", Host: "198.51.100.2", Port: 443, Role: "exit", Type: "vless", Enabled: true, UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "pbk", ShortID: "11223344"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.nodes.BindRelay("r", "e", ""); err != nil {
		t.Fatal(err)
	}
	code, body := postJSON(s, "/api/editnode", `{"name":"e","role":"relay"}`)
	if code != 400 || body["ok"] != false {
		t.Fatalf("expected 400 on relay-to-relay edit, got HTTP %d body=%v", code, body)
	}
	e, found, err := s.nodes.Get("e")
	if err != nil || !found || e.Role != "exit" {
		t.Fatalf("landing target role mutated despite topology violation: found=%v err=%v role=%s", found, err, e.Role)
	}
}
