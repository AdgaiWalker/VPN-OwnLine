package core

import (
	"math"
	"strings"
)

const maxAllowanceBytes int64 = math.MaxInt64 / 2

// QuotaStatus is the pure evaluation of byte usage against warning/trip thresholds.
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

// EvaluateQuota evaluates byte usage against warning/trip percentages with zero I/O.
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

// BillingStatus is the deterministic evaluation of one host's current cycle
// traffic and balance against its HostBillingRule.
type BillingStatus struct {
	Mode                    string   `json:"mode"`
	Direction               string   `json:"direction"`
	Currency                string   `json:"currency"`
	EffectiveRxBytes        int64    `json:"effective_rx_bytes"`
	EffectiveTxBytes        int64    `json:"effective_tx_bytes"`
	BilledBytes             int64    `json:"billed_bytes"`
	EffectiveRxGB           float64  `json:"effective_rx_gb"`
	EffectiveTxGB           float64  `json:"effective_tx_gb"`
	HasDirectional          bool     `json:"has_directional"`
	DirectionalRxGB         *float64 `json:"directional_rx_gb"`
	DirectionalTxGB         *float64 `json:"directional_tx_gb"`
	BilledGB                float64  `json:"billed_gb"`
	BillableGB              float64  `json:"billable_gb"`
	LimitGB                 float64  `json:"limit_gb,omitempty"`
	CycleCost               float64  `json:"cycle_cost"`
	MonthlyFee              float64  `json:"monthly_fee,omitempty"`
	RemainingBalance        float64  `json:"remaining_balance,omitempty"`
	MinBalanceStop          float64  `json:"min_balance_stop,omitempty"`
	MonthlyBudgetCap        float64  `json:"monthly_budget_cap,omitempty"`
	Percent                 float64  `json:"percent"`
	WarnPct                 float64  `json:"warn_pct"`
	TripPct                 float64  `json:"trip_pct"`
	State                   string   `json:"state"` // ok | warning | tripped
	ShouldPause             bool     `json:"should_pause"`
	AutoPause               bool     `json:"auto_pause"`
	Reason                  string   `json:"reason,omitempty"` // package_limit | low_balance | budget_cap | manual_pause
	RemainingAllowanceBytes int64    `json:"remaining_allowance_bytes"`
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func gbToAllowanceBytes(gb float64) int64 {
	if math.IsNaN(gb) || math.IsInf(gb, 0) || gb <= 0 {
		return 0
	}
	raw := gb * float64(BytesPerGiB)
	if raw >= float64(maxAllowanceBytes) {
		return maxAllowanceBytes
	}
	return int64(math.Floor(raw))
}

// EvaluateBilling evaluates one physical host's cycle usage and prepaid balance
// deterministically, preserving monotonicity and hysteresis while computing the
// exact remaining_allowance_bytes handed to the remote node's offline guard.
func EvaluateBilling(rule HostBillingRule, cycleRxBytes, cycleTxBytes int64, currentlyPaused, manualPaused bool) BillingStatus {
	mode := strings.ToLower(strings.TrimSpace(rule.Mode))
	if mode == "" {
		mode = BillingModeUnlimited
	}
	dir, ok := NormalizeBillingDirection(rule.Direction)
	if !ok {
		dir = DirectionTxOnly
	}
	currency := strings.ToUpper(strings.TrimSpace(rule.Currency))
	if currency == "" {
		currency = "USD"
	}
	tripPct := rule.TripPct
	if tripPct <= 0 {
		if mode == BillingModePrepaid {
			tripPct = 95
		} else {
			tripPct = 85
		}
	}
	warnPct := rule.WarnPct
	if warnPct <= 0 {
		warnPct = max(1, tripPct-10)
	}

	effRx := effectiveBytes(cycleRxBytes, rule.Calibration.OffsetRxBytes)
	effTx := effectiveBytes(cycleTxBytes, rule.Calibration.OffsetTxBytes)
	billedBytes := ComputeDirectionalBytes(dir, effRx, effTx)

	rxGB := float64(effRx) / float64(BytesPerGiB)
	txGB := float64(effTx) / float64(BytesPerGiB)
	billedGB := float64(billedBytes) / float64(BytesPerGiB)
	rxRounded := round2(rxGB)
	txRounded := round2(txGB)

	st := BillingStatus{
		Mode:                    mode,
		Direction:               dir,
		Currency:                currency,
		EffectiveRxBytes:        effRx,
		EffectiveTxBytes:        effTx,
		BilledBytes:             billedBytes,
		EffectiveRxGB:           rxRounded,
		EffectiveTxGB:           txRounded,
		HasDirectional:          true,
		DirectionalRxGB:         &rxRounded,
		DirectionalTxGB:         &txRounded,
		BilledGB:                round2(billedGB),
		MonthlyFee:              round2(rule.MonthlyFee),
		WarnPct:                 warnPct,
		TripPct:                 tripPct,
		State:                   "ok",
		AutoPause:               rule.AutoPause,
		RemainingAllowanceBytes: -1,
	}

	if manualPaused {
		st.State = "tripped"
		st.ShouldPause = true
		st.Reason = "manual_pause"
		st.RemainingAllowanceBytes = 0
		return st
	}

	switch mode {
	case BillingModeUnlimited:
		return st

	case BillingModePackage:
		st.LimitGB = round2(rule.PackageLimitGB)
		if rule.PackageLimitGB <= 0 {
			return st
		}
		limitBytes := gbToAllowanceBytes(rule.PackageLimitGB)
		q := EvaluateQuota(billedBytes, limitBytes, warnPct, tripPct)
		st.Percent = math.Round(q.Percent*10) / 10
		st.State = q.State
		if q.ShouldPause || (currentlyPaused && q.Percent >= warnPct) {
			st.State = "tripped"
			st.Reason = "package_limit"
			if rule.AutoPause {
				st.ShouldPause = true
			}
		}
		if rule.AutoPause {
			tripBytes := int64(math.Floor(float64(limitBytes) * (tripPct / 100.0)))
			st.RemainingAllowanceBytes = max(0, tripBytes-billedBytes)
		}
		return st

	case BillingModePrepaid:
		freeGB := max(0, rule.FreeTierGB)
		billableGB := max(0, billedGB-freeGB)
		unitPrice := max(0, rule.UnitPricePerGB)
		cycleCost := billableGB * unitPrice
		remainingBal := rule.BalanceAnchor.Amount - (cycleCost - rule.BalanceAnchor.CostAtAnchor)

		st.BillableGB = round2(billableGB)
		st.CycleCost = round4(cycleCost)
		st.RemainingBalance = round4(remainingBal)
		st.MinBalanceStop = round4(rule.MinBalanceStop)
		st.MonthlyBudgetCap = round4(rule.MonthlyBudgetCap)

		// Compute usage percent from whichever constraint is tighter:
		// available spendable balance or optional monthly budget cap.
		var balancePct, budgetPct float64
		spendableAtAnchor := rule.BalanceAnchor.Amount - rule.MinBalanceStop
		spentSinceAnchor := cycleCost - rule.BalanceAnchor.CostAtAnchor
		if spendableAtAnchor <= 0 {
			if remainingBal <= rule.MinBalanceStop {
				balancePct = 100
			}
		} else if spentSinceAnchor > 0 {
			balancePct = (spentSinceAnchor / spendableAtAnchor) * 100.0
		}
		if rule.MonthlyBudgetCap > 0 {
			budgetPct = (cycleCost / rule.MonthlyBudgetCap) * 100.0
		}
		st.Percent = math.Round(max(0, max(balancePct, budgetPct))*10) / 10

		balanceTripped := remainingBal <= rule.MinBalanceStop
		budgetTripped := rule.MonthlyBudgetCap > 0 && budgetPct >= tripPct
		balanceWarn := spendableAtAnchor > 0 && balancePct >= warnPct
		budgetWarn := rule.MonthlyBudgetCap > 0 && budgetPct >= warnPct

		switch {
		case balanceTripped:
			st.State = "tripped"
			st.Reason = "low_balance"
		case budgetTripped:
			st.State = "tripped"
			st.Reason = "budget_cap"
		case currentlyPaused && (balanceWarn || budgetWarn):
			// Hysteresis: stay tripped until topup/calibration/rollover clears warning zone.
			st.State = "tripped"
			if budgetWarn {
				st.Reason = "budget_cap"
			} else {
				st.Reason = "low_balance"
			}
		case balanceWarn || budgetWarn:
			st.State = "warning"
		}

		if st.State == "tripped" && rule.AutoPause {
			st.ShouldPause = true
		}

		if rule.AutoPause && unitPrice > 0 {
			freeLeftGB := max(0, freeGB-billedGB)
			balSpendLeft := max(0, remainingBal-rule.MinBalanceStop)
			allowByBalGB := freeLeftGB + balSpendLeft/unitPrice
			allowGB := allowByBalGB
			if rule.MonthlyBudgetCap > 0 {
				budgetHard := rule.MonthlyBudgetCap * (tripPct / 100.0)
				budgetLeft := max(0, budgetHard-cycleCost)
				allowByBudgetGB := freeLeftGB + budgetLeft/unitPrice
				if allowByBudgetGB < allowGB {
					allowGB = allowByBudgetGB
				}
			}
			if st.State == "tripped" {
				st.RemainingAllowanceBytes = 0
			} else {
				st.RemainingAllowanceBytes = gbToAllowanceBytes(allowGB)
			}
		}
		return st
	}

	return st
}
