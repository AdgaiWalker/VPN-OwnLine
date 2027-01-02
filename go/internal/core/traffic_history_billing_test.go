package core

import (
	"math"
	"testing"
	"time"
)

func TestTrafficHistoryTelemetryAccumulationAndBackwardCompat(t *testing.T) {
	dir := t.TempDir()
	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)

	// Host A (local_nic) + Host B (agent) report multiple increments on day1.
	if err := recordTelemetryDaily(dir, "192.0.2.10", 1*BytesPerGiB, 2*BytesPerGiB, 2*BytesPerGiB, 0, "CNY", "local_nic", day1); err != nil {
		t.Fatalf("record host A #1: %v", err)
	}
	if err := recordTelemetryDaily(dir, "192.0.2.10", 512<<20, 1*BytesPerGiB, 1*BytesPerGiB, 0, "CNY", "local_nic", day1.Add(time.Minute)); err != nil {
		t.Fatalf("record host A #2: %v", err)
	}
	// Case-insensitive host deduplication and invalid costDelta clamping.
	if err := recordTelemetryDaily(dir, "Relay.Example.COM", 2*BytesPerGiB, 1*BytesPerGiB, 3*BytesPerGiB, 0.36, "usd", "agent", day1); err != nil {
		t.Fatalf("record host B #1: %v", err)
	}
	if err := recordTelemetryDaily(dir, "relay.example.com", 0, 1*BytesPerGiB, 1*BytesPerGiB, math.NaN(), "USD", "agent", day1.Add(2*time.Minute)); err != nil {
		t.Fatalf("record host B #2: %v", err)
	}
	// Cloud refresh on the same day must preserve accumulated telemetry fields on Host A.
	nodes := []Node{{Name: "local", Host: "192.0.2.10", Local: true, Enabled: true}}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{
		"192.0.2.10": {"used": 50.0, "start": "2026-12-01"},
	}, day1.Add(3*time.Minute)); err != nil {
		t.Fatalf("RecordHostTraffic preserve failed: %v", err)
	}

	// Day2 has only agent traffic.
	if err := recordTelemetryDaily(dir, "relay.example.com", 0, 4*BytesPerGiB, 4*BytesPerGiB, 0.48, "USD", "agent", day2); err != nil {
		t.Fatalf("record day2: %v", err)
	}

	daily := LoadTrafficDaily(dir, day2, 30)
	if len(daily) != 2 {
		t.Fatalf("expected 2 daily entries, got %+v", daily)
	}
	if daily[0].Date != "2026-12-20" || daily[0].GB != 7.0 || daily[0].Baseline || daily[0].Source != "telemetry" {
		t.Fatalf("unexpected day1 telemetry point (must NOT be baseline): %+v", daily[0])
	}
	if daily[1].Date != "2026-12-21" || daily[1].GB != 4.0 || daily[1].Baseline || daily[1].Source != "agent" {
		t.Fatalf("unexpected day2 telemetry point: %+v", daily[1])
	}
}

