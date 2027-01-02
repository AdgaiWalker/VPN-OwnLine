package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSysstatInterpretsIntervalsWithoutCountingLoopbackOrDuplicates(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	midnight := now.Add(-10*time.Hour).Unix() + 1
	var input strings.Builder
	input.WriteString("# host;interval;timestamp;IFACE;rxkB/s;txkB/s\n")
	for _, name := range []string{"lo", "eth0", "eth0", "docker0", "unknown"} {
		fmt.Fprintf(&input, "host;600;%d;%s;999;1024\n", midnight, name)
	}
	fmt.Fprintf(&input, "host;600;%d;eth0;5;NaN\nhost;600;%d;eth0;0;1024\n", midnight+600, midnight+1200)
	data := parseSysstat(strings.NewReader(input.String()), now, map[string]uint64{"eth0": 1, "lo": 1, "docker0": 1})
	if len(data) != 2 || data["2026-12-18"].GB != 600.0/1024 || data["2026-12-19"].Seconds != 600 {
		t.Fatalf("incorrect export: %v", data)
	}
}

func TestSysstatFillsMissingDaysWithoutChangingBilling(t *testing.T) {
	now := time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	host := Node{Local: true, Host: "local"}
	nodes := []Node{host, host}
	samples := sysstatDays{
		"2026-12-17": {GB: 7.2, Seconds: 86387, Last: now.AddDate(0, 0, -2).Unix()},
		"2026-12-18": {GB: 0.35, Seconds: 86387, Last: now.AddDate(0, 0, -1).Unix()},
		"2026-12-19": {GB: 4.6, Seconds: 62700, Last: now.Unix()},
	}
	for i := 0; i < 2; i++ {
		if err := saveSysstat(dir, now, samples); err != nil {
			t.Fatal(err)
		}
	}
	usage := map[string]any{"_ts": now.Format(time.RFC3339), "local": map[string]any{"used": 181.08, "total": 512.0, "start": "2026-11-23", "end": "2026-12-23"}}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{"local": usage["local"].(map[string]any)}, now); err != nil {
		t.Fatal(err)
	}
	stats := TrafficStats(dir, nodes, usage, 90, now)
	days := stats["daily"].([]TrafficDaily)
	total := stats["total"].(map[string]any)
	if len(days) != 3 || days[0].GB != 7.2 || days[0].Baseline || days[2].GB != 4.6 || days[2].Source != "sysstat" || !days[2].Baseline || total["this_month_gb"] != 181.08 || total["today_gb"] != nil {
		t.Fatalf("unexpected history %v, total %v", days, total)
	}
	if err := RecordHostTraffic(dir, nodes, map[string]map[string]any{"local": usage["local"].(map[string]any)}, now.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	stats = TrafficStats(dir, nodes, usage, 90, now)
	days = stats["daily"].([]TrafficDaily)
	if days[2].GB != 0 || days[2].Source != "" || stats["daily_source"] != "mixed" {
		t.Fatalf("observed zero must take precedence: %v", days)
	}
	multi := TrafficStats(dir, append(nodes, Node{Host: "remote"}), usage, 90, now)
	if len(multi["daily"].([]TrafficDaily)) != 2 || multi["daily_source"] != "cloud_api" {
		t.Fatal("single-host estimate mixed into fleet total")
	}
}

func TestDisplayDailyMergesLegacyTrafficLocalReadOnly(t *testing.T) {
	now := time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	const gb = uint64(1e9)
	if err := recordLocalTrafficSample(dir, map[string]uint64{"eth0": 10 * gb}, now.AddDate(0, 0, -2)); err != nil {
		t.Fatal(err)
	}
	if err := recordLocalTrafficSample(dir, map[string]uint64{"eth0": 14 * gb}, now.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	if err := recordLocalTrafficSample(dir, map[string]uint64{"eth0": 17 * gb}, now.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(localTrafficPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	nodes := []Node{{Local: true, Host: "local"}}
	stats := TrafficStats(dir, nodes, map[string]any{}, 85, now)
	days := stats["daily"].([]TrafficDaily)
	found := false
	for _, d := range days {
		if d.Date == "2026-12-18" && d.Source == "local_tx" && d.GB == 7 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected legacy traffic_local.json day 2026-12-18 (7 GB) merged read-only, got %+v", days)
	}
	after, err := os.ReadFile(localTrafficPath(dir))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("traffic_local.json must stay untouched on read")
	}

	// Mixed history: adding a newer local_nic telemetry day must preserve earlier legacy dates.
	if err := recordTelemetryDaily(dir, "local", 1*BytesPerGiB, 2*BytesPerGiB, 3*BytesPerGiB, 0, "USD", "local_nic", now); err != nil {
		t.Fatal(err)
	}
	mixed := TrafficStats(dir, nodes, map[string]any{}, 85, now)
	mixedDays := mixed["daily"].([]TrafficDaily)
	hasLegacy, hasTel := false, false
	for _, d := range mixedDays {
		if d.Date == "2026-12-18" && d.Source == "local_tx" && d.GB == 7 {
			hasLegacy = true
		}
		if d.Date == "2026-12-19" && d.Source == "local_nic" {
			hasTel = true
		}
	}
	if !hasLegacy || !hasTel || mixed["daily_source"] != "mixed" {
		t.Fatalf("expected mixed legacy+telemetry series, got source=%v days=%+v", mixed["daily_source"], mixedDays)
	}

	// Per-direction validity: TX-only interface remains readable for sysstat backfill when RX is absent.
	sysDir := t.TempDir()
	txOnlyDir := filepath.Join(sysDir, "eth0", "statistics")
	if err := os.MkdirAll(txOnlyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(txOnlyDir, "tx_bytes"), []byte("12345\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := readInterfaceCounters(sysDir)
	if nc, ok := got["eth0"]; !ok || !nc.RxMissing || nc.TxMissing || nc.TxBytes != 12345 {
		t.Fatalf("expected TX-only interface preserved with RxMissing=true, got %+v", got)
	}
}
