package httpapi

import (
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func round2f(v float64) float64 { return math.Round(v*100) / 100 }
func round4f(v float64) float64 { return math.Round(v*10000) / 10000 }

func (s *Server) replayPendingBillingSettlements(snap *requestSnapshot) bool {
	replayed := false
	for hostKey, tel := range snap.telDoc.Hosts {
		if tel.PendingSettlement == nil {
			continue
		}
		host := strings.TrimSpace(tel.Host)
		if host == "" {
			host = hostKey
		}
		ps := *tel.PendingSettlement
		if serr := s.billing.SettleClosedCycleIdempotent(host, ps.CycleID, ps.ClosedCycleCost, snap.now); serr != nil {
			log.Printf("billing settlement replay deferred for host %s cycle %s: %v", host, ps.CycleID, serr)
			continue
		}
		refreshed, hasRule, rerr := s.billing.GetHost(host)
		if rerr != nil {
			log.Printf("billing rule reload deferred during settlement replay for host %s: %v", host, rerr)
			continue
		}
		eval := guard.EvaluateBilling(refreshed, tel.CycleRxBytes, tel.CycleTxBytes, false, tel.ManualPaused)
		if cerr := s.telemetry.CommitBreakerAndSettlement(host, eval.State, eval.Reason, nil, ps.CycleID); cerr != nil {
			log.Printf("telemetry settlement commit deferred during replay for host %s cycle %s: %v", host, ps.CycleID, cerr)
			continue
		}
		if hasRule {
			snap.billingDoc.Hosts[hostKey] = refreshed
		}
		tel.PendingSettlement = nil
		tel.BreakerState = eval.State
		tel.BreakerReason = eval.Reason
		snap.telDoc.Hosts[hostKey] = tel
		_, _ = s.syncHostQuotaState(host, eval.ShouldPause, eval.Reason)
		replayed = true
	}
	return replayed
}

func (s *Server) buildBillingPayloadFrom(snap requestSnapshot) (map[string]any, error) {
	now := snap.now
	if now.IsZero() {
		now = time.Now().UTC()
		snap.now = now
	}
	if snap.nodesErr != nil {
		return nil, snap.nodesErr
	}
	if snap.billingErr != nil {
		return nil, snap.billingErr
	}
	if snap.telErr != nil {
		return nil, snap.telErr
	}
	nodes := snap.nodes
	billingDoc := snap.billingDoc
	telDoc := snap.telDoc
	usageMap := snap.usage
	agentTokensDoc := snap.agentTokensDoc
	tripPct := float64(snap.threshold)
	warnPct := max(1.0, tripPct-10.0)

	type hostMeta struct {
		host  string
		name  string
		role  string
		local bool
	}
	metas := map[string]hostMeta{}
	for _, n := range nodes {
		k := strings.ToLower(strings.TrimSpace(n.Host))
		if k == "" {
			continue
		}
		if _, exists := metas[k]; !exists || !strings.EqualFold(n.Type, "hysteria2") {
			role := strings.ToLower(strings.TrimSpace(n.Role))
			if role == "" {
				role = "exit"
			}
			metas[k] = hostMeta{host: strings.TrimSpace(n.Host), name: n.Name, role: role, local: n.Local}
		}
	}
	for k := range billingDoc.Hosts {
		if _, exists := metas[k]; !exists {
			metas[k] = hostMeta{host: k, name: k, role: "exit"}
		}
	}
	for k, t := range telDoc.Hosts {
		if _, exists := metas[k]; !exists {
			h := strings.TrimSpace(t.Host)
			if h == "" {
				h = k
			}
			metas[k] = hostMeta{host: h, name: h, role: "exit"}
		}
	}

	keys := make([]string, 0, len(metas))
	for k := range metas {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	hostsOut := make(map[string]any, len(keys))
	var (
		totalRxBytes     int64
		totalTxBytes     int64
		totalBilledBytes int64
		onlineAgents     int
		hasRelay         bool
		hasExit          bool
	)
	byRoleBilled := map[string]int64{}
	costByCurrency := map[string]float64{}

	for _, k := range keys {
		meta := metas[k]
		rule, hasRule := billingDoc.Hosts[k]
		if !hasRule {
			rule = core.DefaultBillingRule()
		}
		tel, hasTel := telDoc.Hosts[k]
		prevTripped := tel.BreakerState == "tripped" || tel.QuotaPaused
		eval := guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
		online := meta.local || (hasTel && tel.Online(now, core.DefaultAgentOfflineTTL))
		if !meta.local && hasTel && tel.Online(now, core.DefaultAgentOfflineTTL) {
			onlineAgents++
		}

		dataSource := "none"
		if hasTel && tel.Source != "" {
			dataSource = tel.Source
		}

		// Preserve official cloud API package usage (e.g. Tencent Lighthouse tc.json)
		// when no explicit billing.json rule overrides this host, so mixed clusters and
		// legacy users never see their real package quota hidden behind "0.0 GB unlimited".
		if !hasRule && core.UsageFresh(usageMap, meta.host, now) {
			if row, ok := usageMap[meta.host].(map[string]any); ok {
				uVal, uOK := row["used"].(float64)
				tVal, tOK := row["total"].(float64)
				if uOK && tOK && !math.IsNaN(uVal) && !math.IsNaN(tVal) && uVal >= 0 && tVal > 0 {
					usedBytes := int64(math.Round(uVal * float64(core.BytesPerGiB)))
					limitBytes := int64(math.Round(tVal * float64(core.BytesPerGiB)))
					q := guard.EvaluateQuota(usedBytes, limitBytes, warnPct, tripPct)
					eval.Mode = core.BillingModePackage
					eval.BilledBytes = usedBytes
					eval.BilledGB = round2f(uVal)
					eval.LimitGB = round2f(tVal)
					eval.Percent = math.Round(q.Percent*10) / 10
					eval.WarnPct = warnPct
					eval.TripPct = tripPct
					eval.State = q.State
					if q.ShouldPause {
						eval.ShouldPause = true
						eval.Reason = "package_limit"
					}
					if eval.EffectiveTxBytes == 0 && eval.EffectiveRxBytes == 0 {
						eval.EffectiveTxBytes = usedBytes
						eval.EffectiveTxGB = round2f(uVal)
					}
					dataSource = "cloud_api"
				}
			}
		}

		totalRxBytes = core.SaturatingAdd(totalRxBytes, eval.EffectiveRxBytes)
		totalTxBytes = core.SaturatingAdd(totalTxBytes, eval.EffectiveTxBytes)
		totalBilledBytes = core.SaturatingAdd(totalBilledBytes, eval.BilledBytes)
		byRoleBilled[meta.role] = core.SaturatingAdd(byRoleBilled[meta.role], eval.BilledBytes)
		if meta.role == "relay" {
			hasRelay = true
		} else {
			hasExit = true
		}

		hostCost := eval.CycleCost + eval.MonthlyFee
		if hostCost > 0 {
			costByCurrency[eval.Currency] = round4f(costByCurrency[eval.Currency] + hostCost)
		}

		hostsOut[meta.host] = map[string]any{
			"host":             meta.host,
			"name":             meta.name,
			"role":             meta.role,
			"local":            meta.local,
			"rule_configured":  hasRule,
			"agent_registered": hasAgentToken(agentTokensDoc, meta.host),
			"agent_online":     online,
			"last_seen_at":     tel.LastSeenAt,
			"singbox_active":   tel.SingBoxActive,
			"quota_paused":     tel.QuotaPaused,
			"manual_paused":    tel.ManualPaused,
			"data_source":      dataSource,
			"cycle_start_at":   tel.CycleStartAt,
			"cycle_end_at":     tel.CycleEndAt,
			"rule":             rule,
			"status":           eval,
		}
	}

	byRoleGB := map[string]float64{}
	for r, b := range byRoleBilled {
		byRoleGB[r] = round2f(float64(b) / float64(core.BytesPerGiB))
	}

	return map[string]any{
		"ok": true,
		"fleet_total": map[string]any{
			"host_count":                 len(keys),
			"online_agents":              onlineAgents,
			"this_cycle_rx_gb":           round2f(float64(totalRxBytes) / float64(core.BytesPerGiB)),
			"this_cycle_tx_gb":           round2f(float64(totalTxBytes) / float64(core.BytesPerGiB)),
			"this_cycle_billed_gb":       round2f(float64(totalBilledBytes) / float64(core.BytesPerGiB)),
			"by_role_billed_gb":          byRoleGB,
			"mixed_relay_and_exit":       hasRelay && hasExit,
			"estimated_cost_by_currency": costByCurrency,
		},
		"hosts": hostsOut,
	}, nil
}

func (s *Server) buildBillingPayload(now time.Time) (map[string]any, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nodes, nodesErr := s.nodes.List()
	billingDoc, billingErr := s.billing.LoadAll()
	telDoc, telErr := s.telemetry.LoadAll()
	usageMap, usageErr := store.LoadJSON(s.usagePath, map[string]any{})
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	snap := requestSnapshot{
		now:            now,
		nodes:          nodes,
		nodesErr:       nodesErr,
		billingDoc:     billingDoc,
		billingErr:     billingErr,
		telDoc:         telDoc,
		telErr:         telErr,
		usage:          usageMap,
		usageErr:       usageErr,
		agentTokensDoc: agentTokensDoc,
		threshold:      s.quotaThreshold(),
	}
	if snap.telErr == nil {
		s.replayPendingBillingSettlements(&snap)
	}
	return s.buildBillingPayloadFrom(snap)
}

func (s *Server) handleGetBilling(w http.ResponseWriter) {
	payload, err := s.buildBillingPayload(time.Now().UTC())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) evaluateAndSyncBillingHost(host string) (core.HostBillingRule, guard.BillingStatus, error) {
	rule, _, err := s.billing.GetHost(host)
	if err != nil {
		return core.HostBillingRule{}, guard.BillingStatus{}, err
	}
	tel, _, _ := s.telemetry.GetHost(host)
	prevTripped := tel.BreakerState == "tripped" || tel.QuotaPaused
	eval := guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
	_ = s.telemetry.SetBreakerState(host, eval.State, eval.Reason, nil)
	_, _ = s.syncHostQuotaState(host, eval.ShouldPause, eval.Reason)
	return rule, eval, nil
}

func (s *Server) handlePostBillingRule(w http.ResponseWriter, body map[string]any) {
	host := strings.TrimSpace(stringField(body, "host"))
	if host == "" {
		writeErr(w, http.StatusBadRequest, "missing host")
		return
	}
	rulePayload := body["rule"]
	if rulePayload == nil {
		rulePayload = body
	}
	raw, err := json.Marshal(rulePayload)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid rule payload")
		return
	}
	var rule core.HostBillingRule
	if err := json.Unmarshal(raw, &rule); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid rule json")
		return
	}
	tel, _, _ := s.telemetry.GetHost(host)
	saved, err := s.billing.UpsertRuleAnchored(host, rule, tel.CycleRxBytes, tel.CycleTxBytes, time.Now().UTC())
	if err != nil {
		if errors.Is(err, core.ErrInvalidBillingRule) || errors.Is(err, core.ErrBillingHostMissing) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, eval, err := s.evaluateAndSyncBillingHost(host)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"host":   host,
		"rule":   saved,
		"status": eval,
	})
}

