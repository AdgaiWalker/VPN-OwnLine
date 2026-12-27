package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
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

func newBillingTestServer(t *testing.T, nodes []core.Node) (*Server, string) {
	t.Helper()
	const subToken = "0123456789abcdef0123456789abcdef"
	dir := t.TempDir()
	s := NewServer(dir)
	if _, err := s.settings.SetDomain("panel.example.invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.settings.SetSubToken(subToken); err != nil {
		t.Fatal(err)
	}
	if len(nodes) > 0 {
		if err := s.nodes.AddBatch(nodes); err != nil {
			t.Fatal(err)
		}
	}
	return s, subToken
}

func doTestJSON(t *testing.T, s *Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "https://panel.example.invalid"+path, reader)
	req.Host = "panel.example.invalid"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s returned invalid json (%d): %s", method, path, w.Code, w.Body.String())
	}
	return w.Code, out
}

func postTestHeartbeat(t *testing.T, s *Server, host, token string, hb nodeagent.HeartbeatRequest) (int, nodeagent.HeartbeatResponse) {
	t.Helper()
	b, err := json.Marshal(hb)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/agent/heartbeat", bytes.NewReader(b))
	req.Host = "panel.example.invalid"
	req.RemoteAddr = host + ":50000"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-OwnLine-Host", host)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var resp nodeagent.HeartbeatResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("heartbeat returned invalid json (%d): %s", w.Code, w.Body.String())
	}
	return w.Code, resp
}

func fetchTestSubV2Ray(t *testing.T, s *Server, subToken string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/"+subToken+"/v2ray", nil)
	req.RemoteAddr = "127.0.0.1:41000"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		return w.Code, w.Body.String()
	}
	dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(w.Body.String()))
	if err != nil {
		t.Fatalf("sub decode failed: %v", err)
	}
	return w.Code, string(dec)
}

func fetchTestSubClash(t *testing.T, s *Server, subToken string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/"+subToken+"/clash", nil)
	req.RemoteAddr = "127.0.0.1:41000"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func findGuardByIP(t *testing.T, payload map[string]any, ip string) map[string]any {
	t.Helper()
	rawList, ok := payload["guards"].([]any)
	if !ok {
		t.Fatalf("missing guards list: %+v", payload)
	}
	for _, item := range rawList {
		if m, ok := item.(map[string]any); ok && m["ip"] == ip {
			return m
		}
	}
	t.Fatalf("guard entry for %s not found in %+v", ip, rawList)
	return nil
}

func assertNear(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Fatalf("%s = %.6f, want %.6f (tol %.6f)", label, got, want, tol)
	}
}

