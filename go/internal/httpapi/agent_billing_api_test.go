package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
)

func TestAgentHeartbeatAuthPrepaidTripSubExclusionAndTopupRecovery(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	if _, err := s.settings.SetDomain("panel.example.invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.settings.SetSubToken("0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if err := s.nodes.AddBatch([]core.Node{
		{
			Name: "us-master", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "jp-prepaid", Host: "198.51.100.22", Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	}); err != nil {
		t.Fatal(err)
	}

	tokJP, err := s.agentTokens.Issue("198.51.100.22", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	// Configure prepaid rule on jp-prepaid: $2.00 balance, $0.10/GB, stop at $1.00 (10 GB allowed).
	ruleBody, _ := json.Marshal(map[string]any{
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
	reqRule := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/billing/rule", bytes.NewReader(ruleBody))
	reqRule.Host = "panel.example.invalid"
	wRule := httptest.NewRecorder()
	s.ServeHTTP(wRule, reqRule)
	if wRule.Code != http.StatusOK {
		t.Fatalf("set billing rule failed: %d %s", wRule.Code, wRule.Body.String())
	}

	postHB := func(host, token string, hb nodeagent.HeartbeatRequest) *httptest.ResponseRecorder {
		b, _ := json.Marshal(hb)
		r := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/agent/heartbeat", bytes.NewReader(b))
		r.RemoteAddr = "198.51.100.22:50000"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-OwnLine-Host", host)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}

	// Host mismatch / spoofed host must be rejected 401.
	if w := postHB("203.0.113.10", tokJP, nodeagent.HeartbeatRequest{Host: "203.0.113.10", Seq: 1}); w.Code != http.StatusUnauthorized {
		t.Fatalf("cross-host token must fail 401, got %d", w.Code)
	}

	// Report 11 GiB TX => $1.10 cost => remaining $0.90 <= $1.00 => master trips and pauses jp-prepaid.
	wTrip := postHB("198.51.100.22", tokJP, nodeagent.HeartbeatRequest{
		Host: "198.51.100.22", Seq: 1, TxDeltaBytes: 11 * core.BytesPerGiB, SingBoxActive: true,
	})
	if wTrip.Code != http.StatusOK {
		t.Fatalf("heartbeat failed: %d %s", wTrip.Code, wTrip.Body.String())
	}
	var hbResp nodeagent.HeartbeatResponse
	if err := json.Unmarshal(wTrip.Body.Bytes(), &hbResp); err != nil {
		t.Fatal(err)
	}
	if hbResp.DesiredService != nodeagent.ServiceStatePaused || hbResp.PauseReason != "low_balance" {
		t.Fatalf("expected paused/low_balance, got %+v", hbResp)
	}

	// Subscription must now exclude jp-prepaid while keeping us-master alive.
	fetchSub := func() string {
		r := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/0123456789abcdef0123456789abcdef/v2ray", nil)
		r.RemoteAddr = "127.0.0.1:41000"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("sub fetch failed: %d %s", w.Code, w.Body.String())
		}
		dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(w.Body.String()))
		if err != nil {
			t.Fatal(err)
		}
		return string(dec)
	}
	subTripped := fetchSub()
	if strings.Contains(subTripped, "198.51.100.22") || !strings.Contains(subTripped, "203.0.113.10") {
		t.Fatalf("tripped node must be excluded from subscription while healthy node stays:\n%s", subTripped)
	}

	// Topup +$10.00 -> jp-prepaid recovers automatically into subscription and next heartbeat resumes it.
	topupBody, _ := json.Marshal(map[string]any{"host": "198.51.100.22", "amount": 10.0, "note": "recharge"})
	reqTop := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/billing/topup", bytes.NewReader(topupBody))
	reqTop.Host = "panel.example.invalid"
	wTop := httptest.NewRecorder()
	s.ServeHTTP(wTop, reqTop)
	if wTop.Code != http.StatusOK {
		t.Fatalf("topup failed: %d %s", wTop.Code, wTop.Body.String())
	}

	subRecovered := fetchSub()
	if !strings.Contains(subRecovered, "198.51.100.22") {
		t.Fatalf("recovered node must re-enter subscription after topup:\n%s", subRecovered)
	}
	wResume := postHB("198.51.100.22", tokJP, nodeagent.HeartbeatRequest{
		Host: "198.51.100.22", Seq: 2, TxDeltaBytes: 0, QuotaPaused: true,
	})
	var hbRes2 nodeagent.HeartbeatResponse
	_ = json.Unmarshal(wResume.Body.Bytes(), &hbRes2)
	if hbRes2.DesiredService != nodeagent.ServiceStateRunning {
		t.Fatalf("expected running after topup, got %+v", hbRes2)
	}

	// Security check: agent token must NEVER leak in /api/nodes, /api/bootstrap, /api/backup, or /api/billing.
	for _, ep := range []string{"/api/nodes", "/api/bootstrap", "/api/backup", "/api/billing"} {
		r := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid"+ep, nil)
		r.Host = "panel.example.invalid"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", ep, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), tokJP) {
			t.Fatalf("SECURITY VIOLATION: %s leaked agent token", ep)
		}
	}
}
