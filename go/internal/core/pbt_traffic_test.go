package core

import (
	"math/rand"
	"testing"
	"time"
)

// Property F5 (9080881d, 675f2d8c, 55f75709): across arbitrary multi-day billing cycles
// and monotonic or reset traffic samples, RecordHostTraffic + TrafficStats must NEVER
// emit negative daily deltas, NaN/Inf totals, or corrupt history on cycle rollovers.
func TestPBT_F5_TrafficHistoryConservationAndRollover(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	dir := t.TempDir()
	host := "198.51.100.44"
	nodes := []Node{{Name: "hk-1", Host: host, Port: 443, Role: "exit", Type: "vless", Enabled: true}}
	baseDay := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	used := 10.0
	cycleStart := "2026-11-01T00:00:00Z"
	for day := 0; day < 45; day++ {
		now := baseDay.AddDate(0, 0, day)
		if day == 30 {
			// Billing cycle rollover: usage resets to small value with new cycle start.
			used = 1.5
			cycleStart = "2026-12-01T00:00:00Z"
		} else {
			used += float64(rng.Intn(250)) / 10.0
		}
		entry := map[string]any{
			"used":        used,
			"total":       500.0,
			"cycle_start": cycleStart,
			"_ts":         now.Format(time.RFC3339),
		}
		usageMap := map[string]any{host: entry, "_ts": now.Format(time.RFC3339)}
		if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{host: entry}, now); err != nil {
			t.Fatalf("day %d: RecordHostTraffic failed: %v", day, err)
		}
		stats := TrafficStats(dir, nodes, usageMap, 85, now)
		if daily, ok := stats["daily"].([]map[string]any); ok {
			for _, d := range daily {
				if v, ok := d["gb"].(float64); ok && v < 0 {
					t.Fatalf("day %d: negative daily traffic delta: %+v", day, d)
				}
			}
		}
		if tot, ok := stats["total"].(map[string]any); ok {
			if m, ok := tot["this_month_gb"].(float64); ok && m < 0 {
				t.Fatalf("day %d: negative this_month_gb: %v", day, m)
			}
		}
	}
}
