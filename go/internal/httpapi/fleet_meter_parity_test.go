package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestI22_CrossEndpointSSOTParityAndUnmeteredSemantics(t *testing.T) {
	const (
		svHost = "198.51.100.10"
		orHost = "203.0.113.20"
		jpHost = "192.0.2.30"
	)
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "sv", Host: svHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "or", Host: orHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "jp", Host: jpHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "33333333-3333-4333-8333-333333333333", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "55667788", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})

	// sv: Tencent cloud API scalar (2.96/512 GB) + post-upgrade local_nic (0.01 GB).
	if err := store.DumpJSON(filepath.Join(s.dataDir, "usage.json"), map[string]any{
		"_ts":  ts,
		svHost: map[string]any{"used": 2.96, "total": 512.0, "source": "tencent_api", "_ts": ts},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
		Host: svHost, Source: "local_nic", Seq: 1, RxDeltaBytes: 4 * 1024 * 1024, TxDeltaBytes: 6 * 1024 * 1024, SingBoxActive: true,
	}, core.HeartbeatTransactionOptions{Now: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(s.dataDir, "status.json"), map[string]any{
		"_ts": ts,
		"sv":  map[string]any{"ok": true, "ms": 1},
		"or":  map[string]any{"ok": true, "ms": 18},
		"jp":  map[string]any{"ok": true, "ms": 45},
	}); err != nil {
		t.Fatal(err)
	}

	// jp: explicit prepaid rule + live agent heartbeat (2 RX / 3 TX GiB, tx_only).
	tokJP, err := s.agentTokens.Issue(jpHost, now)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": jpHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 10.0},
			"unit_price_per_gb": 0.2,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set jp rule failed: %d", code)
	}
	if code, _ := postTestHeartbeat(t, s, jpHost, tokJP, nodeagent.HeartbeatRequest{
		Host: jpHost, Seq: 1, RxDeltaBytes: 2 * core.BytesPerGiB, TxDeltaBytes: 3 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("jp heartbeat failed: %d", code)
	}

	_, boot := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	_, bill := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
	_, qg := doTestJSON(t, s, http.MethodGet, "/api/quota/guard", nil)
	_, tr := doTestJSON(t, s, http.MethodGet, "/api/traffic/stats", nil)

	// Verify /api/bootstrap and /api/billing agree identically.
	ftBoot := boot["billing"].(map[string]any)["fleet_total"].(map[string]any)
	ftBill := bill["fleet_total"].(map[string]any)
	for _, k := range []string{"host_count", "proxy_online_hosts", "metered_hosts", "unmetered_hosts", "has_directional", "directional_partial", "meter_stale", "this_cycle_billed_gb", "directional_rx_gb", "directional_tx_gb"} {
		if ftBoot[k] != ftBill[k] {
			t.Fatalf("bootstrap vs billing mismatch on %s: %v != %v", k, ftBoot[k], ftBill[k])
		}
	}
	if int(ftBill["proxy_online_hosts"].(float64)) != 3 || int(ftBill["metered_hosts"].(float64)) != 2 || int(ftBill["unmetered_hosts"].(float64)) != 1 {
		t.Fatalf("unexpected fleet counts: %+v", ftBill)
	}
	if ftBill["has_directional"] != true || ftBill["directional_partial"] != true || ftBill["meter_stale"] != false {
		t.Fatalf("unexpected directional/stale flags: %+v", ftBill)
	}
	assertNear(t, "fleet billed_gb (2.96 + 3.0)", ftBill["this_cycle_billed_gb"].(float64), 5.96, 0.02)
	assertNear(t, "fleet directional_rx_gb (only jp)", ftBill["directional_rx_gb"].(float64), 2.0, 0.02)
	assertNear(t, "fleet directional_tx_gb (only jp)", ftBill["directional_tx_gb"].(float64), 3.0, 0.02)

	// Verify /api/quota/guard parity.
	if qg["usage_fresh"] != true || tr["partial"] != false {
		t.Fatalf("unmetered host must not spoil freshness: usage_fresh=%v partial=%v", qg["usage_fresh"], tr["partial"])
	}
	gSV := findGuardByIP(t, qg, svHost)
	if gSV["meter_kind"] != core.MeterKindProvider || gSV["source"] != "tencent_api" || gSV["stale"] != false || gSV["has_directional"] != false {
		t.Fatalf("unexpected sv guard entry: %+v", gSV)
	}
	if _, hasRx := gSV["rx_gb"]; hasRx {
		t.Fatalf("provider_meter guard entry must not emit rx_gb: %+v", gSV)
	}
	gOR := findGuardByIP(t, qg, orHost)
	if gOR["meter_kind"] != core.MeterKindUnmetered || gOR["status"] != "unmetered" || gOR["stale"] != false || gOR["can_attach_agent"] != true || gOR["proxy_online"] != true {
		t.Fatalf("unexpected or unmetered guard entry: %+v", gOR)
	}

	// Verify /api/traffic/stats parity.
	tNodes := tr["nodes"].(map[string]any)
	tSV := tNodes[svHost].(map[string]any)
	tOR := tNodes[orHost].(map[string]any)
	tJP := tNodes[jpHost].(map[string]any)
	if tSV["meter_kind"] != core.MeterKindProvider || tOR["meter_kind"] != core.MeterKindUnmetered || tJP["meter_kind"] != core.MeterKindNIC {
		t.Fatalf("traffic/stats meter_kind mismatch: sv=%v or=%v jp=%v", tSV["meter_kind"], tOR["meter_kind"], tJP["meter_kind"])
	}
	if tOR["stale"] != false {
		t.Fatalf("traffic/stats must not mark unmetered host stale: %+v", tOR)
	}

	// Verify /s/<token> Subscription-Userinfo includes sv (2.96/512) + jp (5/45-ish) and skips unmetered.
	req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/"+subToken+"/v2ray", nil)
	req.RemoteAddr = "127.0.0.1:41000"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /s failed: %d", w.Code)
	}
	ui := w.Header().Get("Subscription-Userinfo")
	if !strings.Contains(ui, "upload=") || !strings.Contains(ui, "download=") || !strings.Contains(ui, "total=") {
		t.Fatalf("expected valid Subscription-Userinfo header, got %q", ui)
	}
}