func floatPtrFromBody(body map[string]any, key string) (*float64, bool) {
	raw, exists := body[key]
	if !exists || raw == nil {
		return nil, false
	}
	v, ok := raw.(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, true
	}
	return &v, true
}

func (s *Server) handlePostBillingCalibrate(w http.ResponseWriter, body map[string]any) {
	host := strings.TrimSpace(stringField(body, "host"))
	if host == "" {
		writeErr(w, http.StatusBadRequest, "missing host")
		return
	}
	note := stringField(body, "note")
	now := time.Now().UTC()
	tel, _, _ := s.telemetry.GetHost(host)

	rxGB, hasRx := floatPtrFromBody(body, "target_rx_gb")
	txGB, hasTx := floatPtrFromBody(body, "target_tx_gb")
	totGB, hasTot := floatPtrFromBody(body, "target_total_gb")
	bal, hasBal := floatPtrFromBody(body, "actual_balance")
	if (hasRx && rxGB == nil) || (hasTx && txGB == nil) || (hasTot && totGB == nil) || (hasBal && bal == nil) {
		writeErr(w, http.StatusBadRequest, "invalid numeric calibration value")
		return
	}
	if !hasRx && !hasTx && !hasTot && !hasBal {
		writeErr(w, http.StatusBadRequest, "specify target_rx_gb, target_tx_gb, target_total_gb, or actual_balance")
		return
	}

	var saved core.HostBillingRule
	var err error
	if hasRx || hasTx || hasTot {
		var pRx, pTx, pTot *int64
		if rxGB != nil {
			v := int64(math.Round(*rxGB * float64(core.BytesPerGiB)))
			pRx = &v
		}
		if txGB != nil {
			v := int64(math.Round(*txGB * float64(core.BytesPerGiB)))
			pTx = &v
		}
		if totGB != nil {
			v := int64(math.Round(*totGB * float64(core.BytesPerGiB)))
			pTot = &v
		}
		saved, err = s.billing.CalibrateTraffic(host, pRx, pTx, pTot, tel.CycleRxBytes, tel.CycleTxBytes, note, now)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if hasBal && bal != nil {
		curRule, _, _ := s.billing.GetHost(host)
		curEval := guard.EvaluateBilling(curRule, tel.CycleRxBytes, tel.CycleTxBytes, false, false)
		saved, err = s.billing.CalibrateBalance(host, *bal, curEval.CycleCost, note, now)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	_, eval, err := s.evaluateAndSyncBillingHost(host)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"host":   host,
		"rule":   saved,
		"status": eval,
	})
}

