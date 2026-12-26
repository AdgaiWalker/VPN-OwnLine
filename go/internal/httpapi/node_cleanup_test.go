package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestRemoveNodeCleansAgentAndBilling(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	if err := s.nodes.AddBatch([]core.Node{
		{
			Name: "master-local", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "jp-exit", Host: "198.51.100.22", Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "jp-exit-HY2", Host: "198.51.100.22", Port: 443, Role: "exit", Type: "hysteria2",
			Password: "hy2-test-password", ObfsPassword: "hy2-test-obfs", SNI: "www.apple.com",
			Enabled: true, Source: "reverse_join",
		},
	}); err != nil {
		t.Fatal(err)
	}

	tokJP, err := s.agentTokens.Issue("198.51.100.22", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	ruleRec := postJSONRequest(s, "/api/billing/rule", map[string]any{
		"host": "198.51.100.22",
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"cycle":             map[string]any{"mode": "monthly", "reset_day": 1, "timezone": "UTC"},
			"balance_anchor":    map[string]any{"amount": 2.0},
			"unit_price_per_gb": 0.10,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	})
	if ruleRec.Code != http.StatusOK {
		t.Fatalf("set billing rule failed: %d %s", ruleRec.Code, ruleRec.Body.String())
	}

	sendHB := func(seq uint64, txBytes int64) *httptest.ResponseRecorder {
		b, _ := json.Marshal(nodeagent.HeartbeatRequest{
			Host: "198.51.100.22", Seq: seq, TxDeltaBytes: txBytes, SingBoxActive: true,
		})
		req := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/agent/heartbeat", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tokJP)
		req.Header.Set("X-OwnLine-Host", "198.51.100.22")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec
	}

	// Trip jp-exit so quota_state.json also records it.
	if w := sendHB(1, 12*core.BytesPerGiB); w.Code != http.StatusOK {
		t.Fatalf("initial heartbeat expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Confirm host is present in /api/billing and quota_state.json before removal.
	getBilling := func() (map[string]any, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/api/billing", nil)
		req.Host = "panel.example.invalid"
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/billing failed: %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out["fleet_total"].(map[string]any), out["hosts"].(map[string]any)
	}
	fleetBefore, hostsBefore := getBilling()
	if _, ok := hostsBefore["198.51.100.22"]; !ok {
		t.Fatalf("expected 198.51.100.22 in /api/billing before removal, got %+v", hostsBefore)
	}
	if int(fleetBefore["host_count"].(float64)) != 2 {
		t.Fatalf("expected host_count=2 before removal, got %v", fleetBefore["host_count"])
	}

	// Remove jp-exit (removes VLESS + HY2 on 198.51.100.22).
	rmRec := postJSONRequest(s, "/api/removenode", map[string]any{
		"name":              "jp-exit",
		"cleanup_confirmed": true,
	})
	if rmRec.Code != http.StatusOK {
		t.Fatalf("removenode failed: %d %s", rmRec.Code, rmRec.Body.String())
	}

	// Old agent token must immediately fail with 401 on heartbeat.
	if w := sendHB(2, 1024); w.Code != http.StatusUnauthorized {
		t.Fatalf("removed host heartbeat expected 401, got %d: %s", w.Code, w.Body.String())
	}
	if s.agentTokens.HasToken("198.51.100.22") {
		t.Fatal("expected agent token revoked for removed host")
	}

	// Telemetry, billing, and quota_state must no longer contain the removed host.
	if _, found, err := s.telemetry.GetHost("198.51.100.22"); err != nil || found {
		t.Fatalf("expected telemetry deleted for removed host, found=%v err=%v", found, err)
	}
	billingDoc, err := s.billing.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := billingDoc.Hosts["198.51.100.22"]; exists {
		t.Fatal("expected billing rule deleted for removed host")
	}
	qs, err := store.LoadJSON(s.quotaStatePath, multiHostQuotaState{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range qs.Stopped {
		if ip == "198.51.100.22" {
			t.Fatalf("expected removed host cleared from quota_state stopped_ips: %+v", qs)
		}
	}
	if _, exists := qs.Reasons["198.51.100.22"]; exists {
		t.Fatalf("expected removed host cleared from quota_state reasons: %+v", qs)
	}

	// /api/billing must exclude removed host and recalculate host_count.
	fleetAfter, hostsAfter := getBilling()
	if _, ok := hostsAfter["198.51.100.22"]; ok {
		t.Fatalf("removed host must not remain in /api/billing: %+v", hostsAfter)
	}
	if int(fleetAfter["host_count"].(float64)) != 1 {
		t.Fatalf("expected host_count=1 after removal, got %v", fleetAfter["host_count"])
	}
	if int(fleetAfter["online_agents"].(float64)) != 0 {
		t.Fatalf("expected online_agents=0 after removal, got %v", fleetAfter["online_agents"])
	}
}
