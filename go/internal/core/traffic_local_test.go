package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocalTrafficDailyUsesCumulativeCounterContinuity(t *testing.T) {
	dir := t.TempDir()
	day := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }
	// Day 1 baseline (partial), day 2 full delta from day 1 last counter.
	const gb = uint64(1e9)
	if err := recordLocalTrafficSample(dir, map[string]uint64{"eth0": 100 * gb}, day(1)); err != nil {
		t.Fatal(err)
	}
	if err := recordLocalTrafficSample(dir, map[string]uint64{"eth0": 150 * gb}, day(1)); err != nil {
		t.Fatal(err)
	}
	if err := recordLocalTrafficSample(dir, map[string]uint64{"eth0": 200 * gb}, day(2)); err != nil {
		t.Fatal(err)
	}
	if err := recordLocalTrafficSample(dir, map[string]uint64{"eth0": 206 * gb}, day(2)); err != nil {
		t.Fatal(err)
	}
	daily := loadLocalTrafficDaily(dir, day(2), 371)
	if len(daily) != 2 {
		t.Fatalf("expected 2 recorded days, got %+v", daily)
	}
	if daily[0].Date != "2026-12-01" || !daily[0].Baseline {
		t.Fatalf("first day must be flagged baseline: %+v", daily[0])
	}
	if daily[1].Date != "2026-12-02" || daily[1].Baseline {
		t.Fatalf("second day must be a full delta: %+v", daily[1])
	}
	// day2 last(206 GB) - day1 last(150 GB) = 56 GB of egress
	if daily[1].GB != 56 {
		t.Fatalf("unexpected day2 GB: %v", daily[1].GB)
	}
}

func TestLocalTrafficDailyHandlesCounterReset(t *testing.T) {
	dir := t.TempDir()
	day := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }
	_ = recordLocalTrafficSample(dir, map[string]uint64{"eth0": 5e9}, day(1))
	_ = recordLocalTrafficSample(dir, map[string]uint64{"eth0": 1e8}, day(2))
	daily := loadLocalTrafficDaily(dir, day(2), 371)
	if len(daily) != 2 {
		t.Fatalf("expected 2 days, got %+v", daily)
	}
	if !daily[1].Baseline || daily[1].GB != 0 {
		t.Fatalf("counter reset must fall back to the witnessed span: %+v", daily[1])
	}
}

func TestInterfaceCountersAreDecimal(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"eth0": "7\n", "eth1": "123456789123456789\n", "lo": "2000", "eth2": "broken"} {
		folder := filepath.Join(dir, name, "statistics")
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "rx_bytes"), []byte("1\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "tx_bytes"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := readInterfaceCounters(dir)
	if len(got) != 3 ||
		got["eth0"].TxBytes != 7 || got["eth0"].TxMissing || got["eth0"].RxMissing ||
		got["eth1"].TxBytes != 123456789123456789 || got["eth1"].TxMissing || got["eth1"].RxMissing ||
		!got["eth2"].TxMissing || got["eth2"].RxMissing {
		t.Fatalf("bad counters: %v", got)
	}
}
func TestLocalTrafficRebootAndPartialInterfaces(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	sample := func(at time.Time, counters map[string]uint64) {
		if err := recordLocalTrafficSample(dir, counters, at); err != nil {
			t.Fatal(err)
		}
	}
	sample(now, map[string]uint64{"eth0": 5e9})
	sample(now, map[string]uint64{"eth0": 1e8})
	first := loadLocalTrafficDaily(dir, now, 371)
	if len(first) != 1 || first[0].GB != 0 || !first[0].Baseline {
		t.Fatalf("unexpected rollover: %v", first)
	}
	tomorrow := now.AddDate(0, 0, 1)
	sample(tomorrow, map[string]uint64{"eth0": 1.1e9, "eth1": 1e9})
	sample(tomorrow, map[string]uint64{"eth0": 2.1e9, "eth1": 3e9})
	for i := 0; i < 32; i++ {
		got := loadLocalTrafficDaily(dir, tomorrow, 371)
		if len(got) != 2 || got[1].GB != 4 || !got[1].Baseline {
			t.Fatalf("expected 4 GB, partial: %v", got)
		}
	}
}