func TestAgentOfflineDetection(t *testing.T) {
	const (
		masterHost = "203.0.113.10"
		remoteHost = "198.51.100.22"
	)
	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "us-master", Host: masterHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "jp-exit", Host: remoteHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	tok, err := s.agentTokens.Issue(remoteHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": remoteHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 20.0},
			"unit_price_per_gb": 0.10,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set rule failed: %d", code)
	}
	if code, _ := postTestHeartbeat(t, s, remoteHost, tok, nodeagent.HeartbeatRequest{
		Host: remoteHost, Seq: 1, TxDeltaBytes: core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("heartbeat failed: %d", code)
	}

	writeLastSeenExternal := func(age time.Duration) string {
		fsDoc, err := s.fleetState.LoadAll()
		if err != nil {
			t.Fatal(err)
		}
		entry := fsDoc.Hosts[remoteHost]
		h := *entry.Telemetry
		ts := time.Now().UTC().Add(-age).Format(time.RFC3339)
		h.LastSeenAt = ts
		entry.Telemetry = &h
		fsDoc.Hosts[remoteHost] = entry
		raw, err := json.Marshal(fsDoc)
		if err != nil {
			t.Fatal(err)
		}
		// Write directly to verify external fleet_state.json changes invalidate bootstrap cache.
		if err := os.WriteFile(s.fleetState.Path(), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return ts
	}

	// At 4m age, agent_online must be true everywhere and node must stay healthy in subscription.
	ts4 := writeLastSeenExternal(4 * time.Minute)
	code, billing4 := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/billing failed: %d", code)
	}
	h4 := billing4["hosts"].(map[string]any)[remoteHost].(map[string]any)
	st4 := h4["status"].(map[string]any)
	if h4["agent_online"] != true || h4["last_seen_at"] != ts4 || st4["state"] != "ok" {
		t.Fatalf("expected online & ok at 4m, got %+v", h4)
	}
	code, boot4 := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/bootstrap failed: %d", code)
	}
	bh4 := boot4["billing"].(map[string]any)["hosts"].(map[string]any)[remoteHost].(map[string]any)
	g4 := findGuardByIP(t, boot4["quota"].(map[string]any), remoteHost)
	if bh4["agent_online"] != true || g4["agent_online"] != true || g4["stale"] != false || g4["paused"] != false {
		t.Fatalf("bootstrap/guard mismatch at 4m: billing=%+v guard=%+v", bh4, g4)
	}

	// At 6m age, agent_online must flip to false (cache invalidated), but healthy node stays ok and in sub.
	ts6 := writeLastSeenExternal(6 * time.Minute)
	code, boot6 := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/bootstrap failed: %d", code)
	}
	bh6 := boot6["billing"].(map[string]any)["hosts"].(map[string]any)[remoteHost].(map[string]any)
	bs6 := bh6["status"].(map[string]any)
	g6 := findGuardByIP(t, boot6["quota"].(map[string]any), remoteHost)
	if bh6["agent_online"] != false || bh6["last_seen_at"] != ts6 || bs6["state"] != "ok" || bs6["should_pause"] != false {
		t.Fatalf("expected offline but NOT tripped at 6m, got %+v", bh6)
	}
	if g6["agent_online"] != false || g6["stale"] != true || g6["paused"] != false || g6["status"] != "normal" {
		t.Fatalf("expected guard offline/stale but normal/unpaused at 6m, got %+v", g6)
	}
	subCode, subBody := fetchTestSubV2Ray(t, s, subToken)
	if subCode != http.StatusOK || !strings.Contains(subBody, remoteHost) {
		t.Fatalf("offline healthy node must remain in subscription (%d):\n%s", subCode, subBody)
	}
}

