package guard

import (
	"os"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

// QuotaPausedPath is the host sentinel file checked by systemd ConditionPathExists=!/var/lib/ownline/quota-paused.
// It is a var so tests can override it safely.
var QuotaPausedPath = "/var/lib/ownline/quota-paused"

// QuotaStatus aliases core.QuotaStatus so existing callers remain source-compatible.
type QuotaStatus = core.QuotaStatus

func resolveSentinelPath(sentinelPath ...string) string {
	if len(sentinelPath) > 0 && sentinelPath[0] != "" {
		return sentinelPath[0]
	}
	return QuotaPausedPath
}

// IsQuotaPaused reports whether the quota-paused sentinel file exists.
func IsQuotaPaused(sentinelPath ...string) bool {
	p := resolveSentinelPath(sentinelPath...)
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// EvaluateQuota delegates to the pure core.EvaluateQuota implementation.
func EvaluateQuota(usedBytes, limitBytes int64, warnPct, tripPct float64) QuotaStatus {
	return core.EvaluateQuota(usedBytes, limitBytes, warnPct, tripPct)
}

// EvaluateQuotaWithSentinel evaluates byte usage against thresholds and overlays
// the host quota-paused sentinel file state.
func EvaluateQuotaWithSentinel(usedBytes, limitBytes int64, warnPct, tripPct float64, sentinelPath ...string) QuotaStatus {
	st := EvaluateQuota(usedBytes, limitBytes, warnPct, tripPct)
	p := resolveSentinelPath(sentinelPath...)
	st.SentinelPath = p
	if IsQuotaPaused(p) {
		st.Paused = true
		st.ShouldPause = true
		st.State = "tripped"
	}
	return st
}
