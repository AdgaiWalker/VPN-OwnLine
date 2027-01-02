package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
)

func round2f(v float64) float64 { return math.Round(v*100) / 100 }
func round4f(v float64) float64 { return math.Round(v*10000) / 10000 }

func (s *Server) replayPendingBillingSettlements(snap *requestSnapshot) bool {
	hasPending := false
	for _, entry := range snap.fleetDoc.Hosts {
		if entry.Telemetry != nil && entry.Telemetry.PendingSettlement != nil {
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
	if snap.fleetErr != nil {
		return nil, snap.fleetErr
	}
	fleet := snap.fleetMeter()
	hostsOut := make(map[string]any, len(fleet.Order))
	for _, k := range fleet.Order {
		h := fleet.Hosts[k]
		var tel core.HostTelemetry
		if entry, ok := snap.fleetDoc.Hosts[k]; ok && entry.Telemetry != nil {
			tel = *entry.Telemetry
		}
		agentVer := tel.AgentVersion
		agentArch := tel.AgentArch
		agentSelfUpdate := nodeagent.HasCapability(tel.Capabilities, nodeagent.CapabilityAgentSelfUpdateV1)
		agentConfigPull := nodeagent.HasCapability(tel.Capabilities, nodeagent.CapabilityConfigPullV1)
		upgradeStatus := ""
		upgradeErr := ""
		if h.Local {
			agentVer = CurrentVersion
			agentArch = runtime.GOARCH
			agentSelfUpdate = true
			agentConfigPull = true
			upgradeStatus = "up_to_date"
		} else if tel.AgentVersion != "" && !nodeagent.IsUpgradeNeeded(tel.AgentVersion, CurrentVersion) {
			upgradeStatus = "up_to_date"
		} else if h.AgentOnline && tel.UpgradeStatus == nodeagent.UpgradeStatusFailed && tel.UpgradeTarget == CurrentVersion {
			upgradeStatus = "failed"
			upgradeErr = tel.UpgradeError
		} else if h.AgentOnline && agentSelfUpdate && nodeagent.IsUpgradeNeeded(tel.AgentVersion, CurrentVersion) {
			upgradeStatus = "syncing"
		} else if h.AgentOnline && !agentSelfUpdate && (tel.AgentVersion == "" || nodeagent.IsUpgradeNeeded(tel.AgentVersion, CurrentVersion)) {
			upgradeStatus = "manual_upgrade_needed"
		}
		row := map[string]any{
			"host":                 h.Host,
			"name":                 h.Name,
			"role":                 h.Role,
			"local":                h.Local,
			"meter_kind":           h.MeterKind,
			"meter_online":         h.MeterOnline,
			"proxy_online":         h.ProxyOnline,
			"has_directional":      h.HasDirectional,
			"can_attach_agent":     h.CanAttachAgent,
			"stale":                h.Stale,
			"provider_source":      h.ProviderSource,
			"rule_configured":      h.RuleConfigured,
			"agent_registered":     h.AgentRegistered,
			"agent_online":         h.AgentOnline,
			"agent_version":        agentVer,
			"agent_arch":           agentArch,
			"agent_self_update":    agentSelfUpdate,
			"agent_config_pull":    agentConfigPull,
			"agent_upgrade_status": upgradeStatus,
			"last_seen_at":         h.LastSeenAt,
			"singbox_active":       h.SingBoxActive,
			"quota_paused":         h.QuotaPaused,
			"manual_paused":        h.ManualPaused,
			"data_source":          h.DataSource,
			"cycle_start_at":       h.CycleStartAt,
			"cycle_end_at":         h.CycleEndAt,
			"rule":                 h.Rule,
			"status":               h.Status,
		}
		if !h.Local && len(tel.Capabilities) > 0 {
			row["agent_capabilities"] = tel.Capabilities
		}
		if upgradeErr != "" {
			row["agent_upgrade_error"] = upgradeErr
		}
		hostsOut[h.Host] = row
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
	if snap.fleetErr == nil && s.replayPendingBillingSettlements(&snap) {
		if fleetDoc, ferr := s.fleetState.LoadAll(); ferr == nil {
			snap.fleetDoc = fleetDoc
			snap.fleetErr = nil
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

func (s *Server) logBillingQuotaSideEffects(host string, eval core.BillingStatus, quotaChanged bool) {
	if !quotaChanged {
		return
	}
	if !eval.ShouldPause {
		s.clearHostStaleProbeFailure(host, true)
	}
	s.invalidateSubCache()
	if eval.ShouldPause {
		s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "breaker_tripped", host, fmt.Sprintf("reason=%s billed=%.2fGB state=%s", eval.Reason, eval.BilledGB, eval.State))
	} else {
		s.events.Log(core.EventLevelInfo, core.EventSrcGuard, "breaker_recovered", host, fmt.Sprintf("billed=%.2fGB state=%s", eval.BilledGB, eval.State))
	}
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
	autoAnchor := !s.agentTokens.HasToken(host)
	saved, eval, quotaChanged, err := s.fleetState.UpsertBillingRuleTransaction(host, rule, autoAnchor, now)
	if err != nil {
		if errors.Is(err, core.ErrInvalidBillingRule) || errors.Is(err, core.ErrBillingHostMissing) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logBillingQuotaSideEffects(host, eval, quotaChanged)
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

	saved, eval, quotaChanged, err := s.fleetState.CalibrateBillingTransaction(host, pRx, pTx, pTot, bal, note, now)
	if err != nil {
		if errors.Is(err, core.ErrInvalidBillingRule) || errors.Is(err, core.ErrBillingHostMissing) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logBillingQuotaSideEffects(host, eval, quotaChanged)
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
	saved, eval, quotaChanged, err := s.fleetState.TopupBillingTransaction(host, *amt, stringField(body, "note"), time.Now().UTC())
	if err != nil {
		if errors.Is(err, core.ErrInvalidBillingRule) || errors.Is(err, core.ErrBillingHostMissing) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logBillingQuotaSideEffects(host, eval, quotaChanged)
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
		quotaChanged = core.SyncHostQuotaState(&doc.QuotaState, host, eval.ShouldPause, eval.Reason)
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logBillingQuotaSideEffects(host, eval, quotaChanged)
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "billing_pause_changed", host,
		fmt.Sprintf("manual_paused=%t state=%s reason=%s", manualPaused, eval.State, eval.Reason))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"host":          host,
		"manual_paused": manualPaused,
		"status":        eval,
	})
}
