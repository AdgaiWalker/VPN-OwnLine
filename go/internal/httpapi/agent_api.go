package httpapi

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const maxAgentHeartbeatBytes = 64 * 1024

type multiHostQuotaState struct {
	Stopped []string          `json:"stopped_ips"`
	Pending string            `json:"pending,omitempty"`
	Reasons map[string]string `json:"reasons,omitempty"`
}

func extractBearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 8 || !strings.EqualFold(auth[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(auth[7:])
}

// syncHostQuotaState atomically adds or removes host in quota_state.json so
// subscription filtering (/s/<token>) reflects multi-host breaker transitions immediately.
func (s *Server) syncHostQuotaState(host string, shouldPause bool, reason string) (bool, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return false, nil
	}
	statePath := s.quotaStatePath
	var changed bool
	err := store.WithFileLock(statePath+".transition", func(string) error {
		st, err := store.LoadJSON(statePath, multiHostQuotaState{})
		if err != nil {
			return err
		}
		if st.Reasons == nil {
			st.Reasons = map[string]string{}
		}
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
			if reason != "" && st.Reasons[host] != reason {
				st.Reasons[host] = reason
				changed = true
			}
		} else {
			if idx >= 0 {
				st.Stopped = append(st.Stopped[:idx], st.Stopped[idx+1:]...)
				changed = true
			}
			if _, ok := st.Reasons[host]; ok {
				delete(st.Reasons, host)
				changed = true
			}
		}
		if !changed {
			return nil
		}
		if st.Stopped == nil {
			st.Stopped = []string{}
		}
		return store.DumpJSON(statePath, st)
	})
	if err == nil && changed {
		if !shouldPause {
			s.clearHostStaleProbeFailure(host)
		}
		s.invalidateSubCache()
	}
	return changed, err
}

