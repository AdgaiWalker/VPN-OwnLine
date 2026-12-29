package core

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Days is the legacy aggregate. Never attribute a legacy total to an individual host.
type TrafficHistoryDoc struct {
	Days    map[string]float64                  `json:"days,omitempty"`
	Hosts   map[string]map[string]BillingSample `json:"hosts,omitempty"`
	Partial map[string]bool                     `json:"partial,omitempty"`
}

type BillingSample struct {
	Used        float64 `json:"used"`
	Start       string  `json:"start,omitempty"`
	RxBytes     int64   `json:"rx_bytes,omitempty"`
	TxBytes     int64   `json:"tx_bytes,omitempty"`
	BilledBytes int64   `json:"billed_bytes,omitempty"`
	Cost        float64 `json:"cost,omitempty"`
	Currency    string  `json:"currency,omitempty"`
	Source      string  `json:"source,omitempty"`
}

type TrafficDaily struct {
	Date     string  `json:"date"`
	GB       float64 `json:"gb"`
	Baseline bool    `json:"baseline,omitempty"`
	Source   string  `json:"source,omitempty"`
}

func isTelemetrySample(s BillingSample) bool {
	return s.BilledBytes > 0 || s.Source == "agent" || s.Source == "local_nic"
}

func roundGB(v float64) float64 { return math.Round(v*100) / 100 }
func validUsage(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

func normalizeUTCTime(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now().UTC()
	}
	return now.UTC()
}

// Keep the legacy writer for installations importing daily totals.
func RecordTrafficSnapshot(dir string, used float64, now time.Time) error {
	if dir == "" || !validUsage(used) {
		return nil
	}
	now = normalizeUTCTime(now)
	_, err := NewFleetStateStore(dir).Update(func(state *FleetStateDoc) error {
		if state.TrafficHistory.Days == nil {
			state.TrafficHistory.Days = map[string]float64{}
		}
		state.TrafficHistory.Days[now.Format(time.DateOnly)] = roundGB(used)
		state.TrafficHistory.prune(now)
		return nil
	})
	return err
}

