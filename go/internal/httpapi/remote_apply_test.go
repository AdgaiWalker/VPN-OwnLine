package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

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

func startInProcessSSHServer(t *testing.T, expectedUser, expectedPass string) (host string, port int, fingerprint string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	fp := ssh.FingerprintSHA256(signer.PublicKey())
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == expectedUser && string(pass) == expectedPass {
				return nil, nil
			}
			return nil, errors.New("permission denied")
		},
	}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(raw net.Conn) {
				defer raw.Close()
				sc, chans, reqs, serr := ssh.NewServerConn(raw, cfg)
				if serr != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					if nc.ChannelType() != "session" {
						_ = nc.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, creqs, err := nc.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range creqs {
							if req.Type == "exec" {
								_ = req.Reply(true, nil)
								_, _ = ch.Write([]byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`))
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
								return
							}
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}(conn)
		}
	}()
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconvAtoi(pStr)
	return h, p, fp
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
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) (remoteEgressCheck, error) {
		return remoteEgressCheck{Status: "verified", ObservedIP: "203.0.113.50"}, nil
	}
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
	state, err := srv.loadRemoteApplyState()
	if err != nil {
		t.Fatal(err)
	}
	if rec, ok := state["198.51.100.10"]; !ok || !rec.EgressVerified || rec.EgressIP != "203.0.113.50" || rec.ConfigSHA256 == "" || rec.AppliedMode != "global" {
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
		return errRemoteRolledBack
	}
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) (remoteEgressCheck, error) {
		return remoteEgressCheck{Status: "verified"}, nil
	}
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
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) (remoteEgressCheck, error) {
		return remoteEgressCheck{Status: "mismatch", Detail: "egress IP mismatch"}, nil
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

func TestPostEditNodeRemoteWithoutCredentialStaysManualAndSubHoldsUDP(t *testing.T) {
	origProbe := exitProbeFn
	t.Cleanup(func() { exitProbeFn = origProbe })
	srv := newRemoteApplyTestServer(t)
	if _, err := srv.settings.SetSubToken("tok-pending-sub"); err != nil {
		t.Fatal(err)
	}
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "203.0.113.50", []string{"ok"} }

	// Initial global mount without SSH creds marks pending_apply=true, desired_mode=global.
	code, out := postJSON(srv, "/api/editnode", `{"name":"oregon","isp":{"type":"socks","server":"203.0.113.50","server_port":6174}}`)
	if code != http.StatusOK || out["config_sync"] != "remote_manual_required" {
		t.Fatalf("no in-memory remote credential must stay explicit manual, got %d %+v", code, out)
	}
	// Switching desired mode to ai_only while still pending must NOT prematurely emit udp: true in Clash YAML.
	codeAI, outAI := postJSON(srv, "/api/editnode", `{"name":"oregon","isp_ai_only":true}`)
	if codeAI != http.StatusOK || outAI["config_sync"] != "remote_manual_required" {
		t.Fatalf("pending ai_only edit must remain remote_manual_required, got %d %+v", codeAI, outAI)
	}
	subRec := httptest.NewRecorder()
	srv.ServeHTTP(subRec, httptest.NewRequest(http.MethodGet, "/s/tok-pending-sub/clash", nil))
	if subRec.Code != http.StatusOK || !strings.Contains(subRec.Body.String(), "udp: false") {
		t.Fatalf("pending remote ai_only node must keep udp: false in Clash YAML, got %d:\n%s", subRec.Code, subRec.Body.String())
	}

	// Supplying one-time SSH credentials applies pending change and unlocks udp: true.
	origRead, origWrite, origVerify := remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn
	t.Cleanup(func() {
		remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn = origRead, origWrite, origVerify
	})
	live := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	var appliedCfg []byte
	var verifySawAIOnly bool
	remoteReadSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials) ([]byte, error) { return live, nil }
	remoteWriteSingBoxConfigFn = func(_ context.Context, _ sshkit.Target, _ sshkit.Credentials, cfg, _ []byte) error {
		appliedCfg = append([]byte(nil), cfg...)
		return nil
	}
	remoteVerifyEgressFn = func(_ context.Context, _ sshkit.Target, _ sshkit.Credentials, n core.Node, _ string) (remoteEgressCheck, error) {
		verifySawAIOnly = n.ISP != nil && n.ISP.AIOnly
		return remoteEgressCheck{Status: "verified", ObservedIP: "203.0.113.50"}, nil
	}
	code2, out2 := postJSON(srv, "/api/editnode", `{"name":"oregon","isp_ai_only":true,"ssh_user":"ubuntu","ssh_private_key":"test-only-key"}`)
	if code2 != http.StatusOK || out2["config_sync"] != "applied_remote" {
		t.Fatalf("expected one-time SSH apply to succeed, got %d %+v", code2, out2)
	}
	if !verifySawAIOnly || !strings.Contains(string(appliedCfg), `"type": "direct"`) || !strings.Contains(string(appliedCfg), `"exit-dns"`) {
		t.Fatalf("expected AI-only remote config and AI-only verify flag, verify=%t cfg=%s", verifySawAIOnly, string(appliedCfg))
	}
	state2, err := srv.loadRemoteApplyState()
	if err != nil {
		t.Fatal(err)
	}
	if rec := state2["198.51.100.10"]; rec.PendingApply || rec.AppliedMode != "ai_only" || !rec.EgressVerified {
		t.Fatalf("expected pending cleared and applied_mode=ai_only, got %+v", rec)
	}
	// Once applied, Clash subscription unlocks udp: true.
	subRec2 := httptest.NewRecorder()
	srv.ServeHTTP(subRec2, httptest.NewRequest(http.MethodGet, "/s/tok-pending-sub/clash", nil))
	if subRec2.Code != http.StatusOK || !strings.Contains(subRec2.Body.String(), "udp: true") {
		t.Fatalf("applied remote ai_only node must emit udp: true in Clash YAML, got %d:\n%s", subRec2.Code, subRec2.Body.String())
	}
}

func TestOneTimeSSHRequiresHostKeyConfirmationAndDoesNotPolluteCache(t *testing.T) {
	if cmd := remoteWriteCommand("ubuntu"); cmd != "sudo -n bash -c 'sh -s'" {
		t.Fatalf("unexpected non-root remoteWriteCommand: %q", cmd)
	}
	if cmd := remoteWriteCommand("root"); cmd != "sh -s" {
		t.Fatalf("unexpected root remoteWriteCommand: %q", cmd)
	}

	host, port, fp := startInProcessSSHServer(t, "ubuntu", "secret-ssh-pw")
	dir := t.TempDir()
	if _, err := provenance.LoadMasterSecret(dir, true); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(dir)
	if err := srv.nodes.Add(core.Node{
		Name: "real-ssh", Host: host, Port: 443, SSHPort: port, SSHUser: "ubuntu", Role: "exit", Type: "vless", Source: "builtin", Enabled: true,
		ISP: &core.ISPConfig{Type: "socks", Server: "203.0.113.50", ServerPort: 6174, AIOnly: false},
	}); err != nil {
		t.Fatal(err)
	}
	// Seed an existing cached credential with a pinned fingerprint; one-time SSH must NOT overwrite it.
	srv.rememberRemoteSSHCred(host, sshkit.Target{Host: host, Port: port, Username: "other-user", Fingerprint: "SHA256:pinned"}, sshkit.Credentials{Password: "cached-pw"})

	// 1. One-time SSH without fingerprint returns 409 HOST_KEY_CONFIRMATION with server fingerprint.
	code, out := postJSON(srv, "/api/editnode", `{"name":"real-ssh","isp_ai_only":true,"ssh_user":"ubuntu","ssh_password":"secret-ssh-pw"}`)
	if code != http.StatusConflict || out["code"] != "HOST_KEY_CONFIRMATION" || out["fingerprint"] != fp {
		t.Fatalf("expected 409 HOST_KEY_CONFIRMATION with fp %q, got %d %+v", fp, code, out)
	}
	cached, ok := srv.remoteSSHCredFor(host)
	if !ok || cached.Target.Fingerprint != "SHA256:pinned" || cached.Creds.Password != "cached-pw" {
		t.Fatalf("one-time SSH must not mutate cached credentials: ok=%t cached=%+v", ok, cached)
	}

	// 2. With confirmed fingerprint, real SSH read succeeds and reaches write stage (stubbed cleanly).
	origWrite, origVerify := remoteWriteSingBoxConfigFn, remoteVerifyEgressFn
	t.Cleanup(func() { remoteWriteSingBoxConfigFn, remoteVerifyEgressFn = origWrite, origVerify })
	remoteWriteSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials, []byte, []byte) error { return nil }
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) (remoteEgressCheck, error) {
		return remoteEgressCheck{Status: "verified", ObservedIP: "203.0.113.50"}, nil
	}
	code2, out2 := postJSON(srv, "/api/editnode", `{"name":"real-ssh","isp_ai_only":true,"ssh_user":"ubuntu","ssh_password":"secret-ssh-pw","ssh_fingerprint":"`+fp+`"}`)
	if code2 != http.StatusOK || out2["config_sync"] != "applied_remote" {
		t.Fatalf("expected confirmed fingerprint apply to succeed, got %d %+v", code2, out2)
	}
}

func TestEvaluateRemoteEgressOutputAndPureHY2Unverified(t *testing.T) {
	cases := []struct {
		name       string
		aiOnly     bool
		expectedIP string
		out        string
		wantStatus string
	}{
		{
			name: "ai_only_verified", aiOnly: true, expectedIP: "203.0.113.50",
			out:        "direct_base=136.67.3.190\nvia_normal=136.67.3.190\nvia_ai=203.0.113.50\nai_state=ok\n",
			wantStatus: "verified",
		},
		{
			name: "ai_only_ai_went_direct_mismatch", aiOnly: true, expectedIP: "",
			out:        "direct_base=136.67.3.190\nvia_normal=136.67.3.190\nvia_ai=136.67.3.190\nai_state=ok\n",
			wantStatus: "mismatch",
		},
		{
			name: "ai_only_normal_went_isp_mismatch", aiOnly: true, expectedIP: "203.0.113.50",
			out:        "direct_base=136.67.3.190\nvia_normal=203.0.113.50\nvia_ai=203.0.113.50\nai_state=ok\n",
			wantStatus: "mismatch",
		},
		{
			name: "ai_only_upstream_5xx_inconclusive", aiOnly: true, expectedIP: "203.0.113.50",
			out:        "direct_base=136.67.3.190\nvia_normal=136.67.3.190\nvia_ai=\nai_state=inconclusive\n",
			wantStatus: "inconclusive",
		},
		{
			name: "ai_only_proxy_error_mismatch", aiOnly: true, expectedIP: "203.0.113.50",
			out:        "direct_base=136.67.3.190\nvia_normal=136.67.3.190\nvia_ai=\nai_state=proxy_error\n",
			wantStatus: "mismatch",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluateRemoteEgressOutput(tc.aiOnly, tc.expectedIP, tc.out)
			if got.Status != tc.wantStatus {
				t.Fatalf("got %+v, want status %s", got, tc.wantStatus)
			}
		})
	}

	// Pure HY2 node without VLESS probeNode must NOT set egress_verified=true.
	origRead, origWrite := remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn
	t.Cleanup(func() { remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn = origRead, origWrite })
	dir := t.TempDir()
	_, _ = provenance.LoadMasterSecret(dir, true)
	srv := NewServer(dir)
	_ = srv.nodes.Add(core.Node{
		Name: "hy-only", Host: "198.51.100.70", Port: 443, Role: "exit", Type: "hysteria2", Source: "builtin", Enabled: true,
		Password: "pw", ISP: &core.ISPConfig{Type: "socks", Server: "203.0.113.50", ServerPort: 6174},
	})
	srv.rememberRemoteSSHCred("198.51.100.70", sshkit.Target{Host: "198.51.100.70", Port: 22, Username: "root", Fingerprint: "SHA256:test"}, sshkit.Credentials{PrivateKey: "k"})
	remoteReadSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials) ([]byte, error) { return []byte(`{}`), nil }
	remoteWriteSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials, []byte, []byte) error { return nil }
	code, out := postJSON(srv, "/api/editnode", `{"name":"hy-only","isp_ai_only":true}`)
	if code != http.StatusOK || out["config_sync"] != "applied_remote" {
		t.Fatalf("hy2-only edit failed: %d %+v", code, out)
	}
	st, err := srv.loadRemoteApplyState()
	if err != nil {
		t.Fatal(err)
	}
	if rec := st["198.51.100.70"]; rec.EgressVerified || rec.EgressIP != "" {
		t.Fatalf("pure HY2 node without VLESS probe must not claim egress_verified: %+v", rec)
	}
}

func TestRemoteApplyStateCorruptionAndAmbiguousRollback(t *testing.T) {
	srv := newRemoteApplyTestServer(t)
	if err := os.WriteFile(srv.remoteApplyStatePath(), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.loadRemoteApplyState(); err == nil {
		t.Fatal("expected corrupt remote_apply_state.json to return error")
	}

	// Ambiguous write failure where remote SHA differs from prevSHA must return state_reconcile_required.
	origRead, origWrite, origVerify, origProbe := remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn
	t.Cleanup(func() {
		remoteReadSingBoxConfigFn, remoteWriteSingBoxConfigFn, remoteVerifyEgressFn, exitProbeFn = origRead, origWrite, origVerify, origProbe
	})
	_ = os.Remove(srv.remoteApplyStatePath())
	srv.rememberRemoteSSHCred("198.51.100.10", sshkit.Target{Host: "198.51.100.10", Port: 22, Username: "ubuntu"}, sshkit.Credentials{PrivateKey: "test-only"})
	live := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"}}}]}`)
	readIdx := 0
	remoteReadSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials) ([]byte, error) {
		readIdx++
		if readIdx == 1 {
			return live, nil
		}
		return []byte(`{"different":true}`), nil
	}
	remoteWriteSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials, []byte, []byte) error {
		return errors.New("ssh connection reset")
	}
	remoteVerifyEgressFn = func(context.Context, sshkit.Target, sshkit.Credentials, core.Node, string) (remoteEgressCheck, error) {
		return remoteEgressCheck{Status: "verified"}, nil
	}
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "203.0.113.50", []string{"ok"} }

	code, out := postJSON(srv, "/api/editnode", `{"name":"oregon","isp":{"type":"socks","server":"203.0.113.50","server_port":6174}}`)
	if code != http.StatusBadGateway || out["code"] != "state_reconcile_required" {
		t.Fatalf("ambiguous remote apply must return state_reconcile_required, got %d %+v", code, out)
	}
}

