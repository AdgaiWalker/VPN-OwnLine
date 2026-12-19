package core

import (
	"math"
	"path/filepath"
	"sort"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// TrafficHistoryDoc stores one latest monthly-usage snapshot per calendar day.
type TrafficHistoryDoc struct {
	Days map[string]float64 `json:"days"`
}

// TrafficDaily is one calendar day's consumed traffic (delta of the monthly
// cumulative usage snapshot against the previous recorded day).
type TrafficDaily struct {
	Date     string  `json:"date"`
	GB       float64 `json:"gb"`
	Baseline bool    `json:"baseline,omitempty"`
}

func trafficHistoryPath(dataDir string) string {
	return filepath.Join(dataDir, "traffic_history.json")
}

// RecordTrafficSnapshot stores the latest cumulative monthly usage for today.
// It is idempotent per day and keeps at most ~400 days of history.
func RecordTrafficSnapshot(dataDir string, usedGB float64, now time.Time) error {
	if dataDir == "" || math.IsNaN(usedGB) || math.IsInf(usedGB, 0) || usedGB < 0 {
		return nil
	}
	dayKey := now.Format("2006-01-02")
	cutoff := now.AddDate(0, 0, -400).Format("2006-01-02")
	_, err := store.UpdateJSON(trafficHistoryPath(dataDir), TrafficHistoryDoc{Days: map[string]float64{}}, func(cur TrafficHistoryDoc) (TrafficHistoryDoc, error) {
		if cur.Days == nil {
			cur.Days = map[string]float64{}
		}
		cur.Days[dayKey] = math.Round(usedGB*100) / 100
		for d := range cur.Days {
			if d < cutoff {
				delete(cur.Days, d)
			}
		}
		return cur, nil
	})
	return err
}

// LoadTrafficDaily converts recorded cumulative snapshots into daily consumed
// GB deltas within the trailing window. The first recorded day is emitted with
// 0 GB because no prior snapshot exists to diff against; a decrease against the
// previous snapshot is treated as a billing-cycle reset.
func LoadTrafficDaily(dataDir string, now time.Time, maxDays int) []TrafficDaily {
	if dataDir == "" {
		return []TrafficDaily{}
	}
	doc, err := store.LoadJSON(trafficHistoryPath(dataDir), TrafficHistoryDoc{Days: map[string]float64{}})
	if err != nil || len(doc.Days) == 0 {
		return []TrafficDaily{}
	}
	dates := make([]string, 0, len(doc.Days))
	for d := range doc.Days {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	out := make([]TrafficDaily, 0, len(dates))
	var prev float64
	havePrev := false
	for _, d := range dates {
		used := doc.Days[d]
		if math.IsNaN(used) || math.IsInf(used, 0) || used < 0 {
			continue
		}
		gb := 0.0
		baseline := !havePrev
		if havePrev {
			if used >= prev {
				gb = used - prev
			} else {
				// Monthly package usage dropped: a new cycle started.
				gb = used
			}
		}
		prev = used
		havePrev = true
		out = append(out, TrafficDaily{Date: d, GB: math.Round(gb*100) / 100, Baseline: baseline})
	}
	if maxDays > 0 && len(out) > maxDays {
		out = out[len(out)-maxDays:]
	}
	return out
}
