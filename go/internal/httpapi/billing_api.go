package httpapi

import (
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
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
	if snap.nodesErr != nil {
		return nil, snap.nodesErr
	}
	if snap.billingErr != nil {
		return nil, snap.billingErr
	}
	if snap.telErr != nil {
		return nil, snap.telErr
	}
	fleet := snap.fleetMeter()
	hostsOut := make(map[string]any, len(fleet.Order))
	for _, k := range fleet.Order {
		h := fleet.Hosts[k]
		hostsOut[h.Host] = map[string]any{
			"host":             h.Host,
			"name":             h.Name,
			"role":             h.Role,
			"local":            h.Local,
			"meter_kind":       h.MeterKind,
			"meter_online":     h.MeterOnline,
			"proxy_online":     h.ProxyOnline,
			"has_directional":  h.HasDirectional,
			"can_attach_agent": h.CanAttachAgent,
			"stale":            h.Stale,
			"provider_source":  h.ProviderSource,
			"rule_configured":  h.RuleConfigured,
			"agent_registered": h.AgentRegistered,
			"agent_online":     h.AgentOnline,
			"last_seen_at":     h.LastSeenAt,
			"singbox_active":   h.SingBoxActive,
			"quota_paused":     h.QuotaPaused,
			"manual_paused":    h.ManualPaused,
			"data_source":      h.DataSource,
			"cycle_start_at":   h.CycleStartAt,
			"cycle_end_at":     h.CycleEndAt,
			"rule":             h.Rule,
			"status":           h.Status,
		}
	}

	sum := fleet.Summary
	return map[string]any{
		"ok": true,
		"fleet_total": map[string]any{
			"host_count":                 sum.HostCount,
			"online_agents":              sum.OnlineAgents,
			"proxy_online_hosts":         sum.ProxyOnlineHosts,
			"metered_hosts":              sum.MeteredHosts,
			"metered_online_hosts":       sum.MeteredOnlineHosts,
			"unmetered_hosts":            sum.UnmeteredHosts,
			"provider_meter_hosts":       sum.ProviderMeterHosts,
			"nic_meter_hosts":            sum.NICMeterHosts,
			"has_directional":            sum.HasDirectional,
			"directional_partial":        sum.DirectionalPartial,
			"meter_stale":                sum.MeterStale,
			"this_cycle_rx_gb":           sum.ThisCycleRxGB,
			"this_cycle_tx_gb":           sum.ThisCycleTxGB,
			"directional_rx_gb":          sum.DirectionalRxGB,
			"directional_tx_gb":          sum.DirectionalTxGB,
			"this_cycle_billed_gb":       sum.ThisCycleBilledGB,
			"by_role_billed_gb":          sum.ByRoleBilledGB,
			"mixed_relay_and_exit":       sum.MixedRelayAndExit,
			"estimated_cost_by_currency": sum.EstimatedCostByCurrency,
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
	statusMap, statusErr := store.LoadJSON(s.statusPath, map[string]any{})
	qState, qStateErr := store.LoadJSON(s.quotaStatePath, map[string]any{})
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
		status:         statusMap,
		statusErr:      statusErr,
		qState:         qState,
		qStateErr:      qStateErr,
		agentTokensDoc: agentTokensDoc,
		threshold:      s.quotaThreshold(),
		hostPaused:     guard.IsQuotaPaused(),
	}
	if snap.telErr == nil && s.replayPendingBillingSettlements(&snap) {
		snap.billingDoc, snap.billingErr = s.billing.LoadAll()
		snap.telDoc, snap.telErr = s.telemetry.LoadAll()
		snap.qState, snap.qStateErr = store.LoadJSON(s.quotaStatePath, map[string]any{})
		snap.fleetReady = false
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
	now := time.Now().UTC()
	tel, _, _ := s.telemetry.GetHost(host)
	// When transitioning a host for the first time from provider_meter (cloud
	// usage.json scalar) to an explicit billing.json rule without caller-supplied
	// calibration and without a registered agent token, auto-anchor from a valid
	// positive usage.json row regardless of 30m staleness so consumed cycle
	// traffic matches BuildFleetMeterSnapshot and the UI prompt.
	if _, existed, _ := s.billing.GetHost(host); !existed && rule.Calibration == (core.TrafficCalibration{}) && !s.agentTokens.HasToken(host) {
		usageMap, _ := store.LoadJSON(s.usagePath, map[string]any{})
		row, ok := usageMap[host].(map[string]any)
		if !ok {
			normKey := strings.ToLower(strings.TrimSpace(host))
			if r, ok2 := usageMap[normKey].(map[string]any); ok2 {
				row = r
			}
		}
		if row != nil {
			uVal, uOK := row["used"].(float64)
			tVal, tOK := row["total"].(float64)
			if uOK && tOK &&
				!math.IsNaN(uVal) && !math.IsInf(uVal, 0) && uVal > 0 &&
				!math.IsNaN(tVal) && !math.IsInf(tVal, 0) && tVal > 0 {
				rule.Calibration = core.AutoAnchorCalibrationFromUsage(rule, tel.CycleRxBytes, tel.CycleTxBytes, uVal, now)
			}
		}
	}
	saved, err := s.billing.UpsertRuleAnchored(host, rule, tel.CycleRxBytes, tel.CycleTxBytes, now)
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
