package httpapi

import (
	"math"
	"math/rand"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestPBT_P15_AtomicBillingAndRolloverConservation(t *testing.T) {
	rng := rand.New(rand.NewSource(2026122915))
	dir := t.TempDir()
	srv := NewServer(dir)
	host := "203.0.113.55"
	now := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)

	_, _, _, err := srv.fleetState.UpsertBillingRuleTransaction(host, core.HostBillingRule{
		Mode:           core.BillingModePrepaid,
		Direction:      core.DirectionTxOnly,
		Currency:       "USD",
		Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1},
		UnitPricePerGB: 1.0,
		FreeTierGB:     0,
		MinBalanceStop: 0,
		BalanceAnchor:  core.BalanceAnchor{Amount: 100.0, CostAtAnchor: 0, SettledCycleID: "2026-11-01T00:00:00Z"},
		AutoPause:      true,
	}, false, now)
	if err != nil {
		t.Fatal(err)
	}

	var seq uint64
	expectedBalance := 100.0
	currentRate := 1.0
	lastSettledID := "2026-11-01T00:00:00Z"
	rates := []float64{0.5, 1.0, 1.5, 2.0}

	for step := 0; step < 60; step++ {
		action := rng.Intn(4)
		switch action {
		case 0: // Heartbeat delta (occasionally stepping 1h across a month boundary)
			seq++
			if rng.Intn(6) == 0 {
				nextMonth := time.Date(now.Year(), now.Month()+1, 1, 0, 30, 0, 0, time.UTC)
				// Seed last_seen right before the boundary so rollover is continuous, not a 31-day gap rebaseline.
				preRes, err := srv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
					Host:   host,
					Source: "agent",
					Seq:    seq,
				}, core.HeartbeatTransactionOptions{
					Now:            nextMonth.Add(-1 * time.Hour),
					EvalBreaker:    true,
					SyncQuotaState: true,
					RecordDaily:    true,
				})
				if err != nil {
					t.Fatalf("step %d pre-rollover heartbeat: %v", step, err)
				}
				if preRes.ClosedCycle != nil {
					lastSettledID = preRes.ClosedCycle.CycleStartAt.UTC().Format(time.RFC3339)
				}
				seq++
				now = nextMonth
			} else {
				now = now.Add(15 * time.Minute)
			}
			txGB := int64(rng.Intn(5) + 1)
			txRes, err := srv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
				Host:         host,
				Source:       "agent",
				Seq:          seq,
				TxDeltaBytes: txGB * core.BytesPerGiB,
			}, core.HeartbeatTransactionOptions{
				Now:            now,
				EvalBreaker:    true,
				SyncQuotaState: true,
				RecordDaily:    true,
			})
			if err != nil {
				t.Fatalf("step %d heartbeat: %v", step, err)
			}
			expectedBalance -= float64(txGB) * currentRate
			if txRes.ClosedCycle != nil {
				lastSettledID = txRes.ClosedCycle.CycleStartAt.UTC().Format(time.RFC3339)
			}
		case 1: // Topup
			amt := float64(rng.Intn(20) + 5)
			rec := doJSONReq(t, srv, http.MethodPost, "/api/billing/topup", nil, map[string]any{
				"host":   host,
				"amount": amt,
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("step %d topup failed: %d %s", step, rec.Code, rec.Body.String())
			}
			expectedBalance += amt
		case 2: // Calibrate balance (must preserve SettledCycleID and exact target balance)
			targetBal := math.Round((50.0+float64(rng.Intn(100)))*100) / 100
			rec := doJSONReq(t, srv, http.MethodPost, "/api/billing/calibrate", nil, map[string]any{
				"host":           host,
				"actual_balance": targetBal,
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("step %d calibrate failed: %d %s", step, rec.Code, rec.Body.String())
			}
			expectedBalance = targetBal
		case 3: // Mid-cycle rate change (must not retroactively reprice or drop SettledCycleID)
			rule, _, err := srv.billing.GetHost(host)
			if err != nil {
				t.Fatal(err)
			}
			nextRate := rates[rng.Intn(len(rates))]
			rule.UnitPricePerGB = nextRate
			currentRate = nextRate
			rec := doJSONReq(t, srv, http.MethodPost, "/api/billing/rule", nil, map[string]any{
				"host": host,
				"rule": rule,
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("step %d rule update failed: %d %s", step, rec.Code, rec.Body.String())
			}
		}

		rule, ok, err := srv.billing.GetHost(host)
		if err != nil || !ok {
			t.Fatalf("step %d get billing: ok=%v err=%v", step, ok, err)
		}
		if rule.BalanceAnchor.SettledCycleID != lastSettledID {
			t.Fatalf("step %d: SettledCycleID lost! got %q want %q", step, rule.BalanceAnchor.SettledCycleID, lastSettledID)
		}
		tel, _, err := srv.telemetry.GetHost(host)
		if err != nil {
			t.Fatal(err)
		}
		curCost := core.ComputePrepaidCycleCost(rule, tel.CycleRxBytes, tel.CycleTxBytes)
		actualRemaining := rule.BalanceAnchor.Amount - (curCost - rule.BalanceAnchor.CostAtAnchor)
		if math.Abs(actualRemaining-expectedBalance) > 1e-3 {
			t.Fatalf("step %d: balance drift! got %.4f want %.4f (anchor=%+v curCost=%.4f)",
				step, actualRemaining, expectedBalance, rule.BalanceAnchor, curCost)
		}
	}

	// Concurrent stress subtest: rollovers racing topup/calibrate/rule must keep
	// SettledCycleID non-empty and never anchor a fresh 0-byte cycle with stale positive cost.
	t.Run("ConcurrentRolloverVsBillingHTTP", func(t *testing.T) {
		cDir := t.TempDir()
		cSrv := NewServer(cDir)
		cHost := "203.0.113.77"
		baseTime := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
		_, _, _, err := cSrv.fleetState.UpsertBillingRuleTransaction(cHost, core.HostBillingRule{
			Mode:           core.BillingModePrepaid,
			Direction:      core.DirectionTxOnly,
			Currency:       "USD",
			Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1},
			UnitPricePerGB: 1.0,
			BalanceAnchor:  core.BalanceAnchor{Amount: 100.0, CostAtAnchor: 0, SettledCycleID: "2026-11-01T00:00:00Z"},
			AutoPause:      true,
		}, false, baseTime)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = cSrv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
			Host: cHost, Source: "agent", Seq: 1, TxDeltaBytes: 10 * core.BytesPerGiB,
		}, core.HeartbeatTransactionOptions{Now: baseTime, EvalBreaker: true, SyncQuotaState: true})

		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			for i := 0; i < 6; i++ {
				rollAt := baseTime.AddDate(0, i+1, 0)
				_, _ = cSrv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
					Host: cHost, Source: "agent", Seq: uint64(2 + i),
				}, core.HeartbeatTransactionOptions{Now: rollAt, EvalBreaker: true, SyncQuotaState: true})
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				_ = doJSONReq(t, cSrv, http.MethodPost, "/api/billing/topup", nil, map[string]any{
					"host": cHost, "amount": 5.0,
				})
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				_ = doJSONReq(t, cSrv, http.MethodPost, "/api/billing/calibrate", nil, map[string]any{
					"host": cHost, "actual_balance": 80.0,
				})
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				r := core.HostBillingRule{
					Mode: core.BillingModePrepaid, Direction: core.DirectionTxOnly,
					Currency: "USD", Cycle: core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1},
					UnitPricePerGB: rates[i%len(rates)], AutoPause: true,
				}
				_ = doJSONReq(t, cSrv, http.MethodPost, "/api/billing/rule", nil, map[string]any{
					"host": cHost, "rule": r,
				})
			}
		}()
		wg.Wait()

		finalRule, ok, err := cSrv.billing.GetHost(cHost)
		if err != nil || !ok {
			t.Fatalf("failed reading final billing rule: ok=%v err=%v", ok, err)
		}
		if finalRule.BalanceAnchor.SettledCycleID == "" {
			t.Fatalf("SettledCycleID was cleared under concurrent rollover stress: %+v", finalRule.BalanceAnchor)
		}
		finalTel, _, err := cSrv.telemetry.GetHost(cHost)
		if err != nil {
			t.Fatal(err)
		}
		curCost := core.ComputePrepaidCycleCost(finalRule, finalTel.CycleRxBytes, finalTel.CycleTxBytes)
		if curCost == 0 && finalRule.BalanceAnchor.CostAtAnchor > 1e-4 {
			t.Fatalf("impossible stale CostAtAnchor %.4f on 0-cost cycle (anchor=%+v)", finalRule.BalanceAnchor.CostAtAnchor, finalRule.BalanceAnchor)
		}
	})
}