func TestTrafficStatsMultiHostTelemetryAndCloudHybrid(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	yesterday := now.AddDate(0, 0, -1)

	nodes := []Node{
		{Name: "cn-relay", Host: "192.0.2.10", Role: "relay", Type: "vless", Local: true, Enabled: true},
		{Name: "cn-relay-HY2", Host: "192.0.2.10", Role: "relay", Type: "hysteria2", Local: true, Enabled: true},
		{Name: "us-exit", Host: "203.0.113.20", Role: "exit", Type: "vless", Enabled: true},
		{Name: "us-exit-HY2", Host: "203.0.113.20", Role: "exit", Type: "hysteria2", Enabled: true},
		{Name: "sg-cloud", Host: "198.51.100.30", Role: "exit", Type: "vless", Enabled: true},
	}

	// Host 1: Explicit package rule (CNY 30/mo) + local_nic telemetry (3 RX / 5 TX GiB, tx_only)
	// alongside fresh cloud usage 120/500 GB. Per I16-B, explicit billing.json rules win.
	bs := newBillingTestStore(dir)
	if _, err := bs.UpsertRule("192.0.2.10", HostBillingRule{
		Mode:           BillingModePackage,
		Direction:      DirectionTxOnly,
		Currency:       "CNY",
		Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		PackageLimitGB: 500,
		MonthlyFee:     30,
		AutoPause:      true,
	}, now); err != nil {
		t.Fatal(err)
	}

	// Host 2: GCP prepaid pay-as-you-go (USD), 1 GB free, $0.12/GB, balance $10.00.
	if _, err := bs.UpsertRule("203.0.113.20", HostBillingRule{
		Mode:           BillingModePrepaid,
		Direction:      DirectionRxPlusTx,
		Currency:       "USD",
		Cycle:          CycleConfig{Mode: CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
		BalanceAnchor:  BalanceAnchor{Amount: 10.0, CostAtAnchor: 0},
		FreeTierGB:     1.0,
		UnitPricePerGB: 0.12,
		MinBalanceStop: 1.0,
		AutoPause:      true,
	}, now); err != nil {
		t.Fatal(err)
	}

	ts := newTelemetryTestStore(dir)
	cnRule, _, _ := bs.GetHost("192.0.2.10")
	usRule, _, _ := bs.GetHost("203.0.113.20")
	if _, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: "192.0.2.10", Source: "local_nic", Seq: 1, RxDeltaBytes: 3 * BytesPerGiB, TxDeltaBytes: 5 * BytesPerGiB, SingBoxActive: true,
	}, cnRule, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.ApplyHeartbeat(HeartbeatApplyInput{
		Host: "203.0.113.20", Source: "agent", Seq: 1, RxDeltaBytes: 2 * BytesPerGiB, TxDeltaBytes: 4 * BytesPerGiB, SingBoxActive: true,
	}, usRule, now); err != nil {
		t.Fatal(err)
	}

	// Multi-host daily history: yesterday had cloud baseline + agent, today has cloud + agent deltas.
	if err := RecordHostTraffic(dir, nodes[:1], map[string]map[string]any{"192.0.2.10": {"used": 100.0, "start": "2026-12-01"}}, yesterday); err != nil {
		t.Fatal(err)
	}
	if err := RecordHostTraffic(dir, nodes[:1], map[string]map[string]any{"192.0.2.10": {"used": 120.0, "start": "2026-12-01"}}, now); err != nil {
		t.Fatal(err)
	}
	if err := recordTelemetryDaily(dir, "203.0.113.20", 2*BytesPerGiB, 4*BytesPerGiB, 6*BytesPerGiB, 0.60, "USD", "agent", now); err != nil {
		t.Fatal(err)
	}

	// Host 3 (198.51.100.30) has NO explicit billing.json rule, so fresh cloud usage.json is used.
	usage := map[string]any{
		"_ts":           now.Format(time.RFC3339),
		"192.0.2.10":    map[string]any{"used": 120.0, "total": 500.0, "start": "2026-12-01", "end": "2027-01-01", "_ts": now.Format(time.RFC3339)},
		"198.51.100.30": map[string]any{"used": 120.0, "total": 500.0, "start": "2026-12-01", "end": "2027-01-01", "_ts": now.Format(time.RFC3339)},
	}
	stats := TrafficStats(dir, nodes, usage, 85, now)

	// Backward-compatible top-level keys must exist.
	for _, k := range []string{"ok", "as_of", "_ts", "breaker_threshold_pct", "nodes", "daily", "daily_source", "partial", "total"} {
		if _, exists := stats[k]; !exists {
			t.Fatalf("missing backward-compatible key %q in TrafficStats", k)
		}
	}
	if stats["daily_source"] != "mixed" {
		t.Fatalf("expected daily_source=mixed for cloud+agent multi-host series, got %v", stats["daily_source"])
	}
	if stats["partial"] != false {
		t.Fatalf("expected partial=false when cloud host is fresh and agent is online, got %v", stats["partial"])
	}

	byHost := stats["nodes"].(map[string]any)
	if len(byHost) != 3 {
		t.Fatalf("expected VLESS+HY2 deduplicated to 3 physical hosts, got %d (%+v)", len(byHost), byHost)
	}
	us := byHost["203.0.113.20"].(map[string]any)
	if us["name"] != "us-exit" || us["used_gb"] != 6.0 || us["rx_gb"] != 2.0 || us["tx_gb"] != 4.0 || us["cycle_cost"] != 0.6 || us["remaining_balance"] != 9.4 {
		t.Fatalf("unexpected prepaid US host enrichment: %+v", us)
	}
	cn := byHost["192.0.2.10"].(map[string]any)
	if cn["name"] != "cn-relay" || cn["used_gb"] != 5.0 || cn["total_gb"] != 500.0 || cn["stale"] != false {
		t.Fatalf("explicit package rule must take precedence over cloud usage.json (I16-B): %+v", cn)
	}
	sg := byHost["198.51.100.30"].(map[string]any)
	if sg["name"] != "sg-cloud" || sg["used_gb"] != 120.0 || sg["total_gb"] != 500.0 || sg["stale"] != false {
		t.Fatalf("host without explicit rule must fall back to fresh cloud usage.json: %+v", sg)
	}

	tot := stats["total"].(map[string]any)
	if tot["this_month_gb"] != 131.0 || tot["today_gb"] != 26.0 {
		t.Fatalf("unexpected totals (cloud 20 + agent 6 = 26 today, 5+6+120=131 month): %+v", tot)
	}
	if tot["host_count"] != 3 || tot["online_agents"] != 1 || tot["mixed_relay_and_exit"] != true {
		t.Fatalf("unexpected fleet metadata: %+v", tot)
	}
	costs := tot["estimated_cost_by_currency"].(map[string]float64)
	if math.Abs(costs["CNY"]-30.0) > 1e-4 || math.Abs(costs["USD"]-0.60) > 1e-4 {
		t.Fatalf("unexpected multi-currency cost summary: %+v", costs)
	}
	roles := tot["by_role_billed_gb"].(map[string]float64)
	if roles["relay"] != 5.0 || roles["exit"] != 126.0 {
		t.Fatalf("unexpected role breakdown: %+v", roles)
	}
}