func (doc *TrafficHistoryDoc) prune(now time.Time) {
	now = normalizeUTCTime(now)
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

func collectCloudHostSamples(nodes []Node, entries map[string]map[string]any) (map[string]BillingSample, map[string]bool) {
	samples := map[string]BillingSample{}
	missingCloudHosts := map[string]bool{}
	for _, n := range nodes {
		if n.Host == "" {
			continue
		}
		row := entries[n.Host]
		used, ok := row["used"].(float64)
		if !ok || !validUsage(used) {
			if n.QuotaControlManaged || n.Local {
				missingCloudHosts[n.Host] = true
			}
			continue
		}
		start, _ := row["start"].(string)
		samples[n.Host] = BillingSample{Used: roundGB(used), Start: start}
	}
	return samples, missingCloudHosts
}

// ApplyHostTrafficToDoc records cloud traffic snapshots into doc without performing
// I/O. Missing observations never overwrite a previous reading with zero.
// Returns true when doc was mutated.
func ApplyHostTrafficToDoc(doc *TrafficHistoryDoc, nodes []Node, entries map[string]map[string]any, now time.Time) bool {
	if doc == nil {
		return false
	}
	samples, missingCloudHosts := collectCloudHostSamples(nodes, entries)
	if len(samples) == 0 {
		return false
	}
	now = normalizeUTCTime(now)
	day := now.Format(time.DateOnly)
	if doc.Hosts == nil {
		doc.Hosts = map[string]map[string]BillingSample{}
	}
	if doc.Partial == nil {
		doc.Partial = map[string]bool{}
	}
	partial := false
	for host := range missingCloudHosts {
		if prev, exists := doc.Hosts[day][host]; !exists || !isTelemetrySample(prev) {
			partial = true
		}
	}
	for host, prev := range doc.Hosts[day] {
		if cur, ok := samples[host]; !ok {
			samples[host] = prev
			// Telemetry hosts (agent / local_nic) are metered by byte-delta heartbeats,
			// not cloud API snapshots — preserving them is NOT a partial cloud refresh.
			if !isTelemetrySample(prev) {
				partial = true
			}
		} else if isTelemetrySample(prev) {
			// Preserve accumulated telemetry deltas when a cloud snapshot updates the same host.
			cur.RxBytes = prev.RxBytes
			cur.TxBytes = prev.TxBytes
			cur.BilledBytes = prev.BilledBytes
			cur.Cost = prev.Cost
			cur.Currency = prev.Currency
			cur.Source = prev.Source
			samples[host] = cur
		}
	}
	doc.Hosts[day] = samples
	doc.Partial[day] = partial
	// Self-heal yesterday's partial flag if it was poisoned by older versions
	// treating preserved telemetry hosts as missing cloud samples.
	if !partial {
		prevDay := now.AddDate(0, 0, -1).Format(time.DateOnly)
		if doc.Partial[prevDay] {
			if prevHosts := doc.Hosts[prevDay]; len(prevHosts) > 0 {
				prevHasTel := false
				prevLegacy := 0
				for _, s := range prevHosts {
					if isTelemetrySample(s) {
						prevHasTel = true
					} else {
						prevLegacy++
					}
				}
				todayLegacy := 0
				allMatched := true
				for host, cur := range samples {
					if isTelemetrySample(cur) {
						continue
					}
					todayLegacy++
					old, ok := prevHosts[host]
					if !ok || isTelemetrySample(old) || !validUsage(old.Used) {
						allMatched = false
						break
					}
				}
				if prevHasTel && todayLegacy > 0 && prevLegacy == todayLegacy && allMatched {
					doc.Partial[prevDay] = false
				}
			}
		}
	}
	doc.prune(now)
	return true
}

// RecordHostTraffic is called only by the sampler. Missing observations never
// overwrite a previous reading with zero, even during a partial cloud refresh.
func RecordHostTraffic(dir string, nodes []Node, entries map[string]map[string]any, now time.Time) error {
	if dir == "" {
		return nil
	}
	samples, _ := collectCloudHostSamples(nodes, entries)
	if len(samples) == 0 {
		return nil
	}
	_, err := NewFleetStateStore(dir).Update(func(state *FleetStateDoc) error {
		ApplyHostTrafficToDoc(&state.TrafficHistory, nodes, entries, now)
		return nil
	})
	return err
}

func applyTelemetryDaily(doc *TrafficHistoryDoc, host string, rxDelta, txDelta, billedDelta int64, costDelta float64, currency, source string, now time.Time) {
	host = strings.TrimSpace(host)
	if doc == nil || host == "" {
		return
	}
	now = normalizeUTCTime(now)
	rx := max(rxDelta, 0)
	tx := max(txDelta, 0)
	billed := max(billedDelta, 0)
	costDelta = isFiniteCostDelta(costDelta)
	src := strings.TrimSpace(source)
	if src == "" {
		src = "agent"
	}
	curCode := strings.ToUpper(strings.TrimSpace(currency))
	day := now.Format(time.DateOnly)
	if doc.Hosts == nil {
		doc.Hosts = map[string]map[string]BillingSample{}
	}
	if doc.Hosts[day] == nil {
		doc.Hosts[day] = map[string]BillingSample{}
	}
	targetKey := host
	for existing := range doc.Hosts[day] {
		if strings.EqualFold(existing, host) {
			targetKey = existing
			break
		}
	}
	sample := doc.Hosts[day][targetKey]
	sample.RxBytes = SaturatingAdd(sample.RxBytes, rx)
	sample.TxBytes = SaturatingAdd(sample.TxBytes, tx)
	sample.BilledBytes = SaturatingAdd(sample.BilledBytes, billed)
	sample.Cost = math.Round((sample.Cost+costDelta)*10000) / 10000
	if curCode != "" {
		sample.Currency = curCode
	}
	sample.Source = src
	doc.Hosts[day][targetKey] = sample
	doc.prune(now)
}

// RecordTelemetryDaily atomically accumulates per-day per-host RX/TX/billed
// byte deltas and incremental spend inside fleet_state.json while leaving
// legacy cumulative Used readings intact.
func RecordTelemetryDaily(dir, host string, rxDelta, txDelta, billedDelta int64, costDelta float64, currency, source string, now time.Time) error {
	host = strings.TrimSpace(host)
	if dir == "" || host == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, err := NewFleetStateStore(dir).Update(func(state *FleetStateDoc) error {
		applyTelemetryDaily(&state.TrafficHistory, host, rxDelta, txDelta, billedDelta, costDelta, currency, source, now)
		return nil
	})
	return err
}

func LoadTrafficDaily(dir string, now time.Time, maxDays int) []TrafficDaily {
	if dir == "" {
		return []TrafficDaily{}
	}
	state, err := NewFleetStateStore(dir).LoadAll()
	if err != nil {
		return []TrafficDaily{}
	}
	return loadTrafficDailyFromDoc(state.TrafficHistory, now, maxDays)
}

func loadTrafficDailyFromDoc(doc TrafficHistoryDoc, now time.Time, maxDays int) []TrafficDaily {
	now = normalizeUTCTime(now)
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
			var hasTel, hasLegacy bool
			var seenAgent, seenLocalNIC, seenOtherTel bool
			var legacyCurCount int
			for _, cur := range hosts {
				if isTelemetrySample(cur) {
					hasTel = true
					switch cur.Source {
					case "agent":
						seenAgent = true
					case "local_nic":
						seenLocalNIC = true
					default:
						seenOtherTel = true
					}
				} else {
					hasLegacy = true
					legacyCurCount++
				}
			}
			if !hasTel {
				point.Baseline = doc.Partial[d] || doc.Partial[prevDate] || len(prev) != len(hosts)
			} else if hasLegacy {
				legacyPrevCount := 0
				for _, old := range prev {
					if !isTelemetrySample(old) {
						legacyPrevCount++
					}
				}
				point.Baseline = doc.Partial[prevDate] || legacyPrevCount != legacyCurCount
			}
			for host, cur := range hosts {
				if isTelemetrySample(cur) {
					point.GB += float64(max(cur.BilledBytes, 0)) / float64(BytesPerGiB)
					continue
				}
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
			switch {
			case hasTel && hasLegacy:
				point.Source = "mixed"
			case hasTel && seenAgent && !seenLocalNIC && !seenOtherTel:
				point.Source = "agent"
			case hasTel && seenLocalNIC && !seenAgent && !seenOtherTel:
				point.Source = "local_nic"
			case hasTel:
				point.Source = "telemetry"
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
	now = normalizeUTCTime(now)
	var (
		billingDoc     BillingDoc
		telDoc         TelemetryDoc
		agentTokensDoc AgentTokenDoc
		daily          []TrafficDaily
	)
	if dir != "" {
		state, _ := NewFleetStateStore(dir).LoadAll()
		billingDoc = BillingDoc{Version: 1, Hosts: make(map[string]HostBillingRule, len(state.Hosts))}
		telDoc = TelemetryDoc{Version: 1, Hosts: make(map[string]HostTelemetry, len(state.Hosts))}
		for k, entry := range state.Hosts {
			if entry.Billing != nil {
				billingDoc.Hosts[k] = *entry.Billing
			}
			if entry.Telemetry != nil {
				telDoc.Hosts[k] = *entry.Telemetry
			}
		}
		agentTokensDoc, _ = NewAgentTokenStore(dir).LoadAll()
		daily = loadTrafficDailyFromDoc(state.TrafficHistory, now, 371)
	} else {
		daily = []TrafficDaily{}
	}
	fleet := BuildFleetMeterSnapshot(FleetMeterInput{
		Now:            now,
		Nodes:          nodes,
		BillingDoc:     billingDoc,
		TelDoc:         telDoc,
		Usage:          usage,
		AgentTokensDoc: agentTokensDoc,
		Threshold:      threshold,
	})
	return trafficStatsWithSnapshot(dir, fleet, usage, threshold, now, daily)
}

// TrafficStatsWithSnapshot renders the /api/traffic/stats payload directly from a
// precomputed FleetMeterSnapshot so callers avoid rebuilding fleet metering.
func TrafficStatsWithSnapshot(dir string, fleet FleetMeterSnapshot, usage map[string]any, threshold int, now time.Time) map[string]any {
	if now.IsZero() {
		now = fleet.Now
	}
	now = normalizeUTCTime(now)
	return trafficStatsWithSnapshot(dir, fleet, usage, threshold, now, LoadTrafficDaily(dir, now, 371))
}

// TrafficStatsWithHistory renders /api/traffic/stats from an already-loaded
// FleetMeterSnapshot and TrafficHistoryDoc without reading fleet_state.json again.
func TrafficStatsWithHistory(dir string, fleet FleetMeterSnapshot, usage map[string]any, history TrafficHistoryDoc, threshold int, now time.Time) map[string]any {
	if now.IsZero() {
		now = fleet.Now
	}
	now = normalizeUTCTime(now)
	return trafficStatsWithSnapshot(dir, fleet, usage, threshold, now, loadTrafficDailyFromDoc(history, now, 371))
}

func trafficStatsWithSnapshot(dir string, fleet FleetMeterSnapshot, usage map[string]any, threshold int, now time.Time, daily []TrafficDaily) map[string]any {
	if now.IsZero() {
		now = fleet.Now
	}
	now = normalizeUTCTime(now)

	byHost := make(map[string]any, len(fleet.Order))
	var (
		total                 float64
		hasLocal              bool
		hasTelemetryOrBilling bool
	)

	for _, key := range fleet.Order {
		h := fleet.Hosts[key]
		hasLocal = hasLocal || h.Local

		used := h.Status.BilledGB
		limit := h.Status.LimitGB
		var pct any
		if h.MeterKind == MeterKindProvider {
			if limit > 0 {
				pct = h.Status.Percent
			}
		} else if h.MeterKind == MeterKindNIC {
			if h.Status.Mode == BillingModePackage && limit > 0 {
				pct = h.Status.Percent
			} else {
				limit = 0
			}
		} else {
			used = 0
			limit = 0
		}

		entry := map[string]any{
			"name":            h.Name,
			"host":            h.Host,
			"used_gb":         used,
			"total_gb":        limit,
			"percent":         pct,
			"stale":           h.Stale,
			"start":           h.Start,
			"end":             h.End,
			"meter_kind":      h.MeterKind,
			"has_directional": h.HasDirectional,
		}

		if h.HasBillingOrTel || h.MeterKind == MeterKindNIC {
			hasTelemetryOrBilling = true
			if h.MeterKind == MeterKindNIC {
				entry["rx_gb"] = h.Status.EffectiveRxGB
				entry["tx_gb"] = h.Status.EffectiveTxGB
				entry["billed_gb"] = h.Status.BilledGB
				entry["billing_mode"] = h.Status.Mode
				entry["direction"] = h.Status.Direction
				entry["currency"] = h.Status.Currency
				entry["data_source"] = h.DataSource
				entry["agent_online"] = h.AgentOnline
				if h.Status.Mode == BillingModePrepaid {
					entry["cycle_cost"] = h.Status.CycleCost
					entry["remaining_balance"] = h.Status.RemainingBalance
				}
				if h.LastSeenAt != "" {
					entry["last_seen_at"] = h.LastSeenAt
				}
				if h.BreakerReason != "" {
					entry["breaker_state"] = h.Status.State
				}
			} else if h.MeterKind == MeterKindProvider {
				entry["billed_gb"] = h.Status.BilledGB
				entry["data_source"] = h.DataSource
				entry["agent_online"] = h.AgentOnline
			}
		}

		total += used
		byHost[h.Host] = entry
	}

	source := "cloud_api"
	var (
		hasTelDaily   bool
		hasCloudDaily bool
		seenAgent     bool
		seenLocal     bool
		seenMixed     bool
	)
	for _, p := range daily {
		switch p.Source {
		case "agent":
			hasTelDaily = true
			seenAgent = true
		case "local_nic":
			hasTelDaily = true
			seenLocal = true
		case "telemetry":
			hasTelDaily = true
			seenAgent = true
			seenLocal = true
		case "mixed":
			hasTelDaily = true
			seenMixed = true
		default:
			if !p.Baseline {
				hasCloudDaily = true
			}
		}
	}
	if hasTelDaily {
		switch {
		case hasCloudDaily || seenMixed:
			source = "mixed"
		case seenAgent && seenLocal:
			source = "telemetry"
		case seenAgent:
			source = "agent"
		case seenLocal:
			source = "local_nic"
		default:
			source = "telemetry"
		}
	} else if hasLocal && len(byHost) == 1 {
		daily, source = displayDaily(dir, now, daily)
	}

	var today any
	if len(daily) > 0 {
		last := daily[len(daily)-1]
		if last.Date == now.Format(time.DateOnly) && !last.Baseline {
			today = last.GB
		}
	}

	sum := fleet.Summary
	totalMap := map[string]any{
		"this_month_gb": roundGB(total),
		"today_gb":      today,
	}
	if hasTelemetryOrBilling {
		totalMap["this_cycle_rx_gb"] = sum.ThisCycleRxGB
		totalMap["this_cycle_tx_gb"] = sum.ThisCycleTxGB
		totalMap["directional_rx_gb"] = sum.DirectionalRxGB
		totalMap["directional_tx_gb"] = sum.DirectionalTxGB
		totalMap["this_cycle_billed_gb"] = sum.ThisCycleBilledGB
		totalMap["by_role_billed_gb"] = sum.ByRoleBilledGB
		totalMap["mixed_relay_and_exit"] = sum.MixedRelayAndExit
		totalMap["estimated_cost_by_currency"] = sum.EstimatedCostByCurrency
		totalMap["online_agents"] = sum.OnlineAgents
		totalMap["host_count"] = sum.HostCount
		totalMap["has_directional"] = sum.HasDirectional
		totalMap["metered_hosts"] = sum.MeteredHosts
		totalMap["unmetered_hosts"] = sum.UnmeteredHosts
		totalMap["proxy_online_hosts"] = sum.ProxyOnlineHosts
		totalMap["meter_stale"] = sum.MeterStale
	}

	return map[string]any{
		"ok":                    true,
		"as_of":                 now.Format(time.DateOnly),
		"_ts":                   usage["_ts"],
		"breaker_threshold_pct": threshold,
		"nodes":                 byHost,
		"daily":                 daily,
		"daily_source":          source,
		"partial":               fleet.Partial,
		"total":                 totalMap,
		"meter_summary": map[string]any{
			"host_count":           sum.HostCount,
			"proxy_online_hosts":   sum.ProxyOnlineHosts,
			"metered_hosts":        sum.MeteredHosts,
			"metered_online_hosts": sum.MeteredOnlineHosts,
			"unmetered_hosts":      sum.UnmeteredHosts,
			"has_directional":      sum.HasDirectional,
			"directional_partial":  sum.DirectionalPartial,
			"meter_stale":          sum.MeterStale,
		},
	}
}
