package core

import (
	"math"
	"path/filepath"
	"sort"
	"strings"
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
			if cur, ok := samples[host]; !ok {
				samples[host] = prev
				partial = true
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
		doc.prune(now)
		return doc, nil
	})
	return err
}

// RecordTelemetryDaily atomically accumulates per-day per-host RX/TX/billed
// byte deltas and incremental spend inside traffic_history.json while leaving
// legacy cumulative Used readings intact.
func RecordTelemetryDaily(dir, host string, rxDelta, txDelta, billedDelta int64, costDelta float64, currency, source string, now time.Time) error {
	host = strings.TrimSpace(host)
	if dir == "" || host == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rx := max(rxDelta, 0)
	tx := max(txDelta, 0)
	billed := max(billedDelta, 0)
	if math.IsNaN(costDelta) || math.IsInf(costDelta, 0) || costDelta < 0 {
		costDelta = 0
	}
	src := strings.TrimSpace(source)
	if src == "" {
		src = "agent"
	}
	curCode := strings.ToUpper(strings.TrimSpace(currency))
	day := now.Format(time.DateOnly)
	_, err := store.UpdateJSON(trafficHistoryPath(dir), TrafficHistoryDoc{}, func(doc TrafficHistoryDoc) (TrafficHistoryDoc, error) {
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
	telDoc, _ := NewTelemetryStore(dir).LoadAll()
	billingDoc, _ := NewBillingStore(dir).LoadAll()

	// Deduplicate nodes by physical host, preferring non-HY2 entries for display name/role.
	seenNodes := make(map[string]Node, len(nodes))
	order := make([]string, 0, len(nodes))
	var hasLocal bool
	for _, n := range nodes {
		hasLocal = hasLocal || n.Local
		key := billingHostKey(n.Host)
		if key == "" {
			continue
		}
		prev, exists := seenNodes[key]
		if !exists {
			seenNodes[key] = n
			order = append(order, key)
		} else if strings.EqualFold(prev.Type, "hysteria2") && !strings.EqualFold(n.Type, "hysteria2") {
			seenNodes[key] = n
		}
	}

	byHost := make(map[string]any, len(order))
	var (
		total                 float64
		partial               bool
		hasTelemetryOrBilling bool
		totalRxBytes          int64
		totalTxBytes          int64
		totalBilledBytes      int64
		onlineAgents          int
		hasRelay              bool
		hasExit               bool
	)
	byRoleBilled := map[string]int64{}
	costByCurrency := map[string]float64{}

	for _, key := range order {
		n := seenNodes[key]
		row, _ := usage[n.Host].(map[string]any)
		used, ok := row["used"].(float64)
		limit, _ := row["total"].(float64)
		fresh := UsageFresh(usage, n.Host, now)
		var pct any
		if ok && validUsage(used) {
			used = roundGB(used)
			if limit > 0 {
				pct = math.Round(used/limit*1000) / 10
			}
		} else {
			used = 0
			fresh = false
		}
		startVal := row["start"]
		endVal := row["end"]

		tel, hasTel := telDoc.Hosts[key]
		rule, hasRule := billingDoc.Hosts[key]
		role := strings.ToLower(strings.TrimSpace(n.Role))
		if role == "" {
			role = "exit"
		}
		if role == "relay" {
			hasRelay = true
		} else {
			hasExit = true
		}

		entry := map[string]any{
			"name": n.Name, "host": n.Host,
			"used_gb": used, "total_gb": limit, "percent": pct,
			"stale": !fresh, "start": startVal, "end": endVal,
		}

		if hasTel || hasRule {
			hasTelemetryOrBilling = true
			normRule := DefaultBillingRule()
			if hasRule {
				normRule = normalizeBillingRule(rule)
			}
			effRx := EffectiveBytes(tel.CycleRxBytes, normRule.Calibration.OffsetRxBytes)
			effTx := EffectiveBytes(tel.CycleTxBytes, normRule.Calibration.OffsetTxBytes)
			dirNorm, okDir := NormalizeBillingDirection(normRule.Direction)
			if !okDir {
				dirNorm = DirectionTxOnly
			}
			billedBytes := ComputeDirectionalBytes(dirNorm, effRx, effTx)
			billedGBRaw := float64(billedBytes) / float64(BytesPerGiB)
			rxGB := roundGB(float64(effRx) / float64(BytesPerGiB))
			txGB := roundGB(float64(effTx) / float64(BytesPerGiB))
			billedGB := roundGB(billedGBRaw)
			online := n.Local || (hasTel && tel.Online(now, DefaultAgentOfflineTTL))
			if !n.Local && hasTel && tel.Online(now, DefaultAgentOfflineTTL) {
				onlineAgents++
			}
			dataSource := "none"
			if hasTel && tel.Source != "" {
				dataSource = tel.Source
			} else if n.Local {
				dataSource = "local_nic"
			} else if !hasRule && fresh {
				dataSource = "cloud_api"
			}

			// Align precedence with buildBillingPayload: explicit billing.json rules
			// always govern metrics; fresh cloud usage.json is used only when !hasRule.
			useTelemetry := hasRule || (!fresh && hasTel)
			if useTelemetry {
				used = billedGB
				entry["used_gb"] = used
				if normRule.Mode == BillingModePackage && normRule.PackageLimitGB > 0 {
					limit = roundGB(normRule.PackageLimitGB)
					entry["total_gb"] = limit
					entry["percent"] = math.Round(billedGBRaw/normRule.PackageLimitGB*1000) / 10
				} else {
					limit = 0
					entry["total_gb"] = 0.0
					entry["percent"] = nil
				}
				fresh = online
				entry["stale"] = !fresh
				if startVal == nil && tel.CycleStartAt != nil {
					entry["start"] = tel.CycleStartAt.UTC().Format(time.DateOnly)
				}
				if endVal == nil && tel.CycleEndAt != nil {
					entry["end"] = tel.CycleEndAt.UTC().Format(time.DateOnly)
				}
			}

			totalRxBytes = SaturatingAdd(totalRxBytes, effRx)
			totalTxBytes = SaturatingAdd(totalTxBytes, effTx)
			hostBilledBytes := billedBytes
			if !useTelemetry && !hasTel && used > 0 {
				hostBilledBytes = int64(math.Round(used * float64(BytesPerGiB)))
			}
			totalBilledBytes = SaturatingAdd(totalBilledBytes, hostBilledBytes)
			byRoleBilled[role] = SaturatingAdd(byRoleBilled[role], hostBilledBytes)

			var cycleCost float64
			if normRule.Mode == BillingModePrepaid {
				cycleCost = ComputePrepaidCycleCost(normRule, tel.CycleRxBytes, tel.CycleTxBytes)
				remBal := round4(normRule.BalanceAnchor.Amount - (cycleCost - normRule.BalanceAnchor.CostAtAnchor))
				entry["cycle_cost"] = cycleCost
				entry["remaining_balance"] = remBal
			}
			hostCost := cycleCost + normRule.MonthlyFee
			if hostCost > 0 {
				costByCurrency[normRule.Currency] = math.Round((costByCurrency[normRule.Currency]+hostCost)*10000) / 10000
			}

			entry["rx_gb"] = rxGB
			entry["tx_gb"] = txGB
			entry["billed_gb"] = billedGB
			entry["billing_mode"] = normRule.Mode
			entry["direction"] = dirNorm
			entry["currency"] = normRule.Currency
			entry["data_source"] = dataSource
			entry["agent_online"] = online
			if tel.LastSeenAt != "" {
				entry["last_seen_at"] = tel.LastSeenAt
			}
			if tel.BreakerState != "" {
				entry["breaker_state"] = tel.BreakerState
			}
		} else if used > 0 {
			cloudBytes := int64(math.Round(used * float64(BytesPerGiB)))
			totalBilledBytes = SaturatingAdd(totalBilledBytes, cloudBytes)
			byRoleBilled[role] = SaturatingAdd(byRoleBilled[role], cloudBytes)
		}

		total += used
		partial = partial || !fresh
		byHost[n.Host] = entry
	}

	daily := LoadTrafficDaily(dir, now, 371)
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

	totalMap := map[string]any{"this_month_gb": roundGB(total), "today_gb": today}
	if hasTelemetryOrBilling {
		byRoleGB := make(map[string]float64, len(byRoleBilled))
		for r, b := range byRoleBilled {
			byRoleGB[r] = roundGB(float64(b) / float64(BytesPerGiB))
		}
		totalMap["this_cycle_rx_gb"] = roundGB(float64(totalRxBytes) / float64(BytesPerGiB))
		totalMap["this_cycle_tx_gb"] = roundGB(float64(totalTxBytes) / float64(BytesPerGiB))
		totalMap["this_cycle_billed_gb"] = roundGB(float64(totalBilledBytes) / float64(BytesPerGiB))
		totalMap["by_role_billed_gb"] = byRoleGB
		totalMap["mixed_relay_and_exit"] = hasRelay && hasExit
		totalMap["estimated_cost_by_currency"] = costByCurrency
		totalMap["online_agents"] = onlineAgents
		totalMap["host_count"] = len(byHost)
	}

	return map[string]any{"ok": true, "as_of": now.Format(time.DateOnly), "_ts": usage["_ts"], "breaker_threshold_pct": threshold, "nodes": byHost,
		"daily": daily, "daily_source": source, "partial": partial,
		"total": totalMap}
}
