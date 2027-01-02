package core

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// Property P8 / I10: RecordTopupAnchored re-anchors CostAtAnchor at currentCycleCost
// so large prior spend never keeps spendable balance hysteresis stuck tripped.
func TestPBT_P8_I10_AnchoredTopupLiveness(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20261226))
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 200; i++ {
		dir := t.TempDir()
		bs := newBillingTestStore(dir)
		host := fmt.Sprintf("203.0.113.%d", 1+(i%200))
		minStop := 1.0
		historicalSpend := 50.0 + float64(rng.Intn(45000))/100.0
		topup := 2.0 + float64(rng.Intn(2000))/100.0
		prevCycleID := fmt.Sprintf("2026-11-01T00:00:00Z-%d", i)

		rule := HostBillingRule{
			Mode:           BillingModePrepaid,
			Direction:      DirectionTxOnly,
			Currency:       "USD",
			Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
			BalanceAnchor:  BalanceAnchor{Amount: round4(historicalSpend), CostAtAnchor: 0, SettledCycleID: prevCycleID},
			UnitPricePerGB: 0.10,
			MinBalanceStop: minStop,
			WarnPct:        75,
			TripPct:        95,
			AutoPause:      true,
		}
		if _, err := bs.UpsertRule(host, rule, now); err != nil {
			t.Fatalf("iter %d: UpsertRule failed: %v", i, err)
		}

		// User has exhausted the entire historical balance (remainingBefore == 0) and tops up.
		saved, err := bs.RecordTopupAnchored(host, topup, historicalSpend, "liveness topup", now)
		if err != nil {
			t.Fatalf("iter %d: RecordTopupAnchored failed: %v", i, err)
		}
		if math.Abs(saved.BalanceAnchor.Amount-round4(topup)) > 1e-4 {
			t.Fatalf("iter %d: got Amount=%v, want %v", i, saved.BalanceAnchor.Amount, round4(topup))
		}
		if math.Abs(saved.BalanceAnchor.CostAtAnchor-round4(historicalSpend)) > 1e-4 {
			t.Fatalf("iter %d: got CostAtAnchor=%v, want %v", i, saved.BalanceAnchor.CostAtAnchor, round4(historicalSpend))
		}
		if saved.BalanceAnchor.SettledCycleID != prevCycleID {
			t.Fatalf("iter %d: SettledCycleID lost: got %q want %q", i, saved.BalanceAnchor.SettledCycleID, prevCycleID)
		}
		// Immediately after topup, spentSinceAnchor must be 0 so breaker recovers to ok.
		spentSinceAnchor := historicalSpend - saved.BalanceAnchor.CostAtAnchor
		spendableAtAnchor := saved.BalanceAnchor.Amount - saved.MinBalanceStop
		if math.Abs(spentSinceAnchor) > 1e-4 || spendableAtAnchor <= 0 {
			t.Fatalf("iter %d: anchored topup failed liveness: spentSinceAnchor=%v spendable=%v", i, spentSinceAnchor, spendableAtAnchor)
		}
	}

	// Invalid arguments must fail without mutating state.
	bs := newBillingTestStore(t.TempDir())
	for _, bad := range []struct{ amt, cost float64 }{
		{0, 1}, {-5, 1}, {math.NaN(), 1}, {math.Inf(1), 1}, {5, -1}, {5, math.NaN()}, {5, math.Inf(1)},
	} {
		if _, err := bs.RecordTopupAnchored("203.0.113.1", bad.amt, bad.cost, "bad", now); err == nil {
			t.Fatalf("expected error for amount=%v cost=%v", bad.amt, bad.cost)
		}
	}
}

