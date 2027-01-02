package scheduler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestLocalTelemetrySampling(t *testing.T) {
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "quota-paused")
	nm := core.NewNodeManager(dir)
	host := "192.0.2.10"
	if err := nm.Add(core.Node{Name: "master", Host: host, Port: 443, Role: "exit", Type: "vless", Local: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	const gib = uint64(core.BytesPerGiB)
	const mib = uint64(1 << 20)
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	var sample LocalNicSample
	sched := New(Options{
		DataDir:           dir,
		QuotaSentinelPath: sentinel,
		DisableInitialRun: true,
		LocalNicSamplerFn: func() LocalNicSample { return sample },
	})

	// 1. Initial baseline sample (500 GiB RX/TX) -> establishes baseline with 0 delta.
	sample = LocalNicSample{
		Counters:      map[string]core.NetCounter{"eth0": {RxBytes: 500 * gib, TxBytes: 500 * gib}},
		BootID:        "boot-1",
		UptimeSec:     3600,
		SingBoxActive: true,
		Now:           base,
	}
	sched.RunUsageRefreshOnce(context.Background())

	fs := core.NewFleetStateStore(dir)
	tel, ok, err := fs.GetTelemetryHost(host)
	if err != nil || !ok {
		t.Fatalf("expected telemetry.json populated without tc.json: ok=%v err=%v", ok, err)
	}
	// Phase 3A AC-P3A-07: RunUsageRefreshOnce must no longer write traffic_local.json.
	if _, err := os.Stat(filepath.Join(dir, "traffic_local.json")); !os.IsNotExist(err) {
		t.Fatalf("traffic_local.json must not be written by scheduler, stat err=%v", err)
	}
	if tel.Source != "local_nic" || tel.CycleRxBytes != 0 || tel.CycleTxBytes != 0 {
		t.Fatalf("unexpected baseline telemetry: %+v", tel)
	}

	// 2. Normal increment: +1 GiB RX, +2 GiB TX.
	sample.Counters = map[string]core.NetCounter{"eth0": {RxBytes: 501 * gib, TxBytes: 502 * gib}}
	sample.UptimeSec = 3660
	sample.Now = base.Add(time.Minute)
	sched.RunLocalTelemetryOnce(context.Background())

	// 3. Transient driver dip to 0 followed by rebound above high-water mark:
	// RX rebounds to 501 GiB + 200 MiB (must add only 200 MiB, NOT 501 GiB!).
	// TX rebounds to 502 GiB + 100 MiB (must add only 100 MiB, NOT 502 GiB!).
	sample.Counters = map[string]core.NetCounter{"eth0": {RxBytes: 0, TxBytes: 0}}
	sample.UptimeSec = 3720
	sample.Now = base.Add(2 * time.Minute)
	sched.RunLocalTelemetryOnce(context.Background())

	sample.Counters = map[string]core.NetCounter{"eth0": {RxBytes: 501*gib + 200*mib, TxBytes: 502*gib + 100*mib}}
	sample.UptimeSec = 3780
	sample.Now = base.Add(3 * time.Minute)
	sched.RunLocalTelemetryOnce(context.Background())

	tel, _, _ = fs.GetTelemetryHost(host)
	wantRx := int64(gib + 200*mib)
	wantTx := int64(2*gib + 100*mib)
	if tel.CycleRxBytes != wantRx || tel.CycleTxBytes != wantTx {
		t.Fatalf("rebound protection failed: got rx=%d tx=%d, want rx=%d tx=%d", tel.CycleRxBytes, tel.CycleTxBytes, wantRx, wantTx)
	}

	// 4. Confirmed reboot (boot_id changed): post-boot counter 50 MiB RX / 75 MiB TX must count in full.
	sample.BootID = "boot-2"
	sample.UptimeSec = 10
	sample.Counters = map[string]core.NetCounter{"eth0": {RxBytes: 50 * mib, TxBytes: 75 * mib}}
	sample.Now = base.Add(4 * time.Minute)
	sched.RunLocalTelemetryOnce(context.Background())

	tel, _, _ = fs.GetTelemetryHost(host)
	if tel.CycleRxBytes != wantRx+int64(50*mib) || tel.CycleTxBytes != wantTx+int64(75*mib) {
		t.Fatalf("reboot delta failed: got %+v", tel)
	}

	// 5. No tc.json means usage.json must NOT be fabricated.
	if _, err := os.Stat(filepath.Join(dir, "usage.json")); err == nil {
		t.Fatal("usage.json must not be fabricated when tc.json is absent")
	}

	// 6. traffic_history.json daily series must contain local_nic point without baseline flag.
	daily := core.LoadTrafficDaily(dir, sample.Now, 30)
	if len(daily) != 1 || daily[0].Source != "local_nic" || daily[0].Baseline || daily[0].GB != 2.17 {
		t.Fatalf("unexpected local_nic daily history: %+v", daily)
	}
}

func TestLocalHostBillingBreaker(t *testing.T) {
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "quota-paused")
	host := "192.0.2.10"
	remoteHost := "203.0.113.99"

	nm := core.NewNodeManager(dir)
	if err := nm.Add(core.Node{Name: "master", Host: host, Port: 443, Role: "exit", Type: "vless", Local: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	// Seed an already-stopped remote host in quota_state.json to ensure local transitions never clobber it.
	if err := store.DumpJSON(filepath.Join(dir, "quota_state.json"), quotaState{
		Stopped: []string{remoteHost},
		Reasons: map[string]string{remoteHost: "low_balance"},
	}); err != nil {
		t.Fatal(err)
	}

	// Configure prepaid rule on master: balance $2.00, min stop $1.00, free 0 GB, $0.50/GB, warn 80%, trip 95%.
	// Spendable = $1.00 (2 GB). Warning starts at 1.6 GB ($0.80); trip at remaining <= $1.00 (2 GB).
	fs := core.NewFleetStateStore(dir)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if _, _, _, err := fs.UpsertBillingRuleTransaction(host, core.HostBillingRule{
		Mode:           core.BillingModePrepaid,
		Direction:      core.DirectionTxOnly,
		Currency:       "USD",
		Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		BalanceAnchor:  core.BalanceAnchor{Amount: 2.0, CostAtAnchor: 0},
		FreeTierGB:     0,
		UnitPricePerGB: 0.50,
		MinBalanceStop: 1.0,
		WarnPct:        80,
		TripPct:        95,
		AutoPause:      true,
	}, false, now); err != nil {
		t.Fatal(err)
	}

	const gib = uint64(core.BytesPerGiB)
	var sample LocalNicSample
	var actions []string
	sched := New(Options{
		DataDir:           dir,
		QuotaSentinelPath: sentinel,
		DisableInitialRun: true,
		LocalNicSamplerFn: func() LocalNicSample { return sample },
		ControlServiceFn: func(_ context.Context, action string) error {
			actions = append(actions, action)
			return nil
		},
	})

	// Baseline.
	sample = LocalNicSample{
		Counters: map[string]core.NetCounter{"eth0": {RxBytes: 0, TxBytes: 10 * gib}},
		BootID:   "boot-a", UptimeSec: 100, SingBoxActive: true, Now: now,
	}
	sched.RunLocalTelemetryOnce(context.Background())
	if len(actions) != 0 || guard.IsQuotaPaused(sentinel) {
		t.Fatalf("baseline must not pause: actions=%v paused=%v", actions, guard.IsQuotaPaused(sentinel))
	}

	// Consume 2.5 GiB TX -> cost $1.25 -> remaining $0.75 <= $1.00 -> TRIP!
	sample.Counters = map[string]core.NetCounter{"eth0": {RxBytes: 0, TxBytes: 12*gib + gib/2}}
	sample.UptimeSec = 160
	sample.Now = now.Add(time.Minute)
	sched.RunLocalTelemetryOnce(context.Background())
	if strings.Join(actions, ",") != "stop" || !guard.IsQuotaPaused(sentinel) {
		t.Fatalf("expected stop + sentinel on prepaid trip, actions=%v paused=%v", actions, guard.IsQuotaPaused(sentinel))
	}
	qs, _ := sched.fleetState.GetQuotaState()
	if len(qs.Stopped) != 2 || qs.Reasons[host] != "low_balance" || qs.Reasons[remoteHost] != "low_balance" {
		t.Fatalf("expected both remote and local host preserved in fleet_state quota_state: %+v", qs)
	}

	// Small unanchored balance bump (+$0.35 -> anchor $2.35, cost_at_anchor $0, spendable $1.35, spent $1.25 = 92.6% >= 80%):
	// hysteresis must keep the breaker paused while still inside the warning zone.
	if _, err := fs.Update(func(doc *core.FleetStateDoc) error {
		entry := doc.Hosts[host]
		b := *entry.Billing
		b.BalanceAnchor.Amount += 0.35
		entry.Billing = &b
		doc.Hosts[host] = entry
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sample.UptimeSec = 220
	sample.Now = now.Add(2 * time.Minute)
	sched.RunLocalTelemetryOnce(context.Background())
	if strings.Join(actions, ",") != "stop" || !guard.IsQuotaPaused(sentinel) {
		t.Fatalf("hysteresis must keep paused inside warning zone: actions=%v paused=%v", actions, guard.IsQuotaPaused(sentinel))
	}

	// Large topup (+$5.00 -> anchor $7.35, well below warn%) -> must remove sentinel & call start!
	if _, _, _, err := fs.TopupBillingTransaction(host, 5.0, "full topup", sample.Now.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	sample.UptimeSec = 280
	sample.Now = now.Add(3 * time.Minute)
	sched.RunLocalTelemetryOnce(context.Background())
	if strings.Join(actions, ",") != "stop,start" || guard.IsQuotaPaused(sentinel) {
		t.Fatalf("expected stop,start recovery after topup, actions=%v paused=%v", actions, guard.IsQuotaPaused(sentinel))
	}
	qs, _ = sched.fleetState.GetQuotaState()
	if len(qs.Stopped) != 1 || qs.Stopped[0] != remoteHost || qs.Reasons[host] != "" {
		t.Fatalf("expected local host removed and remote host preserved in fleet_state quota_state: %+v", qs)
	}
}

func TestLocalHostBillingBreakerTCCoexistence(t *testing.T) {
	// Subcase A: tc.json configured + NO billing.json rule -> RunLocalTelemetryOnce MUST NOT clear tc.json pause!
	t.Run("no_rule_respects_tc_pause", func(t *testing.T) {
		dir := t.TempDir()
		sentinel := filepath.Join(dir, "quota-paused")
		host := "192.0.2.10"
		_ = core.NewNodeManager(dir).Add(core.Node{Name: "master", Host: host, Port: 443, Local: true, QuotaControlManaged: true})
		_ = store.DumpJSON(filepath.Join(dir, "tc.json"), map[string]any{"secret_id": "AKID", "secret_key": "SEC"})
		_ = store.DumpJSON(filepath.Join(dir, "quota_state.json"), quotaState{Stopped: []string{host}})
		_ = store.AtomicWriteFile(sentinel, []byte("2026-12-22T00:00:00Z\n"), 0o600)

		var actions []string
		sched := New(Options{
			DataDir:           dir,
			QuotaSentinelPath: sentinel,
			DisableInitialRun: true,
			LocalNicSamplerFn: func() LocalNicSample {
				return LocalNicSample{Counters: map[string]core.NetCounter{"eth0": {RxBytes: 100, TxBytes: 200}}, BootID: "b1", UptimeSec: 10}
			},
			ControlServiceFn: func(_ context.Context, action string) error {
				actions = append(actions, action)
				return nil
			},
		})
		sched.RunLocalTelemetryOnce(context.Background())
		if len(actions) != 0 || !guard.IsQuotaPaused(sentinel) {
			t.Fatalf("must not override tc.json pause when billing.json has no rule: actions=%v paused=%v", actions, guard.IsQuotaPaused(sentinel))
		}
	})

	// Subcase B: tc.json configured + explicit prepaid rule -> prepaid overrides cloud package breaker!
	t.Run("prepaid_overrides_tc_breaker", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Header.Get("X-TC-Action") {
			case "DescribeRegions":
				_ = json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"RegionSet": []map[string]any{{"Region": "ap-hongkong", "RegionState": "AVAILABLE"}}}})
			case "DescribeInstances":
				_ = json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"TotalCount": 1, "InstanceSet": []map[string]any{{"InstanceId": "lh-1", "InstanceName": "hk", "InstanceState": "RUNNING", "PublicAddresses": []string{"192.0.2.10"}}}}})
			case "DescribeInstancesTrafficPackages":
				// Cloud says 99% used, which would trip tc.json breaker if prepaid override didn't win.
				_ = json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"InstanceTrafficPackageSet": []map[string]any{{"InstanceId": "lh-1", "TrafficPackageSet": []map[string]any{{"TrafficUsed": int64(99 * core.BytesPerGiB), "TrafficPackageTotal": int64(100 * core.BytesPerGiB), "StartTime": "2026-12-01T00:00:00Z", "EndTime": "2027-01-01T00:00:00Z"}}}}}})
			}
		}))
		defer srv.Close()

		dir := t.TempDir()
		sentinel := filepath.Join(dir, "quota-paused")
		host := "192.0.2.10"
		_ = core.NewNodeManager(dir).Add(core.Node{Name: "hk", Host: host, Port: 443, Local: true, QuotaControlManaged: true})
		_ = store.DumpJSON(filepath.Join(dir, "tc.json"), map[string]any{"secret_id": "AKID", "secret_key": "SEC"})
		_, _, _, _ = core.NewFleetStateStore(dir).UpsertBillingRuleTransaction(host, core.HostBillingRule{
			Mode: core.BillingModePrepaid, Direction: core.DirectionTxOnly, Currency: "USD",
			Cycle:         core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
			BalanceAnchor: core.BalanceAnchor{Amount: 20.0}, UnitPricePerGB: 0.1, MinBalanceStop: 1.0, AutoPause: true,
		}, false, time.Now().UTC())

		var actions []string
		sched := New(Options{
			DataDir:           dir,
			QuotaSentinelPath: sentinel,
			TencentEndpoint:   srv.URL,
			HTTPClient:        srv.Client(),
			DisableInitialRun: true,
			LocalNicSamplerFn: func() LocalNicSample {
				return LocalNicSample{Counters: map[string]core.NetCounter{"eth0": {RxBytes: 0, TxBytes: 100}}, BootID: "b1", UptimeSec: 10}
			},
			ControlServiceFn: func(_ context.Context, action string) error {
				actions = append(actions, action)
				return nil
			},
		})
		sched.RunUsageRefreshOnce(context.Background())
		if len(actions) != 0 || guard.IsQuotaPaused(sentinel) {
			t.Fatalf("prepaid billing rule must override tc.json package breaker: actions=%v paused=%v", actions, guard.IsQuotaPaused(sentinel))
		}
	})

	// Subcase C: tc.json configured + stale cloud data + explicit package rule -> enforces local_nic fallback!
	t.Run("package_falls_back_when_tc_stale", func(t *testing.T) {
		dir := t.TempDir()
		sentinel := filepath.Join(dir, "quota-paused")
		host := "192.0.2.10"
		_ = core.NewNodeManager(dir).Add(core.Node{Name: "hk", Host: host, Port: 443, Local: true, QuotaControlManaged: true})
		_ = store.DumpJSON(filepath.Join(dir, "tc.json"), map[string]any{"secret_id": "AKID", "secret_key": "SEC"})
		_ = store.DumpJSON(filepath.Join(dir, "usage.json"), map[string]any{
			"_ts": time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339),
			host:  map[string]any{"used": 10.0, "total": 100.0},
		})
		now := time.Now().UTC()
		_, _, _, _ = core.NewFleetStateStore(dir).UpsertBillingRuleTransaction(host, core.HostBillingRule{
			Mode: core.BillingModePackage, Direction: core.DirectionTxOnly, Currency: "USD",
			Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
			PackageLimitGB: 10.0, WarnPct: 75, TripPct: 85, AutoPause: true,
		}, false, now)

		var sample LocalNicSample
		var actions []string
		sched := New(Options{
			DataDir:           dir,
			QuotaSentinelPath: sentinel,
			DisableInitialRun: true,
			LocalNicSamplerFn: func() LocalNicSample { return sample },
			ControlServiceFn: func(_ context.Context, action string) error {
				actions = append(actions, action)
				return nil
			},
		})
		sample = LocalNicSample{Counters: map[string]core.NetCounter{"eth0": {TxBytes: 0}}, BootID: "b1", UptimeSec: 10, Now: now}
		sched.RunLocalTelemetryOnce(context.Background())
		sample = LocalNicSample{Counters: map[string]core.NetCounter{"eth0": {TxBytes: uint64(9 * core.BytesPerGiB)}}, BootID: "b1", UptimeSec: 70, Now: now.Add(time.Minute)}
		sched.RunLocalTelemetryOnce(context.Background())
		if strings.Join(actions, ",") != "stop" || !guard.IsQuotaPaused(sentinel) {
			t.Fatalf("expected package rule to enforce local_nic when tc.json is stale: actions=%v paused=%v", actions, guard.IsQuotaPaused(sentinel))
		}
	})
}

