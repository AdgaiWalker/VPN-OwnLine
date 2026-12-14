package localsetup

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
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
		req.Header.Set("Cookie", "ownline_setup="+srv.Guard.Token)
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

	// 1. GET / sets HttpOnly ownline_setup cookie and serves local-setup.html
	resp, body := doReq(t, srv, http.MethodGet, "/", nil, false, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `id="no-server-guide"`) {
		t.Fatalf("GET / failed: status=%d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Set-Cookie"), "ownline_setup=") {
		t.Fatalf("GET / missing Set-Cookie")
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
