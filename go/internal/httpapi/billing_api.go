package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
)

func round2f(v float64) float64 { return math.Round(v*100) / 100 }
func round4f(v float64) float64 { return math.Round(v*10000) / 10000 }

func (s *Server) replayPendingBillingSettlements(snap *requestSnapshot) bool {
	hasPending := false
	for _, tel := range snap.telDoc.Hosts {
		if tel.PendingSettlement != nil {
			hasPending = true
			break
		}
	}
	if !hasPending {
		return false
	}
	replayed, err := s.fleetState.ReplayPendingSettlements(snap.now)
	if err != nil || !replayed {
		return false
	}
	s.invalidateSubCache()
	return true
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
	snap := s.loadRequestSnapshot(now)
	if snap.telErr == nil && s.replayPendingBillingSettlements(&snap) {
		if fleetDoc, ferr := s.fleetState.LoadAll(); ferr == nil {
			snap.billingDoc, snap.telDoc, snap.qState, snap.usage = splitFleetStateDoc(fleetDoc)
			snap.billingErr, snap.telErr, snap.qStateErr, snap.usageErr = nil, nil, nil, nil
		}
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

func syncQuotaStateInSlice(st *core.FleetQuotaState, host string, shouldPause bool, reason string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if st.Reasons == nil {
		st.Reasons = map[string]string{}
	}
	var changed bool
	idx := -1
	for i, ip := range st.Stopped {
		if strings.EqualFold(strings.TrimSpace(ip), host) {
			idx = i
			break
		}
	}
	if shouldPause {
		if idx < 0 {
			st.Stopped = append(st.Stopped, host)
			changed = true
		}
		if reason != "" {
			var existing string
			var foundExact bool
			for k, v := range st.Reasons {
				if strings.EqualFold(strings.TrimSpace(k), host) {
					if k == host {
						existing = v
						foundExact = true
					} else {
						delete(st.Reasons, k)
						changed = true
					}
				}
			}
			if !foundExact || existing != reason {
				st.Reasons[host] = reason
				changed = true
			}
		}
	} else {
		if idx >= 0 {
			filtered := make([]string, 0, len(st.Stopped))
			for _, ip := range st.Stopped {
				if strings.EqualFold(strings.TrimSpace(ip), host) {
					changed = true
					continue
				}
				filtered = append(filtered, ip)
			}
			st.Stopped = filtered
		}
		for k := range st.Reasons {
			if strings.EqualFold(strings.TrimSpace(k), host) {
				delete(st.Reasons, k)
				changed = true
			}
		}
	}
	return changed
}

func (s *Server) evaluateAndSyncBillingHost(host string) (core.HostBillingRule, guard.BillingStatus, error) {
	key := strings.ToLower(strings.TrimSpace(host))
	var (
		rule         core.HostBillingRule
		eval         guard.BillingStatus
		quotaChanged bool
	)
	_, err := s.fleetState.Update(func(doc *core.FleetStateDoc) error {
		entry := doc.Hosts[key]
		if entry.Billing != nil {
			rule = *entry.Billing
		} else {
			rule = core.DefaultBillingRule()
		}
		var tel core.HostTelemetry
		if entry.Telemetry != nil {
			tel = *entry.Telemetry
		} else {
			tel.Host = strings.TrimSpace(host)
		}
		prevTripped := tel.BreakerState == "tripped" || tel.QuotaPaused
		eval = guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
		tel.BreakerState = eval.State
		tel.BreakerReason = eval.Reason
		entry.Telemetry = &tel
		doc.Hosts[key] = entry
		quotaChanged = syncQuotaStateInSlice(&doc.QuotaState, host, eval.ShouldPause, eval.Reason)
		return nil
	})
	if err != nil {
		return core.HostBillingRule{}, guard.BillingStatus{}, err
	}
	if quotaChanged {
		if !eval.ShouldPause {
			s.clearHostStaleProbeFailure(host)
		}
		s.invalidateSubCache()
		if eval.ShouldPause {
			s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "breaker_tripped", host, fmt.Sprintf("reason=%s billed=%.2fGB state=%s", eval.Reason, eval.BilledGB, eval.State))
		} else {
			s.events.Log(core.EventLevelInfo, core.EventSrcGuard, "breaker_recovered", host, fmt.Sprintf("billed=%.2fGB state=%s", eval.BilledGB, eval.State))
		}
	}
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
		usageMap, _ := s.fleetState.GetUsage()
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
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "billing_rule_saved", host,
		fmt.Sprintf("mode=%s direction=%s auto_pause=%t state=%s", saved.Mode, saved.Direction, saved.AutoPause, eval.State))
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
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "billing_calibrated", host,
		fmt.Sprintf("rx=%.2fGB tx=%.2fGB billed=%.2fGB state=%s", eval.EffectiveRxGB, eval.EffectiveTxGB, eval.BilledGB, eval.State))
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
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "billing_topup", host,
		fmt.Sprintf("amount=%.2f currency=%s remaining=%.2f state=%s", *amt, eval.Currency, eval.RemainingBalance, eval.State))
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
	key := strings.ToLower(strings.TrimSpace(host))
	var (
		eval         guard.BillingStatus
		quotaChanged bool
	)
	if _, err := s.fleetState.Update(func(doc *core.FleetStateDoc) error {
		entry := doc.Hosts[key]
		rule := core.DefaultBillingRule()
		if entry.Billing != nil {
			rule = *entry.Billing
		}
		var tel core.HostTelemetry
		if entry.Telemetry != nil {
			tel = *entry.Telemetry
		} else {
			tel.Host = host
		}
		tel.ManualPaused = manualPaused
		// Explicit resume clears hysteresis by passing currentlyPaused=false.
		eval = guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, false, manualPaused)
		tel.BreakerState = eval.State
		tel.BreakerReason = eval.Reason
		entry.Telemetry = &tel
		doc.Hosts[key] = entry
		quotaChanged = syncQuotaStateInSlice(&doc.QuotaState, host, eval.ShouldPause, eval.Reason)
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if quotaChanged {
		if !eval.ShouldPause {
			s.clearHostStaleProbeFailure(host)
		}
		s.invalidateSubCache()
		if eval.ShouldPause {
			s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "breaker_tripped", host, fmt.Sprintf("reason=%s billed=%.2fGB state=%s", eval.Reason, eval.BilledGB, eval.State))
		} else {
			s.events.Log(core.EventLevelInfo, core.EventSrcGuard, "breaker_recovered", host, fmt.Sprintf("billed=%.2fGB state=%s", eval.BilledGB, eval.State))
		}
	}
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "billing_pause_changed", host,
		fmt.Sprintf("manual_paused=%t state=%s reason=%s", manualPaused, eval.State, eval.Reason))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"host":          host,
		"manual_paused": manualPaused,
		"status":        eval,
	})
}
