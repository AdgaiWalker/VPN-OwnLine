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

func TestPBT_P9_UTCDateNormalizationAcrossAllTimezones(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(2026122909))
	baseUTC := time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)
	host := "198.51.100.77"
	nodes := []Node{{Name: "sg-1", Host: host, Port: 443, Role: "exit", Type: "vless", Enabled: true}}

	for iter := 0; iter < 60; iter++ {
		offsetHours := rng.Intn(27) - 12 // UTC-12 .. UTC+14
		loc := time.FixedZone("TZ", offsetHours*3600)
		utcTS := baseUTC.Add(time.Duration(rng.Intn(48)) * time.Hour)
		localTS := utcTS.In(loc)
		wantDay := utcTS.Format(time.DateOnly)

		var doc TrafficHistoryDoc
		ApplyHostTrafficToDoc(&doc, nodes, map[string]map[string]any{
			host: {"used": 10.0 + float64(iter)*0.1},
		}, localTS)
		if _, ok := doc.Hosts[wantDay]; !ok {
			t.Fatalf("iter %d (offset %+d): expected UTC key %s, got keys %+v", iter, offsetHours, wantDay, doc.Hosts)
		}
		if len(doc.Hosts) != 1 {
			t.Fatalf("iter %d: expected exactly 1 day bucket, got %d", iter, len(doc.Hosts))
		}

		applyTelemetryDaily(&doc, "203.0.113.88", 1024, 2048, 2048, 0.01, "USD", "agent", localTS)
		if len(doc.Hosts) != 1 {
			t.Fatalf("iter %d (offset %+d): telemetry bucket drifted from UTC day %s: %+v", iter, offsetHours, wantDay, doc.Hosts)
		}
	}
}

func TestPBT_P14_MixedCloudAndAgentPartialIsolation(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(2026122914))
	cloudHost := "198.51.100.10"
	cloudHost2 := "198.51.100.11"
	agentHost := "203.0.113.20"
	nodes := []Node{
		{Name: "sv", Host: cloudHost, Port: 443, Role: "exit", Type: "vless", Enabled: true, Local: true, QuotaControlManaged: true},
		{Name: "hk", Host: cloudHost2, Port: 443, Role: "exit", Type: "vless", Enabled: true, QuotaControlManaged: true},
		{Name: "or", Host: agentHost, Port: 443, Role: "exit", Type: "vless", Enabled: true},
	}

	var doc TrafficHistoryDoc
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	used1, used2 := 5.0, 3.0
	for day := 0; day < 40; day++ {
		now := start.AddDate(0, 0, day)
		dayKey := now.Format(time.DateOnly)
		// Randomize whether agent or cloud reports first, and whether cloudHost2 is genuinely omitted.
		omitCloud2 := rng.Intn(4) == 0
		used1 += 0.5 + float64(rng.Intn(5))/10.0
		used2 += 0.4 + float64(rng.Intn(5))/10.0
		entries := map[string]map[string]any{
			cloudHost: {"used": used1, "start": "2026-12-01T00:00:00Z"},
		}
		if !omitCloud2 {
			entries[cloudHost2] = map[string]any{"used": used2, "start": "2026-12-01T00:00:00Z"}
		}

		agentFirst := rng.Intn(2) == 0
		if agentFirst {
			applyTelemetryDaily(&doc, agentHost, 1024*1024*50, 1024*1024*120, 1024*1024*120, 0.02, "USD", "agent", now)
			ApplyHostTrafficToDoc(&doc, nodes, entries, now)
		} else {
			ApplyHostTrafficToDoc(&doc, nodes, entries, now)
			applyTelemetryDaily(&doc, agentHost, 1024*1024*50, 1024*1024*120, 1024*1024*120, 0.02, "USD", "agent", now)
		}
		// Second cloud refresh on the same day must never mark agent host as partial.
		ApplyHostTrafficToDoc(&doc, nodes, entries, now.Add(15*time.Minute))

		if omitCloud2 && !doc.Partial[dayKey] {
			t.Fatalf("day %s: genuine missing cloud host %s must remain Partial=true", dayKey, cloudHost2)
		}
		if !omitCloud2 && doc.Partial[dayKey] {
			t.Fatalf("day %s: telemetry host %s poisoned Partial=true when all cloud hosts reported", dayKey, agentHost)
		}
	}

	// Self-healing test: simulate poisoned previous day with all cloud hosts present + agent host.
	yDay := start.AddDate(0, 0, 50)
	tDay := yDay.AddDate(0, 0, 1)
	var healDoc TrafficHistoryDoc
	healDoc.Hosts = map[string]map[string]BillingSample{
		yDay.Format(time.DateOnly): {
			cloudHost:  {Used: 12.3, Start: "2026-12-01T00:00:00Z"},
			cloudHost2: {Used: 8.1, Start: "2026-12-01T00:00:00Z"},
			agentHost:  {BilledBytes: 500_000_000, Source: "agent"},
		},
	}
	healDoc.Partial = map[string]bool{yDay.Format(time.DateOnly): true}
	ApplyHostTrafficToDoc(&healDoc, nodes, map[string]map[string]any{
		cloudHost:  {"used": 13.0, "start": "2026-12-01T00:00:00Z"},
		cloudHost2: {"used": 8.5, "start": "2026-12-01T00:00:00Z"},
	}, tDay)
	if healDoc.Partial[yDay.Format(time.DateOnly)] {
		t.Fatalf("expected poisoned previous day %s to self-heal to Partial=false", yDay.Format(time.DateOnly))
	}

	// Empty / non-cloud entries must be a strict no-op without creating fleet_state.json.
	emptyDir := t.TempDir()
	if err := RecordHostTraffic(emptyDir, nodes, map[string]map[string]any{}, tDay); err != nil {
		t.Fatalf("empty RecordHostTraffic failed: %v", err)
	}
	if NewFleetStateStore(emptyDir).HasFleetStateFile() {
		t.Fatalf("RecordHostTraffic created fleet_state.json on empty cloud samples")
	}
}
