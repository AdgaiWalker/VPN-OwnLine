package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const maxAgentHeartbeatBytes = 64 * 1024

type multiHostQuotaState = core.FleetQuotaState

func extractBearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 8 || !strings.EqualFold(auth[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(auth[7:])
}

// clearHostStaleProbeFailure removes stale probe failure entries (e.g. reason="port"
// recorded while sing-box was deliberately paused for billing) once the host recovers,
// so subscriptions and dashboard status recover immediately instead of waiting for the
// next periodic probe cycle.
// When markRecovery is false (steady-state healthy heartbeat), status.json is written
// ONLY when an actual stale failure entry is removed — avoiding per-heartbeat writes
// and preventing healthy heartbeats from masking genuine port failures.
func (s *Server) clearHostStaleProbeFailure(host string, markRecovery bool) {
	host = strings.TrimSpace(host)
	if host == "" {
		return
	}
	nodes, err := s.nodes.List()
	if err != nil || len(nodes) == 0 {
		return
	}
	names := make([]string, 0, 2)
	for _, n := range nodes {
		if strings.EqualFold(strings.TrimSpace(n.Host), host) && strings.TrimSpace(n.Name) != "" {
			names = append(names, n.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	statusPath := filepath.Join(s.dataDir, "status.json")
	now := time.Now().UTC()
	cutoff := now.Add(-10 * time.Minute)
	var removed bool
	_ = store.WithFileLock(statusPath, func(abs string) error {
		st, exists, err := store.ReadJSONExistingLocked(abs, map[string]any{})
		if err != nil {
			return err
		}
		if !exists {
			if !markRecovery {
				return nil
			}
			st = map[string]any{}
		}
		for _, name := range names {
			entry, ok := st[name].(map[string]any)
			if ok {
				if v, known := entry["ok"].(bool); known && !v {
					delete(st, name)
					removed = true
				}
			}
		}
		if !removed && !markRecovery {
			return nil
		}
		cleared, _ := st["_cleared"].(map[string]any)
		if cleared == nil {
			cleared = map[string]any{}
		}
		for k, v := range cleared {
			ts, _ := v.(string)
			t, perr := time.Parse(time.RFC3339Nano, ts)
			if perr != nil || t.Before(cutoff) {
				delete(cleared, k)
			}
		}
		nowStr := now.Format(time.RFC3339Nano)
		for _, name := range names {
			// Record the recovery timestamp so an in-flight probe started before
			// recovery cannot re-insert a stale failure after we unlock.
			cleared[name] = nowStr
		}
		if len(cleared) > 0 {
			st["_cleared"] = cleared
		} else {
			delete(st, "_cleared")
		}
		return store.WriteJSONLocked(abs, st)
	})
	if removed {
		s.invalidateSubCache()
	}
}

func cycleKeyFromTelemetry(t core.HostTelemetry) string {
	if t.CycleStartAt != nil {
		return t.CycleStartAt.UTC().Format("2006-01-02")
	}
	return "manual"
}

func (s *Server) handlePostAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	host := strings.TrimSpace(r.Header.Get("X-OwnLine-Host"))
	token := extractBearerToken(r)
	clientIP := extractClientIP(r)
	rlKey := clientIP + "|" + strings.ToLower(host)
	if !s.agentRL.Allow(rlKey) {
		s.events.LogDedup(core.DefaultEventDedupWindow, core.EventLevelWarn, core.EventSrcAgent, "heartbeat_rate_limited", host, fmt.Sprintf("client=%s rate limit exceeded", clientIP))
		writeErr(w, http.StatusTooManyRequests, "agent rate limit exceeded")
		return
	}
	if host == "" || token == "" {
		s.events.LogDedup(core.DefaultEventDedupWindow, core.EventLevelWarn, core.EventSrcAgent, "heartbeat_auth_failed", host, fmt.Sprintf("client=%s reason=missing_credentials", clientIP))
		writeErr(w, http.StatusUnauthorized, "missing agent credentials")
		return
	}
	valid, err := s.agentTokens.Verify(host, token)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "agent auth unavailable")
		return
	}
	if !valid {
		s.events.LogDedup(core.DefaultEventDedupWindow, core.EventLevelWarn, core.EventSrcAgent, "heartbeat_auth_failed", host, fmt.Sprintf("client=%s reason=invalid_credentials", clientIP))
		writeErr(w, http.StatusUnauthorized, "invalid agent credentials")
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxAgentHeartbeatBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed reading heartbeat body")
		return
	}
	if len(raw) > maxAgentHeartbeatBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "heartbeat payload too large")
		return
	}
	var req nodeagent.HeartbeatRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid heartbeat json")
		return
	}
	if req.Host != "" && !strings.EqualFold(strings.TrimSpace(req.Host), host) {
		s.events.LogDedup(core.DefaultEventDedupWindow, core.EventLevelWarn, core.EventSrcAgent, "heartbeat_host_mismatch", host, fmt.Sprintf("client=%s body_host=%s", clientIP, req.Host))
		writeErr(w, http.StatusForbidden, "heartbeat host mismatch")
		return
	}

	now := time.Now().UTC()
	hbIn := core.HeartbeatApplyInput{
		Host:                  host,
		Source:                "agent",
		Seq:                   req.Seq,
		RxDeltaBytes:          req.RxDeltaBytes,
		TxDeltaBytes:          req.TxDeltaBytes,
		BootID:                strings.TrimSpace(req.BootID),
		UptimeSec:             req.UptimeSec,
		SingBoxActive:         req.SingBoxActive,
		QuotaPaused:           req.QuotaPaused,
		ConfigSHA256:          strings.TrimSpace(req.ConfigSHA256),
		AppliedTemplateSHA256: strings.TrimSpace(req.AppliedTemplateSHA256),
		Capabilities:          req.Capabilities,
		AgentVersion:          strings.TrimSpace(req.AgentVersion),
		AgentArch:             strings.ToLower(strings.TrimSpace(req.Arch)),
	}
	if req.LastUpgrade != nil {
		hbIn.UpgradeStatus = strings.TrimSpace(req.LastUpgrade.Status)
		hbIn.UpgradeTarget = strings.TrimSpace(req.LastUpgrade.TargetVersion)
		hbIn.UpgradeError = strings.TrimSpace(req.LastUpgrade.Error)
		hbIn.UpgradeAt = strings.TrimSpace(req.LastUpgrade.AttemptedAt)
	}
	if req.AgentVersion != "" {
		if cmp, ok := nodeagent.CompareSemver(req.AgentVersion, CurrentVersion); ok && cmp >= 0 {
			hbIn.ClearUpgradeState = true
		}
	}
	txRes, err := s.fleetState.ApplyHeartbeatTransaction(hbIn, core.HeartbeatTransactionOptions{
		Now:            now,
		EvalBreaker:    true,
		SyncQuotaState: true,
		RecordDaily:    true,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed recording heartbeat")
		return
	}

	tel := txRes.Telemetry
	eval := txRes.Eval
	if txRes.QuotaChanged {
		s.invalidateSubCache()
	}
	if !eval.ShouldPause && (txRes.Recovered || (req.SingBoxActive && !req.QuotaPaused)) {
		s.clearHostStaleProbeFailure(host, txRes.Recovered)
	}
	s.logAgentHeartbeatEvents(host, req, txRes, now)

	desired := nodeagent.ServiceStateRunning
	if eval.ShouldPause {
		desired = nodeagent.ServiceStatePaused
	}
	localGuard := &nodeagent.LocalGuardPolicy{
		Enabled:                 eval.AutoPause && eval.RemainingAllowanceBytes >= 0,
		Direction:               eval.Direction,
		RemainingAllowanceBytes: eval.RemainingAllowanceBytes,
		CycleKey:                cycleKeyFromTelemetry(tel),
		UpdatedAt:               now.Format(time.RFC3339),
	}

	heartbeatSec := nodeagent.DefaultHeartbeatIntervalSec
	var desiredConfig *nodeagent.DesiredConfigBundle
	var desiredUpgrade *nodeagent.DesiredAgentUpgrade
	if !(txRes.Deduped && req.Seq > 0 && req.Seq < tel.LastSeq) {
		heartbeatSec, desiredConfig = s.reconcileRemotePullOnHeartbeat(host, req)
		if desiredConfig == nil {
			desiredUpgrade = s.desiredAgentUpgradeForHeartbeat(req)
			if desiredUpgrade != nil && heartbeatSec > nodeagent.MinHeartbeatIntervalSec {
				heartbeatSec = nodeagent.MinHeartbeatIntervalSec
			}
		}
	}

	writeJSON(w, http.StatusOK, nodeagent.HeartbeatResponse{
		OK:             true,
		AckedSeq:       tel.LastSeq,
		Deduped:        txRes.Deduped,
		HeartbeatSec:   heartbeatSec,
		DesiredService: desired,
		PauseReason:    eval.Reason,
		LocalGuard:     localGuard,
		DesiredConfig:  desiredConfig,
		DesiredUpgrade: desiredUpgrade,
	})
}