func TestBillingCalibrateAndDirectionSwitch(t *testing.T) {
	const remoteHost = "198.51.100.40"
	s, _ := newBillingTestServer(t, []core.Node{
		{
			Name: "jp-cal", Host: remoteHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	tok, err := s.agentTokens.Issue(remoteHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": remoteHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 20.0},
			"unit_price_per_gb": 0.20,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set rule failed: %d", code)
	}
	// Seed 2 GiB RX + 6 GiB TX (ratio 1:3).
	if code, _ := postTestHeartbeat(t, s, remoteHost, tok, nodeagent.HeartbeatRequest{
		Host: remoteHost, Seq: 1, RxDeltaBytes: 2 * core.BytesPerGiB, TxDeltaBytes: 6 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("seed heartbeat failed: %d", code)
	}

	// Calibrate combined total to 12 GiB -> split 1:3 yields effective RX=3 GiB, TX=9 GiB.
	code, calTot := doTestJSON(t, s, http.MethodPost, "/api/billing/calibrate", map[string]any{
		"host":            remoteHost,
		"target_total_gb": 12.0,
		"note":            "align total",
	})
	if code != http.StatusOK {
		t.Fatalf("calibrate target_total_gb failed: %d %+v", code, calTot)
	}
	stTot := calTot["status"].(map[string]any)
	assertNear(t, "after target_total_gb effective_rx_gb", stTot["effective_rx_gb"].(float64), 3.0, 0.01)
	assertNear(t, "after target_total_gb effective_tx_gb", stTot["effective_tx_gb"].(float64), 9.0, 0.01)
	assertNear(t, "tx_only billed_gb", stTot["billed_gb"].(float64), 9.0, 0.01)

	// Switch direction from tx_only to rx_plus_tx; calibration offsets must stay intact.
	code, sw := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": remoteHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "rx_plus_tx",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 20.0},
			"unit_price_per_gb": 0.20,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	})
	if code != http.StatusOK {
		t.Fatalf("switch direction failed: %d %+v", code, sw)
	}
	stSw := sw["status"].(map[string]any)
	assertNear(t, "after switch effective_rx_gb", stSw["effective_rx_gb"].(float64), 3.0, 0.01)
	assertNear(t, "after switch effective_tx_gb", stSw["effective_tx_gb"].(float64), 9.0, 0.01)
	assertNear(t, "rx_plus_tx billed_gb", stSw["billed_gb"].(float64), 12.0, 0.01)

	// Calibrate target_tx_gb to 15 GiB -> effective TX=15 GiB, RX remains 3 GiB, billed=18 GiB.
	code, calTx := doTestJSON(t, s, http.MethodPost, "/api/billing/calibrate", map[string]any{
		"host":         remoteHost,
		"target_tx_gb": 15.0,
		"note":         "align tx",
	})
	if code != http.StatusOK {
		t.Fatalf("calibrate target_tx_gb failed: %d %+v", code, calTx)
	}
	stTx := calTx["status"].(map[string]any)
	assertNear(t, "after target_tx_gb effective_rx_gb", stTx["effective_rx_gb"].(float64), 3.0, 0.01)
	assertNear(t, "after target_tx_gb effective_tx_gb", stTx["effective_tx_gb"].(float64), 15.0, 0.01)
	assertNear(t, "after target_tx_gb billed_gb", stTx["billed_gb"].(float64), 18.0, 0.01)
	assertNear(t, "after target_tx_gb cycle_cost", stTx["cycle_cost"].(float64), 3.6, 0.0001)

	// Calibrate actual_balance to 8.40 and confirm zero drift across 100 zero-delta heartbeats.
	code, calBal := doTestJSON(t, s, http.MethodPost, "/api/billing/calibrate", map[string]any{
		"host":           remoteHost,
		"actual_balance": 8.40,
		"note":           "match console balance",
	})
	if code != http.StatusOK {
		t.Fatalf("calibrate actual_balance failed: %d %+v", code, calBal)
	}
	assertNear(t, "calibrated remaining_balance", calBal["status"].(map[string]any)["remaining_balance"].(float64), 8.40, 0.0001)

	// Allow 100+ sequential HTTP heartbeats in this single-second drift test.
	s.agentRL = newRateLimiter(200, 60*time.Second)
	for seq := uint64(2); seq <= 101; seq++ {
		if hCode, _ := postTestHeartbeat(t, s, remoteHost, tok, nodeagent.HeartbeatRequest{
			Host: remoteHost, Seq: seq, SingBoxActive: true,
		}); hCode != http.StatusOK {
			t.Fatalf("zero-delta heartbeat seq=%d failed: %d", seq, hCode)
		}
	}
	_, bAfter100 := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
	bal100 := bAfter100["hosts"].(map[string]any)[remoteHost].(map[string]any)["status"].(map[string]any)["remaining_balance"].(float64)
	assertNear(t, "remaining_balance after 100 heartbeats", bal100, 8.40, 0.0001)

	// +1 GiB TX charges exactly $0.20 -> $8.20 remaining.
	if hCode, _ := postTestHeartbeat(t, s, remoteHost, tok, nodeagent.HeartbeatRequest{
		Host: remoteHost, Seq: 102, TxDeltaBytes: core.BytesPerGiB, SingBoxActive: true,
	}); hCode != http.StatusOK {
		t.Fatalf("delta heartbeat failed: %d", hCode)
	}
	_, bAfter1GB := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
	balAfter := bAfter1GB["hosts"].(map[string]any)[remoteHost].(map[string]any)["status"].(map[string]any)["remaining_balance"].(float64)
	assertNear(t, "remaining_balance after +1 GiB", balAfter, 8.20, 0.0001)
}

func TestPrepaidTripCascadesRelayExclusion(t *testing.T) {
	const (
		healthyHost = "203.0.113.10"
		prepaidHost = "198.51.100.22"
		relayHost   = "198.51.100.33"
	)
	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "us-healthy", Host: healthyHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "jp-prepaid", Host: prepaidHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "cn-relay", Host: relayHost, Port: 443, Role: "relay", Type: "vless",
			UUID: "33333333-3333-4333-8333-333333333333", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "55667788", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			Landing: &core.LandingTarget{Name: "jp-prepaid", Host: prepaidHost, Port: 443},
		},
	})
	tokJP, err := s.agentTokens.Issue(prepaidHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": prepaidHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 2.0},
			"unit_price_per_gb": 0.10,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set rule failed: %d", code)
	}

	// Initially all three nodes appear in subscription.
	_, subBefore := fetchTestSubV2Ray(t, s, subToken)
	for _, host := range []string{healthyHost, prepaidHost, relayHost} {
		if !strings.Contains(subBefore, host) {
			t.Fatalf("expected %s in initial sub:\n%s", host, subBefore)
		}
	}

	// Tripping jp-prepaid ($1.10 cost -> $0.90 remaining <= $1.00) excludes both exit and its relay.
	code, hb := postTestHeartbeat(t, s, prepaidHost, tokJP, nodeagent.HeartbeatRequest{
		Host: prepaidHost, Seq: 1, TxDeltaBytes: 11 * core.BytesPerGiB, SingBoxActive: true,
	})
	if code != http.StatusOK || hb.DesiredService != nodeagent.ServiceStatePaused || hb.PauseReason != "low_balance" {
		t.Fatalf("expected paused/low_balance, got %d %+v", code, hb)
	}
	_, subTripped := fetchTestSubV2Ray(t, s, subToken)
	if strings.Contains(subTripped, prepaidHost) || strings.Contains(subTripped, relayHost) || !strings.Contains(subTripped, healthyHost) {
		t.Fatalf("tripped exit and exclusive relay must be excluded while healthy exit stays:\n%s", subTripped)
	}
	_, clashTripped := fetchTestSubClash(t, s, subToken)
	if strings.Contains(clashTripped, "jp-prepaid") || strings.Contains(clashTripped, "cn-relay") || !strings.Contains(clashTripped, "us-healthy") {
		t.Fatalf("clash sub mismatch after cascade trip:\n%s", clashTripped)
	}

	// Topup recovers both jp-prepaid and cn-relay.
	if tCode, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/topup", map[string]any{
		"host": prepaidHost, "amount": 10.0, "note": "recover exit",
	}); tCode != http.StatusOK {
		t.Fatalf("topup failed: %d", tCode)
	}
	_, subRecovered := fetchTestSubV2Ray(t, s, subToken)
	for _, host := range []string{healthyHost, prepaidHost, relayHost} {
		if !strings.Contains(subRecovered, host) {
			t.Fatalf("expected %s restored after topup:\n%s", host, subRecovered)
		}
	}
}