func TestRemoteApplyScriptShellExecutionAndManifestRollback(t *testing.T) {
	script := buildRemoteApplyScript([]byte(`{}`), []byte(`{"node_id":"x"}`))
	for _, needle := range []string{"OWNLINE_LOCK_TIMEOUT", "had_prev_prov=0", "rm -f \"$prov\"", "OWNLINE_ROLLBACK_OK", "OWNLINE_ROLLBACK_FAILED"} {
		if !strings.Contains(script, needle) {
			t.Fatalf("remote apply script missing %q:\n%s", needle, script)
		}
	}
	if bashBin, err := exec.LookPath("bash"); err == nil {
		cmd := exec.Command(bashBin, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bash -n failed on remote apply script: %v\n%s", err, string(out))
		}
	}
	// Verify script syntax also passes POSIX sh -n since root runs `sh -s`.
	if shBin, err := exec.LookPath("sh"); err == nil {
		cmd := exec.Command(shBin, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sh -n failed on remote apply script: %v\n%s", err, string(out))
		}
	}
	// Verify rollback_all snippet removes a newly created manifest when had_prev_prov=0.
	tmp := t.TempDir()
	prov := filepath.Join(tmp, "prov.json")
	cfg := filepath.Join(tmp, "cfg.json")
	prev := filepath.Join(tmp, "prev.json")
	_ = os.WriteFile(prev, []byte("old"), 0o600)
	_ = os.WriteFile(cfg, []byte("new"), 0o600)
	_ = os.WriteFile(prov, []byte("new-prov"), 0o600)
	rbTest := `set -u
had_prev_prov=0
prev="` + prev + `"
cfg="` + cfg + `"
prov="` + prov + `"
prev_prov="` + filepath.Join(tmp, "none") + `"
systemctl() { return 0; }
` + script[strings.Index(script, "rollback_all() {"):strings.Index(script, "printf '%s'")] + "\nrollback_all\n"
	cmd := exec.Command("sh", "-c", rbTest)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "OWNLINE_ROLLBACK_OK") {
		t.Fatalf("rollback_all test failed: %v out=%s", err, string(out))
	}
	if _, serr := os.Stat(prov); !os.IsNotExist(serr) {
		t.Fatalf("expected rollback_all to remove newly created manifest when had_prev_prov=0")
	}
	gotCfg, _ := os.ReadFile(cfg)
	if string(gotCfg) != "old" {
		t.Fatalf("expected cfg restored to old, got %q", string(gotCfg))
	}
}
