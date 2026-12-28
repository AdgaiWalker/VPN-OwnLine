package core

import (
	"testing"
	"time"
)

func TestTrafficDailyDeltasAndCycleReset(t *testing.T) {
	dir := t.TempDir()
	day := func(d int) time.Time { return time.Date(2026, 12, d, 10, 0, 0, 0, time.UTC) }
	for _, snap := range []struct {
		day  int
		used float64
	}{{10, 100}, {10, 101}, {11, 112.5}, {12, 130}, {13, 3.2}} {
		if err := RecordTrafficSnapshot(dir, snap.used, day(snap.day)); err != nil {
			t.Fatal(err)
		}
	}
	daily := LoadTrafficDaily(dir, day(13), 371)
	if len(daily) != 4 {
		t.Fatalf("expected 4 recorded days, got %+v", daily)
	}
	want := []struct {
		date string
		gb   float64
	}{
		{"2026-12-10", 0},
		{"2026-12-11", 11.5},
		{"2026-12-12", 17.5},
		{"2026-12-13", 3.2},
	}
	for i, w := range want {
		if daily[i].Date != w.date || daily[i].GB != w.gb {
			t.Fatalf("day %d = %+v, want %+v", i, daily[i], w)
		}
	}
	if !daily[0].Baseline || daily[1].Baseline {
		t.Fatalf("only the first recorded day must be marked baseline: %+v", daily)
	}
	if got := LoadTrafficDaily(dir, day(13), 2); len(got) != 2 || got[0].Date != "2026-12-12" {
		t.Fatalf("maxDays window must tail-slice, got %+v", got)
	}
}

func TestHostHistoryNeverSplitsLegacyAggregateOrBridgesGaps(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	nodes := []Node{{Host: "a", Local: true}, {Host: "b", QuotaControlManaged: true}}
	if err := RecordTrafficSnapshot(dir, 190, now.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	sample := func(day int, entries map[string]map[string]any) {
		if err := RecordHostTraffic(dir, nodes, entries, now.AddDate(0, 0, day)); err != nil {
			t.Fatal(err)
		}
	}
	sample(0, map[string]map[string]any{"a": {"used": 2.0}, "b": {"used": 105.0}})
	sample(1, map[string]map[string]any{"a": {"used": 3.0}})
	sample(3, map[string]map[string]any{"a": {"used": 4.0}, "b": {"used": 115.0}})
	points := LoadTrafficDaily(dir, now.AddDate(0, 0, 3), 371)
	if len(points) != 4 {
		t.Fatalf("history size %d", len(points))
	}
	for _, p := range points {
		if !p.Baseline || p.GB == 107 {
			t.Fatalf("unexpected complete day: %+v", p)
		}
	}
	if total := TrafficStats(dir, nodes, nil, 85, now)["total"].(map[string]any); total["today_gb"] != nil {
		t.Error("partial day cannot have an exact total")
	}
}

func TestPartialRefreshCannotMakeOldUsageFresh(t *testing.T) {
	now := time.Now()
	usage := map[string]any{"_ts": now.Format(time.RFC3339), "old": map[string]any{"_ts": now.Add(-time.Hour).Format(time.RFC3339)}, "new": map[string]any{"_ts": now.Format(time.RFC3339)}}
	if UsageFresh(usage, "old", now) || !UsageFresh(usage, "new", now) || UsageFresh(usage, "missing", now) {
		t.Fatal("freshness must be per host")
	}
}

func TestTrafficStatsNormalizesCSTToUTC(t *testing.T) {
	dir := t.TempDir()
	cst := time.FixedZone("CST", 8*3600)
	local3am := time.Date(2026, 12, 28, 3, 0, 0, 0, cst) // 2026-12-27 19:00:00Z
	nodes := []Node{{Name: "sv", Host: "203.0.113.10", Port: 443, Local: true}}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{"203.0.113.10": {"used": 100.0}}, local3am.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{"203.0.113.10": {"used": 125.5}}, local3am); err != nil {
		t.Fatal(err)
	}
	usage := map[string]any{
		"203.0.113.10": map[string]any{"used": 125.5, "total": 512.0},
		"_ts":          local3am.UTC().Format(time.RFC3339),
	}
	stats := TrafficStats(dir, nodes, usage, 80, local3am)
	if stats["as_of"] != "2026-12-27" {
		t.Fatalf("expected as_of=2026-12-27, got %v", stats["as_of"])
	}
	daily, ok := stats["daily"].([]TrafficDaily)
	if !ok || len(daily) != 2 {
		t.Fatalf("expected 2 daily entries, got %+v", stats["daily"])
	}
	if daily[1].Date != "2026-12-27" || daily[1].GB != 25.5 {
		t.Fatalf("expected 2026-12-27 GB=25.5, got %+v", daily[1])
	}
	total, _ := stats["total"].(map[string]any)
	if total["today_gb"] != 25.5 {
		t.Fatalf("expected today_gb=25.5, got %v", total["today_gb"])
	}
}
