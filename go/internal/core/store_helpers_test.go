package core

import (
	"fmt"
	"strings"
	"time"
)

// billingTestStore is a test-only helper directly backed by FleetStateStore
// after the production BillingStore shallow shell was removed in Phase 3A.
type billingTestStore struct {
	fleet *FleetStateStore
}

func newBillingTestStore(dataDir string) *billingTestStore {
	return &billingTestStore{fleet: NewFleetStateStore(dataDir)}
}

func (s *billingTestStore) Path() string { return s.fleet.Path() }

func (s *billingTestStore) GetHost(host string) (HostBillingRule, bool, error) {
	return s.fleet.GetBillingHost(host)
}

func (s *billingTestStore) UpsertRule(host string, rule HostBillingRule, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	norm := normalizeBillingRule(copyBillingRule(rule))
	if err := validateBillingRule(norm); err != nil {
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
			if norm.Calibration == (trafficCalibration{}) {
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

func (s *billingTestStore) UpsertRuleAnchored(host string, rule HostBillingRule, cycleRxBytes, cycleTxBytes int64, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	norm := normalizeBillingRule(copyBillingRule(rule))
	if err := validateBillingRule(norm); err != nil {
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

func (s *billingTestStore) RecordTopup(host string, amount float64, note string, now time.Time) (HostBillingRule, error) {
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
		rule := DefaultBillingRule()
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
			rule.Mode = BillingModePrepaid
		}
		ts := now.UTC().Format(time.RFC3339)
		rule.BalanceAnchor.Amount = round4(rule.BalanceAnchor.Amount + amount)
		rule.BalanceAnchor.UpdatedAt = ts
		rule.Topups = append(rule.Topups, topupRecord{At: ts, Amount: round4(amount), Note: strings.TrimSpace(note)})
		if len(rule.Topups) > maxTopupHistory {
			rule.Topups = rule.Topups[len(rule.Topups)-maxTopupHistory:]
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

func (s *billingTestStore) RecordTopupAnchored(host string, amount, currentCycleCost float64, note string, now time.Time) (HostBillingRule, error) {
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
		rule := DefaultBillingRule()
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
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

func (s *billingTestStore) CalibrateTraffic(host string, targetRx, targetTx, targetTotal *int64, rawCycleRx, rawCycleTx int64, note string, now time.Time) (HostBillingRule, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, ErrBillingHostMissing
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var saved HostBillingRule
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		rule := DefaultBillingRule()
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		}
		applyTrafficCalibration(&rule, targetRx, targetTx, targetTotal, rawCycleRx, rawCycleTx, note, now.UTC().Format(time.RFC3339))
		cp := copyBillingRule(rule)
		entry.Billing = &cp
		cur.Hosts[key] = entry
		saved = copyBillingRule(cp)
		return nil
	})
	return saved, err
}

func (s *billingTestStore) SettleClosedCycle(host string, closedCycleCost float64, now time.Time) error {
	return s.SettleClosedCycleIdempotent(host, "", closedCycleCost, now)
}

func (s *billingTestStore) SettleClosedCycleIdempotent(host, cycleID string, closedCycleCost float64, now time.Time) error {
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

func (s *billingTestStore) DeleteHost(host string) error {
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

// telemetryTestStore is a test-only helper directly backed by FleetStateStore
// after the production TelemetryStore shallow shell was removed in Phase 3A.
type telemetryTestStore struct {
	fleet *FleetStateStore
}

func newTelemetryTestStore(dataDir string) *telemetryTestStore {
	return &telemetryTestStore{fleet: NewFleetStateStore(dataDir)}
}

func (s *telemetryTestStore) Path() string { return s.fleet.Path() }

func (s *telemetryTestStore) GetHost(host string) (HostTelemetry, bool, error) {
	return s.fleet.GetTelemetryHost(host)
}

func (s *telemetryTestStore) ApplyHeartbeat(in HeartbeatApplyInput, rule HostBillingRule, now time.Time) (heartbeatApplyResult, error) {
	return s.ApplyHeartbeatWithBreaker(in, rule, now, nil)
}

func (s *telemetryTestStore) ApplyHeartbeatWithBreaker(
	in HeartbeatApplyInput,
	rule HostBillingRule,
	now time.Time,
	evalBreaker func(prevTripped bool, h HostTelemetry, closed *closedCycleSnapshot) (state, reason string, apply bool),
) (heartbeatApplyResult, error) {
	key := billingHostKey(in.Host)
	if key == "" {
		return heartbeatApplyResult{}, errInvalidAgentHost
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	normRule := normalizeBillingRule(rule)

	var out heartbeatApplyResult
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		var prev HostTelemetry
		if entry.Telemetry != nil {
			prev = copyHostTelemetry(*entry.Telemetry)
		}
		prevTripped := prev.BreakerState == "tripped" || prev.QuotaPaused
		h, deduped, closed := applyHeartbeatState(prev, in, normRule, now)
		if evalBreaker != nil {
			if state, reason, apply := evalBreaker(prevTripped, h, closed); apply {
				h.BreakerState = state
				h.BreakerReason = reason
			}
		}
		cp := copyHostTelemetry(h)
		entry.Telemetry = &cp
		cur.Hosts[key] = entry
		out = heartbeatApplyResult{Telemetry: copyHostTelemetry(cp), Deduped: deduped, ClosedCycle: closed}
		return nil
	})
	return out, err
}

func (s *telemetryTestStore) CommitBreakerAndSettlement(host, state, reason string, manualPaused *bool, clearPendingCycleID string) error {
	key := billingHostKey(host)
	if key == "" {
		return nil
	}
	clearID := strings.TrimSpace(clearPendingCycleID)
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		var h HostTelemetry
		if entry.Telemetry != nil {
			h = copyHostTelemetry(*entry.Telemetry)
		}
		if h.Host == "" {
			h.Host = strings.TrimSpace(host)
		}
		if state != "" {
			h.BreakerState = state
			h.BreakerReason = reason
		}
		if manualPaused != nil {
			h.ManualPaused = *manualPaused
		}
		if clearID != "" && h.PendingSettlement != nil {
			if clearID == "*" || h.PendingSettlement.CycleID == clearID {
				h.PendingSettlement = nil
			}
		}
		cp := copyHostTelemetry(h)
		entry.Telemetry = &cp
		cur.Hosts[key] = entry
		return nil
	})
	return err
}
