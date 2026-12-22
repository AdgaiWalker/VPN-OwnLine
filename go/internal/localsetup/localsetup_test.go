package localsetup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

func doReq(t *testing.T, srv *Server, method, path string, body any, withCookie, withOrigin bool) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, srv.Guard.Origin+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = srv.Guard.Host
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withCookie {
		req.Header.Set("Cookie", srv.Guard.CookieName()+"="+srv.Guard.Token)
	}
	if withOrigin {
		req.Header.Set("Origin", srv.Guard.Origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func TestLocalSetupHTTPGuardsAndCoreRoutes(t *testing.T) {
	dir := t.TempDir()
	srv, err := NewServer(ServerOptions{
		Port:        0,
		Version:     "v0.9.8",
		DiagLogPath: filepath.Join(dir, "diag.jsonl"),
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })

	// 1. GET / sets HttpOnly port-scoped ownline_setup_<port> cookie and serves local-setup.html
	resp, body := doReq(t, srv, http.MethodGet, "/", nil, false, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `id="no-server-guide"`) {
		t.Fatalf("GET / failed: status=%d", resp.StatusCode)
	}
	wantCookie := srv.Guard.CookieName() + "="
	if !strings.Contains(resp.Header.Get("Set-Cookie"), wantCookie) {
		t.Fatalf("GET / missing port-scoped Set-Cookie %q, got %q", wantCookie, resp.Header.Get("Set-Cookie"))
	}

	// 2. Unauthorized GET /api/status without cookie -> 403
	resp, _ = doReq(t, srv, http.MethodGet, "/api/status", nil, false, false)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 without cookie, got %d", resp.StatusCode)
	}

	// 3. Authorized GET /api/status -> idle
	resp, body = doReq(t, srv, http.MethodGet, "/api/status", nil, true, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"idle"`) {
		t.Fatalf("GET /api/status unexpected: %d %s", resp.StatusCode, body)
	}

	// 4. POST without Origin -> 403
	resp, _ = doReq(t, srv, http.MethodPost, "/api/vault/clear", map[string]any{}, true, false)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 without Origin, got %d", resp.StatusCode)
	}

	// 5. Vault request -> status -> submit -> handles -> clear lifecycle
	resp, body = doReq(t, srv, http.MethodPost, "/api/vault/request", map[string]any{"slot": "panel_auth", "label": "test"}, true, true)
	if resp.StatusCode != 201 {
		t.Fatalf("vault request failed: %d %s", resp.StatusCode, body)
	}
	var reqResp map[string]any
	_ = json.Unmarshal(body, &reqResp)
	rid, _ := reqResp["request_id"].(string)
	if rid == "" {
		t.Fatalf("missing request_id: %+v", reqResp)
	}

	resp, body = doReq(t, srv, http.MethodGet, "/api/vault/status?id="+rid, nil, true, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"pending"`) {
		t.Fatalf("vault status failed: %d %s", resp.StatusCode, body)
	}

	resp, body = doReq(t, srv, http.MethodPost, "/api/vault/submit", map[string]any{
		"request_id": rid,
		"payload":    map[string]any{"username": "admin", "password": "MyStrong#Password2026"},
	}, true, true)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"vh_`) {
		t.Fatalf("vault submit failed: %d %s", resp.StatusCode, body)
	}

	resp, body = doReq(t, srv, http.MethodGet, "/api/vault/handles", nil, true, false)
	if resp.StatusCode != 200 || strings.Contains(string(body), "MyStrong#Password2026") {
		t.Fatalf("vault handles failed or leaked secret: %d %s", resp.StatusCode, body)
	}

	resp, body = doReq(t, srv, http.MethodPost, "/api/vault/clear", map[string]any{}, true, true)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"cleared":1`) {
		t.Fatalf("vault clear failed: %d %s", resp.StatusCode, body)
	}

	// 6. POST /api/ux/episode & GET /api/ux/summary (JSON + HTML)
	resp, _ = doReq(t, srv, http.MethodPost, "/api/ux/episode", map[string]any{"episode": "setup_server", "outcome": "direct_hit"}, true, true)
	if resp.StatusCode != 200 {
		t.Fatalf("ux episode failed: %d", resp.StatusCode)
	}
	resp, body = doReq(t, srv, http.MethodGet, "/api/ux/summary", nil, true, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"episode_count":1`) {
		t.Fatalf("ux summary JSON failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq(t, srv, http.MethodGet, "/api/ux/summary?format=html", nil, true, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "OwnLine Local UX Summary") {
		t.Fatalf("ux summary HTML failed: %d %s", resp.StatusCode, body)
	}

	// 7. POST /api/probe-ports on loopback
	resp, body = doReq(t, srv, http.MethodPost, "/api/probe-ports", map[string]any{"host": "127.0.0.1", "ports": []any{srv.Port()}}, true, true)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"all_open":true`) {
		t.Fatalf("probe-ports failed: %d %s", resp.StatusCode, body)
	}

	// 8. GET /api/capabilities & /api/diag/events
	resp, body = doReq(t, srv, http.MethodGet, "/api/capabilities", nil, true, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "panel-password") {
		t.Fatalf("capabilities failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq(t, srv, http.MethodGet, "/api/diag/events?limit=10", nil, true, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "ux_episode_recorded") {
		t.Fatalf("diag events failed: %d %s", resp.StatusCode, body)
	}
}

func TestPortScopedCookieIsolationAndLegacyFallback(t *testing.T) {
	s1, err := NewServer(ServerOptions{Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := NewServer(ServerOptions{Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s1.Serve() }()
	go func() { _ = s2.Serve() }()
	t.Cleanup(func() { _ = s1.Close(); _ = s2.Close() })

	if s1.Guard.CookieName() == s2.Guard.CookieName() {
		t.Fatalf("expected distinct port-scoped cookie names, both %q", s1.Guard.CookieName())
	}

	reqWithCookie := func(s *Server, cookie string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, s.Guard.Origin+"/api/status", nil)
		req.Host = s.Guard.Host
		req.Header.Set("Cookie", cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	combined := s1.Guard.CookieName() + "=" + s1.Guard.Token + "; " + s2.Guard.CookieName() + "=" + s2.Guard.Token
	if st := reqWithCookie(s1, combined); st != 200 {
		t.Fatalf("s1 rejected combined browser jar: %d", st)
	}
	if st := reqWithCookie(s2, combined); st != 200 {
		t.Fatalf("s2 rejected combined browser jar: %d", st)
	}
	if st := reqWithCookie(s2, s1.Guard.CookieName()+"="+s1.Guard.Token); st != 403 {
		t.Fatalf("s2 accepted s1 cookie: %d", st)
	}
	// Wrong port-scoped cookie must not fall back to legacy cookie.
	if st := reqWithCookie(s2, s2.Guard.CookieName()+"=wrong; ownline_setup="+s2.Guard.Token); st != 403 {
		t.Fatalf("s2 fell back past invalid port-scoped cookie: %d", st)
	}
	// Legacy direct cookie still works when port-scoped cookie is absent.
	if st := reqWithCookie(s2, "ownline_setup="+s2.Guard.Token); st != 200 {
		t.Fatalf("s2 rejected legacy direct cookie: %d", st)
	}
}

func TestTrustKeyedByHostPortOnUserSwitch(t *testing.T) {
	const fp1 = "SHA256:FIRST-HOST-KEY"
	const fp2 = "SHA256:CHANGED-HOST-KEY"
	var currentFP atomic.Value
	currentFP.Store(fp1)
	diagPath := filepath.Join(t.TempDir(), "diag.jsonl")

	sess := NewSession(func(_ context.Context, target sshkit.Target, _ sshkit.Credentials, _ bool) (map[string]any, error) {
		cur := currentFP.Load().(string)
		if target.Fingerprint == "" {
			return nil, &sshkit.Problem{Code: "HOST_KEY_CONFIRMATION", Fingerprint: cur, HostKeyType: "ED25519", Status: 409}
		}
		if target.Fingerprint != cur {
			return nil, &sshkit.Problem{Code: "HOST_KEY_CHANGED", Fingerprint: cur, HostKeyType: "ED25519", Status: 409}
		}
		if target.Username == "root" {
			return nil, &sshkit.Problem{Code: "REMOTE_CHECK_FAILED", Message: `远程预检命令执行失败：Please login as the user "ubuntu"`, Status: 502}
		}
		return map[string]any{
			"ready_for_install": true, "fingerprint": cur, "host_key_type": "ED25519",
			"machine_id": "0123456789abcdef0123456789abcdef", "address": target.Host, "username": target.Username, "architecture": "x86_64",
		}, nil
	}, nil)
	srv, err := NewServer(ServerOptions{Port: 0, Session: sess, DiagLogPath: diagPath})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })

	// 1. Initial check prompts with host_key_type ED25519.
	resp, raw := doReq(t, srv, http.MethodPost, "/api/check", map[string]any{"host": "203.0.113.10", "username": "root", "password": "pw"}, true, true)
	if resp.StatusCode != 409 || !strings.Contains(string(raw), `"host_key_type":"ED25519"`) || !strings.Contains(string(raw), `"HOST_KEY_CONFIRMATION"`) {
		t.Fatalf("unexpected initial check response: %d %s", resp.StatusCode, raw)
	}
	// 2. Trusting fp1 as root verifies host key even when root precheck fails.
	resp, raw = doReq(t, srv, http.MethodPost, "/api/check", map[string]any{"host": "203.0.113.10", "username": "root", "password": "pw", "fingerprint": fp1}, true, true)
	if resp.StatusCode != 502 || !strings.Contains(string(raw), "ubuntu") {
		t.Fatalf("unexpected root precheck failure: %d %s", resp.StatusCode, raw)
	}
	// 3. Switching root -> ubuntu on same host:port does NOT re-prompt.
	resp, raw = doReq(t, srv, http.MethodPost, "/api/check", map[string]any{"host": "203.0.113.10", "username": "ubuntu", "password": "pw"}, true, true)
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"check_token"`) || !strings.Contains(string(raw), `"host_key_type":"ED25519"`) {
		t.Fatalf("expected ubuntu check to reuse trusted host:port fp, got %d %s", resp.StatusCode, raw)
	}
	// 4. Different port must still prompt.
	resp, raw = doReq(t, srv, http.MethodPost, "/api/check", map[string]any{"host": "203.0.113.10", "ssh_port": 2222, "username": "ubuntu", "password": "pw"}, true, true)
	if resp.StatusCode != 409 || !strings.Contains(string(raw), `"HOST_KEY_CONFIRMATION"`) {
		t.Fatalf("expected different port to prompt, got %d %s", resp.StatusCode, raw)
	}
	// 5. Changed host key on same host:port must be strictly rejected.
	currentFP.Store(fp2)
	resp, raw = doReq(t, srv, http.MethodPost, "/api/check", map[string]any{"host": "203.0.113.10", "username": "ubuntu", "password": "pw"}, true, true)
	if resp.StatusCode != 409 || !strings.Contains(string(raw), `"HOST_KEY_CHANGED"`) || !strings.Contains(string(raw), `"host_key_type":"ED25519"`) {
		t.Fatalf("expected HOST_KEY_CHANGED on rotated key, got %d %s", resp.StatusCode, raw)
	}

	diagRaw, _ := os.ReadFile(diagPath)
	if !strings.Contains(string(diagRaw), `"event":"ssh_check_failed"`) || !strings.Contains(string(diagRaw), `"HOST_KEY_CHANGED"`) {
		t.Fatalf("expected ssh_check_failed diag event, got %s", diagRaw)
	}
}