func (s *Server) logAgentHeartbeatEvents(host string, req nodeagent.HeartbeatRequest, txRes core.HeartbeatTransactionResult, now time.Time) {
	tel := txRes.Telemetry
	eval := txRes.Eval

	if txRes.FirstSeen {
		s.events.ResetDedup(core.EventSrcAgent, "heartbeat_auth_failed", host)
		s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "agent_online", host,
			fmt.Sprintf("version=%s singbox_active=%t seq=%d", strings.TrimSpace(req.AgentVersion), req.SingBoxActive, tel.LastSeq))
	} else if txRes.Reconnected {
		s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "agent_reconnected", host,
			fmt.Sprintf("prev_seen=%s version=%s seq=%d", txRes.PrevLastSeenAt, strings.TrimSpace(req.AgentVersion), tel.LastSeq))
	}
	if txRes.RebootDetected {
		s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "agent_reboot_detected", host,
			fmt.Sprintf("uptime_sec=%d seq=%d", req.UptimeSec, tel.LastSeq))
	}
	if lastErr := strings.TrimSpace(req.LastError); lastErr != "" {
		s.events.Log(core.EventLevelWarn, core.EventSrcAgent, "agent_error_reported", host,
			fmt.Sprintf("remote agent recovered after error: %s", lastErr))
	}
	if req.OfflineGuardTripped {
		s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "offline_guard_tripped", host,
			"remote agent tripped offline local traffic guard while master was unreachable")
	}
	if txRes.ClosedCycle != nil {
		cc := txRes.ClosedCycle
		s.events.Log(core.EventLevelInfo, core.EventSrcMeter, "cycle_rolled_over", host,
			fmt.Sprintf("start=%s end=%s rx=%.2fGB tx=%.2fGB billed=%.2fGB cost=%.4f",
				cc.CycleStartAt.UTC().Format("2006-01-02"), cc.CycleEndAt.UTC().Format("2006-01-02"),
				float64(cc.EffectiveRx)/float64(core.BytesPerGiB), float64(cc.EffectiveTx)/float64(core.BytesPerGiB),
				float64(cc.BilledBytes)/float64(core.BytesPerGiB), cc.CycleCost))
	}
	if eval.ShouldPause && (txRes.QuotaChanged || txRes.PrevBreakerState != "tripped") {
		s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "breaker_tripped", host,
			fmt.Sprintf("reason=%s billed=%.2fGB state=%s", eval.Reason, eval.BilledGB, eval.State))
	} else if eval.State == "warning" && txRes.PrevBreakerState != "warning" && txRes.PrevBreakerState != "tripped" {
		s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "breaker_warning", host,
			fmt.Sprintf("percent=%.1f%% billed=%.2fGB", eval.Percent, eval.BilledGB))
	} else if txRes.Recovered {
		s.events.Log(core.EventLevelInfo, core.EventSrcGuard, "breaker_recovered", host,
			fmt.Sprintf("billed=%.2fGB state=%s", eval.BilledGB, eval.State))
	}
	if req.LastUpgrade != nil {
		switch req.LastUpgrade.Status {
		case nodeagent.UpgradeStatusApplied:
			s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "agent_upgrade_applied", host,
				fmt.Sprintf("target=%s", strings.TrimSpace(req.LastUpgrade.TargetVersion)))
		case nodeagent.UpgradeStatusFailed:
			s.events.Log(core.EventLevelWarn, core.EventSrcAgent, "agent_upgrade_failed", host,
				fmt.Sprintf("target=%s err=%s", strings.TrimSpace(req.LastUpgrade.TargetVersion), strings.TrimSpace(req.LastUpgrade.Error)))
		}
	}
	if !txRes.Deduped && s.events.ShouldEmitMeterRollup("agent:"+strings.ToLower(host), tel.CycleRxBytes, tel.CycleTxBytes, eval.BilledBytes, now) {
		s.events.Log(core.EventLevelInfo, core.EventSrcMeter, "meter_rollup", host,
			fmt.Sprintf("source=agent rx=%.2fGB tx=%.2fGB billed=%.2fGB seq=%d",
				float64(tel.CycleRxBytes)/float64(core.BytesPerGiB), float64(tel.CycleTxBytes)/float64(core.BytesPerGiB), float64(eval.BilledBytes)/float64(core.BytesPerGiB), tel.LastSeq))
	}
}