// clearHostStaleProbeFailure removes stale probe failure entries (e.g. reason="port"
// recorded while sing-box was deliberately paused for billing) once the host recovers,
// so subscriptions and dashboard status recover immediately instead of waiting for the
// next periodic probe cycle.
func (s *Server) clearHostStaleProbeFailure(host string) {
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
	var removed bool
	_ = store.WithFileLock(statusPath+".lock", func(string) error {
		st, err := store.LoadJSON(statusPath, map[string]any{})
		if err != nil || len(st) == 0 {
			return err
		}
		for _, name := range names {
			entry, ok := st[name].(map[string]any)
			if !ok {
				continue
			}
			if v, known := entry["ok"].(bool); known && !v {
				delete(st, name)
				removed = true
			}
		}
		if !removed {
			return nil
		}
		return store.DumpJSON(statusPath, st)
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
	rlKey := extractClientIP(r) + "|" + strings.ToLower(host)
	if !s.agentRL.Allow(rlKey) {
		writeErr(w, http.StatusTooManyRequests, "agent rate limit exceeded")
		return
	}
	if host == "" || token == "" {
		writeErr(w, http.StatusUnauthorized, "missing agent credentials")
		return
	}
	valid, err := s.agentTokens.Verify(host, token)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "agent auth unavailable")
		return
	}
	if !valid {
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
		writeErr(w, http.StatusForbidden, "heartbeat host mismatch")
		return
	}

	now := time.Now().UTC()
	rule, _, err := s.billing.GetHost(host)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "billing store unavailable")
		return
	}
	prevTel, _, _ := s.telemetry.GetHost(host)

	var (
		eval         guard.BillingStatus
		evalCaptured bool
	)
	applyRes, err := s.telemetry.ApplyHeartbeatWithBreaker(core.HeartbeatApplyInput{
		Host:          host,
		Source:        "agent",
		Seq:           req.Seq,
		RxDeltaBytes:  req.RxDeltaBytes,
		TxDeltaBytes:  req.TxDeltaBytes,
		BootID:        strings.TrimSpace(req.BootID),
		UptimeSec:     req.UptimeSec,
		SingBoxActive: req.SingBoxActive,
		QuotaPaused:   req.QuotaPaused,
		ConfigSHA256:  strings.TrimSpace(req.ConfigSHA256),
		AgentVersion:  strings.TrimSpace(req.AgentVersion),
	}, rule, now, func(prevTripped bool, h core.HostTelemetry, closed *core.ClosedCycleSnapshot) (string, string, bool) {
		if closed != nil || h.PendingSettlement != nil {
			return "", "", false
		}
		eval = guard.EvaluateBilling(rule, h.CycleRxBytes, h.CycleTxBytes, prevTripped, h.ManualPaused)
		evalCaptured = true
		return eval.State, eval.Reason, true
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed recording heartbeat")
		return
	}

	tel := applyRes.Telemetry
	// Settle prepaid spend idempotently when a cycle closes or a prior settlement is pending.
	ps := tel.PendingSettlement
	if ps == nil && applyRes.ClosedCycle != nil {
		ps = &core.PendingCycleSettlement{
			CycleID:         applyRes.ClosedCycle.CycleStartAt.UTC().Format(time.RFC3339),
			ClosedCycleCost: applyRes.ClosedCycle.CycleCost,
		}
	}
	if ps != nil {
		if serr := s.billing.SettleClosedCycleIdempotent(host, ps.CycleID, ps.ClosedCycleCost, now); serr != nil {
			log.Printf("billing settlement deferred for host %s cycle %s: %v", host, ps.CycleID, serr)
		} else if refreshed, _, rerr := s.billing.GetHost(host); rerr != nil {
			log.Printf("billing rule reload deferred after settlement for host %s: %v", host, rerr)
		} else {
			rule = refreshed
			eval = guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, false, tel.ManualPaused)
			evalCaptured = true
			if cerr := s.telemetry.CommitBreakerAndSettlement(host, eval.State, eval.Reason, nil, ps.CycleID); cerr != nil {
				log.Printf("telemetry settlement commit deferred for host %s cycle %s: %v", host, ps.CycleID, cerr)
			} else {
				tel.BreakerState = eval.State
				tel.BreakerReason = eval.Reason
				tel.PendingSettlement = nil
			}
		}
	}
	if !evalCaptured {
		prevTripped := prevTel.BreakerState == "tripped" || prevTel.QuotaPaused
		eval = guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
	}

	if !applyRes.Deduped && (req.RxDeltaBytes > 0 || req.TxDeltaBytes > 0) {
		rebaselined := applyRes.ClosedCycle != nil && tel.CycleRxBytes == 0 && tel.CycleTxBytes == 0
		if !rebaselined {
			var billedDelta int64
			var costDelta float64
			if applyRes.ClosedCycle != nil {
				billedDelta = core.ComputeDirectionalBytes(eval.Direction, tel.CycleRxBytes, tel.CycleTxBytes)
				costDelta = eval.CycleCost
			} else {
				prevEval := guard.EvaluateBilling(rule, prevTel.CycleRxBytes, prevTel.CycleTxBytes, false, false)
				billedDelta = max(0, eval.BilledBytes-prevEval.BilledBytes)
				costDelta = max(0, eval.CycleCost-prevEval.CycleCost)
			}
			_ = core.RecordTelemetryDaily(s.dataDir, host, req.RxDeltaBytes, req.TxDeltaBytes, billedDelta, costDelta, eval.Currency, "agent", now)
		}
	}
	_, _ = s.syncHostQuotaState(host, eval.ShouldPause, eval.Reason)
	if !eval.ShouldPause && req.SingBoxActive && !req.QuotaPaused {
		s.clearHostStaleProbeFailure(host)
	}

	desired := nodeagent.ServiceStateRunning
	if eval.ShouldPause {
		desired = nodeagent.ServiceStatePaused
	}
	localGuard := &nodeagent.LocalGuardPolicy{
		Enabled:                 rule.AutoPause && eval.RemainingAllowanceBytes >= 0,
		Direction:               eval.Direction,
		RemainingAllowanceBytes: eval.RemainingAllowanceBytes,
		CycleKey:                cycleKeyFromTelemetry(tel),
		UpdatedAt:               now.Format(time.RFC3339),
	}

	writeJSON(w, http.StatusOK, nodeagent.HeartbeatResponse{
		OK:             true,
		AckedSeq:       tel.LastSeq,
		Deduped:        applyRes.Deduped,
		HeartbeatSec:   nodeagent.DefaultHeartbeatIntervalSec,
		DesiredService: desired,
		PauseReason:    eval.Reason,
		LocalGuard:     localGuard,
	})
}

// handleGetAgentBinary streams the master's own ownlined binary to same-arch joining nodes
// authenticated by an active single-use join token (without consuming it before /join/register).
func (s *Server) handleGetAgentBinary(w http.ResponseWriter, r *http.Request) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	tok := strings.TrimSpace(r.URL.Query().Get("token"))
	if _, ok := s.joinTokens.Lookup(tok, false); !ok {
		writeCodeErr(w, http.StatusNotFound, "JOIN_TOKEN_EXPIRED", "invalid or expired join token")
		return
	}
	reqArch := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("arch")))
	if reqArch != "" && reqArch != runtime.GOARCH {
		writeCodeErr(w, http.StatusNotFound, "ARCH_MISMATCH", "master binary architecture differs from node")
		return
	}
	serveOwnlinedBinary(w, r)
}
