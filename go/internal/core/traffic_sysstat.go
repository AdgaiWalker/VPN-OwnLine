package core

import (
	"bufio"
	"context"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// sadf exports interval averages in KiB/s. Keep the estimates separate from
// the provider's cumulative bill and from raw, since-boot interface counters.
type sysstatDay struct {
	GB      float64 `json:"gb"`
	Seconds int64   `json:"seconds"`
	Last    int64   `json:"last"`
}
type sysstatDays map[string]sysstatDay

func parseSysstat(r io.Reader, now time.Time, interfaces map[string]uint64) sysstatDays {
	days := sysstatDays{}
	scanner := bufio.NewScanner(r)
	tx := -1
	last := map[string]int64{}
	coverage := map[string]map[string]int64{}
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ";")
		if len(fields) < 5 {
			continue
		}
		if fields[3] == "IFACE" {
			tx = -1
			for i, f := range fields {
				if f == "txkB/s" {
					tx = i
					break
				}
			}
			continue
		}
		if tx < 0 || tx >= len(fields) {
			continue
		}
		name := fields[3]
		if _, ok := interfaces[name]; !ok || skipInterface(name) {
			continue
		}
		seconds, e1 := strconv.ParseInt(fields[1], 10, 64)
		end, e2 := strconv.ParseInt(fields[2], 10, 64)
		rate, e3 := strconv.ParseFloat(fields[tx], 64)
		if e1 != nil || e2 != nil || e3 != nil || seconds <= 0 || seconds > 3600 || !validUsage(rate) || end > now.Unix()+60 || end <= last[name] {
			continue
		}
		last[name] = end
		// The midnight row closes the preceding interval. Assign by midpoint
		// so a few seconds of collection jitter cannot shift it to tomorrow.
		day := time.Unix(end-seconds/2, 0).In(now.Location()).Format(time.DateOnly)
		rec := days[day]
		rec.GB += rate * float64(seconds) / (1024 * 1024)
		if coverage[day] == nil {
			coverage[day] = map[string]int64{}
		}
		coverage[day][name] += seconds
		rec.Seconds = max(rec.Seconds, coverage[day][name])
		rec.Last = max(end, rec.Last)
		days[day] = rec
	}
	if scanner.Err() != nil {
		return nil
	}
	return days
}

var sysstatFile = regexp.MustCompile(`^sa([0-9]{2}|[0-9]{8})$`)

func sysstatPath(dir string) string { return filepath.Join(dir, "traffic_sysstat.json") }

// BackfillSysstat uses only an already installed sysstat. No package install,
// extra service, or shell is needed. This runs in the sampler, never during GET.
func BackfillSysstat(ctx context.Context, dir string, now time.Time, interfaces map[string]uint64) error {
	if dir == "" || len(interfaces) == 0 {
		return nil
	}
	const bin = "/usr/bin/sadf"
	if _, err := os.Stat(bin); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	samples := sysstatDays{}
	saved, _ := store.LoadJSON(sysstatPath(dir), sysstatDays{})
	for _, root := range []string{"/var/log/sysstat", "/var/log/sa"} {
		files, _ := os.ReadDir(root)
		for _, file := range files {
			if !file.Type().IsRegular() || !sysstatFile.MatchString(file.Name()) {
				continue
			}
			// Completed historical files are immutable until sysstat rotates them.
			if info, err := file.Info(); err == nil {
				stamp := info.ModTime().In(now.Location())
				day := stamp.Add(-5 * time.Minute).Format(time.DateOnly)
				if prev, ok := saved[day]; ok && day < now.Format(time.DateOnly) && prev.Seconds >= 82080 && prev.Last >= stamp.Unix()-60 {
					continue
				}
			}
			if ctx.Err() != nil {
				break
			}
			cmd := exec.CommandContext(ctx, bin, "-d", "-U", filepath.Join(root, file.Name()), "--", "-n", "DEV")
			cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
			stdout, err := cmd.StdoutPipe()
			if err != nil || cmd.Start() != nil {
				continue
			}
			batch := parseSysstat(io.LimitReader(stdout, 8<<20), now, interfaces)
			_ = stdout.Close()
			if cmd.Wait() != nil {
				continue
			}
			for d, v := range batch {
				if v.Seconds > samples[d].Seconds {
					samples[d] = v
				}
			}
		}
	}
	if len(samples) == 0 {
		return nil
	}
	return saveSysstat(dir, now, samples)
}

func saveSysstat(dir string, now time.Time, samples sysstatDays) error {
	_, err := store.UpdateJSON(sysstatPath(dir), sysstatDays{}, func(days sysstatDays) (sysstatDays, error) {
		for d, v := range samples {
			if old := days[d]; v.Seconds >= old.Seconds && v.Last >= old.Last && validUsage(v.GB) {
				days[d] = v
			}
		}
		cutoff := now.AddDate(0, 0, -400).Format(time.DateOnly)
		for d := range days {
			if d < cutoff {
				delete(days, d)
			}
		}
		return days, nil
	})
	return err
}

// Merge only a single local server's estimates. They cannot stand in for a
// multi-server account. A complete cloud delta always wins, including zero.
func displayDaily(dir string, now time.Time, cloud []TrafficDaily) ([]TrafficDaily, string) {
	byDate := map[string]TrafficDaily{}
	for _, p := range cloud {
		byDate[p.Date] = p
	}
	estimates, _ := store.LoadJSON(sysstatPath(dir), sysstatDays{})
	for d, v := range estimates {
		if p, ok := byDate[d]; ok && !p.Baseline {
			continue
		}
		date, err := time.ParseInLocation(time.DateOnly, d, now.Location())
		if err != nil || date.After(now) || v.Seconds <= 0 || !validUsage(v.GB) {
			continue
		}
		span := date.AddDate(0, 0, 1).Sub(date).Seconds()
		incomplete := float64(v.Seconds) < span*0.95 || d == now.Format(time.DateOnly)
		byDate[d] = TrafficDaily{Date: d, GB: math.Round(v.GB*100) / 100, Source: "sysstat", Baseline: incomplete}
	}
	for _, local := range LoadLocalTrafficDaily(dir, now, 371) {
		if old, ok := byDate[local.Date]; ok && (!old.Baseline || old.Source == "sysstat") {
			continue
		}
		if local.Baseline && local.GB == 0 {
			continue
		}
		local.Source = "local_tx"
		byDate[local.Date] = local
	}
	out := make([]TrafficDaily, 0, len(byDate))
	hasEstimate, hasCloud := false, false
	for _, p := range byDate {
		if p.Source != "" {
			hasEstimate = true
		} else if !p.Baseline {
			hasCloud = true
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	if len(out) > 371 {
		out = out[len(out)-371:]
	}
	if hasEstimate && hasCloud {
		return out, "mixed"
	}
	if hasEstimate {
		return out, "local_tx"
	}
	return out, "cloud_api"
}
