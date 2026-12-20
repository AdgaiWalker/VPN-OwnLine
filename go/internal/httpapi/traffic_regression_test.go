package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestRegressionLegacyStandaloneRole(t *testing.T) {
	s := NewServer(t.TempDir())
	r := httptest.NewRequest("POST", "/api/addnode", strings.NewReader(`{"name":"sample","host":"192.0.2.10","role":"standalone","user":"root","ssh_port":22,"password":"mock"}`))
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r.WithContext(ctx))
	if !strings.Contains(w.Body.String(), "SSH_UNAVAILABLE") && !strings.Contains(w.Body.String(), "SSH_TIMEOUT") {
		t.Errorf("legacy standalone request should reach canceled SSH, got HTTP %d", w.Code)
	}
}

func TestRegressionQuotaAndSubscription(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	old := guard.QuotaPausedPath
	defer func() { guard.QuotaPausedPath = old }()
	guard.QuotaPausedPath = filepath.Join(dir, "quota-paused")
	if err := os.WriteFile(guard.QuotaPausedPath, []byte("mock"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.settings.SetSubToken("audit-mock"); err != nil {
		t.Fatal(err)
	}
	usage := map[string]any{"_ts": time.Now().UTC().Format(time.RFC3339)}
	for _, n := range []core.Node{
		{Name: "paused-local", Host: "192.0.2.10", Local: true, Role: "exit", Type: "vless", Port: 443, Enabled: true, QuotaControlManaged: true},
		{Name: "good-remote", Host: "192.0.2.20", Role: "exit", Type: "vless", Port: 443, Enabled: true},
		{Name: "standalone-host", Host: "192.0.2.30", Role: "standalone", Type: "vless", Port: 443, Enabled: true},
		{Name: "blocked-host", Host: "192.0.2.40", Role: "exit", Health: "blocked", Type: "vless", Port: 443, Enabled: true},
	} {
		n.UUID = "11111111-1111-4111-8111-111111111111"
		n.PublicKey = "sample"
		n.ShortID = "abcd1234"
		if err := s.nodes.Add(n); err != nil {
			t.Fatal(err)
		}
		used := 5.0
		if n.Local {
			used = 90
		}
		usage[n.Host] = map[string]any{"used": used, "total": 100.0}
	}
	if err := store.DumpJSON(filepath.Join(dir, "usage.json"), usage); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "quota_state.json"), map[string]any{"stopped_ips": []string{"192.0.2.10"}}); err != nil {
		t.Fatal(err)
	}
	for _, row := range s.buildQuotaGuardPayload()["guards"].([]map[string]any) {
		if row["name"] == "good-remote" && (row["paused"] == true || row["status"] == "tripped") {
			t.Errorf("remote at 5%% reported paused=%v status=%v", row["paused"], row["status"])
		}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/s/audit-mock/clash", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "good-remote") {
		t.Fatalf("expected working subscription %d", w.Code)
	}
	for _, name := range []string{"paused-local", "standalone-host", "blocked-host"} {
		if strings.Contains(w.Body.String(), name) {
			t.Errorf("Clash subscription includes %s", name)
		}
	}
}

func TestRegressionMissingUsage(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	now := time.Now()
	if err := s.nodes.Add(core.Node{Name: "local", Host: "192.0.2.10", Port: 443}); err != nil {
		t.Fatal(err)
	}
	if err := core.RecordTrafficSnapshot(dir, 103, now); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/api/traffic/stats", nil))
	doc, err := store.LoadJSON(filepath.Join(dir, "traffic_history.json"), core.TrafficHistoryDoc{})
	if err != nil {
		t.Fatal(err)
	}
	got := doc.Days[now.Format("2006-01-02")]
	if got != 103 {
		t.Errorf("without usage.json, GET returned %d and overwrote 103 GB with %v GB", w.Code, got)
	}
}

