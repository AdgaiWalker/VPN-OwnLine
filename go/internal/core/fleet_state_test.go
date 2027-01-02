package core

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestFleetStatePermissionsAndCrashAtomicity(t *testing.T) {
	dir := t.TempDir()
	fs := NewFleetStateStore(dir)
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	if _, err := fs.Update(func(doc *FleetStateDoc) error {
		rule := DefaultBillingRule()
		rule.Mode = BillingModePackage
		rule.PackageLimitGB = 500
		doc.Hosts["203.0.113.10"] = FleetStateHost{Billing: &rule}
		doc.QuotaState.Stopped = []string{"203.0.113.10"}
		return nil
	}); err != nil {
		t.Fatalf("initial Update failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		for _, p := range []string{fs.Path(), fs.Path() + ".lock"} {
			st, err := os.Stat(p)
			if err != nil {
				t.Fatalf("Stat %s failed: %v", p, err)
			}
			if st.Mode().Perm() != 0o600 {
				t.Fatalf("expected 0600 on %s, got %o", p, st.Mode().Perm())
			}
		}
	}

	beforeBytes, err := os.ReadFile(fs.Path())
	if err != nil {
		t.Fatal(err)
	}
	epBefore := store.PathEpoch(fs.Path())

	// Mutator failure must leave fleet_state.json byte-for-byte intact and leak zero temp files.
	_, err = fs.Update(func(doc *FleetStateDoc) error {
		doc.QuotaState.Stopped = append(doc.QuotaState.Stopped, "198.51.100.99")
		return fmt.Errorf("simulated crash before commit")
	})
	if err == nil {
		t.Fatal("expected error from failing mutator")
	}
	afterBytes, err := os.ReadFile(fs.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("mutator error altered fleet_state.json on disk")
	}
	if store.PathEpoch(fs.Path()) != epBefore {
		t.Fatalf("PathEpoch changed on failed Update: %d -> %d", epBefore, store.PathEpoch(fs.Path()))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.Contains(ent.Name(), ".tmp") || strings.HasPrefix(ent.Name(), ".fleet_state.json-") {
			t.Fatalf("leftover temp file found: %s", ent.Name())
		}
	}

	// Mutator error on empty dir must not create fleet_state.json.
	emptyDir := t.TempDir()
	emptyFS := NewFleetStateStore(emptyDir)
	if _, err := emptyFS.Update(func(doc *FleetStateDoc) error {
		return fmt.Errorf("abort empty")
	}); err == nil {
		t.Fatal("expected error on empty dir abort")
	}
	if emptyFS.HasFleetStateFile() {
		t.Fatal("failed Update on empty dir must not create fleet_state.json")
	}
	_ = now
}