func (s *Server) agentBinaryMeta() (string, string, error) {
	if s.agentBinaryMetaFn != nil {
		return s.agentBinaryMetaFn()
	}
	return resolveOwnlinedExecutableSHA256()
}

func (s *Server) desiredAgentUpgradeForHeartbeat(req nodeagent.HeartbeatRequest) *nodeagent.DesiredAgentUpgrade {
	if !nodeagent.HasCapability(req.Capabilities, nodeagent.CapabilityAgentSelfUpdateV1) {
		return nil
	}
	if !nodeagent.IsUpgradeNeeded(req.AgentVersion, CurrentVersion) {
		return nil
	}
	arch := strings.ToLower(strings.TrimSpace(req.Arch))
	if arch != "amd64" && arch != "arm64" {
		return nil
	}
	if arch == runtime.GOARCH {
		if _, sumHex, err := s.agentBinaryMeta(); err == nil && sumHex != "" {
			return &nodeagent.DesiredAgentUpgrade{
				Version:      CurrentVersion,
				Arch:         arch,
				SHA256:       sumHex,
				DownloadPath: "/join/agent/binary?arch=" + arch,
			}
		}
	}
	return &nodeagent.DesiredAgentUpgrade{
		Version:     CurrentVersion,
		Arch:        arch,
		ReleaseRepo: nodeagent.DefaultReleaseRepository,
	}
}