// Property P8 / I11: Cycle rollover durably records ClosedCycle.CycleCost and
// PendingSettlement in telemetry.json; SettleClosedCycleIdempotent deducts at
// most once across retries/concurrency; ApplyHeartbeatWithBreaker updates counters
// and breaker state in a single atomic write; CommitBreakerAndSettlement only
// clears matching CycleID (or "*").
func TestPBT_P8_I11_CrashAtomicIdempotentRollover(t *testing.T) {
	rng := rand.New(rand.NewSource(20261227))

	for i := 0; i < 60; i++ {
		dir := t.TempDir()
		bs := newBillingTestStore(dir)
		ts := newTelemetryTestStore(dir)
		host := fmt.Sprintf("203.0.113.%d", 1+(i%200))
		unitPrice := 0.05 + float64(rng.Intn(40))/100.0
		freeTier := float64(rng.Intn(3))
		startBal := 50.0 + float64(rng.Intn(100))
		anchorCost := float64(rng.Intn(500)) / 100.0

		rule := HostBillingRule{
			Mode:           BillingModePrepaid,
			Direction:      DirectionTxOnly,
			Currency:       "USD",
			Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
			BalanceAnchor:  BalanceAnchor{Amount: startBal, CostAtAnchor: anchorCost},
			FreeTierGB:     freeTier,
			UnitPricePerGB: unitPrice,
			Calibration:    trafficCalibration{OffsetTxBytes: int64(rng.Intn(3)) * BytesPerGiB},
			AutoPause:      true,
		}
		if _, err := bs.UpsertRule(host, rule, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}

		// Record traffic in December with single-write breaker evaluation.
		t1 := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
		rx := int64(1+rng.Intn(5)) * BytesPerGiB
		tx := int64(1+rng.Intn(15)) * BytesPerGiB
		epBefore := store.PathEpoch(ts.Path())
		r1, err := ts.ApplyHeartbeatWithBreaker(HeartbeatApplyInput{
			Host: host, Source: "agent", Seq: 1, RxDeltaBytes: rx, TxDeltaBytes: tx, SingBoxActive: true,
		}, rule, t1, func(prevTripped bool, h HostTelemetry, closed *closedCycleSnapshot) (string, string, bool) {
			if closed != nil {
				t.Fatalf("iter %d: unexpected rollover on initial heartbeat", i)
			}
			return "ok", "", true
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotDelta := store.PathEpoch(ts.Path()) - epBefore; gotDelta != 1 {
			t.Fatalf("iter %d: ApplyHeartbeatWithBreaker must do 1 atomic write, got epoch delta %d", i, gotDelta)
		}
		if r1.Telemetry.BreakerState != "ok" {
			t.Fatalf("iter %d: breaker state not persisted in same write: %+v", i, r1.Telemetry)
		}

		// Rollover into January; assert CycleCost and PendingSettlement written atomically.
		t2 := time.Date(2027, 1, 1, 0, 1, 0, 0, time.UTC)
		r2, err := ts.ApplyHeartbeatWithBreaker(HeartbeatApplyInput{
			Host: host, Source: "agent", Seq: 2, RxDeltaBytes: 100, TxDeltaBytes: 200, SingBoxActive: true,
		}, rule, t2, func(prevTripped bool, h HostTelemetry, closed *closedCycleSnapshot) (string, string, bool) {
			if closed == nil {
				t.Fatalf("iter %d: expected rollover snapshot", i)
			}
			return "warning", "pending_settle", true
		})
		if err != nil || r2.ClosedCycle == nil || r2.Telemetry.PendingSettlement == nil {
			t.Fatalf("iter %d: missing rollover/pending settlement: %+v err=%v", i, r2, err)
		}
		wantCost := ComputePrepaidCycleCost(rule, rx, tx)
		if r2.ClosedCycle.CycleCost != wantCost {
			t.Fatalf("iter %d: ClosedCycle.CycleCost=%v want %v", i, r2.ClosedCycle.CycleCost, wantCost)
		}
		ps := r2.Telemetry.PendingSettlement
		wantCycleID := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		if ps.CycleID != wantCycleID || ps.ClosedCycleCost != wantCost {
			t.Fatalf("iter %d: unexpected PendingSettlement %+v (want id=%s cost=%v)", i, ps, wantCycleID, wantCost)
		}

		// Replay idempotent settlement concurrently 8 times -> deduct unsettled EXACTLY once.
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if serr := bs.SettleClosedCycleIdempotent(host, ps.CycleID, ps.ClosedCycleCost, t2); serr != nil {
					t.Errorf("iter %d: SettleClosedCycleIdempotent error: %v", i, serr)
				}
			}()
		}
		wg.Wait()

		afterRule, ok, err := bs.GetHost(host)
		if err != nil || !ok {
			t.Fatalf("iter %d: GetHost failed: ok=%v err=%v", i, ok, err)
		}
		wantBal := round4(startBal - (wantCost - anchorCost))
		if math.Abs(afterRule.BalanceAnchor.Amount-wantBal) > 1e-4 {
			t.Fatalf("iter %d: expected single deduction balance=%v, got %v", i, wantBal, afterRule.BalanceAnchor.Amount)
		}
		if afterRule.BalanceAnchor.CostAtAnchor != 0 || afterRule.BalanceAnchor.SettledCycleID != ps.CycleID {
			t.Fatalf("iter %d: post-settlement anchor mismatch: %+v", i, afterRule.BalanceAnchor)
		}
		if afterRule.Calibration != (trafficCalibration{}) {
			t.Fatalf("iter %d: calibration not reset after rollover: %+v", i, afterRule.Calibration)
		}

		// Mismatched clearPendingCycleID must leave PendingSettlement intact.
		if err := ts.CommitBreakerAndSettlement(host, "ok", "", nil, "wrong-cycle-id"); err != nil {
			t.Fatal(err)
		}
		midTel, _, _ := ts.GetHost(host)
		if midTel.PendingSettlement == nil || midTel.PendingSettlement.CycleID != ps.CycleID {
			t.Fatalf("iter %d: mismatched cycle ID cleared PendingSettlement: %+v", i, midTel.PendingSettlement)
		}

		// Matching clearPendingCycleID clears PendingSettlement atomically.
		if err := ts.CommitBreakerAndSettlement(host, "ok", "", nil, ps.CycleID); err != nil {
			t.Fatal(err)
		}
		endTel, _, _ := ts.GetHost(host)
		if endTel.PendingSettlement != nil || endTel.BreakerState != "ok" {
			t.Fatalf("iter %d: matching clear failed: %+v", i, endTel)
		}
	}
}