func TestRecordHostTrafficMixedAgentOrderingAndPoisonedPartialSelfHeal(t *testing.T) {
	dir := t.TempDir()
	day1 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC)
	cloudHost := "198.51.100.10"
	agentHost := "203.0.113.20"
	nodes := []Node{
		{Name: "sv", Host: cloudHost, Role: "exit", Type: "vless", Local: true, Enabled: true},
		{Name: "or", Host: agentHost, Role: "exit", Type: "vless", Enabled: true},
	}

	// Production order on Day 1: agent writes telemetry BEFORE Tencent Cloud snapshot runs.
	if err := recordTelemetryDaily(dir, agentHost, 9*BytesPerGiB, 9*BytesPerGiB, 9*BytesPerGiB, 0, "USD", "agent", day1); err != nil {
		t.Fatalf("day1 agent telemetry: %v", err)
	}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{
		cloudHost: {"used": 3.98, "start": "2026-12-01"},
	}, day1.Add(time.Minute)); err != nil {
		t.Fatalf("day1 cloud snapshot: %v", err)
	}
	// Production order on Day 2: agent writes 1.11 GiB BEFORE Tencent Cloud snapshot runs.
	day2Bytes := int64(math.Round(1.11 * float64(BytesPerGiB)))
	if err := recordTelemetryDaily(dir, agentHost, day2Bytes, day2Bytes, day2Bytes, 0, "USD", "agent", day2); err != nil {
		t.Fatalf("day2 agent telemetry: %v", err)
	}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{
		cloudHost: {"used": 3.98, "start": "2026-12-01"},
	}, day2.Add(time.Minute)); err != nil {
		t.Fatalf("day2 cloud snapshot: %v", err)
	}

	state, err := NewFleetStateStore(dir).LoadAll()
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if state.TrafficHistory.Partial["2026-12-28"] || state.TrafficHistory.Partial["2026-12-29"] {
		t.Fatalf("preserving agent telemetry host must never mark cloud days partial: %+v", state.TrafficHistory.Partial)
	}

	daily := LoadTrafficDaily(dir, day2.Add(time.Minute), 30)
	if len(daily) != 2 {
		t.Fatalf("expected 2 daily entries, got %+v", daily)
	}
	if daily[1].Date != "2026-12-29" || daily[1].Baseline || daily[1].GB != 1.11 || daily[1].Source != "mixed" {
		t.Fatalf("expected non-baseline mixed day2 with 1.11 GB, got %+v", daily[1])
	}
	usage := map[string]any{
		"_ts":     day2.Add(time.Minute).Format(time.RFC3339),
		cloudHost: map[string]any{"used": 3.98, "total": 512.0, "start": "2026-12-01", "_ts": day2.Add(time.Minute).Format(time.RFC3339)},
	}
	stats := TrafficStats(dir, nodes, usage, 85, day2.Add(time.Minute))
	tot := stats["total"].(map[string]any)
	if tot["today_gb"] != 1.11 {
		t.Fatalf("expected today_gb=1.11, got %v", tot["today_gb"])
	}

	// Simulate pre-v1.5.8 poisoned Partial["2026-12-28"]=true and confirm RecordHostTraffic self-heals it.
	if _, err := NewFleetStateStore(dir).Update(func(doc *FleetStateDoc) error {
		doc.TrafficHistory.Partial["2026-12-28"] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if before := LoadTrafficDaily(dir, day2.Add(2*time.Minute), 30); !before[1].Baseline {
		t.Fatalf("expected poisoned partial to trigger baseline before self-heal: %+v", before[1])
	}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{
		cloudHost: {"used": 3.98, "start": "2026-12-01"},
	}, day2.Add(2*time.Minute)); err != nil {
		t.Fatalf("self-heal cloud refresh: %v", err)
	}
	healedState, _ := NewFleetStateStore(dir).LoadAll()
	if healedState.TrafficHistory.Partial["2026-12-28"] {
		t.Fatalf("expected poisoned yesterday partial flag to self-heal, got %+v", healedState.TrafficHistory.Partial)
	}
	if after := LoadTrafficDaily(dir, day2.Add(2*time.Minute), 30); after[1].Baseline || after[1].GB != 1.11 {
		t.Fatalf("expected day2 healed to non-baseline 1.11 GB, got %+v", after[1])
	}

	// Negative guard: genuine missing cloud host on Day 1 must NOT be self-healed.
	dir2 := t.TempDir()
	cloudHostB := "198.51.100.11"
	twoCloudNodes := []Node{
		{Name: "sv", Host: cloudHost, Role: "exit", Type: "vless", Local: true, Enabled: true},
		{Name: "sg", Host: cloudHostB, Role: "exit", Type: "vless", QuotaControlManaged: true, Enabled: true},
		{Name: "or", Host: agentHost, Role: "exit", Type: "vless", Enabled: true},
	}
	_ = recordTelemetryDaily(dir2, agentHost, BytesPerGiB, BytesPerGiB, BytesPerGiB, 0, "USD", "agent", day1)
	_ = RecordHostTraffic(dir2, twoCloudNodes, map[string]map[string]any{
		cloudHost: {"used": 3.98, "start": "2026-12-01"},
	}, day1.Add(time.Minute))
	_ = recordTelemetryDaily(dir2, agentHost, day2Bytes, day2Bytes, day2Bytes, 0, "USD", "agent", day2)
	_ = RecordHostTraffic(dir2, twoCloudNodes, map[string]map[string]any{
		cloudHost:  {"used": 3.98, "start": "2026-12-01"},
		cloudHostB: {"used": 10.0, "start": "2026-12-01"},
	}, day2.Add(time.Minute))
	s2, _ := NewFleetStateStore(dir2).LoadAll()
	if !s2.TrafficHistory.Partial["2026-12-28"] {
		t.Fatalf("genuine missing cloud host on day1 must keep Partial[day1]=true: %+v", s2.TrafficHistory.Partial)
	}
	d2 := LoadTrafficDaily(dir2, day2.Add(time.Minute), 30)
	if !d2[1].Baseline {
		t.Fatalf("day2 after genuine missing cloud host must remain baseline: %+v", d2[1])
	}
}