func TestRegressionMixedBillingCycles(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	now := time.Now()
	usage := map[string]any{"_ts": now.UTC().Format(time.RFC3339)}
	for host, used := range map[string]float64{"192.0.2.10": 2, "192.0.2.20": 105} {
		if err := s.nodes.Add(core.Node{Name: host, Host: host, Port: 443}); err != nil {
			t.Fatal(err)
		}
		start := now.AddDate(0, 0, -10)
		if used == 2 {
			start = now
		}
		usage[host] = map[string]any{"used": used, "total": 200, "start": start.Format("2006-01-02")}
	}
	nodes, err := s.nodes.List()
	if err != nil {
		t.Fatal(err)
	}
	oldStart := now.AddDate(0, 0, -10).Format(time.DateOnly)
	yesterday := map[string]map[string]any{"192.0.2.10": {"used": 90.0, "start": oldStart}, "192.0.2.20": {"used": 100.0, "start": oldStart}}
	if err := core.RecordHostTraffic(dir, nodes, yesterday, now.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	current := map[string]map[string]any{}
	for _, n := range nodes {
		current[n.Host] = usage[n.Host].(map[string]any)
	}
	if err := core.RecordHostTraffic(dir, nodes, current, now); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "usage.json"), usage); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/api/traffic/stats", nil))
	var got struct {
		Daily []core.TrafficDaily
		Total map[string]float64
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Daily) != 2 {
		t.Fatal("missing daily data", err)
	}
	if got.Daily[1].GB != 7 || got.Total["today_gb"] != 7 {
		t.Errorf("A reset 90 -> 2, B 100 -> 105; want 7, got daily=%v today_gb=%v", got.Daily[1].GB, got.Total["today_gb"])
	}
}

func TestCloudResetRequiresExplicitNewPassword(t *testing.T) {
	srv := NewServer(t.TempDir())
	for _, path := range []string{"/resetpw", "/api/resetpw"} {
		for _, req := range []string{`{"host":"192.0.2.15","confirm":true}`, `{"host":"192.0.2.15","confirm":true,"password":" "}`} {
			code, body := postJSON(srv, path, req)
			if code != 400 || body["code"] != "NEW_PASSWORD_REQUIRED" {
				t.Fatalf("missing password must stop before provider creation, got %d %v", code, body["code"])
			}
		}
	}
}

func TestSubscriptionCacheFollowsPauseAndRecovery(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	old := guard.QuotaPausedPath
	guard.QuotaPausedPath = filepath.Join(dir, "quota-paused")
	t.Cleanup(func() { guard.QuotaPausedPath = old })
	if _, err := srv.settings.SetSubToken("test-cache"); err != nil {
		t.Fatal(err)
	}
	if err := srv.nodes.AddBatch([]core.Node{
		{Name: "local", Host: "192.0.2.10", Role: "exit", Type: "vless", Port: 443, Enabled: true, Local: true},
		{Name: "companion", Host: "192.0.2.10", Role: "exit", Type: "hysteria2", Port: 443, Enabled: true},
		{Name: "other", Host: "192.0.2.20", Role: "exit", Type: "vless", Port: 443, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	check := func(wantLocal bool) {
		t.Helper()
		for _, format := range []string{"v2ray", "clash", "shadowrocket"} {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest("GET", "/s/test-cache/"+format, nil))
			if rec.Code != 200 {
				t.Fatalf("%s status %d", format, rec.Code)
			}
			body := rec.Body.String()
			if format == "v2ray" || format == "shadowrocket" {
				decoded, err := base64.StdEncoding.DecodeString(body)
				if err != nil {
					t.Fatal(err)
				}
				body = string(decoded)
			}
			if strings.Contains(body, "192.0.2.10") != wantLocal || !strings.Contains(body, "192.0.2.20") {
				t.Fatalf("wrong host membership for %s, wantLocal=%t", format, wantLocal)
			}
		}
	}
	check(true)
	if err := os.WriteFile(guard.QuotaPausedPath, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.Remove(guard.QuotaPausedPath); err != nil {
		t.Fatal(err)
	}
	check(true)
}

func TestShadowrocketSubscriptionUsesVersionedURIsNotIncompleteConf(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	if _, err := srv.settings.SetSubToken("test-shadowrocket"); err != nil {
		t.Fatal(err)
	}
	if err := srv.nodes.Add(core.Node{
		Name: "oregon", Host: "192.0.2.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "pubkey", ShortID: "abcd1234",
		SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/s/test-shadowrocket", nil)
	req.Header.Set("User-Agent", "Shadowrocket/2.2.0 CFNetwork/1496.0.7 Darwin/23.4.0")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("shadowrocket status %d: %s", rec.Code, rec.Body.String())
	}
	decoded, err := base64.StdEncoding.DecodeString(rec.Body.String())
	if err != nil {
		t.Fatalf("shadowrocket UA must receive the base64 URI list, not the rule-only .conf: %v", err)
	}
	if !strings.Contains(string(decoded), "vless://") || !strings.Contains(string(decoded), "192.0.2.10") {
		t.Fatalf("shadowrocket URI list missing node: %s", decoded)
	}
	if strings.Contains(string(decoded), "[General]") {
		t.Fatalf("must not return a .conf with no [Proxy] section to Shadowrocket")
	}
}
