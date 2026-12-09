package guard

import "os"

// QuotaPausedPath is the host sentinel file checked by systemd ConditionPathExists=!/var/lib/ownline/quota-paused.
// It is a var so tests can override it safely.
var QuotaPausedPath = "/var/lib/ownline/quota-paused"

type QuotaStatus struct {
	UsedBytes    int64   `json:"used_bytes"`
	LimitBytes   int64   `json:"limit_bytes"`
	Percent      float64 `json:"percent"`
	State        string  `json:"state"` // ok | warning | tripped
	ShouldPause  bool    `json:"should_pause"`
	Paused       bool    `json:"paused"`
	SentinelPath string  `json:"sentinel_path,omitempty"`
	WarningPct   float64 `json:"warning_pct"`
	TripPct      float64 `json:"trip_pct"`
}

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

func EvaluateQuota(usedBytes, limitBytes int64, warnPct, tripPct float64) QuotaStatus {
	if warnPct <= 0 {
		warnPct = 75
	}
	if tripPct <= 0 {
		tripPct = 85
	}
	st := QuotaStatus{
		UsedBytes:  usedBytes,
		LimitBytes: limitBytes,
		State:      "ok",
		WarningPct: warnPct,
		TripPct:    tripPct,
	}
	if limitBytes <= 0 {
		return st
	}
	st.Percent = (float64(usedBytes) / float64(limitBytes)) * 100.0
	if st.Percent >= tripPct {
		st.State = "tripped"
		st.ShouldPause = true
	} else if st.Percent >= warnPct {
		st.State = "warning"
	}
	return st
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
