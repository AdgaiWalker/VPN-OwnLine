package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

func newRemoteApplyTestServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	if _, err := provenance.LoadMasterSecret(dir, true); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(dir)
	if err := srv.nodes.AddBatch([]core.Node{
		{Name: "oregon", Host: "198.51.100.10", Port: 443, SSHPort: 22, SSHUser: "ubuntu", Role: "exit", Type: "vless", Source: "builtin", Enabled: true, UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com"},
		{Name: "oregon-HY2", Host: "198.51.100.10", Port: 443, SSHPort: 22, SSHUser: "ubuntu", Role: "exit", Type: "hysteria2", Source: "builtin", Enabled: true, Password: "hy2-password", SNI: "www.apple.com"},
	}); err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestPostEditNodeRemoteISPAppliesRenderedConfigToBothProtocols(t *testing.T) {
	origRead, origWrite, origVerify, origProbe := remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn
	t.Cleanup(func() {
		remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn = origRead, origWrite, origVerify, origProbe
	})

	srv := newRemoteApplyTestServer(t)
	srv.rememberRemoteSSHCred("198.51.100.10", sshkit.Target{Host: "198.51.100.10", Port: 22, Username: "ubuntu", Fingerprint: "SHA256:test"}, sshkit.Credentials{PrivateKey: "test-only"})
	live := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	var applied []byte
	remoteReadSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials) ([]byte, error) { return live, nil }
	remoteWriteSingBoxConfigFn = func(_ context.Context, _ sshkit.Target, _ sshkit.Credentials, cfg, manifest []byte) error {
		applied = append([]byte(nil), cfg...)
		if !strings.Contains(string(manifest), "config_sha256") {
			t.Fatalf("remote apply must write a signed provenance manifest")
		}
		return nil
	}
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) error { return nil }
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "203.0.113.50", []string{"ok"} }

	code, out := postJSON(srv, "/api/editnode", `{"name":"oregon","isp":{"type":"socks","server":"203.0.113.50","server_port":6174,"username":"u","password":"p"}}`)
	if code != http.StatusOK || out["config_sync"] != "applied_remote" {
		t.Fatalf("remote edit must report applied_remote, got %d %+v", code, out)
	}
	if len(applied) == 0 {
		t.Fatal("remote apply was not called")
	}
	cfg := string(applied)
	if !strings.Contains(cfg, `"isp-out"`) || !strings.Contains(cfg, `"socks"`) || !strings.Contains(cfg, `"isp-dns"`) {
		t.Fatalf("applied config missing fail-closed residential outbound:\n%s", cfg)
	}
	if strings.Contains(cfg, `"type": "direct"`) {
		t.Fatalf("fail-closed ISP config must not leave a direct outbound:\n%s", cfg)
	}
	nodes, _ := srv.nodes.List()
	if len(nodes) != 2 {
		t.Fatalf("expected both protocol nodes, got %d", len(nodes))
	}
	for _, n := range nodes {
		if n.ISP == nil || n.ISP.Server != "203.0.113.50" {
			t.Fatalf("host-level ISP must sync to sibling %s: %+v", n.Name, n.ISP)
		}
	}
	state := srv.loadRemoteApplyState()
	if rec, ok := state["198.51.100.10"]; !ok || !rec.EgressVerified || rec.EgressIP != "203.0.113.50" || rec.ConfigSHA256 == "" {
		t.Fatalf("applied revision state was not recorded: %+v", state)
	}
}

func TestPostEditNodeRemoteApplyFailureRollsBackState(t *testing.T) {
	origRead, origWrite, origVerify, origProbe := remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn
	t.Cleanup(func() {
		remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn = origRead, origWrite, origVerify, origProbe
	})

	srv := newRemoteApplyTestServer(t)
	srv.rememberRemoteSSHCred("198.51.100.10", sshkit.Target{Host: "198.51.100.10", Port: 22, Username: "ubuntu"}, sshkit.Credentials{PrivateKey: "test-only"})
	live := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	remoteReadSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials) ([]byte, error) {
		return live, nil
	}
	remoteWriteSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials, []byte, []byte) error {
		return errors.New("sing-box check rejected the config")
	}
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) error { return nil }
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "203.0.113.50", []string{"ok"} }

	code, out := postJSON(srv, "/api/editnode", `{"name":"oregon","isp":{"type":"socks","server":"203.0.113.50","server_port":6174}}`)
	if code != http.StatusBadGateway || out["ok"] != false {
		t.Fatalf("failed remote apply must fail the edit, got %d %+v", code, out)
	}
	nodes, _ := srv.nodes.List()
	for _, n := range nodes {
		if n.ISP != nil {
			t.Fatalf("failed remote apply must roll back desired state for %s", n.Name)
		}
	}
}

func TestPostEditNodeRemoteEgressMismatchRollsBackConfigAndState(t *testing.T) {
	origRead, origWrite, origVerify, origProbe := remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn
	t.Cleanup(func() {
		remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn = origRead, origWrite, origVerify, origProbe
	})
	srv := newRemoteApplyTestServer(t)
	srv.rememberRemoteSSHCred("198.51.100.10", sshkit.Target{Host: "198.51.100.10", Port: 22, Username: "ubuntu"}, sshkit.Credentials{PrivateKey: "test-only"})
	live := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	remoteReadSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials) ([]byte, error) {
		return live, nil
	}
	var writes [][]byte
	remoteWriteSingBoxConfigFn = func(_ context.Context, _ sshkit.Target, _ sshkit.Credentials, cfg, _ []byte) error {
		writes = append(writes, append([]byte(nil), cfg...))
		return nil
	}
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) error {
		return errors.New("egress IP mismatch")
	}
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "203.0.113.50", []string{"ok"} }

	code, out := postJSON(srv, "/api/editnode", `{"name":"oregon","isp":{"type":"socks","server":"203.0.113.50","server_port":6174}}`)
	if code != http.StatusBadGateway || out["ok"] != false {
		t.Fatalf("egress mismatch must fail the edit, got %d %+v", code, out)
	}
	if len(writes) != 2 {
		t.Fatalf("expected apply then rollback write, got %d writes", len(writes))
	}
	if !strings.Contains(string(writes[0]), `"isp-out"`) || string(writes[1]) != string(live) {
		t.Fatalf("expected first write to be ISP config and second to restore direct config")
	}
	nodes, _ := srv.nodes.List()
	for _, n := range nodes {
		if n.ISP != nil {
			t.Fatalf("egress failure must roll back ISP state for %s", n.Name)
		}
	}
}

func TestPostEditNodeRemoteWithoutCredentialStaysManual(t *testing.T) {
	origProbe := exitProbeFn
	t.Cleanup(func() { exitProbeFn = origProbe })
	srv := newRemoteApplyTestServer(t)
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "203.0.113.50", []string{"ok"} }

	code, out := postJSON(srv, "/api/editnode", `{"name":"oregon","isp":{"type":"socks","server":"203.0.113.50","server_port":6174}}`)
	if code != http.StatusOK || out["config_sync"] != "remote_manual_required" {
		t.Fatalf("no in-memory remote credential must stay explicit manual, got %d %+v", code, out)
	}
	if out["config_sync_reason"] == nil {
		t.Fatalf("manual fallback needs a reason for the UI")
	}
}