func TestNoBrowserDeliveryOpenInstallDoneAndApprovalHashchange(t *testing.T) {
	var opened atomic.Int32
	diagPath := filepath.Join(t.TempDir(), "diag.jsonl")
	sess := NewSession(func(_ context.Context, target sshkit.Target, _ sshkit.Credentials, _ bool) (map[string]any, error) {
		return map[string]any{
			"ready_for_install": true, "fingerprint": "SHA256:TEST", "host_key_type": "ssh-ed25519",
			"machine_id": "0123456789abcdef0123456789abcdef", "address": target.Host, "username": target.Username, "architecture": "x86_64",
		}, nil
	}, func(_ context.Context, _ sshkit.InstallRequest, report func(string)) (sshkit.InstallResult, error) {
		report("cleanup")
		return sshkit.InstallResult{
			Verified: true,
			Delivery: map[string]any{
				"username": "admin", "password": "TopSecretPassword", "sub_url": "https://example.invalid/s/secret-sub",
				"dashboard_url": "https://example.invalid:8443/", "https_ok": true, "login_ok": true, "subscription_ok": true,
			},
		}, nil
	})
	srv, err := NewServer(ServerOptions{
		Port:        0,
		NoBrowser:   true,
		DiagLogPath: diagPath,
		Session:     sess,
		OpenLocal:   func(string) { opened.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })

	resp, html := doReq(t, srv, http.MethodGet, "/approval", nil, false, false)
	if resp.StatusCode != 200 || !strings.Contains(string(html), "hashchange") || !strings.Contains(string(html), "host_key_type") {
		t.Fatalf("approval page missing hashchange/host_key_type handling: %d", resp.StatusCode)
	}

	resp, raw := doReq(t, srv, http.MethodPost, "/api/check", map[string]any{"host": "203.0.113.10", "username": "ubuntu", "password": "pw", "fingerprint": "SHA256:TEST"}, true, true)
	if resp.StatusCode != 200 {
		t.Fatalf("check failed: %d %s", resp.StatusCode, raw)
	}
	var chk map[string]any
	_ = json.Unmarshal(raw, &chk)
	tok, _ := chk["check_token"].(string)
	resp, raw = doReq(t, srv, http.MethodPost, "/api/install", map[string]any{"check_token": tok, "confirm": true}, true, true)
	if resp.StatusCode != 202 {
		t.Fatalf("install start failed: %d %s", resp.StatusCode, raw)
	}

	var status map[string]any
	for i := 0; i < 100; i++ {
		_, sRaw := doReq(t, srv, http.MethodGet, "/api/status", nil, true, false)
		_ = json.Unmarshal(sRaw, &status)
		if status["state"] != "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if status["state"] != "done" || status["host_key_type"] != "ED25519" {
		t.Fatalf("unexpected finished status: %+v", status)
	}
	delivery, _ := status["delivery"].(map[string]any)
	if delivery["username"] != "admin" || delivery["initial_password"] != "TopSecretPassword" {
		t.Fatalf("expected direct initial credentials in local delivery status, got %+v", delivery)
	}

	resp, raw = doReq(t, srv, http.MethodPost, "/api/delivery/open", map[string]any{}, true, true)
	if resp.StatusCode != 202 || opened.Load() != 0 {
		t.Fatalf("NoBrowser delivery/open must return 202 without spawning open: status=%d opened=%d body=%s", resp.StatusCode, opened.Load(), raw)
	}
	if !strings.Contains(string(raw), `"browser_opened":false`) || !strings.Contains(string(raw), `"RECEIPT_MANUAL_OPEN_REQUIRED"`) || !strings.Contains(string(raw), `"receipt_url":"http://`) {
		t.Fatalf("unexpected NoBrowser delivery/open response: %s", raw)
	}

	diagRaw, _ := os.ReadFile(diagPath)
	diagText := string(diagRaw)
	if !strings.Contains(diagText, `"event":"install_done"`) || !strings.Contains(diagText, `"state":"done"`) {
		t.Fatalf("missing install_done diag event: %s", diagText)
	}
	if strings.Contains(diagText, "TopSecretPassword") || strings.Contains(diagText, "secret-sub") {
		t.Fatalf("secret leaked into diag log: %s", diagText)
	}
}

func TestDeliveryReverifyUpgradesAttentionToDone(t *testing.T) {
	const initPW = "InitOnce#2026"
	const subTok = "0123456789abcdef"
	var ready atomic.Bool
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/api/password/state":
			if u, p, ok := r.BasicAuth(); !ok || u != "admin" || p != initPW {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"required":true}`))
		case "/change-password":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body>change</body></html>`))
		case "/s/" + subTok + "/shadowrocket":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte("vless://11111111-1111-1111-1111-111111111111@203.0.113.10:443#demo\n"))))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer panel.Close()

	diagPath := filepath.Join(t.TempDir(), "diag.jsonl")
	sess := NewSession(func(_ context.Context, target sshkit.Target, _ sshkit.Credentials, _ bool) (map[string]any, error) {
		return map[string]any{
			"ready_for_install": true, "fingerprint": "SHA256:TEST", "host_key_type": "ssh-ed25519",
			"machine_id": "0123456789abcdef0123456789abcdef", "address": target.Host, "username": target.Username, "architecture": "x86_64",
		}, nil
	}, func(_ context.Context, _ sshkit.InstallRequest, report func(string)) (sshkit.InstallResult, error) {
		report("cleanup")
		return sshkit.InstallResult{
			Verified: false,
			Delivery: map[string]any{
				"username": "admin", "password": initPW, "sub_token": subTok,
				"dashboard_url": panel.URL + "/", "https_ok": false, "login_ok": false, "subscription_ok": false,
			},
		}, nil
	})
	srv, err := NewServer(ServerOptions{
		Port: 0, DiagLogPath: diagPath, Session: sess, PanelTransport: panel.Client().Transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })

	_, chkRaw := doReq(t, srv, http.MethodPost, "/api/check", map[string]any{"host": "203.0.113.10", "username": "ubuntu", "password": "pw", "fingerprint": "SHA256:TEST"}, true, true)
	var chk map[string]any
	_ = json.Unmarshal(chkRaw, &chk)
	doReq(t, srv, http.MethodPost, "/api/install", map[string]any{"check_token": chk["check_token"], "confirm": true}, true, true)

	var status map[string]any
	for i := 0; i < 100; i++ {
		_, sRaw := doReq(t, srv, http.MethodGet, "/api/status", nil, true, false)
		_ = json.Unmarshal(sRaw, &status)
		if status["state"] != "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if status["state"] != "attention" || status["error_code"] != "DELIVERY_UNVERIFIED" {
		t.Fatalf("expected attention/DELIVERY_UNVERIFIED before cert ready, got %+v", status)
	}
	ready.Store(true)
	resp, vRaw := doReq(t, srv, http.MethodPost, "/api/delivery/verify", map[string]any{}, true, true)
	if resp.StatusCode != 200 {
		t.Fatalf("reverify failed: %d %s", resp.StatusCode, vRaw)
	}
	var updated map[string]any
	_ = json.Unmarshal(vRaw, &updated)
	del, _ := updated["delivery"].(map[string]any)
	if updated["state"] != "done" || del["https_ok"] != true || del["login_ok"] != true || del["subscription_ok"] != true || del["initial_password"] != initPW || del["username"] != "admin" {
		t.Fatalf("unexpected reverified delivery: %+v", updated)
	}
	diagRaw, _ := os.ReadFile(diagPath)
	if strings.Contains(string(diagRaw), initPW) || strings.Contains(string(diagRaw), subTok) {
		t.Fatalf("reverify leaked secret to diag log: %s", diagRaw)
	}
}