func TestBillingManualPauseAndResume(t *testing.T) {
	const (
		healthyHost = "203.0.113.10"
		remoteHost  = "198.51.100.66"
	)
	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "us-keep", Host: healthyHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "jp-manual", Host: remoteHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	tok, err := s.agentTokens.Issue(remoteHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": remoteHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 15.0},
			"unit_price_per_gb": 0.10,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set rule failed: %d", code)
	}

	// Manual pause excludes node from subscription and instructs agent to pause.
	code, pausedResp := doTestJSON(t, s, http.MethodPost, "/api/billing/resume", map[string]any{
		"host": remoteHost, "paused": true,
	})
	if code != http.StatusOK || pausedResp["manual_paused"] != true {
		t.Fatalf("manual pause failed: %d %+v", code, pausedResp)
	}
	stPaused := pausedResp["status"].(map[string]any)
	if stPaused["should_pause"] != true || stPaused["reason"] != "manual_pause" {
		t.Fatalf("expected manual_pause status, got %+v", stPaused)
	}
	_, subPaused := fetchTestSubV2Ray(t, s, subToken)
	if strings.Contains(subPaused, remoteHost) || !strings.Contains(subPaused, healthyHost) {
		t.Fatalf("manually paused node must be excluded from sub:\n%s", subPaused)
	}
	_, hbPaused := postTestHeartbeat(t, s, remoteHost, tok, nodeagent.HeartbeatRequest{
		Host: remoteHost, Seq: 1, SingBoxActive: false, QuotaPaused: true,
	})
	if hbPaused.DesiredService != nodeagent.ServiceStatePaused || hbPaused.PauseReason != "manual_pause" {
		t.Fatalf("expected heartbeat paused/manual_pause, got %+v", hbPaused)
	}
	_, qPaused := doTestJSON(t, s, http.MethodGet, "/api/quota/guard", nil)
	gp := findGuardByIP(t, qPaused, remoteHost)
	if gp["paused"] != true || gp["status"] != "tripped" || gp["breaker_reason"] != "manual_pause" {
		t.Fatalf("expected guard paused/tripped/manual_pause, got %+v", gp)
	}

	// Manual resume restores node into subscription and heartbeat returns running.
	code, resumeResp := doTestJSON(t, s, http.MethodPost, "/api/billing/resume", map[string]any{
		"host": remoteHost, "paused": false,
	})
	if code != http.StatusOK || resumeResp["manual_paused"] != false {
		t.Fatalf("manual resume failed: %d %+v", code, resumeResp)
	}
	stResumed := resumeResp["status"].(map[string]any)
	if stResumed["should_pause"] != false || stResumed["state"] != "ok" {
		t.Fatalf("expected resumed ok status, got %+v", stResumed)
	}
	_, subResumed := fetchTestSubV2Ray(t, s, subToken)
	if !strings.Contains(subResumed, remoteHost) {
		t.Fatalf("resumed node must re-enter sub:\n%s", subResumed)
	}
	_, hbResumed := postTestHeartbeat(t, s, remoteHost, tok, nodeagent.HeartbeatRequest{
		Host: remoteHost, Seq: 2, QuotaPaused: true,
	})
	if hbResumed.DesiredService != nodeagent.ServiceStateRunning {
		t.Fatalf("expected heartbeat running after resume, got %+v", hbResumed)
	}
	_, qResumed := doTestJSON(t, s, http.MethodGet, "/api/quota/guard", nil)
	gr := findGuardByIP(t, qResumed, remoteHost)
	if gr["paused"] != false || gr["status"] != "normal" {
		t.Fatalf("expected guard normal/unpaused after resume, got %+v", gr)
	}
}