func TestFleetStateSingleTransactionHeartbeatRolloverSettlementAndRecovery(t *testing.T) {
	dir := t.TempDir()
	fs := NewFleetStateStore(dir)
	bs := newBillingTestStore(dir)
	host := "203.0.113.55"

	decTime := time.Date(2026, 12, 31, 23, 58, 0, 0, time.UTC)
	if _, err := bs.UpsertRule(host, HostBillingRule{
		Mode:           BillingModePrepaid,
		Direction:      DirectionTxOnly,
		Currency:       "USD",
		Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		BalanceAnchor:  BalanceAnchor{Amount: 5.0, CostAtAnchor: 0},
		UnitPricePerGB: 1.0,
		MinBalanceStop: 1.0,
		WarnPct:        75,
		TripPct:        95,
		AutoPause:      true,
	}, decTime); err != nil {
		t.Fatal(err)
	}

	// Heartbeat 1 in Dec: 4.5 GiB TX => cost $4.50, remaining $0.50 <= $1.00 => trips breaker & syncs QuotaState in 1 write.
	ep0 := store.PathEpoch(fs.Path())
	r1, err := fs.ApplyHeartbeatTransaction(HeartbeatApplyInput{
		Host:          host,
		Source:        "agent",
		Seq:           1,
		RxDeltaBytes:  BytesPerGiB / 2,
		TxDeltaBytes:  9 * (BytesPerGiB / 2),
		SingBoxActive: true,
	}, HeartbeatTransactionOptions{
		Now:            decTime,
		EvalBreaker:    true,
		SyncQuotaState: true,
		RecordDaily:    true,
	})
	if err != nil {
		t.Fatalf("heartbeat 1 failed: %v", err)
	}
	if store.PathEpoch(fs.Path())-ep0 != 1 {
		t.Fatalf("expected single atomic write on heartbeat 1, epoch delta=%d", store.PathEpoch(fs.Path())-ep0)
	}
	if !r1.Eval.ShouldPause || r1.Eval.Reason != "low_balance" || !r1.QuotaChanged || r1.Recovered {
		t.Fatalf("expected tripped low_balance with QuotaChanged=true: %+v", r1)
	}

	// Duplicate seq must dedup without double counting or duplicating daily history.
	rDup, err := fs.ApplyHeartbeatTransaction(HeartbeatApplyInput{
		Host:          host,
		Source:        "agent",
		Seq:           1,
		TxDeltaBytes:  9 * (BytesPerGiB / 2),
		SingBoxActive: true,
	}, HeartbeatTransactionOptions{
		Now:            decTime.Add(10 * time.Second),
		EvalBreaker:    true,
		SyncQuotaState: true,
		RecordDaily:    true,
	})
	if err != nil || !rDup.Deduped || rDup.Telemetry.CycleTxBytes != 9*(BytesPerGiB/2) {
		t.Fatalf("duplicate seq mishandled: %+v err=%v", rDup, err)
	}

	// Rollover into Jan 1: closes Dec cycle, settles $4.50 into BalanceAnchor ($0.50 left <= $1.00),
	// clears PendingSettlement, records Jan daily delta, and updates QuotaState in ONE write.
	janTime := time.Date(2027, 1, 1, 0, 1, 0, 0, time.UTC)
	ep1 := store.PathEpoch(fs.Path())
	r2, err := fs.ApplyHeartbeatTransaction(HeartbeatApplyInput{
		Host:          host,
		Source:        "agent",
		Seq:           2,
		RxDeltaBytes:  0,
		TxDeltaBytes:  BytesPerGiB / 10,
		SingBoxActive: true,
	}, HeartbeatTransactionOptions{
		Now:            janTime,
		EvalBreaker:    true,
		SyncQuotaState: true,
		RecordDaily:    true,
	})
	if err != nil {
		t.Fatalf("rollover heartbeat failed: %v", err)
	}
	if store.PathEpoch(fs.Path())-ep1 != 1 {
		t.Fatalf("I11 violation: expected single atomic write on rollover+settlement+daily+quota, epoch delta=%d", store.PathEpoch(fs.Path())-ep1)
	}
	if r2.ClosedCycle == nil || r2.Telemetry.PendingSettlement != nil {
		t.Fatalf("expected closed cycle and nil PendingSettlement after single tx: %+v", r2)
	}
	if math.Abs(r2.ClosedCycle.CycleCost-4.5) > 1e-4 {
		t.Fatalf("unexpected closed cycle cost: %v", r2.ClosedCycle.CycleCost)
	}

	ruleAfter, _, err := bs.GetHost(host)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(ruleAfter.BalanceAnchor.Amount-0.5) > 1e-4 || ruleAfter.BalanceAnchor.SettledCycleID != "2026-12-01T00:00:00Z" {
		t.Fatalf("unexpected settled BalanceAnchor: %+v", ruleAfter.BalanceAnchor)
	}
	qs, err := fs.GetQuotaState()
	if err != nil || len(qs.Stopped) != 1 || qs.Stopped[0] != host {
		t.Fatalf("expected host still stopped after low-balance settlement: %+v err=%v", qs, err)
	}

	// Topup +$10, then next heartbeat recovers and sets Recovered=true, QuotaChanged=true.
	if _, err := bs.RecordTopupAnchored(host, 10.0, r2.Eval.CycleCost, "recover", janTime.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	r3, err := fs.ApplyHeartbeatTransaction(HeartbeatApplyInput{
		Host:          host,
		Source:        "agent",
		Seq:           3,
		TxDeltaBytes:  BytesPerGiB / 10,
		SingBoxActive: true,
	}, HeartbeatTransactionOptions{
		Now:            janTime.Add(2 * time.Minute),
		EvalBreaker:    true,
		SyncQuotaState: true,
		RecordDaily:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r3.Eval.ShouldPause || !r3.QuotaChanged || !r3.Recovered {
		t.Fatalf("expected recovery with QuotaChanged=true & Recovered=true, got %+v", r3)
	}
	qsAfter, err := fs.GetQuotaState()
	if err != nil || len(qsAfter.Stopped) != 0 {
		t.Fatalf("expected empty stopped_ips after recovery: %+v err=%v", qsAfter, err)
	}
	daily := LoadTrafficDaily(dir, janTime, 10)
	if len(daily) != 2 || daily[0].GB < 4.4 || daily[1].GB <= 0 {
		t.Fatalf("expected 2 daily traffic points across rollover, got %+v", daily)
	}
}

func TestFleetStateConcurrentUpdateQuotaStateIsolation(t *testing.T) {
	dir := t.TempDir()
	fs := NewFleetStateStore(dir)
	bs := newBillingTestStore(dir)
	localHost := "192.0.2.1"
	remoteHost := "198.51.100.2"
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	if _, err := bs.UpsertRule(remoteHost, HostBillingRule{
		Mode:           BillingModePrepaid,
		Direction:      DirectionTxOnly,
		Currency:       "USD",
		Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		BalanceAnchor:  BalanceAnchor{Amount: 20.0},
		UnitPricePerGB: 0.10,
		AutoPause:      true,
	}, now); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	// Simulate slow systemctl transition holding TransitionLockPath while performing narrow
	// pre- and post-systemctl UpdateQuotaState calls.
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := store.WithFileLock(fs.TransitionLockPath(), func(string) error {
			if _, err := fs.UpdateQuotaState(func(qs *FleetQuotaState) error {
				qs.Pending = "stop"
				return nil
			}); err != nil {
				return err
			}
			// Simulate slow systemctl execution without holding fleet_state.json lock.
			time.Sleep(80 * time.Millisecond)
			_, err := fs.UpdateQuotaState(func(qs *FleetQuotaState) error {
				syncHostQuotaStateInDoc(qs, localHost, true, "package_limit")
				qs.Pending = ""
				return nil
			})
			return err
		}); err != nil {
			t.Errorf("local transition failed: %v", err)
		}
	}()

	// Concurrent remote heartbeats, topups, and daily history writes during the slow systemctl window.
	const remoteUpdates = 10
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 1; i <= remoteUpdates; i++ {
			if _, err := fs.ApplyHeartbeatTransaction(HeartbeatApplyInput{
				Host:          remoteHost,
				Source:        "agent",
				Seq:           uint64(i),
				TxDeltaBytes:  BytesPerGiB,
				SingBoxActive: true,
			}, HeartbeatTransactionOptions{
				Now:            now.Add(time.Duration(i) * time.Millisecond),
				EvalBreaker:    true,
				SyncQuotaState: true,
				RecordDaily:    true,
			}); err != nil {
				t.Errorf("concurrent heartbeat %d failed: %v", i, err)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(20 * time.Millisecond)
		if _, err := bs.RecordTopup(remoteHost, 5.0, "concurrent topup", now.Add(time.Minute)); err != nil {
			t.Errorf("concurrent topup failed: %v", err)
		}
		if _, err := fs.UpdateQuotaState(func(qs *FleetQuotaState) error {
			syncHostQuotaStateInDoc(qs, "203.0.113.99", true, "manual_pause")
			return nil
		}); err != nil {
			t.Errorf("concurrent remote quota update failed: %v", err)
		}
	}()

	wg.Wait()

	doc, err := fs.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if doc.QuotaState.Pending != "" {
		t.Fatalf("expected Pending cleared after transition, got %q", doc.QuotaState.Pending)
	}
	if !quotaStateHasHost(doc.QuotaState, localHost) || !quotaStateHasHost(doc.QuotaState, "203.0.113.99") {
		t.Fatalf("lost UpdateQuotaState entries across concurrent transition: %+v", doc.QuotaState)
	}
	remoteEntry := doc.Hosts[remoteHost]
	if remoteEntry.Telemetry == nil || remoteEntry.Telemetry.CycleTxBytes != remoteUpdates*BytesPerGiB {
		t.Fatalf("lost remote heartbeat deltas: %+v", remoteEntry.Telemetry)
	}
	if remoteEntry.Billing == nil || math.Abs(remoteEntry.Billing.BalanceAnchor.Amount-25.0) > 1e-4 {
		t.Fatalf("lost concurrent topup during quota transition: %+v", remoteEntry.Billing)
	}
}

func TestFleetStateIdempotentAutoMigrationAndFailClosed(t *testing.T) {
	// 1. Empty directory: LoadAll / EnsureMigrated must NOT create fleet_state.json needlessly.
	emptyDir := t.TempDir()
	emptyFS := NewFleetStateStore(emptyDir)
	if err := emptyFS.ensureMigrated(); err != nil {
		t.Fatalf("EnsureMigrated on empty dir failed: %v", err)
	}
	if emptyFS.HasFleetStateFile() {
		t.Fatal("empty dir must not create fleet_state.json")
	}
	emptyDoc, err := emptyFS.LoadAll()
	if err != nil || len(emptyDoc.Hosts) != 0 || emptyDoc.QuotaState.Stopped == nil {
		t.Fatalf("unexpected empty doc: %+v err=%v", emptyDoc, err)
	}
	if emptyFS.HasFleetStateFile() {
		t.Fatal("LoadAll on empty dir must not create fleet_state.json")
	}

	// 2. Full 5-file migration including case normalization, bounded slices, PendingSettlement settlement,
	//    and preserving legacy files on disk.
	fullDir := t.TempDir()
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	ts := now.Format(time.RFC3339)

	topups := make([]topupRecord, 205)
	for i := range topups {
		topups[i] = topupRecord{At: ts, Amount: 1.0}
	}
	if err := store.DumpJSON(filepath.Join(fullDir, "billing.json"), BillingDoc{
		Version: 1,
		Hosts: map[string]HostBillingRule{
			"HostA.Example.COM": {
				Mode:           BillingModePrepaid,
				Direction:      DirectionTxOnly,
				Currency:       "usd",
				Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
				BalanceAnchor:  BalanceAnchor{Amount: 20.0, CostAtAnchor: 1.0},
				UnitPricePerGB: 0.10,
				Topups:         topups,
				AutoPause:      true,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	closed := make([]closedCycleSnapshot, 26)
	for i := range closed {
		closed[i] = closedCycleSnapshot{Host: "HostA.Example.COM", CycleCost: float64(i)}
	}
	if err := store.DumpJSON(filepath.Join(fullDir, "telemetry.json"), TelemetryDoc{
		Version: 1,
		Hosts: map[string]HostTelemetry{
			"hosta.example.com": {
				Host:              "HostA.Example.COM",
				Source:            "agent",
				LastSeenAt:        ts,
				LastSeq:           7,
				CycleTxBytes:      2 * BytesPerGiB,
				ClosedCycles:      closed,
				PendingSettlement: &PendingCycleSettlement{CycleID: "2026-11-01T00:00:00Z", ClosedCycleCost: 6.0},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(fullDir, "quota_state.json"), FleetQuotaState{
		Stopped: []string{"192.0.2.50"},
		Reasons: map[string]string{"192.0.2.50": "package_limit"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(fullDir, "usage.json"), map[string]any{
		"_ts":        ts,
		"192.0.2.50": map[string]any{"used": 12.5, "total": 500.0, "_ts": ts},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(fullDir, "traffic_history.json"), TrafficHistoryDoc{
		Days: map[string]float64{"2026-12-26": 10.0, "2026-12-27": 12.5},
	}); err != nil {
		t.Fatal(err)
	}

	legacyBillingBefore, _ := os.ReadFile(filepath.Join(fullDir, "billing.json"))

	// Concurrent first-read migration race check.
	fullFS := NewFleetStateStore(fullDir)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := fullFS.LoadAll()
			if err != nil {
				t.Errorf("concurrent LoadAll failed: %v", err)
				return
			}
			if _, ok := d.Hosts["hosta.example.com"]; !ok {
				t.Errorf("missing migrated hosta.example.com: %+v", d.Hosts)
			}
		}()
	}
	wg.Wait()

	if !fullFS.HasFleetStateFile() {
		t.Fatal("expected fleet_state.json created after migration")
	}
	doc, err := fullFS.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	ha := doc.Hosts["hosta.example.com"]
	if ha.Billing == nil || ha.Telemetry == nil {
		t.Fatalf("expected merged billing+telemetry for hosta.example.com: %+v", ha)
	}
	if len(ha.Billing.Topups) != maxTopupHistory || len(ha.Telemetry.ClosedCycles) != maxClosedCycleSnapshots {
		t.Fatalf("bounded slice invariant violated: topups=%d closed=%d", len(ha.Billing.Topups), len(ha.Telemetry.ClosedCycles))
	}
	if ha.Telemetry.PendingSettlement != nil {
		t.Fatalf("expected PendingSettlement settled and cleared on migration: %+v", ha.Telemetry.PendingSettlement)
	}
	// Balance 20 - (6.0 - 1.0) = 15.0
	if math.Abs(ha.Billing.BalanceAnchor.Amount-15.0) > 1e-4 || ha.Billing.BalanceAnchor.SettledCycleID != "2026-11-01T00:00:00Z" {
		t.Fatalf("unexpected settled balance on migration: %+v", ha.Billing.BalanceAnchor)
	}
	if len(doc.QuotaState.Stopped) != 1 || doc.CloudUsage["192.0.2.50"] == nil || len(doc.TrafficHistory.Days) != 2 {
		t.Fatalf("missing migrated quota_state/usage/traffic_history: %+v", doc)
	}
	if doc.Migration == nil || len(doc.Migration.Sources) != 5 {
		t.Fatalf("expected 5 migration sources recorded, got %+v", doc.Migration)
	}
	// Legacy files remain intact on disk.
	legacyBillingAfter, _ := os.ReadFile(filepath.Join(fullDir, "billing.json"))
	if !bytes.Equal(legacyBillingBefore, legacyBillingAfter) {
		t.Fatal("migration modified legacy billing.json on disk")
	}

	// Re-run idempotency: update fleet_state.json, then tamper stale legacy billing.json -> must NOT clobber fleet_state.json.
	if _, err := newBillingTestStore(fullDir).RecordTopup("hosta.example.com", 10.0, "post-migration", now); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(fullDir, "billing.json"), BillingDoc{Version: 1, Hosts: map[string]HostBillingRule{}}); err != nil {
		t.Fatal(err)
	}
	if err := fullFS.ensureMigrated(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := fullFS.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(reloaded.Hosts["hosta.example.com"].Billing.BalanceAnchor.Amount-25.0) > 1e-4 {
		t.Fatalf("stale legacy file clobbered newer fleet_state.json: %+v", reloaded.Hosts["hosta.example.com"].Billing)
	}

	// 3. Partial legacy files migration (only quota_state.json + billing.json).
	partialDir := t.TempDir()
	if err := store.DumpJSON(filepath.Join(partialDir, "quota_state.json"), FleetQuotaState{Stopped: nil}); err != nil {
		t.Fatal(err)
	}
	partialFS := NewFleetStateStore(partialDir)
	pDoc, err := partialFS.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if pDoc.QuotaState.Stopped == nil || len(pDoc.Migration.Sources) != 1 {
		t.Fatalf("unexpected partial migration result: %+v", pDoc)
	}

	// 4. Fail-closed on malformed legacy file.
	for _, legacyName := range []string{"billing.json", "telemetry.json", "quota_state.json", "usage.json", "traffic_history.json"} {
		badDir := t.TempDir()
		if err := store.DumpJSON(filepath.Join(badDir, "billing.json"), BillingDoc{Version: 1, Hosts: map[string]HostBillingRule{}}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(badDir, legacyName), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		badFS := NewFleetStateStore(badDir)
		if err := badFS.ensureMigrated(); err == nil {
			t.Fatalf("expected EnsureMigrated to fail closed on malformed %s", legacyName)
		}
		if badFS.HasFleetStateFile() {
			t.Fatalf("malformed %s must not write partial fleet_state.json", legacyName)
		}
	}

	// 5. Fail-closed on malformed fleet_state.json (must not overwrite from legacy files).
	corruptDir := t.TempDir()
	if err := store.DumpJSON(filepath.Join(corruptDir, "billing.json"), BillingDoc{Version: 1, Hosts: map[string]HostBillingRule{}}); err != nil {
		t.Fatal(err)
	}
	corruptRaw := []byte("null")
	if err := os.WriteFile(fleetStatePath(corruptDir), corruptRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	corruptFS := NewFleetStateStore(corruptDir)
	if _, err := corruptFS.LoadAll(); err == nil {
		t.Fatal("expected LoadAll to fail closed on malformed fleet_state.json")
	}
	if err := corruptFS.ensureMigrated(); err == nil {
		t.Fatal("expected EnsureMigrated to fail closed on malformed fleet_state.json")
	}
	afterCorrupt, _ := os.ReadFile(fleetStatePath(corruptDir))
	if !bytes.Equal(corruptRaw, afterCorrupt) {
		t.Fatal("malformed fleet_state.json was overwritten")
	}
}

func TestFleetStateExportLegacyRollbackAndReupgradeRoundTrip(t *testing.T) {
	dir := t.TempDir()
	fs := NewFleetStateStore(dir)
	bs := newBillingTestStore(dir)
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)

	host := "198.51.100.44"
	if _, err := bs.UpsertRule(host, HostBillingRule{
		Mode:           BillingModePrepaid,
		Direction:      DirectionTxOnly,
		Currency:       "USD",
		Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		BalanceAnchor:  BalanceAnchor{Amount: 12.0},
		UnitPricePerGB: 0.10,
		AutoPause:      true,
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ApplyHeartbeatTransaction(HeartbeatApplyInput{
		Host: host, Source: "agent", Seq: 1, TxDeltaBytes: 3 * BytesPerGiB, SingBoxActive: true,
	}, HeartbeatTransactionOptions{Now: now, EvalBreaker: true, SyncQuotaState: true, RecordDaily: true}); err != nil {
		t.Fatal(err)
	}

	// Pre-plant stale usage.json to verify ExportLegacyFiles removes it when CloudUsage is empty.
	staleUsagePath := filepath.Join(dir, "usage.json")
	if err := store.DumpJSON(staleUsagePath, map[string]any{"_ts": now.Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if err := fs.ExportLegacyFiles(false); err != nil {
		t.Fatalf("ExportLegacyFiles(false) failed: %v", err)
	}
	if !fs.HasFleetStateFile() {
		t.Fatal("ExportLegacyFiles(false) must keep fleet_state.json")
	}
	if _, err := os.Stat(staleUsagePath); !os.IsNotExist(err) {
		t.Fatalf("expected stale usage.json removed when CloudUsage is empty, got err=%v", err)
	}

	// Populate CloudUsage and export with archiveFleetState=true.
	if err := fs.SetCloudUsage(map[string]any{
		"_ts":         now.Format(time.RFC3339),
		"203.0.113.9": map[string]any{"used": 42.0, "total": 500.0, "_ts": now.Format(time.RFC3339)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := fs.ExportLegacyFiles(true); err != nil {
		t.Fatalf("ExportLegacyFiles(true) failed: %v", err)
	}
	if fs.HasFleetStateFile() {
		t.Fatal("ExportLegacyFiles(true) must archive fleet_state.json")
	}
	if _, err := os.Stat(staleUsagePath); err != nil {
		t.Fatalf("expected usage.json exported when CloudUsage non-empty: %v", err)
	}

	// Verify rollback archive exists.
	var rollbackCount int
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range ents {
		if strings.HasPrefix(ent.Name(), "fleet_state.json.rollback-") {
			rollbackCount++
		}
	}
	if rollbackCount != 1 {
		t.Fatalf("expected 1 fleet_state.json.rollback-* file, got %d", rollbackCount)
	}

	// Simulate legacy v1.4.2 mutations on exported legacy files before re-upgrading.
	legacyBilling, err := store.LoadJSON(filepath.Join(dir, "billing.json"), BillingDoc{})
	if err != nil {
		t.Fatal(err)
	}
	r := legacyBilling.Hosts[host]
	r.BalanceAnchor.Amount += 8.0
	legacyBilling.Hosts[host] = r
	if err := store.DumpJSON(filepath.Join(dir, "billing.json"), legacyBilling); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "quota_state.json"), FleetQuotaState{
		Stopped: []string{"203.0.113.9"},
		Reasons: map[string]string{"203.0.113.9": "package_limit"},
	}); err != nil {
		t.Fatal(err)
	}

	// Re-upgrade to Phase 2: auto-migration must import the latest legacy mutations cleanly.
	upgradedFS := NewFleetStateStore(dir)
	upgraded, err := upgradedFS.LoadAll()
	if err != nil {
		t.Fatalf("re-upgrade LoadAll failed: %v", err)
	}
	if !upgradedFS.HasFleetStateFile() {
		t.Fatal("expected re-upgrade to materialize fleet_state.json")
	}
	if math.Abs(upgraded.Hosts[host].Billing.BalanceAnchor.Amount-20.0) > 1e-4 {
		t.Fatalf("expected re-migrated balance=20.0, got %+v", upgraded.Hosts[host].Billing)
	}
	if upgraded.Hosts[host].Telemetry == nil || upgraded.Hosts[host].Telemetry.CycleTxBytes != 3*BytesPerGiB {
		t.Fatalf("expected telemetry round-trip preserved: %+v", upgraded.Hosts[host].Telemetry)
	}
	if !quotaStateHasHost(upgraded.QuotaState, "203.0.113.9") {
		t.Fatalf("expected updated legacy quota_state preserved on re-upgrade: %+v", upgraded.QuotaState)
	}
	if upgraded.CloudUsage["203.0.113.9"] == nil {
		t.Fatalf("expected CloudUsage round-trip preserved: %+v", upgraded.CloudUsage)
	}
	daily := LoadTrafficDaily(dir, now, 30)
	if len(daily) != 1 || daily[0].GB != 3.0 {
		t.Fatalf("expected TrafficHistory round-trip preserved, got %+v", daily)
	}
}

func TestFleetStateValidationDeleteHostAndAgentTokenIsolation(t *testing.T) {
	dir := t.TempDir()
	fs := NewFleetStateStore(dir)
	bs := newBillingTestStore(dir)
	ts := newTelemetryTestStore(dir)
	as := NewAgentTokenStore(dir)
	now := time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC)

	if _, err := as.Issue("198.51.100.77", now); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.UpsertRule("198.51.100.77", HostBillingRule{
		Mode:           BillingModePackage,
		Direction:      DirectionTxOnly,
		Currency:       "USD",
		Cycle:          DefaultCycleConfig(),
		PackageLimitGB: 100,
		AutoPause:      true,
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: "198.51.100.77", Source: "agent", Seq: 1, TxDeltaBytes: 1000,
	}, DefaultBillingRule(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.UpdateQuotaState(func(qs *FleetQuotaState) error {
		syncHostQuotaStateInDoc(qs, "198.51.100.77", true, "package_limit")
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// BillingStore.DeleteHost must preserve Telemetry.
	if err := bs.DeleteHost("198.51.100.77"); err != nil {
		t.Fatal(err)
	}
	if _, hasB, _ := bs.GetHost("198.51.100.77"); hasB {
		t.Fatal("expected billing rule deleted")
	}
	if _, hasT, _ := ts.GetHost("198.51.100.77"); !hasT {
		t.Fatal("expected telemetry preserved after BillingStore.DeleteHost")
	}

	// FleetStateStore.DeleteHost removes host + QuotaState, while AgentTokenStore remains strictly isolated.
	if err := fs.DeleteHost("198.51.100.77"); err != nil {
		t.Fatal(err)
	}
	if _, hasT, _ := ts.GetHost("198.51.100.77"); hasT {
		t.Fatal("expected telemetry removed after FleetStateStore.DeleteHost")
	}
	qs, _ := fs.GetQuotaState()
	if quotaStateHasHost(qs, "198.51.100.77") {
		t.Fatalf("expected host removed from QuotaState: %+v", qs)
	}
	if !as.HasToken("198.51.100.77") {
		t.Fatal("AgentTokenStore must remain strictly separate from FleetStateStore")
	}

	// NormalizeAndValidateFleetState rejects invalid billing rule and normalizes valid restore payload.
	invalid := FleetStateDoc{
		Version: 1,
		Hosts: map[string]FleetStateHost{
			"bad.example": {Billing: &HostBillingRule{Mode: BillingModePackage, PackageLimitGB: 0}},
		},
	}
	if err := NormalizeAndValidateFleetState(&invalid, now); err == nil {
		t.Fatal("expected NormalizeAndValidateFleetState to reject invalid package rule")
	}

	valid := FleetStateDoc{
		Version: 0,
		Hosts: map[string]FleetStateHost{
			"Restore.Example.COM": {
				Billing: &HostBillingRule{
					Mode:           BillingModePrepaid,
					Direction:      DirectionTxOnly,
					Currency:       "usd",
					Cycle:          DefaultCycleConfig(),
					BalanceAnchor:  BalanceAnchor{Amount: 10.0},
					UnitPricePerGB: 0.10,
					AutoPause:      true,
				},
				Telemetry: &HostTelemetry{
					PendingSettlement: &PendingCycleSettlement{CycleID: "2026-11-01T00:00:00Z", ClosedCycleCost: 2.5},
				},
			},
		},
		TrafficHistory: TrafficHistoryDoc{
			Days: map[string]float64{"2020-01-01": 99.0, "2026-12-27": 1.5},
		},
	}
	saved, err := fs.ReplaceAll(valid, now)
	if err != nil {
		t.Fatalf("ReplaceAll failed: %v", err)
	}
	if saved.Version != 1 || saved.QuotaState.Stopped == nil {
		t.Fatalf("expected normalized version/quota_state: %+v", saved)
	}
	entry, ok := saved.Hosts["restore.example.com"]
	if !ok || entry.Telemetry.PendingSettlement != nil || math.Abs(entry.Billing.BalanceAnchor.Amount-7.5) > 1e-4 {
		t.Fatalf("expected key normalization and settlement on ReplaceAll: %+v", entry)
	}
	if _, oldKept := saved.TrafficHistory.Days["2020-01-01"]; oldKept {
		t.Fatal("expected >400d TrafficHistory pruned on ReplaceAll")
	}
}

func TestFleetStatePerInstanceCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	s1 := NewFleetStateStore(dir)
	s2 := NewFleetStateStore(dir)

	if _, err := s1.UpdateQuotaState(func(qs *FleetQuotaState) error {
		qs.Stopped = []string{"198.51.100.1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Prime both per-instance caches.
	d1, err := s1.LoadAll()
	if err != nil || len(d1.QuotaState.Stopped) != 1 {
		t.Fatalf("s1 load failed: %+v err=%v", d1.QuotaState, err)
	}
	d2, err := s2.LoadAll()
	if err != nil || len(d2.QuotaState.Stopped) != 1 {
		t.Fatalf("s2 load failed: %+v err=%v", d2.QuotaState, err)
	}

	// Same-process write via s1 must invalidate s2 via store.PathEpoch.
	if _, err := s1.UpdateQuotaState(func(qs *FleetQuotaState) error {
		qs.Stopped = []string{"198.51.100.2"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d2After, err := s2.LoadAll()
	if err != nil || len(d2After.QuotaState.Stopped) != 1 || d2After.QuotaState.Stopped[0] != "198.51.100.2" {
		t.Fatalf("s2 failed to observe s1 update: %+v err=%v", d2After.QuotaState, err)
	}

	// External direct overwrite (I16-A) must invalidate cache via StatMeta.
	raw := []byte(`{"version":1,"hosts":{},"quota_state":{"stopped_ips":["198.51.100.3","198.51.100.4"]}}` + "\n")
	time.Sleep(5 * time.Millisecond)
	if err := os.WriteFile(s1.Path(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	d1Ext, err := s1.LoadAll()
	if err != nil || len(d1Ext.QuotaState.Stopped) != 2 || d1Ext.QuotaState.Stopped[0] != "198.51.100.3" {
		t.Fatalf("s1 failed to observe external overwrite: %+v err=%v", d1Ext.QuotaState, err)
	}
	d2Ext, err := s2.LoadAll()
	if err != nil || len(d2Ext.QuotaState.Stopped) != 2 || d2Ext.QuotaState.Stopped[1] != "198.51.100.4" {
		t.Fatalf("s2 failed to observe external overwrite: %+v err=%v", d2Ext.QuotaState, err)
	}

	// Concurrent external atomic replacements must never publish stale bytes under a newer inode stamp.
	stop := make(chan struct{})
	started := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			tmp := s1.Path() + ".exttmp"
			ip := fmt.Sprintf("198.51.100.%d", 10+(i%50))
			payload := fmt.Appendf(nil, `{"version":1,"hosts":{},"quota_state":{"stopped_ips":[%q]}}`+"\n", ip)
			if err := os.WriteFile(tmp, payload, 0o600); err == nil {
				_ = os.Rename(tmp, s1.Path())
				if i == 0 {
					close(started)
				}
			}
		}
	}()
	<-started
	for i := 0; i < 40; i++ {
		if d, err := s1.LoadAll(); err != nil || len(d.QuotaState.Stopped) != 1 || !strings.HasPrefix(d.QuotaState.Stopped[0], "198.51.100.") {
			close(stop)
			wg.Wait()
			t.Fatalf("concurrent external replace yielded inconsistent doc: %+v err=%v", d.QuotaState, err)
		}
	}
	close(stop)
	wg.Wait()
}
