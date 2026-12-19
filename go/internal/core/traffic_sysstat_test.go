package core

import (
	"fmt"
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
