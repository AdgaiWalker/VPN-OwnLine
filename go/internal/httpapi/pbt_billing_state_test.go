package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestCacheIsolationAndExternalInvalidation(t *testing.T) {
	const (
		hostA = "198.51.100.10"
		hostB = "198.51.100.20"
	)
	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "node-a", Host: hostA, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "node-b", Host: hostB, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	tokB, err := s.agentTokens.Issue(hostB, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": hostB,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 10.0},
			"unit_price_per_gb": 0.50,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set rule failed: %d", code)
	}
	if code, _ := postTestHeartbeat(t, s, hostB, tokB, nodeagent.HeartbeatRequest{
		Host: hostB, Seq: 1, TxDeltaBytes: 2 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("heartbeat failed: %d", code)
	}

	fetchSub := func() (int, string, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/"+subToken+"/v2ray", nil)
		req.RemoteAddr = "127.0.0.1:41000"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code, w.Body.String(), w.Header().Get("Subscription-Userinfo")
	}

	code, _, ui0 := fetchSub()
	if code != http.StatusOK || !strings.Contains(ui0, "upload=") {
		t.Fatalf("expected 200 with Subscription-Userinfo, got %d %q", code, ui0)
	}
	s.subCacheMu.RLock()
	tokSnap := s.subTokenCache
	fastKey0 := s.buildSubFastCacheKey("v2ray", "")
	_, hadFast0 := s.subFastCache[fastKey0]
	s.subCacheMu.RUnlock()
	if tokSnap.token != subToken || !hadFast0 {
		t.Fatalf("expected subTokenCache and subFastCache populated: tok=%+v hadFast=%v", tokSnap, hadFast0)
	}

	// Pick unrelated filenames that do not share an FNV-1a shard with watched cache paths.
	watched := []string{
		s.settingsPath, s.caddyfilePath(), s.nodesPath, s.fleetState.Path(),
		s.quotaSettingsPath, s.agentTokens.Path(), s.statusPath,
	}

	checkUnrelated := func(name string, write func(p string) error) {
		t.Helper()
		// Re-warm caches before each unrelated write so a prior shard collision
		// cannot leave a stale key for the next assertion.
		if c, _, _ := fetchSub(); c != http.StatusOK {
			t.Fatalf("cache warm fetch failed before %s: %d", name, c)
		}
		p := filepath.Join(s.dataDir, name)
		fastKeyBefore := s.buildSubFastCacheKey("v2ray", "")
		before := make([]uint64, len(watched))
		for i, wp := range watched {
			before[i] = store.PathEpoch(wp)
		}
		if err := write(p); err != nil {
			t.Fatal(err)
		}
		for i, wp := range watched {
			if store.PathEpoch(wp) != before[i] {
				// 256-shard FNV-1a collision in random temp dir path; skip shard-collision assertion only for this name.
				t.Logf("note: %s collided on epoch shard with %s in temp dir", name, filepath.Base(wp))
				return
			}
		}
		s.subCacheMu.RLock()
		fastKeyNow := s.buildSubFastCacheKey("v2ray", "")
		// Ignore wall-clock :00 minute boundary crossings during write(p).
		fastKeyNow.minuteBucket = fastKeyBefore.minuteBucket
		_, stillFast := s.subFastCache[fastKeyNow]
		tokSame := s.subTokenCache.settingsEpoch == store.PathEpoch(s.settingsPath) &&
			s.subTokenCache.caddyEpoch == store.PathEpoch(s.caddyfilePath()) &&
			s.subTokenCache.settingsMeta == store.StatMeta(s.settingsPath) &&
			s.subTokenCache.caddyMeta == store.StatMeta(s.caddyfilePath())
		s.subCacheMu.RUnlock()
		if !tokSame {
			t.Fatalf("unrelated write to %s busted subTokenCache", name)
		}
		if fastKeyNow != fastKeyBefore || !stillFast {
			t.Fatalf("unrelated write to %s busted subFastCache", name)
		}
	}

	checkUnrelated("feedback.jsonl", func(p string) error {
		return store.AtomicWriteFile(p, []byte(`{"id":"1","msg":"hello"}`+"\n"), 0o600)
	})
	checkUnrelated("alert_state.json", func(p string) error {
		return store.DumpJSON(p, map[string]any{"last_alert": "none"})
	})

	// Heartbeat updates fleet_state.json (and token last_used_at), which must NOT mutate subTokenCache files.
	tokEpochBefore := store.PathEpoch(s.settingsPath)
	caddyEpochBefore := store.PathEpoch(s.caddyfilePath())
	tokMetaBefore := store.StatMeta(s.settingsPath)
	caddyMetaBefore := store.StatMeta(s.caddyfilePath())
	if hbCode, _ := postTestHeartbeat(t, s, hostB, tokB, nodeagent.HeartbeatRequest{
		Host: hostB, Seq: 2, TxDeltaBytes: core.BytesPerGiB, SingBoxActive: true,
	}); hbCode != http.StatusOK {
		t.Fatalf("heartbeat 2 failed: %d", hbCode)
	}
	if store.StatMeta(s.settingsPath) != tokMetaBefore || store.StatMeta(s.caddyfilePath()) != caddyMetaBefore {
		t.Fatal("agent heartbeat must not modify settings.json or Caddyfile")
	}
	if store.PathEpoch(s.settingsPath) != tokEpochBefore || store.PathEpoch(s.caddyfilePath()) != caddyEpochBefore {
		t.Logf("note: heartbeat path collided on 256-shard epoch bucket with settings.json/Caddyfile in temp dir")
	}

	// External edit to fleet_state.json (billing rule) MUST invalidate subFastCache immediately (I16-A).
	fsDoc, err := s.fleetState.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	hbEntry := fsDoc.Hosts[hostB]
	rb := *hbEntry.Billing
	rb.BalanceAnchor.Amount = 25.0
	hbEntry.Billing = &rb
	fsDoc.Hosts[hostB] = hbEntry
	rawB, _ := json.Marshal(fsDoc)
	if err := os.WriteFile(s.fleetState.Path(), rawB, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, uiBilling := fetchSub()
	if code != http.StatusOK || uiBilling == ui0 {
		t.Fatalf("external fleet_state.json billing edit must invalidate subFastCache: before=%q after=%q", ui0, uiBilling)
	}

	// External edit to fleet_state.json (telemetry) MUST invalidate subFastCache immediately (I16-A).
	tb := *hbEntry.Telemetry
	tb.CycleTxBytes = 10 * core.BytesPerGiB
	hbEntry.Telemetry = &tb
	fsDoc.Hosts[hostB] = hbEntry
	rawT, _ := json.Marshal(fsDoc)
	if err := os.WriteFile(s.fleetState.Path(), rawT, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, uiTel := fetchSub()
	if code != http.StatusOK || uiTel == uiBilling || !strings.Contains(uiTel, fmt.Sprintf("download=%d", 0)) {
		t.Fatalf("external fleet_state.json telemetry edit must invalidate subFastCache: before=%q after=%q", uiBilling, uiTel)
	}
	if !strings.Contains(uiTel, fmt.Sprintf("upload=%d;", 10*core.BytesPerGiB)) {
		t.Fatalf("expected updated upload bytes after external fleet_state.json telemetry edit, got %q", uiTel)
	}
}

func TestPBTBillingStateMachine(t *testing.T) {
	// I10: After $500 prior spend + low-balance trip, a $20 topup via POST /api/billing/topup
	// immediately unpauses host, removes it from quota_state.json, and clears stale probe failure
	// without touching other hosts' stopped_ips.
	t.Run("I10_topup_liveness_and_isolation", func(t *testing.T) {
		const (
			hostA = "198.51.100.11"
			hostB = "198.51.100.22"
		)
		s, subToken := newBillingTestServer(t, []core.Node{
			{
				Name: "node-a", Host: hostA, Port: 443, Role: "exit", Type: "vless",
				UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
				ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			},
			{
				Name: "node-b", Host: hostB, Port: 443, Role: "exit", Type: "vless",
				UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
				ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			},
		})
		tokA, _ := s.agentTokens.Issue(hostA, time.Now().UTC())
		if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
			"host": hostA,
			"rule": map[string]any{
				"mode":              "prepaid",
				"direction":         "tx_only",
				"currency":          "USD",
				"balance_anchor":    map[string]any{"amount": 500.50},
				"unit_price_per_gb": 1.0,
				"min_balance_stop":  1.0,
				"warn_pct":          80.0,
				"trip_pct":          95.0,
				"auto_pause":        true,
			},
		}); code != http.StatusOK {
			t.Fatalf("set rule failed: %d", code)
		}
		// Seed hostB as stopped in fleet_state.json quota_state so we verify isolation.
		if _, err := s.fleetState.UpdateQuotaState(func(qs *core.FleetQuotaState) error {
			qs.Stopped = []string{hostB}
			qs.Reasons = map[string]string{hostB: "manual_pause"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// Spend 500 GiB -> $500 cycle cost -> remaining $0.50 <= $1.00 -> tripped!
		code, hb := postTestHeartbeat(t, s, hostA, tokA, nodeagent.HeartbeatRequest{
			Host: hostA, Seq: 1, TxDeltaBytes: 500 * core.BytesPerGiB, SingBoxActive: true,
		})
		if code != http.StatusOK || hb.DesiredService != nodeagent.ServiceStatePaused {
			t.Fatalf("expected hostA tripped after $500 spend, got %d %+v", code, hb)
		}
		// Record stale probe failure while hostA is paused.
		if err := store.DumpJSON(s.statusPath, map[string]any{
			"_ts":    time.Now().UTC().Format(time.RFC3339),
			"node-a": map[string]any{"ok": false, "reason": "port"},
		}); err != nil {
			t.Fatal(err)
		}
		// Topup $20 via HTTP API.
		tCode, tResp := doTestJSON(t, s, http.MethodPost, "/api/billing/topup", map[string]any{
			"host": hostA, "amount": 20.0, "note": "I10 recovery",
		})
		if tCode != http.StatusOK {
			t.Fatalf("topup failed: %d %+v", tCode, tResp)
		}
		st := tResp["status"].(map[string]any)
		if st["should_pause"] != false || st["state"] != "ok" {
			t.Fatalf("I10 VIOLATION: $20 topup after $500 spend must unpause immediately, got %+v", st)
		}
		assertNear(t, "I10 remaining_balance", st["remaining_balance"].(float64), 20.50, 0.0001)
		qs, _ := s.fleetState.GetQuotaState()
		if len(qs.Stopped) != 1 || qs.Stopped[0] != hostB || qs.Reasons[hostB] != "manual_pause" {
			t.Fatalf("quota_state isolation violated: %+v", qs)
		}
		statusMap, _ := store.LoadJSON(s.statusPath, map[string]any{})
		if _, staleStillThere := statusMap["node-a"]; staleStillThere {
			t.Fatalf("stale probe failure for node-a was not cleared: %+v", statusMap)
		}
		subCode, subBody := fetchTestSubV2Ray(t, s, subToken)
		if subCode != http.StatusOK || !strings.Contains(subBody, hostA) || strings.Contains(subBody, hostB) {
			t.Fatalf("subscription mismatch after I10 recovery (%d):\n%s", subCode, subBody)
		}
	})

	// I11: Simulated crash after telemetry.json rollover before billing.json settlement
	// replays cleanly on next heartbeat AND on GET /api/billing with zero double deduction.
	t.Run("I11_crash_atomic_settlement_replay", func(t *testing.T) {
		for _, replayVia := range []string{"heartbeat", "billing_api"} {
			t.Run(replayVia, func(t *testing.T) {
				const host = "198.51.100.33"
				s, _ := newBillingTestServer(t, []core.Node{
					{
						Name: "rollover-host", Host: host, Port: 443, Role: "exit", Type: "vless",
						UUID: "33333333-3333-4333-8333-333333333333", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
						ShortID: "55667788", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
					},
				})
				tok, _ := s.agentTokens.Issue(host, time.Now().UTC())
				nov := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
				dec := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
				rule := core.HostBillingRule{
					Mode:           core.BillingModePrepaid,
					Direction:      core.DirectionTxOnly,
					Currency:       "USD",
					Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
					BalanceAnchor:  core.BalanceAnchor{Amount: 20.0, CostAtAnchor: 2.0},
					UnitPricePerGB: 1.0,
					MinBalanceStop: 1.0,
					AutoPause:      true,
				}
				if _, _, _, err := s.fleetState.UpsertBillingRuleTransaction(host, rule, false, nov); err != nil {
					t.Fatal(err)
				}
				// Seed cycle 2026-11 with 5 GiB TX ($5 total, $3 unsettled since CostAtAnchor=$2).
				if _, err := s.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
					Host: host, Source: "agent", Seq: 1, TxDeltaBytes: 5 * core.BytesPerGiB, SingBoxActive: true,
				}, core.HeartbeatTransactionOptions{Now: nov}); err != nil {
					t.Fatal(err)
				}
				// Simulate crash right after telemetry rolled over to 2026-12 (set PendingSettlement explicitly).
				if _, err := s.fleetState.Update(func(doc *core.FleetStateDoc) error {
					entry := doc.Hosts[host]
					if entry.Telemetry == nil {
						entry.Telemetry = &core.HostTelemetry{Host: host}
					}
					tCopy := *entry.Telemetry
					decUTC := dec.UTC()
					tCopy.CycleStartAt = &decUTC
					tCopy.CycleRxBytes = 0
					tCopy.CycleTxBytes = 0
					tCopy.LastSeq = 2
					tCopy.PendingSettlement = &core.PendingCycleSettlement{CycleID: "2026-11-01T00:00:00Z", ClosedCycleCost: 5.0}
					entry.Telemetry = &tCopy
					doc.Hosts[host] = entry
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				telMid, _, _ := s.fleetState.GetTelemetryHost(host)
				if telMid.PendingSettlement == nil {
					t.Fatal("expected PendingSettlement persisted after rollover")
				}

				if replayVia == "heartbeat" {
					if code, _ := postTestHeartbeat(t, s, host, tok, nodeagent.HeartbeatRequest{
						Host: host, Seq: 2, SingBoxActive: true,
					}); code != http.StatusOK {
						t.Fatalf("replay heartbeat failed: %d", code)
					}
					// Send another heartbeat to verify zero double deduction.
					if code, _ := postTestHeartbeat(t, s, host, tok, nodeagent.HeartbeatRequest{
						Host: host, Seq: 3, SingBoxActive: true,
					}); code != http.StatusOK {
						t.Fatalf("second heartbeat failed: %d", code)
					}
				} else {
					if code, _ := doTestJSON(t, s, http.MethodGet, "/api/billing", nil); code != http.StatusOK {
						t.Fatalf("GET /api/billing replay failed: %d", code)
					}
					if code, _ := doTestJSON(t, s, http.MethodGet, "/api/billing", nil); code != http.StatusOK {
						t.Fatalf("second GET /api/billing failed: %d", code)
					}
				}
				afterRule, _, _ := s.fleetState.GetBillingHost(host)
				afterTel, _, _ := s.fleetState.GetTelemetryHost(host)
				if afterTel.PendingSettlement != nil {
					t.Fatalf("PendingSettlement must be cleared after replay, got %+v", afterTel.PendingSettlement)
				}
				// Expected: 20.0 - (5.0 - 2.0) = 17.0, CostAtAnchor = 0.0.
				assertNear(t, "settled BalanceAnchor.Amount", afterRule.BalanceAnchor.Amount, 17.0, 0.0001)
				assertNear(t, "settled BalanceAnchor.CostAtAnchor", afterRule.BalanceAnchor.CostAtAnchor, 0.0, 0.0001)
			})
		}
	})

	// I13: Live agent continues authenticating with old token during 15m grace window
	// after attach-agent issues a new token.
	t.Run("I13_agent_token_grace_rotation", func(t *testing.T) {
		const host = "198.51.100.44"
		s, _ := newBillingTestServer(t, []core.Node{
			{
				Name: "live-remote", Host: host, Port: 443, Role: "exit", Type: "vless",
				UUID: "44444444-4444-4444-8444-444444444444", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
				ShortID: "99aabbcc", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			},
		})
		oldTok, err := s.agentTokens.Issue(host, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		code, resp := doTestJSON(t, s, http.MethodPost, "/api/node/attach-agent", map[string]any{
			"name":        "live-remote",
			"issue_token": true,
		})
		if code != http.StatusOK {
			t.Fatalf("attach-agent failed: %d %+v", code, resp)
		}
		newTok, _ := resp["agent_token"].(string)
		if len(newTok) != 64 || newTok == oldTok {
			t.Fatalf("expected rotated distinct agent_token, got len=%d", len(newTok))
		}
		// Simulate attach script failing before updating remote agent: old token MUST keep working!
		if hbCode, _ := postTestHeartbeat(t, s, host, oldTok, nodeagent.HeartbeatRequest{
			Host: host, Seq: 1, SingBoxActive: true,
		}); hbCode != http.StatusOK {
			t.Fatalf("I13 VIOLATION: old agent token rejected during grace window: %d", hbCode)
		}
		// New token also works.
		if hbCode, _ := postTestHeartbeat(t, s, host, newTok, nodeagent.HeartbeatRequest{
			Host: host, Seq: 2, SingBoxActive: true,
		}); hbCode != http.StatusOK {
			t.Fatalf("new agent token rejected: %d", hbCode)
		}
	})

	// I17: joinTokenStore and attachTokenStore remain bounded <= 256 under 500 creations.
	t.Run("I17_bounded_token_stores", func(t *testing.T) {
		j := newJoinTokenStore()
		a := newAttachTokenStore()
		for i := 0; i < 500; i++ {
			j.Create(fmt.Sprintf("n-%d", i), "exit", 443, nil, 900)
			a.Create("/tmp/dir", fmt.Sprintf("n-%d", i), "198.51.100.1", 900)
			if len(j.tokens) > maxPendingTokens {
				t.Fatalf("joinTokenStore exceeded cap %d at iter %d: %d", maxPendingTokens, i, len(j.tokens))
			}
			if len(a.tokens) > maxPendingTokens {
				t.Fatalf("attachTokenStore exceeded cap %d at iter %d: %d", maxPendingTokens, i, len(a.tokens))
			}
		}
		if len(j.tokens) != maxPendingTokens || len(a.tokens) != maxPendingTokens {
			t.Fatalf("expected steady size %d, got join=%d attach=%d", maxPendingTokens, len(j.tokens), len(a.tokens))
		}
	})

	// Seeded deterministic state-machine PBT covering interleaved operations across
	// Heartbeat, Topup, Calibrate, RuleRateChange, ProbeFail, CycleRolloverCrashReplay, SubFetch.
	t.Run("seeded_state_machine_fuzz", func(t *testing.T) {
		const (
			hostA = "198.51.100.71"
			hostB = "198.51.100.72"
		)
		rng := rand.New(rand.NewSource(20261226))
		s, subToken := newBillingTestServer(t, []core.Node{
			{
				Name: "pbt-a", Host: hostA, Port: 443, Role: "exit", Type: "vless",
				UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
				ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			},
			{
				Name: "pbt-b", Host: hostB, Port: 443, Role: "exit", Type: "vless",
				UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
				ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			},
		})
		s.agentRL = newRateLimiter(1000, 60*time.Second)
		s.publicRL = newRateLimiter(1000, 60*time.Second)
		tokA, _ := s.agentTokens.Issue(hostA, time.Now().UTC())
		// HostA has explicit package rule + fresh cloud usage (tests I16-B consistency).
		if code, _ := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
			"host": hostA,
			"rule": map[string]any{
				"mode":              "prepaid",
				"direction":         "tx_only",
				"currency":          "USD",
				"cycle":             map[string]any{"mode": "monthly", "reset_day": 1, "timezone": "UTC"},
				"balance_anchor":    map[string]any{"amount": 25.0},
				"unit_price_per_gb": 0.50,
				"min_balance_stop":  1.0,
				"auto_pause":        true,
			},
		}); code != http.StatusOK {
			t.Fatalf("init rule hostA failed: %d", code)
		}
		// HostB has NO explicit billing rule, only fresh cloud usage.
		if err := s.fleetState.SetCloudUsage(map[string]any{
			"_ts": time.Now().UTC().Format(time.RFC3339),
			hostA: map[string]any{"used": 88.0, "total": 100.0, "source": "tencent_api"},
			hostB: map[string]any{"used": 12.0, "total": 100.0, "source": "tencent_api"},
		}); err != nil {
			t.Fatal(err)
		}

		var seq uint64
		for step := 0; step < 80; step++ {
			switch rng.Intn(7) {
			case 0: // Heartbeat
				seq++
				tx := int64(rng.Intn(4)+1) * core.BytesPerGiB / 2
				rx := int64(rng.Intn(4)) * core.BytesPerGiB / 4
				if code, _ := postTestHeartbeat(t, s, hostA, tokA, nodeagent.HeartbeatRequest{
					Host: hostA, Seq: seq, RxDeltaBytes: rx, TxDeltaBytes: tx, SingBoxActive: true,
				}); code != http.StatusOK {
					t.Fatalf("step %d heartbeat failed: %d", step, code)
				}
			case 1: // Topup
				amt := float64(rng.Intn(15) + 5)
				beforeRule, _, _ := s.fleetState.GetBillingHost(hostA)
				beforeTel, _, _ := s.fleetState.GetTelemetryHost(hostA)
				beforeBal := beforeRule.BalanceAnchor.Amount - (core.ComputePrepaidCycleCost(beforeRule, beforeTel.CycleRxBytes, beforeTel.CycleTxBytes) - beforeRule.BalanceAnchor.CostAtAnchor)
				code, resp := doTestJSON(t, s, http.MethodPost, "/api/billing/topup", map[string]any{
					"host": hostA, "amount": amt, "note": fmt.Sprintf("pbt-%d", step),
				})
				if code != http.StatusOK {
					t.Fatalf("step %d topup failed: %d %+v", step, code, resp)
				}
				gotBal := resp["status"].(map[string]any)["remaining_balance"].(float64)
				if math.Abs(gotBal-(beforeBal+amt)) > 0.01 {
					t.Fatalf("step %d topup balance drift: before=%.4f amt=%.2f got=%.4f", step, beforeBal, amt, gotBal)
				}
			case 2: // Calibrate
				target := float64(rng.Intn(10) + 1)
				if code, resp := doTestJSON(t, s, http.MethodPost, "/api/billing/calibrate", map[string]any{
					"host": hostA, "target_tx_gb": target, "note": fmt.Sprintf("cal-%d", step),
				}); code != http.StatusOK {
					t.Fatalf("step %d calibrate failed: %d %+v", step, code, resp)
				}
			case 3: // RuleRateChange (I14-B: remaining balance must be preserved)
				beforeRule, _, _ := s.fleetState.GetBillingHost(hostA)
				beforeTel, _, _ := s.fleetState.GetTelemetryHost(hostA)
				beforeCost := core.ComputePrepaidCycleCost(beforeRule, beforeTel.CycleRxBytes, beforeTel.CycleTxBytes)
				beforeRem := beforeRule.BalanceAnchor.Amount - (beforeCost - beforeRule.BalanceAnchor.CostAtAnchor)
				newRate := float64(rng.Intn(10)+1) * 0.10
				dirs := []string{"tx_only", "rx_plus_tx", "max_rx_tx"}
				code, resp := doTestJSON(t, s, http.MethodPost, "/api/billing/rule", map[string]any{
					"host": hostA,
					"rule": map[string]any{
						"mode":              "prepaid",
						"direction":         dirs[rng.Intn(len(dirs))],
						"currency":          "USD",
						"cycle":             map[string]any{"mode": "monthly", "reset_day": 1, "timezone": "UTC"},
						"balance_anchor":    map[string]any{"amount": beforeRule.BalanceAnchor.Amount},
						"unit_price_per_gb": newRate,
						"min_balance_stop":  1.0,
						"auto_pause":        true,
					},
				})
				if code != http.StatusOK {
					t.Fatalf("step %d rule change failed: %d %+v", step, code, resp)
				}
				afterRem := resp["status"].(map[string]any)["remaining_balance"].(float64)
				if math.Abs(afterRem-beforeRem) > 0.01 {
					t.Fatalf("step %d I14-B VIOLATION: rate change repriced prior usage: before=%.4f after=%.4f", step, beforeRem, afterRem)
				}
			case 4: // ProbeFail
				_ = store.DumpJSON(s.statusPath, map[string]any{
					"_ts":   time.Now().UTC().Format(time.RFC3339),
					"pbt-a": map[string]any{"ok": false, "reason": "port"},
				})
			case 5: // CycleRolloverCrashReplay
				curRule, _, _ := s.fleetState.GetBillingHost(hostA)
				curTel, _, _ := s.fleetState.GetTelemetryHost(hostA)
				if curTel.PendingSettlement == nil {
					cycleID := fmt.Sprintf("2026-%02d-01T00:00:00Z", (step%12)+1)
					ps := &core.PendingCycleSettlement{CycleID: cycleID, ClosedCycleCost: 1.25}
					_, _ = s.fleetState.Update(func(doc *core.FleetStateDoc) error {
						entry := doc.Hosts[hostA]
						if entry.Telemetry != nil {
							telCopy := *entry.Telemetry
							telCopy.PendingSettlement = ps
							entry.Telemetry = &telCopy
							doc.Hosts[hostA] = entry
						}
						return nil
					})
					beforeAmt := curRule.BalanceAnchor.Amount
					beforeCostAt := curRule.BalanceAnchor.CostAtAnchor
					if code, _ := doTestJSON(t, s, http.MethodGet, "/api/billing", nil); code != http.StatusOK {
						t.Fatalf("step %d replay billing failed: %d", step, code)
					}
					afterRule, _, _ := s.fleetState.GetBillingHost(hostA)
					wantAmt := math.Round((beforeAmt-(1.25-beforeCostAt))*10000) / 10000
					if math.Abs(afterRule.BalanceAnchor.Amount-wantAmt) > 0.001 {
						t.Fatalf("step %d rollover settlement mismatch: got=%.4f want=%.4f", step, afterRule.BalanceAnchor.Amount, wantAmt)
					}
				}
			case 6: // SubFetch + I16-B cross-endpoint consistency check
				subCode, _ := fetchTestSubV2Ray(t, s, subToken)
				if subCode != http.StatusOK && subCode != http.StatusServiceUnavailable {
					t.Fatalf("step %d unexpected sub status: %d", step, subCode)
				}
				_, bill := doTestJSON(t, s, http.MethodGet, "/api/billing", nil)
				_, qg := doTestJSON(t, s, http.MethodGet, "/api/quota/guard", nil)
				_, tr := doTestJSON(t, s, http.MethodGet, "/api/traffic/stats", nil)
				bA := bill["hosts"].(map[string]any)[hostA].(map[string]any)["status"].(map[string]any)
				qA := findGuardByIP(t, qg, hostA)
				tA := tr["nodes"].(map[string]any)[hostA].(map[string]any)
				if math.Abs(bA["billed_gb"].(float64)-qA["used_gb"].(float64)) > 0.02 ||
					math.Abs(bA["billed_gb"].(float64)-tA["used_gb"].(float64)) > 0.02 {
					t.Fatalf("step %d I16-B hostA mismatch: billing=%v guard=%v traffic=%v", step, bA["billed_gb"], qA["used_gb"], tA["used_gb"])
				}
				bB := bill["hosts"].(map[string]any)[hostB].(map[string]any)["status"].(map[string]any)
				qB := findGuardByIP(t, qg, hostB)
				tB := tr["nodes"].(map[string]any)[hostB].(map[string]any)
				if bB["billed_gb"].(float64) != 12.0 || qB["used_gb"].(float64) != 12.0 || tB["used_gb"].(float64) != 12.0 {
					t.Fatalf("step %d I16-B hostB cloud fallback mismatch: billing=%v guard=%v traffic=%v", step, bB["billed_gb"], qB["used_gb"], tB["used_gb"])
				}
			}
		}
	})
	// Also verify Task 6: remote node kernel upgrade returns HTTP 400 instead of broken empty-fingerprint SSH dial.
	t.Run("remote_kernel_upgrade_rejected_400", func(t *testing.T) {
		s, _ := newBillingTestServer(t, nil)
		code, resp := doTestJSON(t, s, http.MethodPost, "/api/system/upgrade-kernel", map[string]any{
			"component": "sing-box",
			"node":      "some-remote",
		})
		if code != http.StatusBadRequest || !strings.Contains(resp["error"].(string), "host-pinned SSH") {
			t.Fatalf("expected 400 host-pinned SSH message, got %d %+v", code, resp)
		}
	})
}

func BenchmarkBootstrap100Hosts(b *testing.B) {
	dir := b.TempDir()
	s := NewServer(dir)
	if _, err := s.settings.SetDomain("panel.example.invalid"); err != nil {
		b.Fatal(err)
	}
	if _, err := s.settings.SetSubToken("0123456789abcdef0123456789abcdef"); err != nil {
		b.Fatal(err)
	}
	nodes := make([]core.Node, 0, 100)
	now := time.Now().UTC()
	usage := map[string]any{"_ts": now.Format(time.RFC3339)}
	for i := 0; i < 100; i++ {
		host := fmt.Sprintf("198.51.100.%d", i+1)
		nodes = append(nodes, core.Node{
			Name: fmt.Sprintf("node-%03d", i), Host: host, Port: 443, Role: "exit", Type: "vless",
			UUID: fmt.Sprintf("11111111-1111-4111-8111-%012d", i), PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		})
		usage[host] = map[string]any{"used": float64(i), "total": 1000.0, "source": "tencent_api"}
		if _, err := s.agentTokens.Issue(host, now); err != nil {
			b.Fatal(err)
		}
		if _, _, _, err := s.fleetState.UpsertBillingRuleTransaction(host, core.HostBillingRule{
			Mode: core.BillingModePrepaid, Direction: core.DirectionTxOnly, Currency: "USD",
			Cycle:         core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
			BalanceAnchor: core.BalanceAnchor{Amount: 50.0}, UnitPricePerGB: 0.10, MinBalanceStop: 1.0, AutoPause: true,
		}, false, now); err != nil {
			b.Fatal(err)
		}
		if _, err := s.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
			Host: host, Source: "agent", Seq: 1, TxDeltaBytes: int64(i+1) * core.BytesPerGiB, SingBoxActive: true,
		}, core.HeartbeatTransactionOptions{Now: now}); err != nil {
			b.Fatal(err)
		}
	}
	if err := s.nodes.AddBatch(nodes); err != nil {
		b.Fatal(err)
	}
	if err := s.fleetState.SetCloudUsage(usage); err != nil {
		b.Fatal(err)
	}

	b.Run("cache_hit", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/api/bootstrap", nil)
		req.Host = "panel.example.invalid"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("warmup failed: %d", w.Code)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				b.Fatalf("unexpected status: %d", w.Code)
			}
		}
	})

	b.Run("cache_miss_single_snapshot", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/api/bootstrap", nil)
		req.Host = "panel.example.invalid"
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			s.bootstrapCacheMu.Lock()
			clear(s.bootstrapCache)
			s.bootstrapCacheMu.Unlock()
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				b.Fatalf("unexpected status: %d", w.Code)
			}
		}
	})
}

func BenchmarkSubFastCacheWithUnrelatedWrites(b *testing.B) {
	dir := b.TempDir()
	s := NewServer(dir)
	s.publicRL = newRateLimiter(1_000_000, 60*time.Second)
	const subTok = "0123456789abcdef0123456789abcdef"
	if _, err := s.settings.SetSubToken(subTok); err != nil {
		b.Fatal(err)
	}
	if err := s.nodes.Add(core.Node{
		Name: "bench-node", Host: "198.51.100.1", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
		ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		b.Fatal(err)
	}
	feedbackPath := filepath.Join(dir, "feedback.jsonl")
	req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/"+subTok+"/v2ray", nil)
	req.RemoteAddr = "127.0.0.1:41000"
	warm := httptest.NewRecorder()
	s.ServeHTTP(warm, req)
	if warm.Code != http.StatusOK {
		b.Fatalf("warmup failed: %d", warm.Code)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := store.AtomicWriteFile(feedbackPath, bytes.Repeat([]byte("a"), 32), 0o600); err != nil {
			b.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("unexpected status: %d", w.Code)
		}
	}
}
