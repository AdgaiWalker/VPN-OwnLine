package core

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	BillingModePackage   = "package"
	BillingModePrepaid   = "prepaid"
	BillingModeUnlimited = "unlimited"

	DirectionTxOnly   = "tx_only"
	DirectionRxOnly   = "rx_only"
	DirectionRxPlusTx = "rx_plus_tx"
	DirectionMaxRxTx  = "max_rx_tx"
	DirectionMinRxTx  = "min_rx_tx"

	BytesPerGiB     int64 = 1073741824 // 1 << 30
	MaxTopupHistory       = 200
)

var (
	ErrInvalidBillingRule = errors.New("invalid billing rule")
	ErrBillingHostMissing = errors.New("host is required")
)

// BalanceAnchor provides drift-free prepaid balance accounting:
// remaining = Amount - (currentCycleCost - CostAtAnchor).
type BalanceAnchor struct {
	Amount         float64 `json:"amount"`
	CostAtAnchor   float64 `json:"cost_at_anchor"`
	UpdatedAt      string  `json:"updated_at,omitempty"`
	SettledCycleID string  `json:"settled_cycle_id,omitempty"`
}

// TrafficCalibration stores per-direction signed byte offsets so changing
// billing direction after calibration remains accurate without mutating raw totals.
type TrafficCalibration struct {
	OffsetRxBytes int64  `json:"offset_rx_bytes,omitempty"`
	OffsetTxBytes int64  `json:"offset_tx_bytes,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
	Note          string `json:"note,omitempty"`
}

type TopupRecord struct {
	At     string  `json:"at"`
	Amount float64 `json:"amount"`
	Note   string  `json:"note,omitempty"`
}

// HostBillingRule defines the billing, cycle, calibration, and breaker settings
// for one physical host (shared across all protocol entries on that host).
type HostBillingRule struct {
	Mode      string      `json:"mode"`                // package | prepaid | unlimited
	Direction string      `json:"direction"`           // tx_only | rx_only | rx_plus_tx | max_rx_tx | min_rx_tx
	Currency  string      `json:"currency,omitempty"`  // USD | CNY | EUR ...
	Cycle     CycleConfig `json:"cycle"`

	// Package mode fields.
	PackageLimitGB float64 `json:"package_limit_gb,omitempty"`
	MonthlyFee     float64 `json:"monthly_fee,omitempty"`

	// Prepaid pay-as-you-go balance fields.
	BalanceAnchor    BalanceAnchor `json:"balance_anchor"`
	FreeTierGB       float64       `json:"free_tier_gb,omitempty"`
	UnitPricePerGB   float64       `json:"unit_price_per_gb,omitempty"`
	MonthlyBudgetCap float64       `json:"monthly_budget_cap,omitempty"`
	MinBalanceStop   float64       `json:"min_balance_stop,omitempty"`

	// Circuit-breaker settings.
	WarnPct   float64 `json:"warn_pct,omitempty"`
	TripPct   float64 `json:"trip_pct,omitempty"`
	AutoPause bool    `json:"auto_pause"`

	// Calibration and prepaid topup ledger.
	Calibration TrafficCalibration `json:"calibration"`
	Topups      []TopupRecord      `json:"topups,omitempty"`
	UpdatedAt   string             `json:"updated_at,omitempty"`
}

type BillingDoc struct {
	Version int                        `json:"version"`
	Hosts   map[string]HostBillingRule `json:"hosts"`
}

func DefaultBillingRule() HostBillingRule {
	return HostBillingRule{
		Mode:      BillingModeUnlimited,
		Direction: DirectionTxOnly,
		Currency:  "USD",
		Cycle:     DefaultCycleConfig(),
		WarnPct:   75,
		TripPct:   85,
		AutoPause: true,
	}
}

// NormalizeBillingDirection accepts canonical names as well as Komari aliases
// (up/down/sum/max/min) and returns the canonical OwnLine constant.
func NormalizeBillingDirection(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "tx_only", "up", "tx":
		return DirectionTxOnly, true
	case "rx_only", "down", "rx":
		return DirectionRxOnly, true
	case "rx_plus_tx", "sum", "both", "all":
		return DirectionRxPlusTx, true
	case "max_rx_tx", "max":
		return DirectionMaxRxTx, true
	case "min_rx_tx", "min":
		return DirectionMinRxTx, true
	default:
		return "", false
	}
}

// ComputeDirectionalBytes applies the host's billing direction rule to effective RX/TX bytes.
func ComputeDirectionalBytes(direction string, rxBytes, txBytes int64) int64 {
	rx := max(rxBytes, 0)
	tx := max(txBytes, 0)
	norm, ok := NormalizeBillingDirection(direction)
	if !ok {
		norm = DirectionTxOnly
	}
	switch norm {
	case DirectionRxOnly:
		return rx
	case DirectionRxPlusTx:
		return SaturatingAdd(rx, tx)
	case DirectionMaxRxTx:
		return max(rx, tx)
	case DirectionMinRxTx:
		return min(rx, tx)
	default:
		return tx
	}
}

// SplitTargetTotal splits a combined target byte count across RX/TX preserving
// the current observed ratio (adapted from komari trafficledger calibration).
func SplitTargetTotal(target, curRx, curTx int64) (rx, tx int64) {
	if target <= 0 {
		return 0, 0
	}
	curRx = max(curRx, 0)
	curTx = max(curTx, 0)
	sum := SaturatingAdd(curRx, curTx)
	if sum <= 0 {
		// Default split puts target on TX (dominant egress direction) when no baseline exists yet.
		return 0, target
	}
	ratio := float64(curRx) / float64(sum)
	rx = int64(math.Round(float64(target) * ratio))
	if rx < 0 {
		rx = 0
	}
	if rx > target {
		rx = target
	}
	return rx, target - rx
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// ComputePrepaidCycleCost returns the rounded current-cycle cost for a prepaid
// billing rule using calibrated directional bytes, or 0 for non-prepaid modes.
func ComputePrepaidCycleCost(rule HostBillingRule, cycleRxBytes, cycleTxBytes int64) float64 {
	mode := strings.ToLower(strings.TrimSpace(rule.Mode))
	if mode != BillingModePrepaid {
		return 0
	}
	effRx := EffectiveBytes(cycleRxBytes, rule.Calibration.OffsetRxBytes)
	effTx := EffectiveBytes(cycleTxBytes, rule.Calibration.OffsetTxBytes)
	dir, ok := NormalizeBillingDirection(rule.Direction)
	if !ok {
		dir = DirectionTxOnly
	}
	billedBytes := ComputeDirectionalBytes(dir, effRx, effTx)
	billedGB := float64(billedBytes) / float64(BytesPerGiB)
	billableGB := max(0, billedGB-max(0, rule.FreeTierGB))
	return round4(billableGB * max(0, rule.UnitPricePerGB))
}

func isFiniteNonNeg(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func ValidateBillingRule(rule HostBillingRule) error {
	mode := strings.ToLower(strings.TrimSpace(rule.Mode))
	switch mode {
	case BillingModePackage, BillingModePrepaid, BillingModeUnlimited:
	default:
		return fmt.Errorf("%w: unsupported billing mode %q", ErrInvalidBillingRule, rule.Mode)
	}
	if _, ok := NormalizeBillingDirection(rule.Direction); !ok {
		return fmt.Errorf("%w: unsupported direction %q", ErrInvalidBillingRule, rule.Direction)
	}
	if err := ValidateCycleConfig(rule.Cycle); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBillingRule, err)
	}
	if !isFiniteNonNeg(rule.PackageLimitGB) || !isFiniteNonNeg(rule.MonthlyFee) ||
		!isFiniteNonNeg(rule.FreeTierGB) || !isFiniteNonNeg(rule.UnitPricePerGB) ||
		!isFiniteNonNeg(rule.MonthlyBudgetCap) || !isFinite(rule.MinBalanceStop) ||
		!isFinite(rule.BalanceAnchor.Amount) || !isFiniteNonNeg(rule.BalanceAnchor.CostAtAnchor) {
		return fmt.Errorf("%w: numeric billing fields must be finite and valid", ErrInvalidBillingRule)
	}
	if mode == BillingModePackage && rule.PackageLimitGB <= 0 {
		return fmt.Errorf("%w: package_limit_gb must be > 0 for package mode", ErrInvalidBillingRule)
	}
	if mode == BillingModePrepaid && rule.UnitPricePerGB <= 0 {
		return fmt.Errorf("%w: unit_price_per_gb must be > 0 for prepaid mode", ErrInvalidBillingRule)
	}
	if rule.TripPct < 0 || rule.TripPct > 100 || rule.WarnPct < 0 || rule.WarnPct > 100 {
		return fmt.Errorf("%w: warn_pct and trip_pct must be within 0..100", ErrInvalidBillingRule)
	}
	if rule.TripPct > 0 && rule.WarnPct > rule.TripPct {
		return fmt.Errorf("%w: warn_pct cannot exceed trip_pct", ErrInvalidBillingRule)
	}
	if cur := strings.TrimSpace(rule.Currency); len(cur) > 8 {
		return fmt.Errorf("%w: currency code too long", ErrInvalidBillingRule)
	}
	return nil
}

func normalizeBillingRule(rule HostBillingRule) HostBillingRule {
	rule.Mode = strings.ToLower(strings.TrimSpace(rule.Mode))
	if rule.Mode == "" {
		rule.Mode = BillingModeUnlimited
	}
	if dir, ok := NormalizeBillingDirection(rule.Direction); ok {
		rule.Direction = dir
	} else {
		rule.Direction = DirectionTxOnly
	}
	rule.Currency = strings.ToUpper(strings.TrimSpace(rule.Currency))
	if rule.Currency == "" {
		rule.Currency = "USD"
	}
	if strings.TrimSpace(rule.Cycle.Mode) == "" {
		rule.Cycle.Mode = CycleModeMonthly
	}
	if rule.Cycle.ResetDay == 0 {
		rule.Cycle.ResetDay = 1
	}
	rule.Cycle.ResetTime = NormalizeResetTime(rule.Cycle.ResetTime)
	if rule.TripPct <= 0 {
		if rule.Mode == BillingModePrepaid {
			rule.TripPct = 95
		} else {
			rule.TripPct = 85
		}
	}
	if rule.WarnPct <= 0 {
		rule.WarnPct = max(1, rule.TripPct-10)
	}
	return rule
}

func billingHostKey(host string) string {
	return strings.ToLower(strings.TrimSpace(host))
}

// BillingStore manages per-host billing rules atomically in fleet_state.json (0600).
type BillingStore struct {
	fleet *FleetStateStore
}

func NewBillingStore(dataDir string) *BillingStore {
	return &BillingStore{fleet: NewFleetStateStore(dataDir)}
}

func (s *BillingStore) Path() string { return s.fleet.Path() }

func (s *BillingStore) LoadAll() (BillingDoc, error) {
	doc, err := s.fleet.LoadAll()
	if err != nil {
		return BillingDoc{Version: 1, Hosts: map[string]HostBillingRule{}}, err
	}
	hosts := make(map[string]HostBillingRule, len(doc.Hosts))
	for k, entry := range doc.Hosts {
		if entry.Billing == nil {
			continue
		}
		hosts[k] = copyBillingRule(*entry.Billing)
	}
	return BillingDoc{Version: 1, Hosts: hosts}, nil
}

func (s *BillingStore) GetHost(host string) (HostBillingRule, bool, error) {
	key := billingHostKey(host)
	if key == "" {
		return DefaultBillingRule(), false, nil
	}
	doc, err := s.fleet.LoadAll()
	if err != nil {
		return DefaultBillingRule(), false, err
	}
	entry, ok := doc.Hosts[key]
	if !ok || entry.Billing == nil {
		return DefaultBillingRule(), false, nil
	}
	return normalizeBillingRule(copyBillingRule(*entry.Billing)), true, nil
}

// UpsertRule validates and saves a host's billing configuration while preserving
// existing calibration offsets and topup history unless explicitly replaced.
func (s *BillingStore) UpsertRule(host string, rule HostBillingRule, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	norm := normalizeBillingRule(copyBillingRule(rule))
	if err := ValidateBillingRule(norm); err != nil {
		return HostBillingRule{}, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var saved HostBillingRule
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		if entry.Billing != nil {
			prev := *entry.Billing
			if norm.Calibration == (TrafficCalibration{}) {
				norm.Calibration = prev.Calibration
			}
			if len(norm.Topups) == 0 && len(prev.Topups) > 0 {
				norm.Topups = copyBillingRule(prev).Topups
			}
		}
		norm.UpdatedAt = now.UTC().Format(time.RFC3339)
		cp := copyBillingRule(norm)
		entry.Billing = &cp
		cur.Hosts[key] = entry
		saved = copyBillingRule(cp)
		return nil
	})
	return saved, err
}

func applyBillingRuleUpsert(prev *HostBillingRule, norm HostBillingRule, cycleRxBytes, cycleTxBytes int64, ts string) HostBillingRule {
	if prev != nil {
		p := *prev
		if norm.Calibration == (TrafficCalibration{}) {
			norm.Calibration = p.Calibration
		}
		if len(norm.Topups) == 0 && len(p.Topups) > 0 {
			norm.Topups = copyBillingRule(p).Topups
		}
		if p.Mode == BillingModePrepaid && norm.Mode == BillingModePrepaid {
			prevNorm := normalizeBillingRule(p)
			rateOrDirChanged := norm.UnitPricePerGB != prevNorm.UnitPricePerGB ||
				norm.FreeTierGB != prevNorm.FreeTierGB ||
				norm.Direction != prevNorm.Direction
			amountUnchanged := norm.BalanceAnchor == (BalanceAnchor{}) || norm.BalanceAnchor.Amount == p.BalanceAnchor.Amount
			if amountUnchanged && rateOrDirChanged {
				oldCost := ComputePrepaidCycleCost(prevNorm, cycleRxBytes, cycleTxBytes)
				remainingBefore := p.BalanceAnchor.Amount - (oldCost - p.BalanceAnchor.CostAtAnchor)
				newCost := ComputePrepaidCycleCost(norm, cycleRxBytes, cycleTxBytes)
				norm.BalanceAnchor = BalanceAnchor{
					Amount:         round4(remainingBefore),
					CostAtAnchor:   round4(newCost),
					UpdatedAt:      ts,
					SettledCycleID: p.BalanceAnchor.SettledCycleID,
				}
			} else if !rateOrDirChanged && (norm.BalanceAnchor == (BalanceAnchor{}) ||
				(norm.BalanceAnchor.Amount == p.BalanceAnchor.Amount && norm.BalanceAnchor.CostAtAnchor == 0 && p.BalanceAnchor.CostAtAnchor != 0)) {
				norm.BalanceAnchor = p.BalanceAnchor
			} else {
				norm.BalanceAnchor.SettledCycleID = p.BalanceAnchor.SettledCycleID
			}
		}
	}
	norm.UpdatedAt = ts
	return norm
}

func applyTopupAnchored(rule *HostBillingRule, amount, currentCycleCost float64, note, ts string) {
	remainingBefore := rule.BalanceAnchor.Amount - (currentCycleCost - rule.BalanceAnchor.CostAtAnchor)
	rule.BalanceAnchor = BalanceAnchor{
		Amount:         round4(remainingBefore + amount),
		CostAtAnchor:   round4(currentCycleCost),
		UpdatedAt:      ts,
		SettledCycleID: rule.BalanceAnchor.SettledCycleID,
	}
	rule.Topups = append(rule.Topups, TopupRecord{
		At:     ts,
		Amount: round4(amount),
		Note:   strings.TrimSpace(note),
	})
	if len(rule.Topups) > MaxTopupHistory {
		rule.Topups = rule.Topups[len(rule.Topups)-MaxTopupHistory:]
	}
	rule.UpdatedAt = ts
}

func applyTrafficCalibration(rule *HostBillingRule, targetRx, targetTx, targetTotal *int64, rawCycleRx, rawCycleTx int64, note, ts string) {
	beforeRx := EffectiveBytes(rawCycleRx, rule.Calibration.OffsetRxBytes)
	beforeTx := EffectiveBytes(rawCycleTx, rule.Calibration.OffsetTxBytes)
	if targetTotal != nil {
		rx, tx := SplitTargetTotal(*targetTotal, beforeRx, beforeTx)
		rule.Calibration.OffsetRxBytes = rx - rawCycleRx
		rule.Calibration.OffsetTxBytes = tx - rawCycleTx
	} else {
		if targetRx != nil {
			rule.Calibration.OffsetRxBytes = *targetRx - rawCycleRx
		}
		if targetTx != nil {
			rule.Calibration.OffsetTxBytes = *targetTx - rawCycleTx
		}
	}
	rule.Calibration.UpdatedAt = ts
	rule.Calibration.Note = strings.TrimSpace(note)
	rule.UpdatedAt = ts
}

func applyBalanceCalibration(rule *HostBillingRule, actualBalance, currentCycleCost float64, note, ts string) {
	rule.BalanceAnchor = BalanceAnchor{
		Amount:         round4(actualBalance),
		CostAtAnchor:   round4(currentCycleCost),
		UpdatedAt:      ts,
		SettledCycleID: rule.BalanceAnchor.SettledCycleID,
	}
	if strings.TrimSpace(note) != "" {
		rule.Calibration.Note = strings.TrimSpace(note)
	}
	rule.UpdatedAt = ts
}

// UpsertRuleAnchored validates and saves a host's billing configuration while
// preserving calibration offsets, topup history, and SettledCycleID. When a
// prepaid host changes unit price, free tier, or billing direction without
// explicitly changing BalanceAnchor.Amount, the balance is re-anchored against
// the current cycle spend so past usage is never repriced retroactively.
func (s *BillingStore) UpsertRuleAnchored(host string, rule HostBillingRule, cycleRxBytes, cycleTxBytes int64, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	norm := normalizeBillingRule(copyBillingRule(rule))
	if err := ValidateBillingRule(norm); err != nil {
		return HostBillingRule{}, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var saved HostBillingRule
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		ts := now.UTC().Format(time.RFC3339)
		cp := copyBillingRule(applyBillingRuleUpsert(entry.Billing, norm, cycleRxBytes, cycleTxBytes, ts))
		entry.Billing = &cp
		cur.Hosts[key] = entry
		saved = copyBillingRule(cp)
		return nil
	})
	return saved, err
}

// RecordTopup adds a prepaid topup amount to BalanceAnchor and logs a bounded topup record.
func (s *BillingStore) RecordTopup(host string, amount float64, note string, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	if !isFinite(amount) || amount <= 0 {
		return HostBillingRule{}, fmt.Errorf("%w: topup amount must be > 0", ErrInvalidBillingRule)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var saved HostBillingRule
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		var rule HostBillingRule
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
			rule = DefaultBillingRule()
			rule.Mode = BillingModePrepaid
		}
		ts := now.UTC().Format(time.RFC3339)
		rule.BalanceAnchor.Amount = round4(rule.BalanceAnchor.Amount + amount)
		rule.BalanceAnchor.UpdatedAt = ts
		rule.Topups = append(rule.Topups, TopupRecord{
			At:     ts,
			Amount: round4(amount),
			Note:   strings.TrimSpace(note),
		})
		if len(rule.Topups) > MaxTopupHistory {
			rule.Topups = rule.Topups[len(rule.Topups)-MaxTopupHistory:]
		}
		rule.UpdatedAt = ts
		cp := copyBillingRule(rule)
		entry.Billing = &cp
		cur.Hosts[key] = entry
		saved = copyBillingRule(cp)
		return nil
	})
	return saved, err
}

// RecordTopupAnchored re-anchors the prepaid balance at currentCycleCost before
// crediting amount so prior cycle spend never keeps the breaker stuck tripped.
func (s *BillingStore) RecordTopupAnchored(host string, amount, currentCycleCost float64, note string, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	if !isFinite(amount) || amount <= 0 {
		return HostBillingRule{}, fmt.Errorf("%w: topup amount must be > 0", ErrInvalidBillingRule)
	}
	if !isFiniteNonNeg(currentCycleCost) {
		return HostBillingRule{}, fmt.Errorf("%w: current_cycle_cost must be finite and >= 0", ErrInvalidBillingRule)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var saved HostBillingRule
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		var rule HostBillingRule
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
			rule = DefaultBillingRule()
			rule.Mode = BillingModePrepaid
		}
		ts := now.UTC().Format(time.RFC3339)
		applyTopupAnchored(&rule, amount, currentCycleCost, note, ts)
		cp := copyBillingRule(rule)
		entry.Billing = &cp
		cur.Hosts[key] = entry
		saved = copyBillingRule(cp)
		return nil
	})
	return saved, err
}

// CalibrateTraffic sets directional offsets so effective traffic aligns with an
// external cloud bill without altering raw measured kernel counters.
func (s *BillingStore) CalibrateTraffic(host string, targetRx, targetTx, targetTotal *int64, rawCycleRx, rawCycleTx int64, note string, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	if targetRx == nil && targetTx == nil && targetTotal == nil {
		return HostBillingRule{}, fmt.Errorf("%w: calibration target required", ErrInvalidBillingRule)
	}
	if (targetRx != nil && *targetRx < 0) || (targetTx != nil && *targetTx < 0) || (targetTotal != nil && *targetTotal < 0) {
		return HostBillingRule{}, fmt.Errorf("%w: calibration targets must be non-negative", ErrInvalidBillingRule)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var saved HostBillingRule
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		var rule HostBillingRule
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
			rule = DefaultBillingRule()
		}
		ts := now.UTC().Format(time.RFC3339)
		applyTrafficCalibration(&rule, targetRx, targetTx, targetTotal, rawCycleRx, rawCycleTx, note, ts)
		cp := copyBillingRule(rule)
		entry.Billing = &cp
		cur.Hosts[key] = entry
		saved = copyBillingRule(cp)
		return nil
	})
	return saved, err
}

// CalibrateBalance resets BalanceAnchor to match the provider's reported live balance.
func (s *BillingStore) CalibrateBalance(host string, actualBalance, currentCycleCost float64, note string, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	if !isFinite(actualBalance) || !isFiniteNonNeg(currentCycleCost) {
		return HostBillingRule{}, fmt.Errorf("%w: invalid balance calibration values", ErrInvalidBillingRule)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var saved HostBillingRule
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		var rule HostBillingRule
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
			rule = DefaultBillingRule()
			rule.Mode = BillingModePrepaid
		}
		ts := now.UTC().Format(time.RFC3339)
		applyBalanceCalibration(&rule, actualBalance, currentCycleCost, note, ts)
		cp := copyBillingRule(rule)
		entry.Billing = &cp
		cur.Hosts[key] = entry
		saved = copyBillingRule(cp)
		return nil
	})
	return saved, err
}

// SettleClosedCycle deducts the unanchored spend of a closed prepaid cycle once
// and resets per-cycle calibration offsets for the new cycle.
func (s *BillingStore) SettleClosedCycle(host string, closedCycleCost float64, now time.Time) error {
	return s.SettleClosedCycleIdempotent(host, "", closedCycleCost, now)
}

// SettleClosedCycleIdempotent deducts the unanchored spend of cycleID at most
// once per host and resets per-cycle calibration offsets for the new cycle.
func (s *BillingStore) SettleClosedCycleIdempotent(host, cycleID string, closedCycleCost float64, now time.Time) error {
	key := billingHostKey(host)
	if key == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry, ok := cur.Hosts[key]
		if !ok || entry.Billing == nil {
			return nil
		}
		rule := copyBillingRule(*entry.Billing)
		if !settleRuleClosedCycle(&rule, cycleID, closedCycleCost, now) {
			return nil
		}
		entry.Billing = &rule
		cur.Hosts[key] = entry
		return nil
	})
	return err
}

func (s *BillingStore) DeleteHost(host string) error {
	key := billingHostKey(host)
	if key == "" {
		return nil
	}
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry, ok := cur.Hosts[key]
		if !ok {
			return nil
		}
		entry.Billing = nil
		if entry.Telemetry == nil {
			delete(cur.Hosts, key)
		} else {
			cur.Hosts[key] = entry
		}
		return nil
	})
	return err
}