// Property P8 / I12: CounterTrackState rebound conservation prevents phantom usage
// during transient dips, counts only (current - reboundBase) on confirmed permanent
// reset, preserves high-water mark across multi-dips, and clears ReboundBase on reboot.
func TestPBT_P8_I12_ReboundCounterConservation(t *testing.T) {
	t.Parallel()
	// Mandatory counterexample regression: [1000, 10, 500, 900, 1010] => total 10, NOT 900.
	var st CounterTrackState
	var total uint64
	for _, sample := range []uint64{1000, 10, 500, 900, 1010} {
		total += st.Advance(sample)
	}
	if total != 10 {
		t.Fatalf("regression [1000,10,500,900,1010]: got total %d, want 10", total)
	}
	if st.Rebound != 0 || st.ReboundBase != 0 || st.ReboundSamples != 0 {
		t.Fatalf("expected rebound state cleared after recovery, got %+v", st)
	}

	// Double dip preserves high-water mark and lowers ReboundBase before confirmed reset.
	var stReset CounterTrackState
	var resetTotal uint64
	resetTotal += stReset.Advance(1000)
	resetTotal += stReset.Advance(50)
	resetTotal += stReset.Advance(200)
	resetTotal += stReset.Advance(10) // lower dip while already in rebound
	if stReset.Rebound != 1000 || stReset.ReboundBase != 10 || stReset.ReboundSamples != 0 {
		t.Fatalf("double-dip state mismatch: %+v", stReset)
	}
	for k := 1; k < counterReboundActiveSamples; k++ {
		if d := stReset.Advance(10 + uint64(k*5)); d != 0 {
			t.Fatalf("tick %d before confirmation emitted %d, want 0", k, d)
		}
	}
	lastVal := uint64(10 + counterReboundActiveSamples*5)
	if d := stReset.Advance(lastVal); d != lastVal-10 {
		t.Fatalf("confirmation tick emitted %d, want %d", d, lastVal-10)
	}
	if resetTotal != 0 {
		t.Fatalf("unexpected pre-confirmation total: %d", resetTotal)
	}

	// ResetForReboot clears ReboundBase.
	stReboot := CounterTrackState{Value: 10, Rebound: 1000, ReboundBase: 10, ReboundSamples: 4, Initialized: true}
	if d := stReboot.ResetForReboot(42); d != 42 || stReboot.ReboundBase != 0 || stReboot.Rebound != 0 || stReboot.ReboundSamples != 0 {
		t.Fatalf("ResetForReboot did not clear rebound state: d=%d st=%+v", d, stReboot)
	}

	// Randomized transient dip-and-recovery sequences must conserve exact net growth.
	rng := rand.New(rand.NewSource(20261228))
	for i := 0; i < 300; i++ {
		var tr CounterTrackState
		hwm := uint64(1000 + rng.Intn(1_000_000))
		tr.Advance(hwm)
		sum := uint64(0)
		// Inject a dip and fewer than CounterReboundActiveSamples climbing ticks below hwm.
		dip := uint64(rng.Intn(int(hwm)))
		if d := tr.Advance(dip); d != 0 {
			t.Fatalf("iter %d: dip emitted %d", i, d)
		}
		steps := 1 + rng.Intn(counterReboundActiveSamples-2)
		cur := dip
		for s := 0; s < steps; s++ {
			if cur+1 >= hwm {
				break
			}
			cur += 1 + uint64(rng.Intn(int(min(uint64(100), hwm-cur-1))))
			if d := tr.Advance(cur); d != 0 {
				t.Fatalf("iter %d: intermediate rebound tick emitted %d (hwm=%d cur=%d)", i, d, hwm, cur)
			}
		}
		final := hwm + uint64(rng.Intn(5000))
		sum += tr.Advance(final)
		if sum != final-hwm {
			t.Fatalf("iter %d: rebound conservation violated: got %d want %d (hwm=%d dip=%d final=%d)", i, sum, final-hwm, hwm, dip, final)
		}
	}
}

