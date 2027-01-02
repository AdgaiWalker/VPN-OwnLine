package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestNormalizeAPIPathParity(t *testing.T) {
	cases := map[string]string{
		"/api/nodes":          "/nodes",
		"/nodes/":             "/nodes",
		"/api":                "",
		"/api/api/ping/":      "/ping",
		"///api//status.json": "/status.json",
	}
	for in, want := range cases {
		if got := NormalizeAPIPath(in); got != want {
			t.Fatalf("NormalizeAPIPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHTTPContractsAndGuards(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)

	// Dual /api/* and bare parity for /ping.
	for _, p := range []string{"/ping", "/api/ping"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s expected 204, got %d", p, rec.Code)
		}
	}

	// Non-object JSON rejected with 400.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/resetpw", strings.NewReader("[]")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on array body, got %d", rec.Code)
	}

	// Unconfirmed resetpw returns 409 CONFIRMATION_REQUIRED.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/resetpw", strings.NewReader("{}")))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d", rec.Code)
	}
	var payload map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &payload)
	if payload["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("expected CONFIRMATION_REQUIRED, got %v", payload)
	}

	// Initial password marker gate.
	if err := os.WriteFile(filepath.Join(dir, ".initial-password-required"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when initial password marker exists, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/password-gate", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/change-password" {
		t.Fatalf("expected 303 -> /change-password, got %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestExpandedControlPlaneEndpoints(t *testing.T) {
	previousProbe := exitProbeFn
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "", nil }
	t.Cleanup(func() { exitProbeFn = previousProbe })
	dir := t.TempDir()
	srv := NewServer(dir)

	// GET read endpoints with /api/* and bare parity.
	readPaths := []string{
		"/settings", "/api/settings",
		"/relay/status", "/api/relay/status",
		"/quota/guard", "/api/quota/guard",
		"/system/version", "/api/system/version",
		"/probe/vantage", "/api/probe/vantage",
		"/ux/summary", "/api/ux/summary",
		"/feedback", "/api/feedback",
		"/backup", "/api/backup",
	}
	for _, p := range readPaths {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d: %s", p, rec.Code, rec.Body.String())
		}
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || m["ok"] != true {
			t.Fatalf("GET %s expected ok=true JSON, got %s", p, rec.Body.String())
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s missing security header", p)
		}
	}

	// POST /addnode validates missing SSH credentials (400) and supports dry_run (200).
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/addnode", strings.NewReader(`{"name":"us-1","host":"203.0.113.10","port":443,"role":"exit","type":"vless"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/addnode without creds expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/addnode", strings.NewReader(`{"name":"us-1","host":"203.0.113.10","port":443,"role":"exit","dry_run":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/addnode dry_run expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Seed node via NodeManager and verify POST /editnode metadata update.
	nm := core.NewNodeManager(dir)
	if err := nm.Upsert(core.Node{Name: "us-1", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/editnode", strings.NewReader(`{"name":"us-1","port":8443,"sni":"cdn.example.com"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/editnode expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var editResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &editResp)
	nodeObj := editResp["node"].(map[string]any)
	if int(nodeObj["port"].(float64)) != 8443 {
		t.Fatalf("unexpected edited node: %+v", nodeObj)
	}
	if storedEdit, _, _ := srv.nodes.Get("us-1"); storedEdit.SNI != "cdn.example.com" {
		t.Fatalf("expected persisted sni cdn.example.com, got %q", storedEdit.SNI)
	}

	// POST /editnode persists expire_at/lifecycle, isp mount/unmount, and newkey rotation.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/editnode", strings.NewReader(`{"name":"us-1","expire_at":"2027-12-31","lifecycle":{"expire_at":"2027-12-31","state":"active"}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/editnode expire_at expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/editnode", strings.NewReader(`{"name":"us-1","expire_at":"not-a-date"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/editnode invalid expire_at expected 400, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/editnode", strings.NewReader(`{"name":"us-1","isp":{"type":"socks","server":"198.51.100.10","server_port":8080,"username":"u","password":"p"},"newkey":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/editnode isp+newkey expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/nodes expected 200, got %d", rec.Code)
	}
	var enrichedNodes []map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &enrichedNodes)
	if len(enrichedNodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(enrichedNodes))
	}
	lc, _ := enrichedNodes[0]["lifecycle"].(map[string]any)
	ispOut, _ := enrichedNodes[0]["isp"].(map[string]any)
	if lc["expire_at"] != "2027-12-31" || enrichedNodes[0]["expire_at"] != "2027-12-31" {
		t.Fatalf("expected expire_at 2027-12-31 in enriched node, got %+v", enrichedNodes[0])
	}
	if ispOut == nil || ispOut["server"] != "198.51.100.10" || int(ispOut["server_port"].(float64)) != 8080 {
		t.Fatalf("expected mounted isp in enriched node, got %+v", enrichedNodes[0])
	}
	if _, hasUUID := enrichedNodes[0]["uuid"]; hasUUID {
		t.Fatalf("GET /api/nodes must not leak uuid in public projection: %+v", enrichedNodes[0])
	}
	if _, hasSID := enrichedNodes[0]["sid"]; hasSID {
		t.Fatalf("GET /api/nodes must not leak sid in public projection: %+v", enrichedNodes[0])
	}
	stored, _, _ := srv.nodes.Get("us-1")
	if stored.UUID == "" || stored.ShortID == "" {
		t.Fatalf("expected rotated uuid and sid in stored node, got %+v", stored)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/editnode", strings.NewReader(`{"name":"us-1","isp":null,"expire_at":""}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/editnode clear isp+expire_at expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	nAfter, ok, err := nm.Get("us-1")
	if err != nil || !ok || nAfter.ISP != nil || nAfter.ExpireAt != "" {
		t.Fatalf("expected cleared isp and expire_at, got %+v err=%v", nAfter, err)
	}

	// GET /api/bootstrap returns aggregated dashboard state in one request.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/bootstrap expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var boot map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("bootstrap invalid json: %v", err)
	}
	for _, key := range []string{"user", "settings", "nodes", "quota", "status", "traffic"} {
		if _, ok := boot[key]; !ok {
			t.Fatalf("GET /api/bootstrap missing key %q: %+v", key, boot)
		}
	}

	// POST /feedback redacts secrets including Webshare host:port:user:pass and user:pass@host:port.
	rec = httptest.NewRecorder()
	fbBody := `{"type":"bug","message":"fail with AKIDTESTSECRET123456 password=SuperSecret123 isp 198.51.100.8:8080:webu:webpass456 and bareu:barepass789@198.51.100.9:1080","contact":"token=tok999","diagnostics":{"ip":"1.2.3.4","secret_key":"raw-key","version":"v0.9.4"}}`
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/feedback", strings.NewReader(fbBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/feedback expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/feedback", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/feedback expected 200, got %d", rec.Code)
	}
	fbText := rec.Body.String()
	for _, leak := range []string{"AKIDTESTSECRET123456", "SuperSecret123", "webpass456", "barepass789", "tok999", "raw-key", "1.2.3.4"} {
		if strings.Contains(fbText, leak) {
			t.Fatalf("GET /api/feedback leaked sensitive token %q in %s", leak, fbText)
		}
	}
	if !strings.Contains(fbText, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in feedback response: %s", fbText)
	}

	// GET /events SSE stays open until context cancellation.
	sseCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	sseReq := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(sseCtx)
	sseRec := httptest.NewRecorder()
	srv.ServeHTTP(sseRec, sseReq)
	if sseRec.Code != http.StatusOK || !strings.Contains(sseRec.Body.String(), "event: ready") {
		t.Fatalf("unexpected SSE response: %d %s", sseRec.Code, sseRec.Body.String())
	}

	// POST /ux/episode validates schema and increments /ux/summary count.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ux/episode", strings.NewReader(`{"episode":"bad"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid ux episode, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ux/episode", strings.NewReader(`{"episode":"connect_device","surface":"bad_surface","platform":"macos","outcome":"direct_hit"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid ux surface, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ux/episode", strings.NewReader(`{"episode":"connect_device","surface":"dashboard","platform":"macos","outcome":"direct_hit","triggers":["missing_host_guide","unknown_trigger"]}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid ux episode, got %d: %s", rec.Code, rec.Body.String())
	}
	epBytes, err := os.ReadFile(filepath.Join(dir, "ux_episodes.jsonl"))
	if err != nil {
		t.Fatalf("read ux_episodes.jsonl: %v", err)
	}
	if !strings.Contains(string(epBytes), `"missing_host_guide"`) || strings.Contains(string(epBytes), `"unknown_trigger"`) {
		t.Fatalf("expected valid trigger persisted and invalid filtered, got %s", string(epBytes))
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ux/summary", nil))
	var uxResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &uxResp)
	if int(uxResp["episode_count"].(float64)) != 1 {
		t.Fatalf("expected episode_count=1, got %+v", uxResp)
	}

	// GET /api/system/version & /api/system/dependencies return structured contract info.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/version", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/system/version expected 200, got %d", rec.Code)
	}
	var verResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &verResp)
	if verResp["version"] != CurrentVersion || verResp["caddy"] == nil {
		t.Fatalf("unexpected /api/system/version payload: %+v", verResp)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/dependencies", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/system/dependencies expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var depResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &depResp)
	comps, _ := depResp["components"].(map[string]any)
	if comps == nil || comps["sing-box"] == nil || comps["caddy"] == nil {
		t.Fatalf("unexpected /api/system/dependencies payload: %+v", depResp)
	}
}

