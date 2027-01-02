package core

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCycleBoundsMonthlyClampingAndFixedDays(t *testing.T) {
	cfg := CycleConfig{Mode: CycleModeMonthly, ResetDay: 31, ResetTime: "00:00:00", Timezone: "UTC"}
	at := time.Date(2026, 2, 15, 12, 0, 0, 0, time.UTC)
	start, end, err := cycleBounds(cfg, at)
	if err != nil {
		t.Fatalf("CycleBounds error: %v", err)
	}
	wantStart := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)
	if !start.Equal(wantStart) || !end.Equal(wantEnd) {
		t.Fatalf("got [%v, %v), want [%v, %v)", start, end, wantStart, wantEnd)
	}

	// Fixed 30-day cycle anchored on Jan 10, 2026.
	anchor := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	fixedCfg := CycleConfig{Mode: CycleModeFixedDays, IntervalDays: 30, AnchorAt: &anchor, Timezone: "UTC"}
	s2, e2, err := cycleBounds(fixedCfg, time.Date(2026, 2, 20, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("fixed_days CycleBounds error: %v", err)
	}
	if !s2.Equal(time.Date(2026, 2, 9, 0, 0, 0, 0, time.UTC)) || !e2.Equal(time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected fixed_days bounds: [%v, %v)", s2, e2)
	}
}

func TestCounterTrackStateReboundProtection(t *testing.T) {
	const gib = uint64(1 << 30)
	var st CounterTrackState
	if d := st.Advance(500 * gib); d != 0 {
		t.Fatalf("baseline must return 0, got %d", d)
	}
	if d := st.Advance(501 * gib); d != gib {
		t.Fatalf("normal increment expected 1 GiB, got %d", d)
	}
	// Transient NIC dip to 0 followed by rebound to 501.2 GiB must only count +0.2 GiB, NOT 501.2 GiB.
	if d := st.Advance(0); d != 0 {
		t.Fatalf("dip must return 0, got %d", d)
	}
	reboundVal := 501*gib + 200*(1<<20)
	if d := st.Advance(reboundVal); d != 200*(1<<20) {
		t.Fatalf("rebound must only count true delta above high-water mark, got %d", d)
	}
}

func TestReadInterfaceCountersAndVirtualFilter(t *testing.T) {
	root := t.TempDir()
	writeIface := func(name, rx, tx string) {
		dir := filepath.Join(root, name, "statistics")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "rx_bytes"), []byte(rx+"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "tx_bytes"), []byte(tx+"\n"), 0o600)
	}
	writeIface("eth0", "1000", "2000")
	writeIface("lo", "999", "999")
	writeIface("vmbr0", "999", "999")
	writeIface("tailscale0", "999", "999")
	writeIface("docker0", "999", "999")

	got := readInterfaceCounters(root)
	if len(got) != 1 || got["eth0"].RxBytes != 1000 || got["eth0"].TxBytes != 2000 {
		t.Fatalf("unexpected interface counters: %+v", got)
	}
}