// Property P8 / I13: AgentTokenStore dual-slot rotation keeps previous token valid
// during DefaultAgentTokenGrace, rejects it after expiry, revokes both immediately,
// and exposes LoadAll/Path cleanly.
func TestPBT_P8_I13_DualSlotTokenRotation(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20261229))
	dir := t.TempDir()
	as := NewAgentTokenStore(dir)
	if as.Path() != filepath.Join(dir, "agent_tokens.json") {
		t.Fatalf("unexpected AgentTokenStore.Path: %s", as.Path())
	}

	for i := 0; i < 40; i++ {
		host := fmt.Sprintf("203.0.113.%d", 1+i)
		otherHost := fmt.Sprintf("198.51.100.%d", 1+i)
		now := time.Now().UTC()

		t1, err := as.Issue(host, now.Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		// Rotate within grace window: both t2 and t1 must authenticate host.
		t2, err := as.Issue(host, now)
		if err != nil {
			t.Fatal(err)
		}
		if ok, _ := as.Verify(host, t2); !ok {
			t.Fatalf("iter %d: new token t2 rejected", i)
		}
		if ok, _ := as.Verify(host, t1); !ok {
			t.Fatalf("iter %d: prev token t1 rejected within grace window", i)
		}
		if ok, _ := as.Verify(otherHost, t1); ok {
			t.Fatalf("iter %d: prev token t1 accepted for wrong host", i)
		}

		// Rotate again with an issuance timestamp older than grace -> t2 must be expired.
		expiredAt := now.Add(-defaultAgentTokenGrace - time.Second)
		t3, err := as.Issue(host, expiredAt)
		if err != nil {
			t.Fatal(err)
		}
		if ok, _ := as.Verify(host, t3); !ok {
			t.Fatalf("iter %d: current token t3 rejected", i)
		}
		if ok, _ := as.Verify(host, t2); ok {
			t.Fatalf("iter %d: expired prev token t2 still accepted", i)
		}
		if ok, _ := as.Verify(host, t1); ok {
			t.Fatalf("iter %d: superseded token t1 still accepted", i)
		}

		// Revoke removes both active and previous slots immediately.
		if rng.Intn(2) == 0 {
			if _, err := as.Issue(host, now); err != nil {
				t.Fatal(err)
			}
			if err := as.Revoke(host); err != nil {
				t.Fatal(err)
			}
			if ok, _ := as.Verify(host, t3); ok {
				t.Fatalf("iter %d: revoked prev token accepted", i)
			}
			if as.HasToken(host) {
				t.Fatalf("iter %d: HasToken true after Revoke", i)
			}
		}
	}

	doc, err := as.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	if doc.Version != 1 || doc.Hosts == nil {
		t.Fatalf("unexpected AgentTokenDoc: %+v", doc)
	}
}