// handleGetAgentBinary streams the master's own ownlined binary to same-arch joining nodes
// authenticated by an active single-use join token (without consuming it before /join/register),
// or to already-attached remote agents authenticated by Bearer agent_token + X-OwnLine-Host.
func (s *Server) handleGetAgentBinary(w http.ResponseWriter, r *http.Request) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	tok := strings.TrimSpace(r.URL.Query().Get("token"))
	if tok != "" {
		if _, ok := s.joinTokens.Lookup(tok, false); !ok {
			writeCodeErr(w, http.StatusNotFound, "JOIN_TOKEN_EXPIRED", "invalid or expired join token")
			return
		}
	} else {
		host := strings.TrimSpace(r.Header.Get("X-OwnLine-Host"))
		bearer := extractBearerToken(r)
		if host == "" || bearer == "" {
			writeErr(w, http.StatusUnauthorized, "missing agent credentials")
			return
		}
		valid, err := s.agentTokens.Verify(host, bearer)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "agent auth unavailable")
			return
		}
		if !valid {
			writeErr(w, http.StatusUnauthorized, "invalid agent credentials")
			return
		}
	}
	reqArch := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("arch")))
	if reqArch != "" && reqArch != runtime.GOARCH {
		writeCodeErr(w, http.StatusNotFound, "ARCH_MISMATCH", "master binary architecture differs from node")
		return
	}
	serveOwnlinedBinary(w, r)
}