func TestBillingStoreCalibrationTopupAndCycleSettlement(t *testing.T) {
	dir := t.TempDir()
	bs := newBillingTestStore(dir)
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	rule := HostBillingRule{
		Mode:           BillingModePrepaid,
		Direction:      DirectionTxOnly,
		Currency:       "USD",
		Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		BalanceAnchor:  BalanceAnchor{Amount: 10.0, CostAtAnchor: 0},
		FreeTierGB:     1.0,
		UnitPricePerGB: 0.12,
		MinBalanceStop: 1.0,
		AutoPause:      true,
	}
	if _, err := bs.UpsertRule("203.0.113.10", rule, now); err != nil {
		t.Fatalf("UpsertRule failed: %v", err)
	}
	// Calibrate TX from raw 5 GiB -> target 8 GiB.
	targetTx := 8 * BytesPerGiB
	cal, err := bs.CalibrateTraffic("203.0.113.10", nil, &targetTx, nil, 2*BytesPerGiB, 5*BytesPerGiB, "align gcp", now)
	if err != nil {
		t.Fatalf("CalibrateTraffic failed: %v", err)
	}
	if cal.Calibration.OffsetTxBytes != 3*BytesPerGiB {
		t.Fatalf("expected offset_tx = +3 GiB, got %d", cal.Calibration.OffsetTxBytes)
	}

	// Topup +5 USD.
	topped, err := bs.RecordTopup("203.0.113.10", 5.0, "second recharge", now)
	if err != nil {
		t.Fatalf("RecordTopup failed: %v", err)
	}
	if math.Abs(topped.BalanceAnchor.Amount-15.0) > 1e-6 || len(topped.Topups) != 1 {
		t.Fatalf("unexpected topup state: %+v", topped)
	}

	// Settle closed cycle with $1.20 spend.
	if err := bs.SettleClosedCycle("203.0.113.10", 1.20, now.AddDate(0, 1, 0)); err != nil {
		t.Fatalf("SettleClosedCycle failed: %v", err)
	}
	after, ok, err := bs.GetHost("203.0.113.10")
	if err != nil || !ok {
		t.Fatalf("GetHost after settle failed: ok=%v err=%v", ok, err)
	}
	if math.Abs(after.BalanceAnchor.Amount-13.80) > 1e-4 || after.Calibration.OffsetTxBytes != 0 {
		t.Fatalf("unexpected post-settlement rule: %+v", after)
	}
}

func TestTelemetryStoreIdempotencyRolloverAndAgentTokenIsolation(t *testing.T) {
	dir := t.TempDir()
	ts := newTelemetryTestStore(dir)
	as := NewAgentTokenStore(dir)
	now := time.Date(2026, 12, 31, 23, 58, 0, 0, time.UTC)

	tokA, err := as.Issue("203.0.113.10", now)
	if err != nil {
		t.Fatalf("Issue token failed: %v", err)
	}
	if ok, _ := as.Verify("203.0.113.10", tokA); !ok {
		t.Fatal("valid host token rejected")
	}
	if ok, _ := as.Verify("203.0.113.11", tokA); ok {
		t.Fatal("host A token must never authenticate host B")
	}

	rule := DefaultBillingRule()
	rule.Cycle = CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"}

	r1, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: "203.0.113.10", Seq: 1, RxDeltaBytes: 100, TxDeltaBytes: 200, SingBoxActive: true,
	}, rule, now)
	if err != nil || r1.Deduped || r1.Telemetry.CycleTxBytes != 200 {
		t.Fatalf("first heartbeat failed: %+v err=%v", r1, err)
	}

	// Retry same seq must be deduped with zero double counting.
	rDup, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: "203.0.113.10", Seq: 1, RxDeltaBytes: 100, TxDeltaBytes: 200, SingBoxActive: true,
	}, rule, now.Add(10*time.Second))
	if err != nil || !rDup.Deduped || rDup.Telemetry.CycleTxBytes != 200 {
		t.Fatalf("duplicate seq must not double-count: %+v err=%v", rDup, err)
	}

	// Rollover into Jan 1 with > CrossCycleGapLimit gap must close Dec cycle AND re-baseline (not add stale delta).
	rRoll, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: "203.0.113.10", Seq: 2, RxDeltaBytes: 9999, TxDeltaBytes: 8888, SingBoxActive: true,
	}, rule, time.Date(2027, 1, 1, 0, 15, 0, 0, time.UTC))
	if err != nil || rRoll.ClosedCycle == nil {
		t.Fatalf("expected closed cycle snapshot on rollover: %+v err=%v", rRoll, err)
	}
	if rRoll.ClosedCycle.AccumulatedTx != 200 {
		t.Fatalf("closed cycle should preserve Dec TX=200, got %+v", rRoll.ClosedCycle)
	}
	if rRoll.Telemetry.CycleTxBytes != 0 {
		t.Fatalf("cross-cycle gap > 5m must re-baseline instead of polluting new cycle, got %d", rRoll.Telemetry.CycleTxBytes)
	}
}