// Property P8 / I14-B: Mid-cycle unit price, free tier, or direction changes via
// UpsertRuleAnchored without changing BalanceAnchor.Amount must preserve remaining
// balance instantaneously and charge only subsequent traffic at the new rule.
func TestPBT_P8_I14B_MidCycleRateChangeNonRetroactive(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20261230))
	dirs := []string{DirectionTxOnly, DirectionRxOnly, DirectionRxPlusTx, DirectionMaxRxTx, DirectionMinRxTx}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	remaining := func(r HostBillingRule, rx, tx int64) float64 {
		c := ComputePrepaidCycleCost(r, rx, tx)
		return r.BalanceAnchor.Amount - (c - r.BalanceAnchor.CostAtAnchor)
	}

	for i := 0; i < 200; i++ {
		dir := t.TempDir()
		bs := newBillingTestStore(dir)
		host := "203.0.113.55"
		cycleID := "2026-11-01T00:00:00Z"

		initRule := HostBillingRule{
			Mode:           BillingModePrepaid,
			Direction:      dirs[rng.Intn(len(dirs))],
			Currency:       "USD",
			Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
			BalanceAnchor:  BalanceAnchor{Amount: 20.0 + float64(rng.Intn(50)), CostAtAnchor: float64(rng.Intn(300)) / 100.0, SettledCycleID: cycleID},
			FreeTierGB:     float64(rng.Intn(3)),
			UnitPricePerGB: 0.05 + float64(rng.Intn(30))/100.0,
			Calibration:    trafficCalibration{OffsetRxBytes: int64(rng.Intn(2)) * BytesPerGiB, OffsetTxBytes: int64(rng.Intn(2)) * BytesPerGiB},
			AutoPause:      true,
		}
		saved0, err := bs.UpsertRule(host, initRule, now)
		if err != nil {
			t.Fatal(err)
		}

		rx := int64(1+rng.Intn(20)) * BytesPerGiB
		tx := int64(1+rng.Intn(20)) * BytesPerGiB
		remBefore := remaining(saved0, rx, tx)

		updated := saved0
		updated.UnitPricePerGB = 0.05 + float64(rng.Intn(80))/100.0
		updated.FreeTierGB = float64(rng.Intn(6))
		updated.Direction = dirs[rng.Intn(len(dirs))]
		if rng.Intn(2) == 0 {
			updated.BalanceAnchor = BalanceAnchor{} // caller omitted balance anchor
		}

		saved1, err := bs.UpsertRuleAnchored(host, updated, rx, tx, now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if saved1.BalanceAnchor.SettledCycleID != cycleID {
			t.Fatalf("iter %d: SettledCycleID lost across UpsertRuleAnchored: %+v", i, saved1.BalanceAnchor)
		}
		remAfter := remaining(saved1, rx, tx)
		if math.Abs(remBefore-remAfter) > 2e-4 {
			t.Fatalf("iter %d: retroactive balance jump! before=%v after=%v old=%+v new=%+v", i, remBefore, remAfter, saved0, saved1)
		}

		// Subsequent usage delta is charged strictly under the new rule.
		extraRx := int64(rng.Intn(5)) * BytesPerGiB
		extraTx := int64(rng.Intn(5)) * BytesPerGiB
		wantDelta := ComputePrepaidCycleCost(saved1, rx+extraRx, tx+extraTx) - ComputePrepaidCycleCost(saved1, rx, tx)
		gotDelta := remAfter - remaining(saved1, rx+extraRx, tx+extraTx)
		if math.Abs(gotDelta-wantDelta) > 2e-4 {
			t.Fatalf("iter %d: post-change spend mismatch: got %v want %v", i, gotDelta, wantDelta)
		}

		// Explicit BalanceAnchor.Amount override must be respected without re-anchoring.
		explicit := saved1
		explicit.UnitPricePerGB = 0.99
		explicit.BalanceAnchor = BalanceAnchor{Amount: 123.45}
		saved2, err := bs.UpsertRuleAnchored(host, explicit, rx, tx, now.Add(2*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if saved2.BalanceAnchor.Amount != 123.45 || saved2.BalanceAnchor.CostAtAnchor != 0 || saved2.BalanceAnchor.SettledCycleID != cycleID {
			t.Fatalf("iter %d: explicit balance override mishandled: %+v", i, saved2.BalanceAnchor)
		}
	}

	// Non-rate rule updates (AutoPause/WarnPct/MinBalanceStop) after an anchored topup
	// must preserve BalanceAnchor when omitted or when CostAtAnchor is sent as zero.
	dir := t.TempDir()
	bs := newBillingTestStore(dir)
	host := "203.0.113.77"
	cycleID := "2026-11-01T00:00:00Z"
	base := HostBillingRule{
		Mode:           BillingModePrepaid,
		Direction:      DirectionTxOnly,
		Currency:       "USD",
		Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		BalanceAnchor:  BalanceAnchor{Amount: 5.0, CostAtAnchor: 0, SettledCycleID: cycleID},
		UnitPricePerGB: 0.10,
		MinBalanceStop: 1.0,
		WarnPct:        75,
		TripPct:        95,
		AutoPause:      true,
	}
	if _, err := bs.UpsertRule(host, base, now); err != nil {
		t.Fatal(err)
	}
	topped, err := bs.RecordTopupAnchored(host, 10.0, 4.0, "anchored topup", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	wantAnchor := topped.BalanceAnchor
	if wantAnchor.CostAtAnchor != 4.0 || wantAnchor.Amount != 11.0 {
		t.Fatalf("unexpected anchored topup baseline: %+v", wantAnchor)
	}

	// Case 1: omit BalanceAnchor while toggling AutoPause and MinBalanceStop.
	omitted := topped
	omitted.AutoPause = false
	omitted.MinBalanceStop = 2.0
	omitted.BalanceAnchor = BalanceAnchor{}
	gotOmitted, err := bs.UpsertRuleAnchored(host, omitted, 0, 40*BytesPerGiB, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if gotOmitted.BalanceAnchor != wantAnchor || gotOmitted.AutoPause || gotOmitted.MinBalanceStop != 2.0 {
		t.Fatalf("omitted balance_anchor was wiped on non-rate update: got %+v want %+v", gotOmitted.BalanceAnchor, wantAnchor)
	}

	// Case 2: pass same Amount with zero CostAtAnchor while updating WarnPct.
	zeroCost := gotOmitted
	zeroCost.WarnPct = 80
	zeroCost.BalanceAnchor = BalanceAnchor{Amount: wantAnchor.Amount, CostAtAnchor: 0}
	gotZeroCost, err := bs.UpsertRuleAnchored(host, zeroCost, 0, 40*BytesPerGiB, now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if gotZeroCost.BalanceAnchor != wantAnchor || gotZeroCost.WarnPct != 80 {
		t.Fatalf("zero CostAtAnchor wiped anchored CostAtAnchor on non-rate update: got %+v want %+v", gotZeroCost.BalanceAnchor, wantAnchor)
	}
}

// Property P8 / I15: billing, telemetry, and traffic state files must persist with 0600 permissions.
func TestPBT_P8_I15_SensitiveFileModes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file mode check not applicable on windows")
	}
	dir := t.TempDir()
	for _, name := range []string{
		"billing.json",
		"telemetry.json",
		"local_nic_state.json",
		"traffic_history.json",
		"quota_state.json",
		"usage.json",
		"fleet_state.json",
	} {
		p := filepath.Join(dir, name)
		if err := store.DumpJSON(p, map[string]any{"ok": true}); err != nil {
			t.Fatalf("DumpJSON %s failed: %v", name, err)
		}
		st, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat %s failed: %v", name, err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 on %s, got %o", name, st.Mode().Perm())
		}
	}
}

// Property P8 / I17: PathEpoch tracks per-shard updates independently and striped
// locks support >256 distinct paths concurrently including nested sentinel locks
// (.operation / .transition) without deadlock or lost updates.
func TestPBT_P8_I17_PathEpochAndStripedLocks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target.json")
	siblings := make([]string, 32)
	beforeSib := make([]uint64, len(siblings))
	for i := range siblings {
		siblings[i] = filepath.Join(dir, fmt.Sprintf("sibling-%d.json", i))
		beforeSib[i] = store.PathEpoch(siblings[i])
	}

	ep0 := store.PathEpoch(target)
	if err := store.AtomicWriteFile(target, []byte("{\"n\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ep1 := store.PathEpoch(target)
	if ep1 <= ep0 {
		t.Fatalf("expected PathEpoch to increment on AtomicWriteFile: %d -> %d", ep0, ep1)
	}
	if err := store.DumpJSON(target, map[string]int{"n": 2}); err != nil {
		t.Fatal(err)
	}
	ep2 := store.PathEpoch(target)
	if ep2 <= ep1 {
		t.Fatalf("expected PathEpoch to increment on DumpJSON: %d -> %d", ep1, ep2)
	}

	unchanged := 0
	for i, s := range siblings {
		if store.PathEpoch(s) == beforeSib[i] {
			unchanged++
		}
	}
	if unchanged == 0 {
		t.Fatal("expected distinct-shard sibling PathEpochs to remain unchanged")
	}

	// Concurrent updates across 300 distinct paths plus nested .operation/.transition locks
	// (by pigeonhole over 256 stripes, sentinel/data shard collisions are exercised).
	const fileCount = 300
	var wg sync.WaitGroup
	wg.Add(fileCount)
	for i := 0; i < fileCount; i++ {
		go func(idx int) {
			defer wg.Done()
			p := filepath.Join(dir, fmt.Sprintf("host-%d.json", idx))
			if err := store.WithFileLock(p+".operation", func(string) error {
				_, err := store.UpdateJSON(p, map[string]int{"v": 0}, func(cur map[string]int) (map[string]int, error) {
					cur["v"] = idx + 1
					return cur, nil
				})
				return err
			}); err != nil {
				t.Errorf("host-%d nested .operation lock failed: %v", idx, err)
				return
			}
			if err := store.WithFileLock(p+".transition", func(string) error {
				got, err := store.LoadJSON(p, map[string]int{})
				if err != nil {
					return err
				}
				if got["v"] != idx+1 {
					return fmt.Errorf("got %d want %d", got["v"], idx+1)
				}
				return nil
			}); err != nil {
				t.Errorf("host-%d nested .transition lock failed: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()
}
