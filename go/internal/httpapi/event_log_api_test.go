package httpapi

import (
	"bytes"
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

func doJSONReq(t *testing.T, srv *Server, method, target string, headers map[string]string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		buf = bytes.NewReader(raw)
	} else {
		buf = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, buf)
	req.Host = "panel.example.invalid"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestGetLogsSupportsCommaLevelFilterAndArchiveBackfill(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)

	archive := strings.Join([]string{
		`{"ts":"2026-12-28T10:00:00Z","level":"WARN","src":"AGENT","event":"old_warn","host":"1.1.1.1","msg":"from archive"}`,
		`{"ts":"2026-12-28T10:01:00Z","level":"INFO","src":"CONTROL","event":"old_info","msg":"ignored"}`,
	}, "\n") + "\n"
	active := strings.Join([]string{
		`{"ts":"2026-12-28T11:00:00Z","level":"INFO","src":"AGENT","event":"agent_online","host":"1.1.1.1","msg":"ok"}`,
		`{"ts":"2026-12-28T11:05:00Z","level":"ERROR","src":"AGENT","event":"agent_err","host":"1.1.1.1","msg":"boom"}`,
		`{"ts":"2026-12-28T11:06:00Z","level":"WARN","src":"METER","event":"cloud_usage_failed","msg":"timeout"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "events.log.1"), []byte(archive), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.log"), []byte(active), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := doJSONReq(t, srv, http.MethodGet, "/api/logs?level=WARN,ERROR&src=AGENT&limit=5", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/logs failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK   bool             `json:"ok"`
		Logs []map[string]any `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || len(resp.Logs) != 2 {
		t.Fatalf("expected 2 filtered logs across active+.1, got %+v", resp.Logs)
	}
	if resp.Logs[0]["event"] != "old_warn" || resp.Logs[1]["event"] != "agent_err" {
		t.Fatalf("unexpected chronological order: %+v", resp.Logs)
	}
}

func TestAgentHeartbeatEventsAuthDedupAndControlMutations(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	const host = "198.51.100.77"

	if err := srv.nodes.Add(core.Node{
		Name: "edge-1", Host: host, Port: 443, Role: "exit", Type: "vless", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	tok, err := srv.agentTokens.Issue(host, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	// 5 rapid bad auth attempts -> deduped to 1 line, bearer token never leaked.
	badTok := "badSecretBearerToken999999999999"
	for i := 0; i < 5; i++ {
		rec := doJSONReq(t, srv, http.MethodPost, "/join/agent/heartbeat", map[string]string{
			"Authorization":  "Bearer " + badTok,
			"X-OwnLine-Host": host,
		}, map[string]any{"host": host, "seq": 1})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	}

	// First valid heartbeat carries last_error (with token secret) + offline_guard_tripped + >=100 MiB delta.
	const mib = int64(1024 * 1024)
	rec := doJSONReq(t, srv, http.MethodPost, "/join/agent/heartbeat", map[string]string{
		"Authorization":  "Bearer " + tok,
		"X-OwnLine-Host": host,
	}, map[string]any{
		"host":                  host,
		"seq":                   1,
		"rx_delta_bytes":        60 * mib,
		"tx_delta_bytes":        60 * mib,
		"boot_id":               "boot-a",
		"uptime_sec":            120,
		"singbox_active":        true,
		"agent_version":         CurrentVersion,
		"last_error":            "heartbeat failed Authorization: Bearer leakedTok123456",
		"offline_guard_tripped": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("valid heartbeat failed: %d %s", rec.Code, rec.Body.String())
	}

	// Consecutive small heartbeats should NOT emit meter_rollup or duplicate agent_online.
	for seq := 2; seq <= 4; seq++ {
		r := doJSONReq(t, srv, http.MethodPost, "/join/agent/heartbeat", map[string]string{
			"Authorization":  "Bearer " + tok,
			"X-OwnLine-Host": host,
		}, map[string]any{
			"host":           host,
			"seq":            seq,
			"rx_delta_bytes": 1024,
			"tx_delta_bytes": 1024,
			"boot_id":        "boot-a",
			"uptime_sec":     180,
			"singbox_active": true,
		})
		if r.Code != http.StatusOK {
			t.Fatalf("small heartbeat seq=%d failed: %d", seq, r.Code)
		}
	}

	// Reboot detected on boot_id change.
	rReboot := doJSONReq(t, srv, http.MethodPost, "/join/agent/heartbeat", map[string]string{
		"Authorization":  "Bearer " + tok,
		"X-OwnLine-Host": host,
	}, map[string]any{
		"host":           host,
		"seq":            5,
		"rx_delta_bytes": 1024,
		"tx_delta_bytes": 1024,
		"boot_id":        "boot-b",
		"uptime_sec":     5,
		"singbox_active": true,
	})
	if rReboot.Code != http.StatusOK {
		t.Fatalf("reboot heartbeat failed: %d", rReboot.Code)
	}

	// Control-plane mutations emit CONTROL events without leaking secrets.
	if r := doJSONReq(t, srv, http.MethodPost, "/api/quota/settings", nil, map[string]any{"threshold": 90}); r.Code != http.StatusOK {
		t.Fatalf("quota settings failed: %d %s", r.Code, r.Body.String())
	}
	if r := doJSONReq(t, srv, http.MethodPost, "/api/rotate", nil, map[string]any{}); r.Code != http.StatusOK {
		t.Fatalf("rotate failed: %d %s", r.Code, r.Body.String())
	}
	if r := doJSONReq(t, srv, http.MethodPost, "/api/billing/rule", nil, map[string]any{
		"host": host,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "tx_only",
			"package_limit_gb": 500,
			"auto_pause":       true,
			"cycle":            map[string]any{"mode": "monthly", "reset_day": 1},
		},
	}); r.Code != http.StatusOK {
		t.Fatalf("billing rule failed: %d %s", r.Code, r.Body.String())
	}

	rawLog, err := os.ReadFile(filepath.Join(dir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	logText := string(rawLog)
	for _, secret := range []string{tok, badTok, "leakedTok123456"} {
		if strings.Contains(logText, secret) {
			t.Fatalf("secret %q leaked into events.log: %s", secret, logText)
		}
	}

	counts := map[string]int{}
	for _, ln := range strings.Split(strings.TrimSpace(logText), "\n") {
		var ev core.EventRecord
		if err := json.Unmarshal([]byte(ln), &ev); err != nil {
			t.Fatalf("bad jsonl %q: %v", ln, err)
		}
		counts[ev.Event]++
	}
	wantExact := map[string]int{
		"heartbeat_auth_failed": 1,
		"agent_online":          1,
		"agent_error_reported":  1,
		"offline_guard_tripped": 1,
		"meter_rollup":          1,
		"agent_reboot_detected": 1,
		"quota_threshold_saved": 1,
		"sub_rotated":           1,
		"billing_rule_saved":    1,
	}
	for evName, want := range wantExact {
		if counts[evName] != want {
			t.Fatalf("event %q count=%d want=%d (all=%+v)", evName, counts[evName], want, counts)
		}
	}
}
