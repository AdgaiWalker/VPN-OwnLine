// Counter rebound protection and reboot-aware delta logic adapted from
// komari-monitor/komari-agent (monitoring/netstatic/static.go) and
// komari-monitor/komari (internal/trafficledger/delta.go), MIT License.
package core

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// CounterReboundActiveSamples bounds how many non-zero ticks a transient
	// counter dip remembers its pre-drop high-water mark before concluding a
	// permanent reset occurred.
	counterReboundActiveSamples = 30

	maxCounterResetValue int64 = 64 << 30 // 64 GiB sanity bound without uptime
)

// NetCounter holds cumulative RX and TX byte counters for one network interface.
// RxMissing/TxMissing default to false (both directions valid) so zero-value
// struct literals remain backward-compatible.
type NetCounter struct {
	RxBytes   uint64 `json:"rx_bytes"`
	TxBytes   uint64 `json:"tx_bytes"`
	RxMissing bool   `json:"-"`
	TxMissing bool   `json:"-"`
}

// CounterTrackState tracks one monotonic kernel byte counter while guarding
// against transient zero/dip rebounds (NIC reload, VM live migration, suspend)
// so a rebound back to a 500 GiB cumulative counter never creates phantom usage.
type CounterTrackState struct {
	Value          uint64 `json:"value"`
	Rebound        uint64 `json:"rebound,omitempty"`
	ReboundBase    uint64 `json:"rebound_base,omitempty"`
	ReboundSamples int    `json:"rebound_samples,omitempty"`
	Initialized    bool   `json:"initialized,omitempty"`
}

// Advance feeds the latest raw counter value and returns the verified positive delta.
// The first sample establishes the baseline and returns 0.
func (s *CounterTrackState) Advance(current uint64) uint64 {
	if !s.Initialized {
		s.Value = current
		s.Initialized = true
		return 0
	}
	if current < s.Value {
		if s.Rebound == 0 {
			s.Rebound = s.Value
			s.ReboundBase = current
		} else {
			s.Rebound = max(s.Rebound, s.Value)
			if current < s.ReboundBase {
				s.ReboundBase = current
			}
		}
		s.ReboundSamples = 0
		s.Value = current
		return 0
	}
	if s.Rebound > 0 {
		if current >= s.Rebound {
			delta := current - s.Rebound
			s.Rebound = 0
			s.ReboundBase = 0
			s.ReboundSamples = 0
			s.Value = current
			return delta
		}
		step := current - s.Value
		s.Value = current
		if step > 0 {
			s.ReboundSamples++
		}
		if s.ReboundSamples >= counterReboundActiveSamples {
			var delta uint64
			if current > s.ReboundBase {
				delta = current - s.ReboundBase
			}
			s.Rebound = 0
			s.ReboundBase = 0
			s.ReboundSamples = 0
			return delta
		}
		return 0
	}
	delta := current - s.Value
	s.Value = current
	return delta
}

// ResetForReboot clears rebound history on a confirmed OS boot_id change and
// counts the full post-boot counter from zero.
func (s *CounterTrackState) ResetForReboot(current uint64) uint64 {
	s.Value = current
	s.Rebound = 0
	s.ReboundBase = 0
	s.ReboundSamples = 0
	s.Initialized = true
	return current
}

// CounterDelta computes the increase between cumulative int64 counters when
// uptime metadata is unavailable.
func counterDelta(current, previous int64) int64 {
	if current < 0 || previous < 0 {
		return 0
	}
	if current >= previous {
		return current - previous
	}
	if current > maxCounterResetValue {
		return 0
	}
	return current
}

// ComputeCounterDelta uses uptime drops (>5s) to distinguish real OS reboots
// from NIC filter or driver jitter when a cumulative counter decreases.
func computeCounterDelta(current, previous, currentUptime, previousUptime int64) int64 {
	if current < 0 || previous < 0 || currentUptime < 0 || previousUptime < 0 {
		return 0
	}
	if currentUptime > 0 && previousUptime > 0 {
		if current >= previous {
			return current - previous
		}
		if previousUptime > 5 && currentUptime < previousUptime-5 {
			return current
		}
		return 0
	}
	return counterDelta(current, previous)
}

func SaturatingAdd(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

func effectiveBytes(base, offset int64) int64 {
	return max(SaturatingAdd(base, offset), 0)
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

// ReadInterfaceCounters reads both rx_bytes and tx_bytes for all real host
// network interfaces, skipping loopback and virtual devices.
func ReadInterfaceCounters() map[string]NetCounter {
	return readInterfaceCounters("/sys/class/net")
}

func readInterfaceCounters(root string) map[string]NetCounter {
	out := map[string]NetCounter{}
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
		rxRaw, rxErr := os.ReadFile(filepath.Join(root, name, "statistics", "rx_bytes"))
		txRaw, txErr := os.ReadFile(filepath.Join(root, name, "statistics", "tx_bytes"))
		nc := NetCounter{RxMissing: true, TxMissing: true}
		if rxErr == nil {
			if rx, e1 := strconv.ParseUint(strings.TrimSpace(string(rxRaw)), 10, 64); e1 == nil {
				nc.RxBytes = rx
				nc.RxMissing = false
			}
		}
		if txErr == nil {
			if tx, e2 := strconv.ParseUint(strings.TrimSpace(string(txRaw)), 10, 64); e2 == nil {
				nc.TxBytes = tx
				nc.TxMissing = false
			}
		}
		if nc.RxMissing && nc.TxMissing {
			continue
		}
		out[name] = nc
	}
	return out
}

// ReadBootID returns the Linux kernel random boot_id when available.
func ReadBootID() string {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// ReadUptimeSeconds reads Linux /proc/uptime integer seconds when available.
func ReadUptimeSeconds() int64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	secStr, _, _ := strings.Cut(fields[0], ".")
	sec, err := strconv.ParseInt(secStr, 10, 64)
	if err != nil || sec < 0 {
		return 0
	}
	return sec
}
