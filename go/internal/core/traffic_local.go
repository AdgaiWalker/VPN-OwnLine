package core

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// LocalTrafficDoc stores observed TX byte counters per interface per calendar
// day. This estimate is kept separate from cloud billing and quota enforcement.
type LocalTrafficDoc struct {
	Ifaces map[string]map[string]LocalTrafficDay `json:"ifaces"`
}

// LocalTrafficDay keeps the first and last TX counter observed on that day.
type LocalTrafficDay struct {
	First    uint64 `json:"first"`
	Last     uint64 `json:"last"`
	Reset    bool   `json:"reset,omitempty"`
	Observed uint64 `json:"observed,omitempty"`
}

func localTrafficPath(dataDir string) string {
	return filepath.Join(dataDir, "traffic_local.json")
}

// RecordLocalTrafficSample stores the current TX counter of every candidate
// interface for today. Repeated samples on the same day keep the first counter
// and always advance the last one.
func RecordLocalTrafficSample(dataDir string, counters map[string]uint64, now time.Time) error {
	if dataDir == "" || len(counters) == 0 {
		return nil
	}
	dayKey := now.Format("2006-01-02")
	cutoff := now.AddDate(0, 0, -400).Format("2006-01-02")
	_, err := store.UpdateJSON(localTrafficPath(dataDir), LocalTrafficDoc{Ifaces: map[string]map[string]LocalTrafficDay{}}, func(cur LocalTrafficDoc) (LocalTrafficDoc, error) {
		if cur.Ifaces == nil {
			cur.Ifaces = map[string]map[string]LocalTrafficDay{}
		}
		for iface, counter := range counters {
			days := cur.Ifaces[iface]
			if days == nil {
				days = map[string]LocalTrafficDay{}
				cur.Ifaces[iface] = days
			}
			entry, ok := days[dayKey]
			if !ok {
				entry = LocalTrafficDay{First: counter, Last: counter}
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

// LoadLocalTrafficDaily derives per-day egress GB from the recorded TX
// counters. The counter is cumulative since boot, so a day is measured against
// the preceding calendar day of the same interface; the earliest recorded day
// can only be measured inside itself and is flagged as a baseline.
func LoadLocalTrafficDaily(dataDir string, now time.Time, maxDays int) []TrafficDaily {
	if dataDir == "" {
		return []TrafficDaily{}
	}
	doc, err := store.LoadJSON(localTrafficPath(dataDir), LocalTrafficDoc{Ifaces: map[string]map[string]LocalTrafficDay{}})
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

// ReadInterfaceTxCounters reads TX byte counters of real network interfaces,
// skipping loopback and virtual devices so the value reflects actual egress.
func ReadInterfaceTxCounters() map[string]uint64 {
	return readInterfaceTxCounters("/sys/class/net")
}

func readInterfaceTxCounters(root string) map[string]uint64 {
	out := map[string]uint64{}
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	for _, ent := range entries {
		name := ent.Name()
		if skipInterface(name) {
			continue
		}
		if target, err := os.Readlink(filepath.Join(root, name)); err == nil && strings.Contains(target, "/devices/virtual/") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, name, "statistics", "tx_bytes"))
		if err != nil {
			continue
		}
		if counter, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64); err == nil {
			out[name] = counter
		}
	}
	return out
}

func skipInterface(name string) bool {
	if name == "lo" {
		return true
	}
	// Virtual/tunnel interface exclusions (including Proxmox/Tailscale/Clash prefixes).
	for _, prefix := range []string{
		"docker", "veth", "br-", "virbr", "vmbr", "vnet", "vmnet", "vboxnet",
		"tun", "tap", "wg", "tailscale", "kube", "cni", "flannel", "cali",
		"nomad", "utun", "zt", "fw", "Meta",
	} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
