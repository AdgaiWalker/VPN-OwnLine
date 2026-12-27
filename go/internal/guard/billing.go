package guard

import "github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"

// BillingStatus aliases core.BillingStatus so existing callers remain source-compatible.
type BillingStatus = core.BillingStatus

// EvaluateBilling delegates to the pure core.EvaluateBilling implementation.
func EvaluateBilling(rule core.HostBillingRule, cycleRxBytes, cycleTxBytes int64, currentlyPaused, manualPaused bool) BillingStatus {
	return core.EvaluateBilling(rule, cycleRxBytes, cycleTxBytes, currentlyPaused, manualPaused)
}