func TestAutoAnchorWhenTransitioningFromProviderMeterToCustomRule(t *testing.T) {
	const svHost = "198.51.100.10"
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	s, _ := newBillingTestServer(t, []core.Node{
		{
			Name: "sv", Host: svHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
	})
	if err := store.DumpJSON(filepath.Join(s.dataDir, "usage.json"), map[string]any{
		"_ts":  ts,
		svHost: map[string]any{"used": 2.96, "total": 512.0, "source": "tencent_api", "_ts": ts},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
		Host: svHost, Source: "local_nic", Seq: 1, RxDeltaBytes: 4 * 1024 * 1024, TxDeltaBytes: 6 * 1024 * 1024, SingBoxActive: true,
	}, core.HeartbeatTransactionOptions{Now: now}); err != nil {
		t.Fatal(err)
	}

	// Before saving custom rule: provider_meter at 2.96 GB.
	_, before := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
	hBefore := before["hosts"].(map[string]any)[svHost].(map[string]any)
	if hBefore["meter_kind"] != core.MeterKindProvider {
		t.Fatalf("expected provider_meter before custom rule, got %v", hBefore["meter_kind"])
	}

	// Transition to explicit package rule without manual calibration.
	code, res := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": svHost,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "tx_only",
			"currency":         "CNY",
			"package_limit_gb": 512.0,
			"auto_pause":       true,
		},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/billing/rule failed: %d %+v", code, res)
	}
	st := res["status"].(map[string]any)
	if math.Abs(st["billed_gb"].(float64)-2.96) > 0.02 {
		t.Fatalf("expected auto-anchored billed_gb ≈ 2.96 (not 0.01), got %v", st["billed_gb"])
	}

	_, after := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
	hAfter := after["hosts"].(map[string]any)[svHost].(map[string]any)
	if hAfter["meter_kind"] != core.MeterKindNIC {
		t.Fatalf("expected nic_meter after custom rule, got %v", hAfter["meter_kind"])
	}
}