func (s *Server) handlePostBillingTopup(w http.ResponseWriter, body map[string]any) {
	host := strings.TrimSpace(stringField(body, "host"))
	if host == "" {
		writeErr(w, http.StatusBadRequest, "missing host")
		return
	}
	amt, hasAmt := floatPtrFromBody(body, "amount")
	if !hasAmt || amt == nil || *amt <= 0 {
		writeErr(w, http.StatusBadRequest, "amount must be a positive number")
		return
	}
	curRule, _, _ := s.billing.GetHost(host)
	tel, _, _ := s.telemetry.GetHost(host)
	curEval := guard.EvaluateBilling(curRule, tel.CycleRxBytes, tel.CycleTxBytes, false, false)
	saved, err := s.billing.RecordTopupAnchored(host, *amt, curEval.CycleCost, stringField(body, "note"), time.Now().UTC())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_, eval, err := s.evaluateAndSyncBillingHost(host)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"host":   host,
		"rule":   saved,
		"status": eval,
	})
}

func (s *Server) handlePostBillingResume(w http.ResponseWriter, body map[string]any) {
	host := strings.TrimSpace(stringField(body, "host"))
	if host == "" {
		writeErr(w, http.StatusBadRequest, "missing host")
		return
	}
	manualPaused := false
	if v, ok := body["paused"].(bool); ok {
		manualPaused = v
	}
	if err := s.telemetry.SetBreakerState(host, "", "", &manualPaused); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rule, _, err := s.billing.GetHost(host)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tel, _, _ := s.telemetry.GetHost(host)
	// Explicit resume clears hysteresis by passing currentlyPaused=false.
	eval := guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, false, manualPaused)
	_ = s.telemetry.SetBreakerState(host, eval.State, eval.Reason, &manualPaused)
	_, _ = s.syncHostQuotaState(host, eval.ShouldPause, eval.Reason)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"host":          host,
		"manual_paused": manualPaused,
		"status":        eval,
	})
}
