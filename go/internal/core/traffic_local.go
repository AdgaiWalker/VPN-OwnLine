package core

import (
	"math"
	"path/filepath"
	"sort"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// localTrafficDoc stores legacy observed TX byte counters per interface per
// calendar day (read-only merged into displayDaily; no longer written by scheduler).
type localTrafficDoc struct {
	Ifaces map[string]map[string]localTrafficDay `json:"ifaces"`
}

// localTrafficDay keeps the first and last TX counter observed on that day.
type localTrafficDay struct {
	First    uint64 `json:"first"`
	Last     uint64 `json:"last"`
	Reset    bool   `json:"reset,omitempty"`
	Observed uint64 `json:"observed,omitempty"`
}

func localTrafficPath(dataDir string) string {
	return filepath.Join(dataDir, "traffic_local.json")
}

// recordLocalTrafficSample stores the current TX counter of every candidate
// interface for today. Retained for unit tests covering legacy traffic_local.json
// decoding; production sampling writes exclusively to fleet_state.json.
func recordLocalTrafficSample(dataDir string, counters map[string]uint64, now time.Time) error {
	if dataDir == "" || len(counters) == 0 {
		return nil
	}
	dayKey := now.Format("2006-01-02")
	cutoff := now.AddDate(0, 0, -400).Format("2006-01-02")
	_, err := store.UpdateJSON(localTrafficPath(dataDir), localTrafficDoc{Ifaces: map[string]map[string]localTrafficDay{}}, func(cur localTrafficDoc) (localTrafficDoc, error) {
		if cur.Ifaces == nil {
			cur.Ifaces = map[string]map[string]localTrafficDay{}
		}
		for iface, counter := range counters {
			days := cur.Ifaces[iface]
			if days == nil {
				days = map[string]localTrafficDay{}
				cur.Ifaces[iface] = days
			}
			entry, ok := days[dayKey]
			if !ok {
				entry = localTrafficDay{First: counter, Last: counter}
			} else {
				if counter < entry.Last {
					if entry.Last >= entry.First {
						entry.Observed += entry.Last - entry.First
					}
					entry.Reset = true
					entry.First = counter
				}
				entry.Last = counter
			}
			days[dayKey] = entry
		}
		for name, days := range cur.Ifaces {
			for d := range days {
				if d < cutoff {
					delete(days, d)
				}
			}
			if len(days) == 0 {
				delete(cur.Ifaces, name)
			}
		}
		return cur, nil
	})
	return err
}

// loadLocalTrafficDaily derives per-day egress GB from the legacy traffic_local.json
// TX counters (read-only fallback for pre-existing 52-week heatmaps).
func loadLocalTrafficDaily(dataDir string, now time.Time, maxDays int) []TrafficDaily {
	if dataDir == "" {
		return []TrafficDaily{}
	}
	doc, err := store.LoadJSON(localTrafficPath(dataDir), localTrafficDoc{Ifaces: map[string]map[string]localTrafficDay{}})
	if err != nil || len(doc.Ifaces) == 0 {
		return []TrafficDaily{}
	}
	// Sum individual interface deltas. Any partial component marks the day
	// partial, independent of Go map traversal order.
	totals := map[string]uint64{}
	incomplete := map[string]bool{}
	for _, days := range doc.Ifaces {
		for d, cur := range days {
			day, err := time.Parse(time.DateOnly, d)
			if err != nil || d > now.Format(time.DateOnly) {
				continue
			}
			prev, ok := days[day.AddDate(0, 0, -1).Format(time.DateOnly)]
			delta := cur.Observed
			if ok && !cur.Reset && cur.First >= prev.Last && cur.Last >= cur.First {
				delta = cur.Last - prev.Last
			} else {
				incomplete[d] = true
				if cur.Last >= cur.First {
					delta += cur.Last - cur.First
				}
			}
			totals[d] += delta
		}
	}
	keys := make([]string, 0, len(totals))
	for d := range totals {
		keys = append(keys, d)
	}
	sort.Strings(keys)
	out := make([]TrafficDaily, 0, len(keys))
	for _, d := range keys {
		out = append(out, TrafficDaily{Date: d, GB: math.Round(float64(totals[d])/1e7) / 100, Baseline: incomplete[d]})
	}
	if maxDays > 0 && len(out) > maxDays {
		out = out[len(out)-maxDays:]
	}
	return out
}

// ReadInterfaceTxCounters returns TX byte counters for real network interfaces
// by delegating to the single canonical ReadInterfaceCounters scanner.
func readInterfaceTxCounters() map[string]uint64 {
	counters := ReadInterfaceCounters()
	out := make(map[string]uint64, len(counters))
	for name, c := range counters {
		if c.TxMissing {
			continue
		}
		out[name] = c.TxBytes
	}
	return out
}
