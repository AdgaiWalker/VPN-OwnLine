package core

import (
	"math"
	"path/filepath"
	"sort"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// Days is the legacy aggregate. Never attribute a legacy total to an individual host.
type TrafficHistoryDoc struct {
	Days    map[string]float64                  `json:"days,omitempty"`
	Hosts   map[string]map[string]BillingSample `json:"hosts,omitempty"`
	Partial map[string]bool                     `json:"partial,omitempty"`
}

type BillingSample struct {
	Used  float64 `json:"used"`
	Start string  `json:"start,omitempty"`
}

type TrafficDaily struct {
	Date     string  `json:"date"`
	GB       float64 `json:"gb"`
	Baseline bool    `json:"baseline,omitempty"`
	Source   string  `json:"source,omitempty"`
}

func trafficHistoryPath(dir string) string { return filepath.Join(dir, "traffic_history.json") }
func roundGB(v float64) float64            { return math.Round(v*100) / 100 }
func validUsage(v float64) bool            { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

// Keep the legacy writer for installations importing daily totals.
func RecordTrafficSnapshot(dir string, used float64, now time.Time) error {
	if dir == "" || !validUsage(used) {
		return nil
	}
	_, err := store.UpdateJSON(trafficHistoryPath(dir), TrafficHistoryDoc{}, func(doc TrafficHistoryDoc) (TrafficHistoryDoc, error) {
		if doc.Days == nil {
			doc.Days = map[string]float64{}
		}
		doc.Days[now.Format(time.DateOnly)] = roundGB(used)
		doc.prune(now)
		return doc, nil
	})
	return err
}

func (doc *TrafficHistoryDoc) prune(now time.Time) {
	cutoff := now.AddDate(0, 0, -400).Format(time.DateOnly)
	for d := range doc.Days {
		if d < cutoff {
			delete(doc.Days, d)
		}
	}
	for d := range doc.Hosts {
		if d < cutoff {
			delete(doc.Hosts, d)
			delete(doc.Partial, d)
		}
	}
}

// RecordHostTraffic is called only by the sampler. Missing observations never
// overwrite a previous reading with zero, even during a partial cloud refresh.
func RecordHostTraffic(dir string, nodes []Node, entries map[string]map[string]any, now time.Time) error {
	samples := map[string]BillingSample{}
	partial := false
	for _, n := range nodes {
		if n.Host == "" {
			continue
		}
		row := entries[n.Host]
		used, ok := row["used"].(float64)
		if !ok || !validUsage(used) {
			if n.QuotaControlManaged || n.Local {
				partial = true
			}
			continue
		}
		start, _ := row["start"].(string)
		samples[n.Host] = BillingSample{Used: roundGB(used), Start: start}
	}
	if dir == "" || len(samples) == 0 {
		return nil
	}
	_, err := store.UpdateJSON(trafficHistoryPath(dir), TrafficHistoryDoc{}, func(doc TrafficHistoryDoc) (TrafficHistoryDoc, error) {
		day := now.Format(time.DateOnly)
		if doc.Hosts == nil {
			doc.Hosts = map[string]map[string]BillingSample{}
		}
		if doc.Partial == nil {
			doc.Partial = map[string]bool{}
		}
		for host, prev := range doc.Hosts[day] {
			if _, ok := samples[host]; !ok {
				samples[host] = prev
				partial = true
			}
		}
		doc.Hosts[day] = samples
		doc.Partial[day] = partial
		doc.prune(now)
		return doc, nil
	})
	return err
}

func LoadTrafficDaily(dir string, now time.Time, maxDays int) []TrafficDaily {
	if dir == "" {
		return []TrafficDaily{}
	}
	doc, err := store.LoadJSON(trafficHistoryPath(dir), TrafficHistoryDoc{})
	if err != nil {
		return []TrafficDaily{}
	}
	dates := make([]string, 0, len(doc.Days)+len(doc.Hosts))
	for d := range doc.Days {
		if doc.Hosts[d] == nil {
			dates = append(dates, d)
		}
	}
	for d := range doc.Hosts {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	out := make([]TrafficDaily, 0, len(dates))
	for _, d := range dates {
		day, err := time.Parse(time.DateOnly, d)
		if err != nil || d > now.Format(time.DateOnly) {
			continue
		}
		prevDate := day.AddDate(0, 0, -1).Format(time.DateOnly)
		point := TrafficDaily{Date: d}
		if hosts := doc.Hosts[d]; hosts != nil {
			prev := doc.Hosts[prevDate]
			point.Baseline = doc.Partial[d] || doc.Partial[prevDate] || len(prev) != len(hosts)
			for host, cur := range hosts {
				old, ok := prev[host]
				switch {
				case !ok || !validUsage(cur.Used) || !validUsage(old.Used):
					point.Baseline = true
				case cur.Start != "" && old.Start != "" && cur.Start != old.Start:
					if cur.Start > old.Start {
						point.GB += cur.Used
					} else {
						point.Baseline = true
					}
				case cur.Used >= old.Used:
					point.GB += cur.Used - old.Used
				default:
					point.Baseline = true
				}
			}
		} else {
			used := doc.Days[d]
			if !validUsage(used) {
				continue
			}
			old, ok := doc.Days[prevDate]
			if !ok || !validUsage(old) {
				point.Baseline = true
			} else if used >= old {
				point.GB = used - old
			} else {
				point.GB = used
			}
		}
		point.GB = roundGB(point.GB)
		out = append(out, point)
	}
	if maxDays > 0 && len(out) > maxDays {
		return out[len(out)-maxDays:]
	}
	return out
}

// UsageFresh permits legacy files with a single timestamp. New files mark
// each host separately so a partial response cannot refresh stale hosts.
func UsageFresh(usage map[string]any, host string, now time.Time) bool {
	ts, _ := usage["_ts"].(string)
	if host != "" {
		row, ok := usage[host].(map[string]any)
		if !ok {
			return false
		}
		if v, exists := row["_ts"]; exists {
			ts, _ = v.(string)
		}
	}
	at, err := time.Parse(time.RFC3339, ts)
	return err == nil && now.Sub(at) >= -5*time.Minute && now.Sub(at) <= 30*time.Minute
}

// TrafficStats is a read-only view shared by HTTP and the scheduled snapshot.
func TrafficStats(dir string, nodes []Node, usage map[string]any, threshold int, now time.Time) map[string]any {
	byHost := map[string]any{}
	var total float64
	var hasLocal, partial bool
	for _, n := range nodes {
		hasLocal = hasLocal || n.Local
		if n.Host == "" || byHost[n.Host] != nil {
			continue
		}
		row, _ := usage[n.Host].(map[string]any)
		used, ok := row["used"].(float64)
		limit, _ := row["total"].(float64)
		fresh := UsageFresh(usage, n.Host, now)
		var pct any
		if ok && validUsage(used) {
			used = roundGB(used)
			total += used
			if limit > 0 {
				pct = math.Round(used/limit*1000) / 10
			}
		} else {
			used = 0
			fresh = false
		}
		partial = partial || !fresh
		byHost[n.Host] = map[string]any{"name": n.Name, "host": n.Host, "used_gb": used, "total_gb": limit, "percent": pct, "stale": !fresh, "start": row["start"], "end": row["end"]}
	}
	daily := LoadTrafficDaily(dir, now, 371)
	source := "cloud_api"
	var today any
	if len(daily) > 0 {
		last := daily[len(daily)-1]
		if last.Date == now.Format(time.DateOnly) && !last.Baseline {
			today = last.GB
		}
	}
	if hasLocal && len(byHost) == 1 {
		daily, source = displayDaily(dir, now, daily)
	}
	return map[string]any{"ok": true, "as_of": now.Format(time.DateOnly), "_ts": usage["_ts"], "breaker_threshold_pct": threshold, "nodes": byHost,
		"daily": daily, "daily_source": source, "partial": partial,
		"total": map[string]any{"this_month_gb": roundGB(total), "today_gb": today}}
}
