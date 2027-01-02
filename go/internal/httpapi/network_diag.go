package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ops"
)

type KernelTuningInfo = ops.KernelTuningInfo
type TCPProbeLeg = ops.TCPProbeLeg
type EgressProbeLeg = ops.EgressProbeLeg
type NetworkDiagVerdict = ops.NetworkDiagVerdict
type NetworkDiagResult = ops.NetworkDiagResult

// exitProbeFn is replaceable in tests to avoid real network calls.
var exitProbeFn = ops.ProbeISPExitIPDetailed

func (s *Server) acquireDiagSlot(hostKey string) (release func(), status int, retryAfterMs int64, msg string) {
	rel, busy, rem, reason := s.diag.Acquire(hostKey)
	if busy {
		return nil, http.StatusTooManyRequests, rem, reason
	}
	return rel, 0, 0, ""
}

func (s *Server) clearDiagCooldown(host string) {
	s.diag.ClearCooldown(remoteHostKey(host))
}

func (s *Server) handlePostNodeDiagnose(w http.ResponseWriter, r *http.Request, body map[string]any) {
	ctx, cancel := context.WithTimeout(r.Context(), 38*time.Second)
	defer cancel()

	name := stringField(body, "name")
	n, found, err := s.nodes.Get(name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeErr(w, http.StatusNotFound, "node not found")
		return
	}

	release, rlStatus, retryAfterMs, rlMsg := s.acquireDiagSlot(remoteHostKey(n.Host))
	if rlStatus != 0 {
		writeJSON(w, rlStatus, map[string]any{"ok": false, "error": rlMsg, "retry_after_ms": retryAfterMs})
		return
	}
	defer release()

	dlMB, ok := intFromAny(body["download_mb"], 4)
	if !ok || dlMB < 1 {
		dlMB = 1
	} else if dlMB > 10 {
		dlMB = 10
	}
	dlBytes := int64(dlMB) * 1_000_000

	var pendingApply bool
	if !n.Local && n.Source != "external" {
		if st, serr := s.loadRemoteApplyState(); serr == nil {
			if rec, exists := st[remoteHostKey(n.Host)]; exists {
				pendingApply = rec.PendingApply
			}
		}
	}

	res := ops.DiagnoseNode(ctx, n, dlBytes, pendingApply)
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "network_diag", n.Host,
		fmt.Sprintf("node=%s vantage=%s remote=%t verdict=%s direct_colo=%s direct_mbps=%.1f isp=%t ai_only=%t",
			n.Name, res.ProbeVantage, res.RemoteNode, res.Verdict.Code, res.DirectEgress.Colo, res.DirectEgress.SteadyMbps, res.HasISP, res.ISPAIOnly))
	writeJSON(w, http.StatusOK, res)
}