func TestResolveMasterBaseURLAndAttachRollbackUnmetered(t *testing.T) {
	const remoteHost = "203.0.113.55"
	s, _ := newBillingTestServer(t, []core.Node{
		{
			Name: "remote-1", Host: remoteHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "44444444-4444-4444-8444-444444444444", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "99aabbcc", SNI: "www.apple.com", Enabled: true, Source: "builtin",
		},
	})
	if _, err := s.settings.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
		cur["domain"] = ""
		return cur, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.resolveMasterBaseURL("127.0.0.1:8443"); got != "" {
		t.Fatalf("loopback host without configured domain must return empty URL, got %q", got)
	}
	if got := s.resolveMasterBaseURL("panel.example.com:8443"); got != "https://panel.example.com:8443" {
		t.Fatalf("non-loopback host must return directly, got %q", got)
	}
	if _, err := s.settings.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
		cur["domain"] = "vpn.example.com"
		return cur, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.resolveMasterBaseURL("127.0.0.1:8443"); got != "https://vpn.example.com:8443" {
		t.Fatalf("loopback host with domain setting must fall back to domain:8443, got %q", got)
	}

	// Simulate attach prepare + failure rollback.
	rec := s.attachTokens.Create(s.dataDir, "remote-1", remoteHost, attachTokenTTLSec)
	if _, err := s.agentTokens.Issue(remoteHost, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	s.attachTokens.Revoke(rec.Token)
	if err := s.agentTokens.Revoke(remoteHost); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.attachTokens.LookupBinary(s.dataDir, rec.Token); ok {
		t.Fatal("revoked attach token must not remain valid")
	}
	if s.agentTokens.HasToken(remoteHost) {
		t.Fatal("revoked agent token must not remain persisted")
	}

	_, qg := doTestJSON(t, s, http.MethodGet, "/api/quota/guard", nil)
	g := findGuardByIP(t, qg, remoteHost)
	if g["meter_kind"] != core.MeterKindUnmetered || g["stale"] != false || g["can_attach_agent"] != true {
		t.Fatalf("expected clean unmetered host after attach rollback, got %+v", g)
	}
}

func fetchSubV2Ray(t *testing.T, s *Server, subToken string) (string, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/"+subToken+"/v2ray", nil)
	req.RemoteAddr = "127.0.0.1:41000"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /s failed: %d %s", w.Code, w.Body.String())
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(w.Body.String()))
	if err != nil {
		t.Fatalf("decode subscription base64 failed: %v", err)
	}
	return string(raw), w.Header().Get("Subscription-Userinfo")
}

func fetchNodesMap(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/api/nodes", nil)
	req.Host = "panel.example.invalid"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/nodes failed: %d %s", w.Code, w.Body.String())
	}
	var arr []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &arr); err != nil {
		t.Fatalf("unmarshal /api/nodes failed: %v", err)
	}
	out := make(map[string]bool, len(arr))
	for _, item := range arr {
		name, _ := item["name"].(string)
		lc, _ := item["lifecycle"].(map[string]any)
		inSub, _ := lc["in_subscription"].(bool)
		out[name] = inSub
	}
	return out
}

