package core

import (
	"math"
	"sort"
	"strings"
	"time"
)

const (
	// MeterKindProvider represents an authoritative cloud-provider scalar quota
	// (for example Tencent Lighthouse package usage). It has no RX/TX split.
	MeterKindProvider = "provider_meter"
	// MeterKindNIC represents bidirectional host NIC/agent telemetry with optional
	// billing.json package/prepaid/unlimited rules.
	MeterKindNIC = "nic_meter"
	// MeterKindUnmetered represents a healthy or configured proxy host with no
	// traffic metering configured yet. It never triggers stale/offline alerts.
	MeterKindUnmetered = "unmetered"
)

// FleetMeterInput gathers the read-only state required to compute one canonical
// fleet metering snapshot without performing any filesystem or network I/O.
// When FleetDoc is provided, its host billing/telemetry entries (and, when
// unset, QuotaState and CloudUsage) populate the corresponding inputs directly.
type FleetMeterInput struct {
	Now            time.Time
	Nodes          []Node
	FleetDoc       *FleetStateDoc
	BillingDoc     BillingDoc
	TelDoc         TelemetryDoc
	Usage          map[string]any
	Status         map[string]any
	QuotaState     map[string]any
	AgentTokensDoc AgentTokenDoc
	Threshold      int
	HostPaused     bool
}

// HostMeterSnapshot is the single authoritative state view for one physical host.
type hostMeterSnapshot struct {
	Key              string
	Host             string
	Name             string
	Role             string
	Local            bool
	MeterKind        string // provider_meter | nic_meter | unmetered
	MeterOnline      bool
	ProxyOnline      bool
	HasDirectional   bool
	CanAttachAgent   bool
	Stale            bool
	RuleConfigured   bool
	AgentRegistered  bool
	AgentOnline      bool // backward-compat field
	DataSource       string
	ProviderSource   string
	GuardStatus      string // normal | warning | tripped | unmetered
	Paused           bool
	Pending          string
	BreakerReason    string
	ControlSupported bool
	ResetDay         any
	Start            any
	End              any
	LastSeenAt       string
	SingBoxActive    bool
	QuotaPaused      bool
	ManualPaused     bool
	CycleStartAt     *time.Time
	CycleEndAt       *time.Time
	Rule             HostBillingRule
	Status           BillingStatus
	HasBillingOrTel  bool
	IsRelayOrStand   bool
}

// FleetMeterSummary holds fleet-wide decoupled proxy liveness and meter coverage totals.
type fleetMeterSummary struct {
	HostCount               int                `json:"host_count"`
	OnlineAgents            int                `json:"online_agents"` // remote online agents (backward-compat)
	ProxyOnlineHosts        int                `json:"proxy_online_hosts"`
	MeteredHosts            int                `json:"metered_hosts"`
	MeteredOnlineHosts      int                `json:"metered_online_hosts"`
	UnmeteredHosts          int                `json:"unmetered_hosts"`
	ProviderMeterHosts      int                `json:"provider_meter_hosts"`
	NICMeterHosts           int                `json:"nic_meter_hosts"`
	HasDirectional          bool               `json:"has_directional"`
	DirectionalPartial      bool               `json:"directional_partial"`
	MeterStale              bool               `json:"meter_stale"`
	ThisCycleRxBytes        int64              `json:"-"`
	ThisCycleTxBytes        int64              `json:"-"`
	ThisCycleBilledBytes    int64              `json:"-"`
	ThisCycleRxGB           float64            `json:"this_cycle_rx_gb"`
	ThisCycleTxGB           float64            `json:"this_cycle_tx_gb"`
	DirectionalRxGB         *float64           `json:"directional_rx_gb"`
	DirectionalTxGB         *float64           `json:"directional_tx_gb"`
	ThisCycleBilledGB       float64            `json:"this_cycle_billed_gb"`
	ByRoleBilledGB          map[string]float64 `json:"by_role_billed_gb"`
	MixedRelayAndExit       bool               `json:"mixed_relay_and_exit"`
	EstimatedCostByCurrency map[string]float64 `json:"estimated_cost_by_currency"`
}

