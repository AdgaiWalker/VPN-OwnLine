package httpapi

import (
	"math"
	"math/rand"
	"net/http"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func runP15Conservation(t *testing.T, tzName string) {
	t.Helper()
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		t.Fatalf("load timezone %q: %v", tzName, err)
	}
	rng := rand.New(rand.NewSource(2026122915))
	dir := t.TempDir()
	srv := NewServer(dir)
	host := "203.0.113.55"
	now := time.Date(2026, 12, 31, 23, 40, 0, 0, loc)

	_, _, _, err = srv.fleetState.UpsertBillingRuleTransaction(host, core.HostBillingRule{
		Mode:           core.BillingModePrepaid,
		Direction:      core.DirectionTxOnly,
		Currency:       "USD",
		Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: tzName},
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
		case 0: // Heartbeat delta (occasionally stepping 2m < CrossCycleGapLimit across a month boundary)
			seq++
			if rng.Intn(6) == 0 {
				nowInLoc := now.In(loc)
				nextMonth := time.Date(nowInLoc.Year(), nowInLoc.Month()+1, 1, 0, 1, 0, 0, loc)
				// Seed last_seen 2m before the boundary (< CrossCycleGapLimit=5m) so rollover is continuous.
				preRes, err := srv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
					Host:   host,
					Source: "agent",
					Seq:    seq,
				}, core.HeartbeatTransactionOptions{
					Now:            nextMonth.Add(-2 * time.Minute),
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
				now = now.Add(2 * time.Minute)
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
			rule, _, err := srv.fleetState.GetBillingHost(host)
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

		rule, ok, err := srv.fleetState.GetBillingHost(host)
		if err != nil || !ok {
			t.Fatalf("step %d get billing: ok=%v err=%v", step, ok, err)
		}
		if rule.BalanceAnchor.SettledCycleID != lastSettledID {
			t.Fatalf("step %d: SettledCycleID lost! got %q want %q", step, rule.BalanceAnchor.SettledCycleID, lastSettledID)
		}
		tel, _, err := srv.fleetState.GetTelemetryHost(host)
		if err != nil {
			t.Fatal(err)
		}
		curCost := core.ComputePrepaidCycleCost(rule, tel.CycleRxBytes, tel.CycleTxBytes)
		actualRemaining := rule.BalanceAnchor.Amount - (curCost - rule.BalanceAnchor.CostAtAnchor)
		if math.Abs(actualRemaining-expectedBalance) > 1e-3 {
			t.Fatalf("step %d (%s): balance drift! got %.4f want %.4f (anchor=%+v curCost=%.4f)",
				step, tzName, actualRemaining, expectedBalance, rule.BalanceAnchor, curCost)
		}
	}
}

func TestPBT_P15_AtomicBillingAndRolloverConservation(t *testing.T) {
	rates := []float64{0.5, 1.0, 1.5, 2.0}
	for _, tzName := range []string{"UTC", "Asia/Shanghai", "America/Los_Angeles"} {
		t.Run(tzName, func(t *testing.T) {
			runP15Conservation(t, tzName)
		})
	}

	// Verify the stale-gap (> CrossCycleGapLimit) rebaseline branch explicitly:
	// crossing a month boundary after a 1h gap closes the old cycle, does NOT
	// overcharge stale gap bytes into the new cycle, and keeps subsequent deltas exact.
	t.Run("StaleGapRolloverRebaselineDoesNotOvercharge", func(t *testing.T) {
		dir := t.TempDir()
		srv := NewServer(dir)
		host := "203.0.113.66"
		beforeBoundary := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
		afterGap := time.Date(2027, 1, 1, 0, 30, 0, 0, time.UTC) // 1h > CrossCycleGapLimit (5m)

		_, _, _, err := srv.fleetState.UpsertBillingRuleTransaction(host, core.HostBillingRule{
			Mode:           core.BillingModePrepaid,
			Direction:      core.DirectionTxOnly,
			Currency:       "USD",
			Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
			UnitPricePerGB: 0.5,
			BalanceAnchor:  core.BalanceAnchor{Amount: 100.0, CostAtAnchor: 0, SettledCycleID: "2026-11-01T00:00:00Z"},
			AutoPause:      true,
		}, false, beforeBoundary)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := srv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
			Host: host, Source: "agent", Seq: 1, TxDeltaBytes: 4 * core.BytesPerGiB,
		}, core.HeartbeatTransactionOptions{Now: beforeBoundary, EvalBreaker: true, SyncQuotaState: true}); err != nil {
			t.Fatal(err)
		}
		rollRes, err := srv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
			Host: host, Source: "agent", Seq: 2, TxDeltaBytes: 1 * core.BytesPerGiB,
		}, core.HeartbeatTransactionOptions{Now: afterGap, EvalBreaker: true, SyncQuotaState: true})
		if err != nil {
			t.Fatal(err)
		}
		if rollRes.ClosedCycle == nil {
			t.Fatal("expected ClosedCycle across month boundary after stale gap")
		}
		expectedSettled := rollRes.ClosedCycle.CycleStartAt.UTC().Format(time.RFC3339)
		rule, ok, err := srv.fleetState.GetBillingHost(host)
		if err != nil || !ok {
			t.Fatalf("get billing: ok=%v err=%v", ok, err)
		}
		if rule.BalanceAnchor.SettledCycleID != expectedSettled {
			t.Fatalf("SettledCycleID mismatch: got %q want %q", rule.BalanceAnchor.SettledCycleID, expectedSettled)
		}
		tel, _, err := srv.fleetState.GetTelemetryHost(host)
		if err != nil {
			t.Fatal(err)
		}
		if tel.CycleTxBytes != 0 {
			t.Fatalf("expected stale-gap delta rebaselined to 0 in new cycle, got %d", tel.CycleTxBytes)
		}
		curCost := core.ComputePrepaidCycleCost(rule, tel.CycleRxBytes, tel.CycleTxBytes)
		actualAfterGap := rule.BalanceAnchor.Amount - (curCost - rule.BalanceAnchor.CostAtAnchor)
		if math.Abs(actualAfterGap-98.0) > 1e-3 {
			t.Fatalf("expected balance 98.0000 (4GB * 0.5 deducted, 1GB stale gap skipped), got %.4f", actualAfterGap)
		}
		// Subsequent continuous delta (2m < 5m) must deduct accurately.
		if _, err := srv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
			Host: host, Source: "agent", Seq: 3, TxDeltaBytes: 2 * core.BytesPerGiB,
		}, core.HeartbeatTransactionOptions{Now: afterGap.Add(2 * time.Minute), EvalBreaker: true, SyncQuotaState: true}); err != nil {
			t.Fatal(err)
		}
		rule, _, _ = srv.fleetState.GetBillingHost(host)
		tel, _, _ = srv.fleetState.GetTelemetryHost(host)
		curCost = core.ComputePrepaidCycleCost(rule, tel.CycleRxBytes, tel.CycleTxBytes)
		actualFinal := rule.BalanceAnchor.Amount - (curCost - rule.BalanceAnchor.CostAtAnchor)
		if math.Abs(actualFinal-97.0) > 1e-3 {
			t.Fatalf("expected final balance 97.0000, got %.4f", actualFinal)
		}
	})

	// Concurrent stress subtest: rollovers racing topup/calibrate/rule must keep
	// SettledCycleID non-empty and never anchor a fresh 0-byte cycle with stale positive cost.
	t.Run("ConcurrentRolloverVsBillingHTTP", func(t *testing.T) {
		cDir := t.TempDir()
		cSrv := NewServer(cDir)
		cHost := "203.0.113.77"
		baseTime := time.Date(2026, 12, 31, 23, 58, 0, 0, time.UTC)
		_, _, _, err := cSrv.fleetState.UpsertBillingRuleTransaction(cHost, core.HostBillingRule{
			Mode:           core.BillingModePrepaid,
			Direction:      core.DirectionTxOnly,
			Currency:       "USD",
			Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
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
					Host: cHost, Source: "agent", Seq: uint64(2 + i*2),
				}, core.HeartbeatTransactionOptions{Now: rollAt.Add(-1 * time.Minute), EvalBreaker: true, SyncQuotaState: true})
				_, _ = cSrv.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
					Host: cHost, Source: "agent", Seq: uint64(3 + i*2),
				}, core.HeartbeatTransactionOptions{Now: rollAt.Add(1 * time.Minute), EvalBreaker: true, SyncQuotaState: true})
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
					Currency: "USD", Cycle: core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
					UnitPricePerGB: rates[i%len(rates)], AutoPause: true,
				}
				_ = doJSONReq(t, cSrv, http.MethodPost, "/api/billing/rule", nil, map[string]any{
					"host": cHost, "rule": r,
				})
			}
		}()
		wg.Wait()

		finalRule, ok, err := cSrv.fleetState.GetBillingHost(cHost)
		if err != nil || !ok {
			t.Fatalf("failed reading final billing rule: ok=%v err=%v", ok, err)
		}
		if finalRule.BalanceAnchor.SettledCycleID == "" {
			t.Fatalf("SettledCycleID was cleared under concurrent rollover stress: %+v", finalRule.BalanceAnchor)
		}
		finalTel, _, err := cSrv.fleetState.GetTelemetryHost(cHost)
		if err != nil {
			t.Fatal(err)
		}
		curCost := core.ComputePrepaidCycleCost(finalRule, finalTel.CycleRxBytes, finalTel.CycleTxBytes)
		if curCost == 0 && finalRule.BalanceAnchor.CostAtAnchor > 1e-4 {
			t.Fatalf("impossible stale CostAtAnchor %.4f on 0-cost cycle (anchor=%+v)", finalRule.BalanceAnchor.CostAtAnchor, finalRule.BalanceAnchor)
		}
	})
}