func TestBootstrapIncludesBillingAndQuotaGuardMerge(t *testing.T) {
	const (
		masterHost  = "203.0.113.10"
		prepaidHost = "198.51.100.22"
		cloudHost   = "198.51.100.88"
	)
	s, _ := newBillingTestServer(t, []core.Node{
		{
			Name: "us-master", Host: masterHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "jp-prepaid", Host: prepaidHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	tokJP, err := s.agentTokens.Issue(prepaidHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": prepaidHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "rx_plus_tx",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 5.0},
			"unit_price_per_gb": 0.10,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set prepaid rule failed: %d", code)
	}
	if code, _ := postTestHeartbeat(t, s, prepaidHost, tokJP, nodeagent.HeartbeatRequest{
		Host: prepaidHost, Seq: 1, RxDeltaBytes: 2 * core.BytesPerGiB, TxDeltaBytes: 3 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("heartbeat failed: %d", code)
	}

	// Verify /api/bootstrap includes billing.fleet_total + billing.hosts and /api/quota/guard reflects agent telemetry without tc.json.
	code, boot := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/bootstrap failed: %d", code)
	}
	billingObj, ok := boot["billing"].(map[string]any)
	if !ok || billingObj["ok"] != true {
		t.Fatalf("bootstrap missing billing payload: %+v", boot["billing"])
	}
	ft := billingObj["fleet_total"].(map[string]any)
	if int(ft["host_count"].(float64)) != 2 || int(ft["online_agents"].(float64)) != 1 {
		t.Fatalf("unexpected fleet_total counts: %+v", ft)
	}
	assertNear(t, "fleet billed_gb", ft["this_cycle_billed_gb"].(float64), 5.0, 0.01)
	costs := ft["estimated_cost_by_currency"].(map[string]any)
	assertNear(t, "fleet USD cost", costs["USD"].(float64), 0.5, 0.0001)
	hosts := billingObj["hosts"].(map[string]any)
	jpHost := hosts[prepaidHost].(map[string]any)
	if jpHost["agent_online"] != true {
		t.Fatalf("expected jp-prepaid online in bootstrap.billing: %+v", jpHost)
	}
	assertNear(t, "jp remaining_balance", jpHost["status"].(map[string]any)["remaining_balance"].(float64), 4.5, 0.0001)

	_, guardResp := doTestJSON(t, s, http.MethodGet, "/api/quota/guard", nil)
	gJP := findGuardByIP(t, guardResp, prepaidHost)
	if gJP["source"] != "agent" || gJP["stale"] != false || gJP["control_supported"] != true ||
		gJP["billing_mode"] != "prepaid" || gJP["direction"] != "rx_plus_tx" || gJP["currency"] != "USD" ||
		gJP["agent_online"] != true || gJP["auto_pause"] != true || gJP["status"] != "normal" || gJP["paused"] != false ||
		gJP["last_seen_at"] == "" {
		t.Fatalf("unexpected merged prepaid guard entry: %+v", gJP)
	}
	assertNear(t, "guard rx_gb", gJP["rx_gb"].(float64), 2.0, 0.01)
	assertNear(t, "guard tx_gb", gJP["tx_gb"].(float64), 3.0, 0.01)
	assertNear(t, "guard billed_gb", gJP["billed_gb"].(float64), 5.0, 0.01)
	assertNear(t, "guard used_gb", gJP["used_gb"].(float64), 5.0, 0.01)
	assertNear(t, "guard remaining_balance", gJP["remaining_balance"].(float64), 4.5, 0.0001)
	assertNear(t, "guard cycle_cost", gJP["cycle_cost"].(float64), 0.5, 0.0001)

	// External fleet_state.json edit must invalidate bootstrap cache immediately.
	fsDoc, err := s.fleetState.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	jpEntry := fsDoc.Hosts[prepaidHost]
	jpRule := *jpEntry.Billing
	jpRule.BalanceAnchor.Amount = 12.0
	jpEntry.Billing = &jpRule
	fsDoc.Hosts[prepaidHost] = jpEntry
	rawB, _ := json.Marshal(fsDoc)
	if err := os.WriteFile(s.fleetState.Path(), rawB, 0o600); err != nil {
		t.Fatal(err)
	}
	_, boot2 := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	jpHost2 := boot2["billing"].(map[string]any)["hosts"].(map[string]any)[prepaidHost].(map[string]any)
	assertNear(t, "refreshed remaining_balance after external fleet_state.json edit", jpHost2["status"].(map[string]any)["remaining_balance"].(float64), 11.5, 0.0001)

	// I16-B precedence check: explicit billing.json rules always govern metrics;
	// fresh cloud usage.json is used only as fallback when no explicit rule exists.
	const cloudOnlyHost = "198.51.100.89"
	if err := s.nodes.AddBatch([]core.Node{
		{
			Name: "cn-tc", Host: cloudHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "33333333-3333-4333-8333-333333333333", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "55667788", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "sg-cloud-only", Host: cloudOnlyHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "44444444-4444-4444-8444-444444444444", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "99aabbcc", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	}); err != nil {
		t.Fatal(err)
	}
	tokCloud, err := s.agentTokens.Issue(cloudHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": cloudHost,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "tx_only",
			"currency":         "CNY",
			"package_limit_gb": 100.0,
			"auto_pause":       true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set cloud package rule failed: %d", code)
	}
	if code, _ := postTestHeartbeat(t, s, cloudHost, tokCloud, nodeagent.HeartbeatRequest{
		Host: cloudHost, Seq: 1, TxDeltaBytes: 5 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("cloud heartbeat failed: %d", code)
	}
	if err := s.fleetState.SetCloudUsage(map[string]any{
		"_ts": time.Now().UTC().Format(time.RFC3339),
		cloudHost: map[string]any{
			"used": 42.0, "total": 100.0, "source": "tencent_api",
		},
		cloudOnlyHost: map[string]any{
			"used": 42.0, "total": 100.0, "source": "tencent_api",
		},
		prepaidHost: map[string]any{
			"used": 99.0, "total": 100.0, "source": "tencent_api",
		},
	}); err != nil {
		t.Fatal(err)
	}
	_, guardMixed := doTestJSON(t, s, http.MethodGet, "/api/quota/guard", nil)
	gCloudRule := findGuardByIP(t, guardMixed, cloudHost)
	if gCloudRule["source"] != "agent" || gCloudRule["stale"] != false || gCloudRule["agent_online"] != true || gCloudRule["billing_mode"] != "package" {
		t.Fatalf("explicit package rule must take precedence over cloud usage.json (I16-B), got %+v", gCloudRule)
	}
	assertNear(t, "package rule used_gb", gCloudRule["used_gb"].(float64), 5.0, 0.01)
	assertNear(t, "package rule total_gb", gCloudRule["total_gb"].(float64), 100.0, 0.01)
	assertNear(t, "package rule tx_gb", gCloudRule["tx_gb"].(float64), 5.0, 0.01)
	if gCloudRule["remaining_balance"] != nil {
		t.Fatalf("expected nil remaining_balance for package host, got %v", gCloudRule["remaining_balance"])
	}
	gCloudFallback := findGuardByIP(t, guardMixed, cloudOnlyHost)
	if gCloudFallback["source"] != "tencent_api" || gCloudFallback["stale"] != false {
		t.Fatalf("host without explicit rule must fall back to fresh cloud usage.json, got %+v", gCloudFallback)
	}
	assertNear(t, "cloud fallback used_gb", gCloudFallback["used_gb"].(float64), 42.0, 0.01)
	assertNear(t, "cloud fallback total_gb", gCloudFallback["total_gb"].(float64), 100.0, 0.01)
	// Prepaid rule explicitly overrides even a fresh cloud API usage.json entry.
	gPrepaidOverride := findGuardByIP(t, guardMixed, prepaidHost)
	if gPrepaidOverride["source"] != "agent" || gPrepaidOverride["billing_mode"] != "prepaid" {
		t.Fatalf("expected prepaid to override cloud_api, got %+v", gPrepaidOverride)
	}
	assertNear(t, "prepaid used_gb override", gPrepaidOverride["used_gb"].(float64), 5.0, 0.01)
}

func TestBillingHostDedupWithHY2(t *testing.T) {
	const dualHost = "198.51.100.55"
	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "jp-dual", Host: dualHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "jp-dual-HY2", Host: dualHost, Port: 443, Role: "exit", Type: "hysteria2",
			Password: "hy2-demo-password", ObfsPassword: "hy2-obfs-password", SNI: "www.apple.com",
			Enabled: true, Source: "reverse_join",
		},
	})
	tok, err := s.agentTokens.Issue(dualHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": dualHost,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "tx_only",
			"currency":         "USD",
			"package_limit_gb": 10.0,
			"monthly_fee":      10.0,
			"trip_pct":         80.0,
			"auto_pause":       true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set rule failed: %d", code)
	}
	if code, _ := postTestHeartbeat(t, s, dualHost, tok, nodeagent.HeartbeatRequest{
		Host: dualHost, Seq: 1, TxDeltaBytes: 5 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("heartbeat 1 failed: %d", code)
	}

	_, bill := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
	ft := bill["fleet_total"].(map[string]any)
	if int(ft["host_count"].(float64)) != 1 {
		t.Fatalf("expected physical host_count=1 for VLESS+HY2, got %+v", ft)
	}
	assertNear(t, "dedup billed_gb", ft["this_cycle_billed_gb"].(float64), 5.0, 0.01)
	assertNear(t, "dedup monthly cost", ft["estimated_cost_by_currency"].(map[string]any)["USD"].(float64), 10.0, 0.0001)

	_, clashBefore := fetchTestSubClash(t, s, subToken)
	if !strings.Contains(clashBefore, "jp-dual") || !strings.Contains(clashBefore, "jp-dual-HY2") {
		t.Fatalf("expected both VLESS and HY2 before trip:\n%s", clashBefore)
	}

	// Add a healthy second node so subscription remains 200 and proves BOTH VLESS and HY2 vanish on trip.
	if err := s.nodes.Add(core.Node{
		Name: "us-keep", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
		ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
	}); err != nil {
		t.Fatal(err)
	}
	code, hb := postTestHeartbeat(t, s, dualHost, tok, nodeagent.HeartbeatRequest{
		Host: dualHost, Seq: 2, TxDeltaBytes: 4 * core.BytesPerGiB, SingBoxActive: true,
	})
	if code != http.StatusOK || hb.DesiredService != nodeagent.ServiceStatePaused {
		t.Fatalf("expected package trip at 9/10 GiB, got %d %+v", code, hb)
	}
	_, clashAfter := fetchTestSubClash(t, s, subToken)
	if strings.Contains(clashAfter, "jp-dual") || strings.Contains(clashAfter, "jp-dual-HY2") || !strings.Contains(clashAfter, "us-keep") {
		t.Fatalf("tripping dual-protocol host must exclude BOTH VLESS and HY2:\n%s", clashAfter)
	}
}

func TestBillingFleetMultiCurrencyAndRoles(t *testing.T) {
	const (
		relayHost = "198.51.100.33"
		exitHost  = "203.0.113.10"
	)
	s, _ := newBillingTestServer(t, []core.Node{
		{
			Name: "cn-relay", Host: relayHost, Port: 443, Role: "relay", Type: "vless",
			UUID: "33333333-3333-4333-8333-333333333333", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "55667788", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			Landing: &core.LandingTarget{Name: "us-exit", Host: exitHost, Port: 443},
		},
		{
			Name: "us-exit", Host: exitHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	tokRelay, err := s.agentTokens.Issue(relayHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	tokExit, err := s.agentTokens.Issue(exitHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": relayHost,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "rx_plus_tx",
			"currency":         "CNY",
			"package_limit_gb": 1000.0,
			"monthly_fee":      30.0,
			"auto_pause":       true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set relay rule failed: %d", code)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": exitHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 10.0},
			"free_tier_gb":      1.0,
			"unit_price_per_gb": 0.15,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set exit rule failed: %d", code)
	}

	// Relay: 4 GiB RX + 6 GiB TX -> 10 GiB billed (CNY 30.00 monthly fee).
	if code, _ := postTestHeartbeat(t, s, relayHost, tokRelay, nodeagent.HeartbeatRequest{
		Host: relayHost, Seq: 1, RxDeltaBytes: 4 * core.BytesPerGiB, TxDeltaBytes: 6 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("relay heartbeat failed: %d", code)
	}
	// Exit: 2 GiB RX + 11 GiB TX -> 11 GiB billed (tx_only), 10 GiB billable -> USD 1.50.
	if code, _ := postTestHeartbeat(t, s, exitHost, tokExit, nodeagent.HeartbeatRequest{
		Host: exitHost, Seq: 1, RxDeltaBytes: 2 * core.BytesPerGiB, TxDeltaBytes: 11 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("exit heartbeat failed: %d", code)
	}

	_, boot := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	ft := boot["billing"].(map[string]any)["fleet_total"].(map[string]any)
	if int(ft["host_count"].(float64)) != 2 || int(ft["online_agents"].(float64)) != 2 || ft["mixed_relay_and_exit"] != true {
		t.Fatalf("unexpected fleet_total flags: %+v", ft)
	}
	assertNear(t, "this_cycle_rx_gb", ft["this_cycle_rx_gb"].(float64), 6.0, 0.01)
	assertNear(t, "this_cycle_tx_gb", ft["this_cycle_tx_gb"].(float64), 17.0, 0.01)
	assertNear(t, "this_cycle_billed_gb", ft["this_cycle_billed_gb"].(float64), 21.0, 0.01)

	byRole := ft["by_role_billed_gb"].(map[string]any)
	assertNear(t, "by_role_billed_gb.relay", byRole["relay"].(float64), 10.0, 0.01)
	assertNear(t, "by_role_billed_gb.exit", byRole["exit"].(float64), 11.0, 0.01)

	costs := ft["estimated_cost_by_currency"].(map[string]any)
	if len(costs) != 2 {
		t.Fatalf("expected exactly 2 currencies, got %+v", costs)
	}
	assertNear(t, "estimated_cost_by_currency.CNY", costs["CNY"].(float64), 30.0, 0.0001)
	assertNear(t, "estimated_cost_by_currency.USD", costs["USD"].(float64), 1.5, 0.0001)
}