// FleetMeterSnapshot is the single source of truth shared across /api/bootstrap,
// /api/billing, /api/quota/guard, /api/traffic/stats, and /s/<token>.
type FleetMeterSnapshot struct {
	Now        time.Time
	WarnPct    float64
	TripPct    float64
	UsageFresh bool
	Partial    bool
	Summary    fleetMeterSummary
	Order      []string
	Hosts      map[string]hostMeterSnapshot
}

type hostMetaAccum struct {
	host        string
	name        string
	role        string
	local       bool
	primaryType string
	resetDay    any
	nodes       []Node
}

// AutoAnchorCalibrationFromUsage computes per-direction calibration offsets so
// transitioning a host from provider_meter (cloud usage scalar) to an explicit
// billing.json rule preserves its already-consumed cycle traffic seamlessly.
func autoAnchorCalibrationFromUsage(rule HostBillingRule, cycleRxBytes, cycleTxBytes int64, usedGB float64, now time.Time) trafficCalibration {
	if math.IsNaN(usedGB) || math.IsInf(usedGB, 0) || usedGB <= 0 {
		return trafficCalibration{}
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	curRx := max(cycleRxBytes, 0)
	curTx := max(cycleTxBytes, 0)
	targetBytes := int64(math.Round(usedGB * float64(BytesPerGiB)))
	dir, ok := NormalizeBillingDirection(rule.Direction)
	if !ok {
		dir = DirectionTxOnly
	}

	cal := trafficCalibration{
		UpdatedAt: now.UTC().Format(time.RFC3339),
		Note:      "auto_anchored_from_provider_usage",
	}
	switch dir {
	case DirectionRxOnly:
		cal.OffsetRxBytes = targetBytes - curRx
	case DirectionRxPlusTx:
		rxT, txT := splitTargetTotal(targetBytes, curRx, curTx)
		cal.OffsetRxBytes = rxT - curRx
		cal.OffsetTxBytes = txT - curTx
	case DirectionMaxRxTx:
		cal.OffsetTxBytes = targetBytes - curTx
		if curRx > targetBytes {
			cal.OffsetRxBytes = targetBytes - curRx
		}
	case DirectionMinRxTx:
		cal.OffsetRxBytes = targetBytes - curRx
		cal.OffsetTxBytes = targetBytes - curTx
	default:
		cal.OffsetTxBytes = targetBytes - curTx
	}
	return cal
}

func computeProxyOnline(nodes []Node, statusMap map[string]any, statusFresh bool) bool {
	enabledCount := 0
	unhealthyByNodeField := 0
	for _, n := range nodes {
		if !n.Enabled {
			continue
		}
		enabledCount++
		if statusFresh && statusMap != nil {
			if st, ok := statusMap[n.Name].(map[string]any); ok {
				if isOK, known := st["ok"].(bool); known && !isOK {
					return false
				}
			}
		}
		if n.Health != "" && n.Health != "ok" && n.Health != "unknown" {
			unhealthyByNodeField++
		}
	}
	if enabledCount == 0 {
		return false
	}
	if unhealthyByNodeField == enabledCount {
		return false
	}
	return true
}

func extractCloudUsageRow(usage map[string]any, displayHost, normKey string, now time.Time) (row map[string]any, matchedKey string, uVal, tVal float64, valid, fresh bool) {
	if usage == nil {
		return nil, "", 0, 0, false, false
	}
	if r, ok := usage[displayHost].(map[string]any); ok {
		row = r
		matchedKey = displayHost
	} else if r, ok := usage[normKey].(map[string]any); ok {
		row = r
		matchedKey = normKey
	}
	if row == nil {
		return nil, "", 0, 0, false, false
	}
	u, uOK := row["used"].(float64)
	t, tOK := row["total"].(float64)
	if !uOK || !tOK || math.IsNaN(u) || math.IsInf(u, 0) || math.IsNaN(t) || math.IsInf(t, 0) || u < 0 || t <= 0 {
		return row, matchedKey, 0, 0, false, false
	}
	return row, matchedKey, u, t, true, UsageFresh(usage, matchedKey, now)
}

// BuildFleetMeterSnapshot is the pure single source of truth that classifies every
// physical host into exactly one of {provider_meter, nic_meter, unmetered}, keeps
// proxy liveness decoupled from meter coverage, and aggregates honest fleet totals.
func BuildFleetMeterSnapshot(in FleetMeterInput) FleetMeterSnapshot {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowUTC := now.UTC()

	if in.FleetDoc != nil {
		if in.BillingDoc.Hosts == nil {
			bHosts := make(map[string]HostBillingRule, len(in.FleetDoc.Hosts))
			for k, entry := range in.FleetDoc.Hosts {
				if entry.Billing != nil {
					bHosts[k] = *entry.Billing
				}
			}
			in.BillingDoc = BillingDoc{Version: 1, Hosts: bHosts}
		}
		if in.TelDoc.Hosts == nil {
			tHosts := make(map[string]HostTelemetry, len(in.FleetDoc.Hosts))
			for k, entry := range in.FleetDoc.Hosts {
				if entry.Telemetry != nil {
					tHosts[k] = *entry.Telemetry
				}
			}
			in.TelDoc = TelemetryDoc{Version: 1, Hosts: tHosts}
		}
		if in.Usage == nil {
			if in.FleetDoc.CloudUsage != nil {
				in.Usage = in.FleetDoc.CloudUsage
			} else {
				in.Usage = map[string]any{}
			}
		}
		if in.QuotaState == nil {
			stopped := make([]any, 0, len(in.FleetDoc.QuotaState.Stopped))
			for _, ip := range in.FleetDoc.QuotaState.Stopped {
				stopped = append(stopped, ip)
			}
			qs := map[string]any{"stopped_ips": stopped}
			if in.FleetDoc.QuotaState.Pending != "" {
				qs["pending"] = in.FleetDoc.QuotaState.Pending
			}
			if len(in.FleetDoc.QuotaState.Reasons) > 0 {
				reasons := make(map[string]any, len(in.FleetDoc.QuotaState.Reasons))
				for k, v := range in.FleetDoc.QuotaState.Reasons {
					reasons[k] = v
				}
				qs["reasons"] = reasons
			}
			in.QuotaState = qs
		}
	}

	tripPct := float64(in.Threshold)
	if tripPct <= 0 {
		tripPct = 85
	}
	warnPct := tripPct - 10
	if warnPct < 1 {
		warnPct = 1
	}

	stopped := map[string]bool{}
	reasons := map[string]string{}
	if in.QuotaState != nil {
		if rawList, ok := in.QuotaState["stopped_ips"].([]any); ok {
			for _, item := range rawList {
				if ip, ok := item.(string); ok && ip != "" {
					stopped[ip] = true
					stopped[billingHostKey(ip)] = true
				}
			}
		}
		if rawReasons, ok := in.QuotaState["reasons"].(map[string]any); ok {
			for k, v := range rawReasons {
				if rs, ok := v.(string); ok && rs != "" {
					reasons[billingHostKey(k)] = rs
				}
			}
		}
	}
	globalPending, _ := in.QuotaState["pending"].(string)

	metas := map[string]*hostMetaAccum{}
	for _, n := range in.Nodes {
		k := billingHostKey(n.Host)
		if k == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(n.Role))
		if role == "" {
			role = "exit"
		}
		m, exists := metas[k]
		if !exists {
			metas[k] = &hostMetaAccum{
				host:        strings.TrimSpace(n.Host),
				name:        n.Name,
				role:        role,
				local:       n.Local,
				primaryType: n.Type,
				resetDay:    n.ResetDay,
				nodes:       []Node{n},
			}
			continue
		}
		m.nodes = append(m.nodes, n)
		m.local = m.local || n.Local
		if strings.EqualFold(m.primaryType, "hysteria2") && !strings.EqualFold(n.Type, "hysteria2") {
			m.host = strings.TrimSpace(n.Host)
			m.name = n.Name
			m.role = role
			m.primaryType = n.Type
			m.resetDay = n.ResetDay
		}
	}
	for k := range in.BillingDoc.Hosts {
		nk := billingHostKey(k)
		if nk == "" {
			continue
		}
		if _, exists := metas[nk]; !exists {
			metas[nk] = &hostMetaAccum{host: k, name: k, role: "exit"}
		}
	}
	for k, t := range in.TelDoc.Hosts {
		nk := billingHostKey(k)
		if nk == "" {
			continue
		}
		if _, exists := metas[nk]; !exists {
			h := strings.TrimSpace(t.Host)
			if h == "" {
				h = k
			}
			metas[nk] = &hostMetaAccum{host: h, name: h, role: "exit"}
		}
	}

	keys := make([]string, 0, len(metas))
	for k := range metas {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	statusFresh := in.Status != nil && UsageFresh(in.Status, "", now)
	hosts := make(map[string]hostMeterSnapshot, len(keys))
	byRoleBilled := map[string]int64{}
	costByCurrency := map[string]float64{}
	var (
		sum              fleetMeterSummary
		hasRelay         bool
		hasExit          bool
		totalRxBytes     int64
		totalTxBytes     int64
		totalBilledBytes int64
	)

	for _, k := range keys {
		meta := metas[k]
		rule, hasRule := in.BillingDoc.Hosts[k]
		if !hasRule {
			rule = DefaultBillingRule()
		}
		tel, hasTel := in.TelDoc.Hosts[k]
		telFresh := hasTel && tel.Online(nowUTC, DefaultAgentOfflineTTL)
		agentReg := false
		if in.AgentTokensDoc.Hosts != nil {
			rec, ok := in.AgentTokensDoc.Hosts[k]
			agentReg = ok && rec.TokenSHA256 != ""
		}
		cloudRow, _, uVal, tVal, hasCloudRow, cloudFresh := extractCloudUsageRow(in.Usage, meta.host, k, now)
		rawProviderSrc := ""
		var startVal, endVal any
		if cloudRow != nil {
			if sv, ok := cloudRow["source"].(string); ok {
				rawProviderSrc = strings.TrimSpace(sv)
			}
			startVal = cloudRow["start"]
			endVal = cloudRow["end"]
		}
		if rawProviderSrc == "" {
			rawProviderSrc = "cloud_api"
		}

		pending := ""
		if meta.local {
			pending = globalPending
		}
		paused := stopped[meta.host] || stopped[k] || (meta.local && in.HostPaused && pending != "stop")
		breakerReason := reasons[k]
		if tel.BreakerReason != "" {
			breakerReason = tel.BreakerReason
		}

		proxyOnline := computeProxyOnline(meta.nodes, in.Status, statusFresh)
		if proxyOnline {
			sum.ProxyOnlineHosts++
		}
		if !meta.local && hasTel && telFresh {
			sum.OnlineAgents++
		}

		ctrlSupported := len(meta.nodes) > 0
		for _, n := range meta.nodes {
			if !n.QuotaManaged() {
				ctrlSupported = false
				break
			}
		}
		if meta.local || agentReg {
			ctrlSupported = true
		}

		isRelayOrStand := len(meta.nodes) > 0
		for _, n := range meta.nodes {
			if n.Role != "relay" && n.Role != "standalone" && !strings.EqualFold(n.ExitCountry, "CN") {
				isRelayOrStand = false
				break
			}
		}

		resetDay := meta.resetDay
		if resetDay == nil && hasRule && rule.Cycle.Mode == CycleModeMonthly && rule.Cycle.ResetDay > 0 {
			resetDay = rule.Cycle.ResetDay
		}
		if startVal == nil && tel.CycleStartAt != nil {
			startVal = tel.CycleStartAt.UTC().Format(time.DateOnly)
		}
		if endVal == nil && tel.CycleEndAt != nil {
			endVal = tel.CycleEndAt.UTC().Format(time.DateOnly)
		}

		hs := hostMeterSnapshot{
			Key:              k,
			Host:             meta.host,
			Name:             meta.name,
			Role:             meta.role,
			Local:            meta.local,
			ProxyOnline:      proxyOnline,
			CanAttachAgent:   !meta.local && !agentReg && (!hasCloudRow || hasRule),
			RuleConfigured:   hasRule,
			AgentRegistered:  agentReg,
			ProviderSource:   rawProviderSrc,
			Paused:           paused,
			Pending:          pending,
			BreakerReason:    breakerReason,
			ControlSupported: ctrlSupported,
			ResetDay:         resetDay,
			Start:            startVal,
			End:              endVal,
			LastSeenAt:       tel.LastSeenAt,
			SingBoxActive:    tel.SingBoxActive,
			QuotaPaused:      tel.QuotaPaused,
			ManualPaused:     tel.ManualPaused,
			CycleStartAt:     tel.CycleStartAt,
			CycleEndAt:       tel.CycleEndAt,
			Rule:             rule,
			HasBillingOrTel:  hasRule || hasTel,
			IsRelayOrStand:   isRelayOrStand,
		}

		prevTripped := tel.BreakerState == "tripped" || tel.QuotaPaused

		switch {
		case hasRule:
			// Explicit billing.json rules always govern (I16-B).
			hs.MeterKind = MeterKindNIC
			hs.HasDirectional = true
			if hasTel && tel.Source != "" {
				hs.DataSource = tel.Source
			} else if meta.local {
				hs.DataSource = "local_nic"
			} else {
				hs.DataSource = "agent"
			}
			eval := EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
			hs.Status = eval
			if eval.ShouldPause {
				hs.Paused = true
			}
			if eval.Reason != "" && tel.BreakerReason == "" {
				hs.BreakerReason = eval.Reason
			}
			if hasTel {
				hs.MeterOnline = telFresh
				hs.Stale = !telFresh
			} else {
				hs.MeterOnline = meta.local
				hs.Stale = !meta.local
			}
			hs.AgentOnline = meta.local || telFresh
			if eval.State == "ok" {
				hs.GuardStatus = "normal"
			} else {
				hs.GuardStatus = eval.State
			}

		case hasCloudRow && (cloudFresh || !agentReg):
			// Official cloud provider scalar quota; NEVER mix local_nic RX/TX into it.
			hs.MeterKind = MeterKindProvider
			hs.HasDirectional = false
			hs.DataSource = "cloud_api"
			usedBytes := int64(math.Round(uVal * float64(BytesPerGiB)))
			limitBytes := int64(math.Round(tVal * float64(BytesPerGiB)))
			q := EvaluateQuota(usedBytes, limitBytes, warnPct, tripPct)
			eval := BillingStatus{
				Mode:                    BillingModePackage,
				Direction:               rule.Direction,
				Currency:                strings.ToUpper(strings.TrimSpace(rule.Currency)),
				EffectiveRxBytes:        0,
				EffectiveTxBytes:        0,
				BilledBytes:             usedBytes,
				EffectiveRxGB:           0,
				EffectiveTxGB:           0,
				HasDirectional:          false,
				DirectionalRxGB:         nil,
				DirectionalTxGB:         nil,
				BilledGB:                round2(uVal),
				LimitGB:                 round2(tVal),
				Percent:                 math.Round(q.Percent*10) / 10,
				WarnPct:                 warnPct,
				TripPct:                 tripPct,
				State:                   q.State,
				AutoPause:               rule.AutoPause,
				RemainingAllowanceBytes: -1,
			}
			if eval.Currency == "" {
				eval.Currency = "USD"
			}
			if q.ShouldPause {
				eval.ShouldPause = true
				eval.Reason = "package_limit"
			}
			if tel.ManualPaused {
				eval.State = "tripped"
				eval.ShouldPause = true
				eval.Reason = "manual_pause"
				eval.RemainingAllowanceBytes = 0
				hs.Paused = true
			}
			hs.Status = eval
			hs.MeterOnline = cloudFresh
			hs.Stale = !cloudFresh
			hs.AgentOnline = cloudFresh || meta.local
			if eval.State == "ok" {
				hs.GuardStatus = "normal"
			} else {
				hs.GuardStatus = eval.State
			}

		case hasTel || agentReg:
			hs.MeterKind = MeterKindNIC
			hs.HasDirectional = true
			if hasTel && tel.Source != "" {
				hs.DataSource = tel.Source
			} else if meta.local {
				hs.DataSource = "local_nic"
			} else {
				hs.DataSource = "agent"
			}
			eval := EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
			hs.Status = eval
			if eval.ShouldPause {
				hs.Paused = true
			}
			if eval.Reason != "" && tel.BreakerReason == "" {
				hs.BreakerReason = eval.Reason
			}
			hs.MeterOnline = telFresh
			hs.Stale = !telFresh
			hs.AgentOnline = meta.local || telFresh
			if eval.State == "ok" {
				hs.GuardStatus = "normal"
			} else {
				hs.GuardStatus = eval.State
			}

		default:
			// Explicitly unmetered host: healthy proxy without billing/agent config.
			hs.MeterKind = MeterKindUnmetered
			hs.HasDirectional = false
			hs.DataSource = "none"
			hs.MeterOnline = false
			hs.Stale = false
			hs.AgentOnline = meta.local
			hs.GuardStatus = "unmetered"
			cur := strings.ToUpper(strings.TrimSpace(rule.Currency))
			if cur == "" {
				cur = "USD"
			}
			hs.Status = BillingStatus{
				Mode:                    rule.Mode,
				Direction:               rule.Direction,
				Currency:                cur,
				HasDirectional:          false,
				DirectionalRxGB:         nil,
				DirectionalTxGB:         nil,
				WarnPct:                 rule.WarnPct,
				TripPct:                 rule.TripPct,
				State:                   "ok",
				AutoPause:               rule.AutoPause,
				RemainingAllowanceBytes: -1,
			}
		}

		if hs.Paused {
			hs.GuardStatus = "tripped"
		}

		if meta.role == "relay" {
			hasRelay = true
		} else {
			hasExit = true
		}

		switch hs.MeterKind {
		case MeterKindProvider:
			sum.ProviderMeterHosts++
			sum.MeteredHosts++
			if hs.MeterOnline {
				sum.MeteredOnlineHosts++
			}
			if hs.Stale {
				sum.MeterStale = true
			}
			totalBilledBytes = SaturatingAdd(totalBilledBytes, hs.Status.BilledBytes)
			byRoleBilled[meta.role] = SaturatingAdd(byRoleBilled[meta.role], hs.Status.BilledBytes)
		case MeterKindNIC:
			sum.NICMeterHosts++
			sum.MeteredHosts++
			if hs.MeterOnline {
				sum.MeteredOnlineHosts++
			}
			if hs.Stale {
				sum.MeterStale = true
			}
			totalRxBytes = SaturatingAdd(totalRxBytes, hs.Status.EffectiveRxBytes)
			totalTxBytes = SaturatingAdd(totalTxBytes, hs.Status.EffectiveTxBytes)
			totalBilledBytes = SaturatingAdd(totalBilledBytes, hs.Status.BilledBytes)
			byRoleBilled[meta.role] = SaturatingAdd(byRoleBilled[meta.role], hs.Status.BilledBytes)
		default:
			sum.UnmeteredHosts++
			if _, ok := byRoleBilled[meta.role]; !ok {
				byRoleBilled[meta.role] = 0
			}
		}

		hostCost := hs.Status.CycleCost + hs.Status.MonthlyFee
		if hostCost > 0 {
			costByCurrency[hs.Status.Currency] = round4(costByCurrency[hs.Status.Currency] + hostCost)
		}

		hosts[k] = hs
	}

	byRoleGB := make(map[string]float64, len(byRoleBilled))
	for r, b := range byRoleBilled {
		byRoleGB[r] = round2(float64(b) / float64(BytesPerGiB))
	}

	sum.HostCount = len(keys)
	sum.HasDirectional = sum.NICMeterHosts > 0
	sum.DirectionalPartial = sum.NICMeterHosts > 0 && sum.ProviderMeterHosts > 0
	sum.ThisCycleRxBytes = totalRxBytes
	sum.ThisCycleTxBytes = totalTxBytes
	sum.ThisCycleBilledBytes = totalBilledBytes
	sum.ThisCycleRxGB = round2(float64(totalRxBytes) / float64(BytesPerGiB))
	sum.ThisCycleTxGB = round2(float64(totalTxBytes) / float64(BytesPerGiB))
	sum.ThisCycleBilledGB = round2(float64(totalBilledBytes) / float64(BytesPerGiB))
	if sum.HasDirectional {
		rxCopy := sum.ThisCycleRxGB
		txCopy := sum.ThisCycleTxGB
		sum.DirectionalRxGB = &rxCopy
		sum.DirectionalTxGB = &txCopy
	}
	sum.ByRoleBilledGB = byRoleGB
	sum.MixedRelayAndExit = hasRelay && hasExit
	sum.EstimatedCostByCurrency = costByCurrency

	usageFresh := sum.MeteredHosts > 0 && !sum.MeterStale
	if sum.MeteredHosts == 0 {
		usageFresh = UsageFresh(in.Usage, "", now)
	}

	return FleetMeterSnapshot{
		Now:        now,
		WarnPct:    warnPct,
		TripPct:    tripPct,
		UsageFresh: usageFresh,
		Partial:    sum.MeterStale,
		Summary:    sum,
		Order:      keys,
		Hosts:      hosts,
	}
}