func TestSchedulerLocalTelemetryTickerRunsAndCancels(t *testing.T) {
	dir := t.TempDir()
	host := "192.0.2.10"
	_ = core.NewNodeManager(dir).Add(core.Node{Name: "master", Host: host, Port: 443, Local: true, Enabled: true})

	var mu sync.Mutex
	calls := 0
	reached := make(chan struct{}, 1)
	sched := New(Options{
		DataDir:           dir,
		ProbeEvery:        time.Hour,
		LocalTrafficEvery: 20 * time.Millisecond,
		UsageEvery:        time.Hour,
		IPCheckEvery:      time.Hour,
		BackupEvery:       time.Hour,
		DisableInitialRun: true,
		LocalNicSamplerFn: func() LocalNicSample {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 2 {
				select {
				case reached <- struct{}{}:
				default:
				}
			}
			c := uint64(n) * 1024
			return LocalNicSample{
				Counters:  map[string]core.NetCounter{"eth0": {RxBytes: c, TxBytes: c * 2}},
				BootID:    "tick-boot",
				UptimeSec: int64(n * 10),
				Now:       time.Now().UTC(),
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	sched.Start(ctx)
	select {
	case <-reached:
		// Wait briefly for the second sample to finish persisting before cancelling.
		time.Sleep(30 * time.Millisecond)
	case <-time.After(2 * time.Second):
	}
	cancel()
	sched.Wait()

	mu.Lock()
	totalCalls := calls
	mu.Unlock()
	if totalCalls < 2 {
		t.Fatalf("expected LocalTrafficEvery ticker to fire >=2 times, got %d", totalCalls)
	}
	tel, ok, err := core.NewFleetStateStore(dir).GetTelemetryHost(host)
	if err != nil || !ok || tel.Source != "local_nic" || tel.CycleRxBytes == 0 {
		t.Fatalf("expected local_nic telemetry accumulated by ticker: ok=%v err=%v tel=%+v", ok, err, tel)
	}
}

// Regression test for Bug 1: legacy Tencent Cloud enforceLocalQuotaBreaker must
// preserve remote stopped hosts and reasons in quota_state.json when local trips or recovers.
func TestLegacyTencentBreakerPreservesRemoteStoppedHosts(t *testing.T) {
	dir := t.TempDir()
	localHost := "198.51.100.1"
	remoteHost := "203.0.113.99"
	sentinel := filepath.Join(dir, "quota-paused")
	nodes := []core.Node{
		{Name: "tc-master", Host: localHost, Port: 443, Local: true, Enabled: true, QuotaControlManaged: true},
		{Name: "gcp-prepaid", Host: remoteHost, Port: 443, Local: false, Enabled: true, Source: "reverse_join"},
	}
	_ = core.NewNodeManager(dir).AddBatch(nodes)
	statePath := filepath.Join(dir, "quota_state.json")
	if err := store.DumpJSON(statePath, quotaState{
		Stopped: []string{remoteHost},
		Reasons: map[string]string{remoteHost: "low_balance"},
	}); err != nil {
		t.Fatal(err)
	}

	var actions []string
	sched := New(Options{
		DataDir:           dir,
		QuotaSentinelPath: sentinel,
		DisableInitialRun: true,
		ControlServiceFn: func(_ context.Context, action string) error {
			actions = append(actions, action)
			return nil
		},
	})

	// 1. Local Tencent host trips 90% >= 85%: both remoteHost and localHost must be in stopped_ips.
	usageTrip := map[string]any{localHost: map[string]any{"used": 900.0, "total": 1000.0}}
	if err := sched.enforceLocalQuotaBreaker(context.Background(), nodes, usageTrip, 85); err != nil {
		t.Fatalf("trip failed: %v", err)
	}
	stTrip, _ := sched.fleetState.GetQuotaState()
	hasLocal, hasRemote := false, false
	for _, ip := range stTrip.Stopped {
		if ip == localHost {
			hasLocal = true
		}
		if ip == remoteHost {
			hasRemote = true
		}
	}
	if !hasLocal || !hasRemote || stTrip.Reasons[remoteHost] != "low_balance" {
		t.Fatalf("local Tencent trip wiped remote host state: %+v", stTrip)
	}

	// 2. Local Tencent host recovers (5% < 75%): localHost removed, remoteHost MUST remain stopped!
	usageRecover := map[string]any{localHost: map[string]any{"used": 50.0, "total": 1000.0}}
	if err := sched.enforceLocalQuotaBreaker(context.Background(), nodes, usageRecover, 85); err != nil {
		t.Fatalf("recover failed: %v", err)
	}
	stRec, _ := sched.fleetState.GetQuotaState()
	if len(stRec.Stopped) != 1 || stRec.Stopped[0] != remoteHost || stRec.Reasons[remoteHost] != "low_balance" {
		t.Fatalf("local Tencent recovery wiped remote stopped host: %+v", stRec)
	}
	if strings.Join(actions, ",") != "stop,start" {
		t.Fatalf("unexpected service actions: %v", actions)
	}
}