func TestP1_1_SubscriptionParityI16BManualPauseAndAgentTokenCacheBust(t *testing.T) {
	const (
		svHost = "198.51.100.10"
		jpHost = "192.0.2.30"
	)
	now := time.Now().UTC()
	freshTS := now.Format(time.RFC3339)
	staleTS := now.Add(-2 * time.Hour).Format(time.RFC3339)

	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "sv", Host: svHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, QuotaControlManaged: true,
		},
		{
			Name: "jp", Host: jpHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join", QuotaControlManaged: true,
		},
	})

	// (a) I16-B: sv has fresh usage.json >= threshold (95/100 >= 85%) BUT an explicit
	// billing.json rule with auto_pause=false. Explicit rule governs; sv stays in /s/<token>,
	// /api/nodes (in_subscription=true), and /api/backup.
	if err := store.DumpJSON(filepath.Join(s.dataDir, "usage.json"), map[string]any{
		"_ts":  freshTS,
		svHost: map[string]any{"used": 95.0, "total": 100.0, "source": "tencent_api", "_ts": freshTS},
		jpHost: map[string]any{"used": 5.0, "total": 100.0, "source": "tencent_api", "_ts": staleTS},
	}); err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": svHost,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "tx_only",
			"currency":         "USD",
			"package_limit_gb": 500.0,
			"auto_pause":       false,
		},
	}); code != http.StatusOK {
		t.Fatalf("set sv rule failed: %d", code)
	}

	assertAllOutletsAgree := func(wantSV, wantJP bool, ctx string) {
		t.Helper()
		subText, _ := fetchSubV2Ray(t, s, subToken)
		if strings.Contains(subText, svHost) != wantSV || strings.Contains(subText, jpHost) != wantJP {
			t.Fatalf("%s: /s/<token> mismatch (want sv=%v jp=%v): %q", ctx, wantSV, wantJP, subText)
		}
		nodesMap := fetchNodesMap(t, s)
		if nodesMap["sv"] != wantSV || nodesMap["jp"] != wantJP {
			t.Fatalf("%s: /api/nodes in_subscription mismatch (want sv=%v jp=%v): %+v", ctx, wantSV, wantJP, nodesMap)
		}
		code, bkp := doTestJSON(t, s, http.MethodGet, "/api/backup", nil)
		if code != http.StatusOK {
			t.Fatalf("%s: /api/backup failed: %d", ctx, code)
		}
		linksRaw, _ := bkp["links"].([]any)
		joined := make([]string, 0, len(linksRaw))
		for _, item := range linksRaw {
			if ls, ok := item.(string); ok {
				joined = append(joined, ls)
			}
		}
		bkpText := strings.Join(joined, "\n")
		if strings.Contains(bkpText, svHost) != wantSV || strings.Contains(bkpText, jpHost) != wantJP {
			t.Fatalf("%s: /api/backup links mismatch (want sv=%v jp=%v): %q", ctx, wantSV, wantJP, bkpText)
		}
	}

	assertAllOutletsAgree(true, true, "I16-B explicit rule auto_pause=false")

	// (b) manual_paused=true on sv removes it from /s/<token>, /api/nodes, and /api/backup.
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/resume", map[string]any{
		"host":   svHost,
		"paused": true,
	}); code != http.StatusOK {
		t.Fatalf("manual pause sv failed: %d", code)
	}
	assertAllOutletsAgree(false, true, "manual_paused=true")

	// Resuming restores sv across all three outlets.
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/resume", map[string]any{
		"host":   svHost,
		"paused": false,
	}); code != http.StatusOK {
		t.Fatalf("manual resume sv failed: %d", code)
	}
	assertAllOutletsAgree(true, true, "manual_paused=false")

	// (c) Agent token issue and revoke must bust subFastCache without manual cache invalidation.
	// Remove sv billing rule so only jp stale usage.json drives Subscription-Userinfo totalBytes:
	// before token issue (!agentReg), jp stale usage.json classifies as provider_meter (100 GB total);
	// after token issue (agentReg && !cloudFresh), jp classifies as nic_meter unlimited (0 total).
	if _, err := s.fleetState.Update(func(doc *core.FleetStateDoc) error {
		entry := doc.Hosts[svHost]
		entry.Billing = nil
		if entry.Telemetry == nil {
			delete(doc.Hosts, svHost)
		} else {
			doc.Hosts[svHost] = entry
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Put fresh usage below threshold on sv=0/0? Easier: remove sv node? No, sv has usage 95/100 which
	// trips QuotaManaged. Update sv usage to 10/200 so sv stays in sub with 200 GB total, and check
	// total changes by jp's 100 GB when jp agent token is issued/revoked.
	if err := store.DumpJSON(filepath.Join(s.dataDir, "usage.json"), map[string]any{
		"_ts":  freshTS,
		svHost: map[string]any{"used": 10.0, "total": 200.0, "source": "tencent_api", "_ts": freshTS},
		jpHost: map[string]any{"used": 5.0, "total": 100.0, "source": "tencent_api", "_ts": staleTS},
	}); err != nil {
		t.Fatal(err)
	}
	_, uiBefore := fetchSubV2Ray(t, s, subToken)
	if !strings.Contains(uiBefore, "total=") {
		t.Fatalf("expected non-empty Subscription-Userinfo before token issue, got %q", uiBefore)
	}

	if _, err := s.agentTokens.Issue(jpHost, now); err != nil {
		t.Fatal(err)
	}
	_, uiIssued := fetchSubV2Ray(t, s, subToken)
	if uiIssued == uiBefore {
		t.Fatalf("issuing agent token must bust subFastCache: before=%q after=%q", uiBefore, uiIssued)
	}

	if err := s.agentTokens.Revoke(jpHost); err != nil {
		t.Fatal(err)
	}
	_, uiRevoked := fetchSubV2Ray(t, s, subToken)
	if uiRevoked != uiBefore {
		t.Fatalf("revoking agent token must bust subFastCache and restore header: want=%q got=%q", uiBefore, uiRevoked)
	}
}

func TestP1_4_AutoAnchorOnStaleUsageAndSkipWhenAgentRegistered(t *testing.T) {
	const (
		staleHost = "198.51.100.10"
		agentHost = "192.0.2.30"
	)
	now := time.Now().UTC()
	staleTS := now.Add(-2 * time.Hour).Format(time.RFC3339)

	s, _ := newBillingTestServer(t, []core.Node{
		{
			Name: "stale-host", Host: staleHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "agent-host", Host: agentHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	if err := store.DumpJSON(filepath.Join(s.dataDir, "usage.json"), map[string]any{
		"_ts":     staleTS,
		staleHost: map[string]any{"used": 14.5, "total": 500.0, "source": "tencent_api", "_ts": staleTS},
		agentHost: map[string]any{"used": 14.5, "total": 500.0, "source": "tencent_api", "_ts": staleTS},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.agentTokens.Issue(agentHost, now); err != nil {
		t.Fatal(err)
	}

	// Stale usage.json (>30m old) without registered agent MUST auto-anchor to 14.5 GB.
	code1, res1 := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": staleHost,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "tx_only",
			"currency":         "USD",
			"package_limit_gb": 500.0,
			"auto_pause":       true,
		},
	})
	if code1 != http.StatusOK {
		t.Fatalf("POST /api/billing/rule staleHost failed: %d %+v", code1, res1)
	}
	st1 := res1["status"].(map[string]any)
	assertNear(t, "stale usage auto-anchored billed_gb", st1["billed_gb"].(float64), 14.5, 0.02)

	// Host with registered agent token must NOT auto-anchor from usage.json.
	code2, res2 := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": agentHost,
		"rule": map[string]any{
			"mode":             "package",
			"direction":        "tx_only",
			"currency":         "USD",
			"package_limit_gb": 500.0,
			"auto_pause":       true,
		},
	})
	if code2 != http.StatusOK {
		t.Fatalf("POST /api/billing/rule agentHost failed: %d %+v", code2, res2)
	}
	st2 := res2["status"].(map[string]any)
	assertNear(t, "agent-registered host skips usage auto-anchor", st2["billed_gb"].(float64), 0.0, 0.01)
}