func TestSanitizeDiagnosticsRedactsCompositeSecretKeysAndResolvesCollisions(t *testing.T) {
	input := map[string]any{
		"password_vh_FAKE_FB_KEY": "FAKE_FB_VAL",
		"kv_json":                 `password={"value":"FAKE_FB_JSON"} end`,
		"[REDACTED]":              "keep_fb",
		"vh_FB_A":                 1,
		"vh_FB_B":                 2,
	}
	firstOut, err := json.Marshal(sanitizeDiagnostics(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"FAKE_FB_KEY", "FAKE_FB_VAL", "FAKE_FB_JSON", "vh_FB_A", "vh_FB_B"} {
		if strings.Contains(string(firstOut), needle) {
			t.Fatalf("sanitizeDiagnostics leaked %q: %s", needle, string(firstOut))
		}
	}
	var obj map[string]any
	if err := json.Unmarshal(firstOut, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["kv_json"] != "password=[REDACTED] end" || obj["[REDACTED]"] != "keep_fb" || obj["[REDACTED]_1"] != float64(1) || obj["[REDACTED]_2"] != float64(2) {
		t.Fatalf("unexpected sanitizeDiagnostics output: %+v", obj)
	}
	for i := 0; i < 20; i++ {
		got, _ := json.Marshal(sanitizeDiagnostics(input))
		if string(got) != string(firstOut) {
			t.Fatalf("non-deterministic sanitizeDiagnostics output on iter %d: %s != %s", i, got, firstOut)
		}
	}
}