func TestTimezoneShiftPreservesCycle(t *testing.T) {
	dir := t.TempDir()
	ts := newTelemetryTestStore(dir)
	host := "203.0.113.20"

	// Initial cycle in UTC: [2026-12-01T00:00Z, 2027-01-01T00:00Z).
	utcRule := DefaultBillingRule()
	utcRule.Cycle = CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, ResetTime: "00:00:00", Timezone: "UTC"}
	t1 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	r1, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: host, Source: "agent", Seq: 1, RxDeltaBytes: 1000, TxDeltaBytes: 2500, SingBoxActive: true,
	}, utcRule, t1)
	if err != nil {
		t.Fatalf("heartbeat 1 failed: %v", err)
	}
	if r1.Telemetry.CycleRxBytes != 1000 || r1.Telemetry.CycleTxBytes != 2500 {
		t.Fatalf("unexpected initial counters: %+v", r1.Telemetry)
	}

	// Shift UTC -> Asia/Shanghai (boundary moves backward to 2026-11-30T16:00Z..2026-12-31T16:00Z).
	shRule := utcRule
	shRule.Cycle.Timezone = "Asia/Shanghai"
	t2 := t1.Add(5 * time.Minute)
	r2, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: host, Source: "agent", Seq: 2, RxDeltaBytes: 300, TxDeltaBytes: 500, SingBoxActive: true,
	}, shRule, t2)
	if err != nil {
		t.Fatalf("heartbeat 2 (UTC->Asia/Shanghai) failed: %v", err)
	}
	if r2.ClosedCycle != nil {
		t.Fatalf("UTC->Asia/Shanghai shift must not close active cycle: %+v", r2.ClosedCycle)
	}
	if r2.Telemetry.CycleRxBytes != 1300 || r2.Telemetry.CycleTxBytes != 3000 {
		t.Fatalf("UTC->Asia/Shanghai shift reset counters: %+v", r2.Telemetry)
	}
	wantSHStart := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	wantSHEnd := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	if !r2.Telemetry.CycleStartAt.Equal(wantSHStart) || !r2.Telemetry.CycleEndAt.Equal(wantSHEnd) {
		t.Fatalf("expected updated Shanghai bounds [%v, %v), got [%v, %v)", wantSHStart, wantSHEnd, r2.Telemetry.CycleStartAt, r2.Telemetry.CycleEndAt)
	}

	// Shift Asia/Shanghai -> America/New_York (start moves FORWARD while still before CycleEndAt).
	nyRule := utcRule
	nyRule.Cycle.Timezone = "America/New_York"
	t3 := t2.Add(5 * time.Minute)
	r3, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: host, Source: "agent", Seq: 3, RxDeltaBytes: 200, TxDeltaBytes: 400, SingBoxActive: true,
	}, nyRule, t3)
	if err != nil {
		t.Fatalf("heartbeat 3 (Asia/Shanghai->America/New_York) failed: %v", err)
	}
	if r3.ClosedCycle != nil {
		t.Fatalf("Asia/Shanghai->America/New_York shift must not close active cycle: %+v", r3.ClosedCycle)
	}
	if r3.Telemetry.CycleRxBytes != 1500 || r3.Telemetry.CycleTxBytes != 3400 {
		t.Fatalf("Asia/Shanghai->America/New_York shift reset counters: %+v", r3.Telemetry)
	}
	wantNYStart := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
	wantNYEnd := time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC)
	if !r3.Telemetry.CycleStartAt.Equal(wantNYStart) || !r3.Telemetry.CycleEndAt.Equal(wantNYEnd) {
		t.Fatalf("expected updated New York bounds [%v, %v), got [%v, %v)", wantNYStart, wantNYEnd, r3.Telemetry.CycleStartAt, r3.Telemetry.CycleEndAt)
	}

	// Advancing past CycleEndAt still rolls over and snapshots the preserved totals.
	t4 := time.Date(2027, 1, 1, 5, 1, 0, 0, time.UTC)
	r4, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: host, Source: "agent", Seq: 4, RxDeltaBytes: 100, TxDeltaBytes: 200, SingBoxActive: true,
	}, nyRule, t4)
	if err != nil || r4.ClosedCycle == nil {
		t.Fatalf("expected rollover after CycleEndAt: %+v err=%v", r4, err)
	}
	if r4.ClosedCycle.AccumulatedRx != 1500 || r4.ClosedCycle.AccumulatedTx != 3400 {
		t.Fatalf("closed cycle should preserve accumulated counters: %+v", r4.ClosedCycle)
	}
}
