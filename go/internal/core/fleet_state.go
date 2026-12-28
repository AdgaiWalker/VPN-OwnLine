package core

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const FleetStateSchemaVersion = 1

func FleetStatePath(dataDir string) string {
	return filepath.Join(dataDir, "fleet_state.json")
}

// FleetStateHost holds the consolidated per-host billing rule and live telemetry.
type FleetStateHost struct {
	Billing   *HostBillingRule `json:"billing,omitempty"`
	Telemetry *HostTelemetry   `json:"telemetry,omitempty"`
}

// FleetQuotaState mirrors legacy quota_state.json inside fleet_state.json.
type FleetQuotaState struct {
	Stopped []string          `json:"stopped_ips"`
	Pending string            `json:"pending,omitempty"`
	Reasons map[string]string `json:"reasons,omitempty"`
}

// FleetStateMigrationMeta records one-time legacy import provenance.
type FleetStateMigrationMeta struct {
	SchemaVersion int               `json:"schema_version"`
	MigratedAt    string            `json:"migrated_at,omitempty"`
	Sources       map[string]string `json:"sources,omitempty"`
}

// FleetStateDoc is the single atomic state document consolidating billing.json,
// telemetry.json, quota_state.json, usage.json, and traffic_history.json.
type FleetStateDoc struct {
	Version        int                       `json:"version"`
	Hosts          map[string]FleetStateHost `json:"hosts"`
	QuotaState     FleetQuotaState           `json:"quota_state"`
	CloudUsage     map[string]any            `json:"cloud_usage,omitempty"`
	TrafficHistory TrafficHistoryDoc         `json:"traffic_history,omitempty"`
	Migration      *FleetStateMigrationMeta  `json:"migration,omitempty"`
}

// HeartbeatTransactionOptions controls optional side effects inside
// FleetStateStore.ApplyHeartbeatTransaction.
type HeartbeatTransactionOptions struct {
	Now            time.Time
	EvalBreaker    bool
	SyncQuotaState bool
	RecordDaily    bool
}

// HeartbeatTransactionResult captures all outcomes of a single-transaction heartbeat.
type HeartbeatTransactionResult struct {
	Telemetry        HostTelemetry
	Deduped          bool
	ClosedCycle      *ClosedCycleSnapshot
	Eval             BillingStatus
	QuotaChanged     bool
	Recovered        bool
	PrevLastSeenAt   string
	PrevBootID       string
	PrevBreakerState string
	FirstSeen        bool
	Reconnected      bool
	RebootDetected   bool
}

// FleetStateStore manages fleet_state.json atomically (0600, flock + temp + fsync + rename).
type FleetStateStore struct {
	dataDir string
	path    string
}

func NewFleetStateStore(dataDir string) *FleetStateStore {
	return &FleetStateStore{
		dataDir: dataDir,
		path:    FleetStatePath(dataDir),
	}
}

func (s *FleetStateStore) DataDir() string            { return s.dataDir }
func (s *FleetStateStore) Path() string               { return s.path }
func (s *FleetStateStore) TransitionLockPath() string { return s.path + ".transition" }
func (s *FleetStateStore) HasFleetStateFile() bool    { return store.StatMeta(s.path).Exists }

func emptyFleetStateDoc() FleetStateDoc {
	return FleetStateDoc{
		Version: FleetStateSchemaVersion,
		Hosts:   map[string]FleetStateHost{},
		QuotaState: FleetQuotaState{
			Stopped: []string{},
		},
	}
}

func readLegacyJSONFile[T any](path string, fallback T) (T, bool, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fallback, false, nil
	}
	if err != nil {
		return fallback, true, err
	}
	parsed, derr := store.DecodeJSON(raw, fallback)
	if derr != nil {
		return fallback, true, fmt.Errorf("malformed legacy file %s: %w", filepath.Base(path), derr)
	}
	return parsed, true, nil
}

func copyBillingRule(r HostBillingRule) HostBillingRule {
	if len(r.Topups) > 0 {
		cp := make([]TopupRecord, len(r.Topups))
		copy(cp, r.Topups)
		r.Topups = cp
	}
	return r
}

func copyHostTelemetry(t HostTelemetry) HostTelemetry {
	if len(t.ClosedCycles) > 0 {
		cp := make([]ClosedCycleSnapshot, len(t.ClosedCycles))
		copy(cp, t.ClosedCycles)
		t.ClosedCycles = cp
	}
	if t.PendingSettlement != nil {
		ps := *t.PendingSettlement
		t.PendingSettlement = &ps
	}
	if t.CycleStartAt != nil {
		ts := *t.CycleStartAt
		t.CycleStartAt = &ts
	}
	if t.CycleEndAt != nil {
		ts := *t.CycleEndAt
		t.CycleEndAt = &ts
	}
	return t
}

func normalizeQuotaState(qs FleetQuotaState) FleetQuotaState {
	stopped := make([]string, 0, len(qs.Stopped))
	seen := make(map[string]struct{}, len(qs.Stopped))
	for _, raw := range qs.Stopped {
		trimmed := strings.TrimSpace(raw)
		k := billingHostKey(trimmed)
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		stopped = append(stopped, trimmed)
	}
	var reasons map[string]string
	if len(qs.Reasons) > 0 {
		reasons = make(map[string]string, len(qs.Reasons))
		for rawK, rawV := range qs.Reasons {
			tk := strings.TrimSpace(rawK)
			tv := strings.TrimSpace(rawV)
			if tk == "" || tv == "" {
				continue
			}
			reasons[tk] = tv
		}
		if len(reasons) == 0 {
			reasons = nil
		}
	}
	return FleetQuotaState{
		Stopped: stopped,
		Pending: strings.TrimSpace(qs.Pending),
		Reasons: reasons,
	}
}

func cloneQuotaStateForMutate(qs FleetQuotaState) FleetQuotaState {
	norm := normalizeQuotaState(qs)
	if norm.Reasons == nil {
		norm.Reasons = map[string]string{}
	}
	return norm
}

func quotaStatesEqual(a, b FleetQuotaState) bool {
	if a.Pending != b.Pending || len(a.Stopped) != len(b.Stopped) || len(a.Reasons) != len(b.Reasons) {
		return false
	}
	for i := range a.Stopped {
		if a.Stopped[i] != b.Stopped[i] {
			return false
		}
	}
	for k, v := range a.Reasons {
		if b.Reasons[k] != v {
			return false
		}
	}
	return true
}

func quotaStateHasHost(qs FleetQuotaState, host string) bool {
	key := billingHostKey(host)
	if key == "" {
		return false
	}
	for _, ip := range qs.Stopped {
		if billingHostKey(ip) == key {
			return true
		}
	}
	return false
}

func syncHostQuotaStateInDoc(qs *FleetQuotaState, host string, shouldPause bool, reason string) bool {
	host = strings.TrimSpace(host)
	key := billingHostKey(host)
	if key == "" {
		return false
	}
	if qs.Reasons == nil {
		qs.Reasons = map[string]string{}
	}
	var changed bool
	idx := -1
	for i, ip := range qs.Stopped {
		if billingHostKey(ip) == key {
			idx = i
			break
		}
	}
	if shouldPause {
		if idx < 0 {
			qs.Stopped = append(qs.Stopped, host)
			changed = true
		}
		if reason != "" {
			var existing string
			var foundExact bool
			for k, v := range qs.Reasons {
				if billingHostKey(k) == key {
					if k == host {
						existing = v
						foundExact = true
					} else {
						delete(qs.Reasons, k)
						changed = true
					}
				}
			}
			if !foundExact || existing != reason {
				qs.Reasons[host] = reason
				changed = true
			}
		}
	} else {
		if idx >= 0 {
			filtered := make([]string, 0, len(qs.Stopped))
			for _, ip := range qs.Stopped {
				if billingHostKey(ip) == key {
					changed = true
					continue
				}
				filtered = append(filtered, ip)
			}
			qs.Stopped = filtered
		}
		for k := range qs.Reasons {
			if billingHostKey(k) == key {
				delete(qs.Reasons, k)
				changed = true
			}
		}
	}
	if qs.Stopped == nil {
		qs.Stopped = []string{}
	}
	if len(qs.Reasons) == 0 {
		qs.Reasons = nil
	}
	return changed
}

func settleRuleClosedCycle(rule *HostBillingRule, cycleID string, closedCycleCost float64, now time.Time) bool {
	if rule == nil {
		return false
	}
	cycleID = strings.TrimSpace(cycleID)
	if cycleID != "" && rule.BalanceAnchor.SettledCycleID == cycleID {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	ts := now.UTC().Format(time.RFC3339)
	if rule.Mode == BillingModePrepaid && isFiniteNonNeg(closedCycleCost) {
		unsettled := closedCycleCost - rule.BalanceAnchor.CostAtAnchor
		rule.BalanceAnchor.Amount = round4(rule.BalanceAnchor.Amount - unsettled)
		rule.BalanceAnchor.CostAtAnchor = 0
		rule.BalanceAnchor.UpdatedAt = ts
	}
	if cycleID != "" {
		rule.BalanceAnchor.SettledCycleID = cycleID
	}
	rule.Calibration = TrafficCalibration{}
	rule.UpdatedAt = ts
	return true
}

func mergeFleetStateHost(dst, src FleetStateHost) FleetStateHost {
	if src.Billing != nil {
		if dst.Billing == nil || src.Billing.UpdatedAt >= dst.Billing.UpdatedAt {
			b := copyBillingRule(*src.Billing)
			dst.Billing = &b
		}
	}
	if src.Telemetry != nil {
		if dst.Telemetry == nil || src.Telemetry.LastSeq > dst.Telemetry.LastSeq ||
			(src.Telemetry.LastSeq == dst.Telemetry.LastSeq && src.Telemetry.LastSeenAt >= dst.Telemetry.LastSeenAt) {
			t := copyHostTelemetry(*src.Telemetry)
			dst.Telemetry = &t
		}
	}
	return dst
}

func normalizeFleetState(doc *FleetStateDoc, now time.Time, validateRules bool, settlePending bool) error {
	if doc == nil {
		return errors.New("fleet_state document is nil")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	if doc.Version == 0 {
		doc.Version = FleetStateSchemaVersion
	}
	if doc.Version != FleetStateSchemaVersion {
		return fmt.Errorf("unsupported fleet_state version %d", doc.Version)
	}

	keys := make([]string, 0, len(doc.Hosts))
	for k := range doc.Hosts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	normHosts := make(map[string]FleetStateHost, len(doc.Hosts))
	for _, rawKey := range keys {
		entry := doc.Hosts[rawKey]
		k := billingHostKey(rawKey)
		if k == "" && entry.Telemetry != nil {
			k = billingHostKey(entry.Telemetry.Host)
		}
		if k == "" {
			continue
		}

		var outEntry FleetStateHost
		if entry.Billing != nil {
			rule := normalizeBillingRule(copyBillingRule(*entry.Billing))
			if validateRules {
				if err := ValidateBillingRule(rule); err != nil {
					return fmt.Errorf("host %s: %w", k, err)
				}
			}
			if len(rule.Topups) > MaxTopupHistory {
				rule.Topups = rule.Topups[len(rule.Topups)-MaxTopupHistory:]
			}
			outEntry.Billing = &rule
		}
		if entry.Telemetry != nil {
			tel := copyHostTelemetry(*entry.Telemetry)
			if strings.TrimSpace(tel.Host) == "" {
				tel.Host = strings.TrimSpace(rawKey)
			}
			if len(tel.ClosedCycles) > MaxClosedCycleSnapshots {
				tel.ClosedCycles = tel.ClosedCycles[len(tel.ClosedCycles)-MaxClosedCycleSnapshots:]
			}
			outEntry.Telemetry = &tel
		}

		if prev, dup := normHosts[k]; dup {
			normHosts[k] = mergeFleetStateHost(prev, outEntry)
		} else {
			normHosts[k] = outEntry
		}
	}
	doc.Hosts = normHosts
	doc.QuotaState = normalizeQuotaState(doc.QuotaState)

	if settlePending {
		settlePendingSettlementsInDoc(doc, now)
	}

	doc.TrafficHistory.prune(now)
	return nil
}

// NormalizeAndValidateFleetState validates and normalizes an incoming FleetStateDoc
// (for example during /api/restore) before persistence.
func NormalizeAndValidateFleetState(doc *FleetStateDoc, now time.Time) error {
	return normalizeFleetState(doc, now, true, true)
}

func settlePendingSettlementsInDoc(doc *FleetStateDoc, now time.Time) bool {
	if doc == nil || len(doc.Hosts) == 0 {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	settledAny := false
	for k, entry := range doc.Hosts {
		if entry.Telemetry == nil || entry.Telemetry.PendingSettlement == nil {
			continue
		}
		tel := copyHostTelemetry(*entry.Telemetry)
		ps := *tel.PendingSettlement
		host := strings.TrimSpace(tel.Host)
		if host == "" {
			host = k
		}
		if entry.Billing != nil {
			rule := normalizeBillingRule(copyBillingRule(*entry.Billing))
			settleRuleClosedCycle(&rule, ps.CycleID, ps.ClosedCycleCost, now)
			entry.Billing = &rule
			eval := EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, false, tel.ManualPaused)
			tel.BreakerState = eval.State
			tel.BreakerReason = eval.Reason
			syncHostQuotaStateInDoc(&doc.QuotaState, host, eval.ShouldPause, eval.Reason)
		}
		tel.PendingSettlement = nil
		entry.Telemetry = &tel
		doc.Hosts[k] = entry
		settledAny = true
	}
	return settledAny
}

func (s *FleetStateStore) migrateLegacyFromDisk(now time.Time) (FleetStateDoc, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	billingDoc, hasBilling, err := readLegacyJSONFile(filepath.Join(s.dataDir, "billing.json"), BillingDoc{Version: 1})
	if err != nil {
		return emptyFleetStateDoc(), false, err
	}
	telDoc, hasTel, err := readLegacyJSONFile(filepath.Join(s.dataDir, "telemetry.json"), TelemetryDoc{Version: 1})
	if err != nil {
		return emptyFleetStateDoc(), false, err
	}
	quotaDoc, hasQuota, err := readLegacyJSONFile(filepath.Join(s.dataDir, "quota_state.json"), FleetQuotaState{})
	if err != nil {
		return emptyFleetStateDoc(), false, err
	}
	usageDoc, hasUsage, err := readLegacyJSONFile(filepath.Join(s.dataDir, "usage.json"), map[string]any{})
	if err != nil {
		return emptyFleetStateDoc(), false, err
	}
	histDoc, hasHist, err := readLegacyJSONFile(filepath.Join(s.dataDir, "traffic_history.json"), TrafficHistoryDoc{})
	if err != nil {
		return emptyFleetStateDoc(), false, err
	}

	anyLegacy := hasBilling || hasTel || hasQuota || hasUsage || hasHist
	if !anyLegacy {
		return emptyFleetStateDoc(), false, nil
	}

	doc := emptyFleetStateDoc()
	sources := map[string]string{}

	if hasBilling {
		sources["billing"] = "billing.json"
		bKeys := make([]string, 0, len(billingDoc.Hosts))
		for rawK := range billingDoc.Hosts {
			bKeys = append(bKeys, rawK)
		}
		sort.Strings(bKeys)
		for _, rawK := range bKeys {
			rule := billingDoc.Hosts[rawK]
			k := billingHostKey(rawK)
			if k == "" {
				continue
			}
			norm := normalizeBillingRule(copyBillingRule(rule))
			doc.Hosts[k] = mergeFleetStateHost(doc.Hosts[k], FleetStateHost{Billing: &norm})
		}
	}
	if hasTel {
		sources["telemetry"] = "telemetry.json"
		tKeys := make([]string, 0, len(telDoc.Hosts))
		for rawK := range telDoc.Hosts {
			tKeys = append(tKeys, rawK)
		}
		sort.Strings(tKeys)
		for _, rawK := range tKeys {
			tel := telDoc.Hosts[rawK]
			k := billingHostKey(rawK)
			if k == "" {
				k = billingHostKey(tel.Host)
			}
			if k == "" {
				continue
			}
			cp := copyHostTelemetry(tel)
			if strings.TrimSpace(cp.Host) == "" {
				cp.Host = strings.TrimSpace(rawK)
			}
			doc.Hosts[k] = mergeFleetStateHost(doc.Hosts[k], FleetStateHost{Telemetry: &cp})
		}
	}
	if hasQuota {
		sources["quota_state"] = "quota_state.json"
		doc.QuotaState = normalizeQuotaState(quotaDoc)
	}
	if hasUsage {
		sources["usage"] = "usage.json"
		doc.CloudUsage = usageDoc
	}
	if hasHist {
		sources["traffic_history"] = "traffic_history.json"
		doc.TrafficHistory = histDoc
	}

	if err := normalizeFleetState(&doc, now, false, true); err != nil {
		return emptyFleetStateDoc(), false, err
	}
	doc.Migration = &FleetStateMigrationMeta{
		SchemaVersion: FleetStateSchemaVersion,
		MigratedAt:    now.Format(time.RFC3339),
		Sources:       sources,
	}
	return doc, true, nil
}

func (s *FleetStateStore) ensureMigratedAndLoad() (FleetStateDoc, error) {
	now := time.Now().UTC()
	out := emptyFleetStateDoc()
	err := store.WithFileLock(s.path, func(abs string) error {
		cur, exists, rerr := store.ReadJSONExistingLocked(abs, FleetStateDoc{})
		if rerr != nil {
			return rerr
		}
		if exists {
			if nerr := normalizeFleetState(&cur, now, false, false); nerr != nil {
				return nerr
			}
			out = cur
			return nil
		}
		migrated, anyLegacy, merr := s.migrateLegacyFromDisk(now)
		if merr != nil {
			return merr
		}
		if anyLegacy {
			if werr := store.WriteJSONLocked(abs, migrated); werr != nil {
				return werr
			}
		}
		out = migrated
		return nil
	})
	if err != nil {
		return emptyFleetStateDoc(), err
	}
	return out, nil
}

// EnsureMigrated idempotently imports any existing legacy state files into
// fleet_state.json without altering legacy files on disk.
func (s *FleetStateStore) EnsureMigrated() error {
	_, exists, err := store.LoadJSONExisting(s.path, FleetStateDoc{})
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	_, err = s.ensureMigratedAndLoad()
	return err
}

// LoadAll returns the fleet state using the lock-free rawCache fast path when
// fleet_state.json exists, or double-checked locking with auto-migration when absent.
func (s *FleetStateStore) LoadAll() (FleetStateDoc, error) {
	doc, exists, err := store.LoadJSONExisting(s.path, FleetStateDoc{})
	if err != nil {
		return emptyFleetStateDoc(), err
	}
	if exists {
		if nerr := normalizeFleetState(&doc, time.Now().UTC(), false, false); nerr != nil {
			return emptyFleetStateDoc(), nerr
		}
		return doc, nil
	}
	return s.ensureMigratedAndLoad()
}

// Update atomically reads (migrating legacy state if needed), mutates,
// normalizes, and persists fleet_state.json with 0600 permissions.
func (s *FleetStateStore) Update(fn func(*FleetStateDoc) error) (FleetStateDoc, error) {
	now := time.Now().UTC()
	out := emptyFleetStateDoc()
	err := store.WithFileLock(s.path, func(abs string) error {
		cur, exists, rerr := store.ReadJSONExistingLocked(abs, FleetStateDoc{})
		if rerr != nil {
			return rerr
		}
		if !exists {
			migrated, _, merr := s.migrateLegacyFromDisk(now)
			if merr != nil {
				return merr
			}
			cur = migrated
		} else if nerr := normalizeFleetState(&cur, now, false, false); nerr != nil {
			return nerr
		}
		if err := fn(&cur); err != nil {
			return err
		}
		if err := normalizeFleetState(&cur, now, false, false); err != nil {
			return err
		}
		if err := store.WriteJSONLocked(abs, cur); err != nil {
			return err
		}
		out = cur
		return nil
	})
	if err != nil {
		return emptyFleetStateDoc(), err
	}
	return out, nil
}

// ReplaceAll validates and atomically replaces fleet_state.json (used by /api/restore).
func (s *FleetStateStore) ReplaceAll(doc FleetStateDoc, now time.Time) (FleetStateDoc, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if err := NormalizeAndValidateFleetState(&doc, now); err != nil {
		return emptyFleetStateDoc(), err
	}
	err := store.WithFileLock(s.path, func(abs string) error {
		return store.WriteJSONLocked(abs, doc)
	})
	if err != nil {
		return emptyFleetStateDoc(), err
	}
	return doc, nil
}

func (s *FleetStateStore) GetQuotaState() (FleetQuotaState, error) {
	doc, err := s.LoadAll()
	if err != nil {
		return FleetQuotaState{Stopped: []string{}, Reasons: map[string]string{}}, err
	}
	return cloneQuotaStateForMutate(doc.QuotaState), nil
}

func (s *FleetStateStore) UpdateQuotaState(fn func(*FleetQuotaState) error) (FleetQuotaState, error) {
	now := time.Now().UTC()
	out := FleetQuotaState{Stopped: []string{}, Reasons: map[string]string{}}
	err := store.WithFileLock(s.path, func(abs string) error {
		cur, exists, rerr := store.ReadJSONExistingLocked(abs, FleetStateDoc{})
		if rerr != nil {
			return rerr
		}
		anyLegacy := false
		if !exists {
			var merr error
			cur, anyLegacy, merr = s.migrateLegacyFromDisk(now)
			if merr != nil {
				return merr
			}
		} else if nerr := normalizeFleetState(&cur, now, false, false); nerr != nil {
			return nerr
		}
		before := normalizeQuotaState(cur.QuotaState)
		next := cloneQuotaStateForMutate(before)
		if err := fn(&next); err != nil {
			return err
		}
		next = normalizeQuotaState(next)
		if exists && quotaStatesEqual(before, next) {
			out = cloneQuotaStateForMutate(next)
			return nil
		}
		if !exists && !anyLegacy && len(next.Stopped) == 0 && next.Pending == "" && len(next.Reasons) == 0 {
			out = cloneQuotaStateForMutate(next)
			return nil
		}
		cur.QuotaState = next
		if err := normalizeFleetState(&cur, now, false, false); err != nil {
			return err
		}
		if err := store.WriteJSONLocked(abs, cur); err != nil {
			return err
		}
		out = cloneQuotaStateForMutate(cur.QuotaState)
		return nil
	})
	return out, err
}

func (s *FleetStateStore) GetUsage() (map[string]any, error) {
	doc, err := s.LoadAll()
	if err != nil {
		return map[string]any{}, err
	}
	if doc.CloudUsage == nil {
		return map[string]any{}, nil
	}
	return doc.CloudUsage, nil
}

func (s *FleetStateStore) SetCloudUsage(usage map[string]any) error {
	_, err := s.Update(func(doc *FleetStateDoc) error {
		if len(usage) == 0 {
			doc.CloudUsage = nil
			return nil
		}
		cp := make(map[string]any, len(usage))
		for k, v := range usage {
			cp[k] = v
		}
		doc.CloudUsage = cp
		return nil
	})
	return err
}

func (s *FleetStateStore) UpdateCloudUsage(fn func(cur map[string]any) (map[string]any, error)) (map[string]any, error) {
	var out map[string]any
	_, err := s.Update(func(doc *FleetStateDoc) error {
		cur := doc.CloudUsage
		if cur == nil {
			cur = map[string]any{}
		}
		next, err := fn(cur)
		if err != nil {
			return err
		}
		if len(next) == 0 {
			doc.CloudUsage = nil
			out = map[string]any{}
		} else {
			doc.CloudUsage = next
			out = next
		}
		return nil
	})
	if err != nil {
		return map[string]any{}, err
	}
	return out, nil
}

func (s *FleetStateStore) DeleteHost(host string) error {
	key := billingHostKey(host)
	if key == "" {
		return nil
	}
	_, err := s.Update(func(doc *FleetStateDoc) error {
		delete(doc.Hosts, key)
		syncHostQuotaStateInDoc(&doc.QuotaState, host, false, "")
		return nil
	})
	return err
}

// ReplayPendingSettlements atomically settles any pending cycle rollovers in fleet_state.json.
func (s *FleetStateStore) ReplayPendingSettlements(now time.Time) (bool, error) {
	doc, err := s.LoadAll()
	if err != nil {
		return false, err
	}
	hasPending := false
	for _, entry := range doc.Hosts {
		if entry.Telemetry != nil && entry.Telemetry.PendingSettlement != nil {
			hasPending = true
			break
		}
	}
	if !hasPending {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var replayed bool
	_, err = s.Update(func(cur *FleetStateDoc) error {
		replayed = settlePendingSettlementsInDoc(cur, now)
		return nil
	})
	return replayed, err
}

// ApplyHeartbeatTransaction atomically applies heartbeat delta, cycle rollover,
// prepaid BalanceAnchor settlement, breaker evaluation, daily TrafficHistory
// recording, and QuotaState sync in a single fleet_state.json transaction.
func (s *FleetStateStore) ApplyHeartbeatTransaction(in HeartbeatApplyInput, opts HeartbeatTransactionOptions) (HeartbeatTransactionResult, error) {
	key := billingHostKey(in.Host)
	if key == "" {
		return HeartbeatTransactionResult{}, ErrInvalidAgentHost
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	rxDelta := max(in.RxDeltaBytes, 0)
	txDelta := max(in.TxDeltaBytes, 0)

	var res HeartbeatTransactionResult
	_, err := s.Update(func(doc *FleetStateDoc) error {
		entry := doc.Hosts[key]
		rule := DefaultBillingRule()
		if entry.Billing != nil {
			rule = normalizeBillingRule(copyBillingRule(*entry.Billing))
		}
		var prevTel HostTelemetry
		if entry.Telemetry != nil {
			prevTel = copyHostTelemetry(*entry.Telemetry)
		}

		inQuota := doc.QuotaState.Pending == "stop" || quotaStateHasHost(doc.QuotaState, in.Host)
		prevTripped := prevTel.BreakerState == "tripped" || prevTel.QuotaPaused || inQuota

		nextTel, deduped, closedCycle := applyHeartbeatState(prevTel, in, rule, now)

		ps := nextTel.PendingSettlement
		if ps == nil && closedCycle != nil {
			ps = &PendingCycleSettlement{
				CycleID:         closedCycle.CycleStartAt.UTC().Format(time.RFC3339),
				ClosedCycleCost: closedCycle.CycleCost,
			}
		}
		settled := false
		if ps != nil {
			if entry.Billing != nil {
				b := normalizeBillingRule(copyBillingRule(*entry.Billing))
				settleRuleClosedCycle(&b, ps.CycleID, ps.ClosedCycleCost, now)
				entry.Billing = &b
				rule = b
			}
			nextTel.PendingSettlement = nil
			settled = true
		}

		evalPrevTripped := prevTripped
		if settled {
			evalPrevTripped = false
		}
		eval := EvaluateBilling(rule, nextTel.CycleRxBytes, nextTel.CycleTxBytes, evalPrevTripped, nextTel.ManualPaused)
		if opts.EvalBreaker {
			nextTel.BreakerState = eval.State
			nextTel.BreakerReason = eval.Reason
		}

		entry.Telemetry = &nextTel
		doc.Hosts[key] = entry

		if opts.RecordDaily && !deduped && (rxDelta > 0 || txDelta > 0) {
			rebaselined := closedCycle != nil && nextTel.CycleRxBytes == 0 && nextTel.CycleTxBytes == 0
			if !rebaselined {
				var billedDelta int64
				var costDelta float64
				if closedCycle != nil {
					billedDelta = ComputeDirectionalBytes(eval.Direction, nextTel.CycleRxBytes, nextTel.CycleTxBytes)
					costDelta = eval.CycleCost
				} else {
					prevEval := EvaluateBilling(rule, prevTel.CycleRxBytes, prevTel.CycleTxBytes, false, false)
					billedDelta = max(0, eval.BilledBytes-prevEval.BilledBytes)
					costDelta = max(0, eval.CycleCost-prevEval.CycleCost)
				}
				applyTelemetryDaily(&doc.TrafficHistory, in.Host, rxDelta, txDelta, billedDelta, costDelta, eval.Currency, nextTel.Source, now)
			}
		}

		var quotaChanged bool
		if opts.SyncQuotaState {
			quotaChanged = syncHostQuotaStateInDoc(&doc.QuotaState, in.Host, eval.ShouldPause, eval.Reason)
		}

		res = HeartbeatTransactionResult{
			Telemetry:        nextTel,
			Deduped:          deduped,
			ClosedCycle:      closedCycle,
			Eval:             eval,
			QuotaChanged:     quotaChanged,
			Recovered:        !eval.ShouldPause && (quotaChanged || prevTripped),
			PrevLastSeenAt:   prevTel.LastSeenAt,
			PrevBootID:       prevTel.BootID,
			PrevBreakerState: prevTel.BreakerState,
			FirstSeen:        prevTel.LastSeenAt == "",
			Reconnected:      prevTel.LastSeenAt != "" && !prevTel.Online(now, DefaultAgentOfflineTTL),
			RebootDetected:   prevTel.BootID != "" && nextTel.BootID != "" && prevTel.BootID != nextTel.BootID,
		}
		return nil
	})
	return res, err
}

func (s *FleetStateStore) writeLegacySnapshot(doc FleetStateDoc) error {
	billingDoc := BillingDoc{Version: 1, Hosts: make(map[string]HostBillingRule)}
	telDoc := TelemetryDoc{Version: 1, Hosts: make(map[string]HostTelemetry)}
	for k, entry := range doc.Hosts {
		if entry.Billing != nil {
			billingDoc.Hosts[k] = copyBillingRule(*entry.Billing)
		}
		if entry.Telemetry != nil {
			telDoc.Hosts[k] = copyHostTelemetry(*entry.Telemetry)
		}
	}
	if err := store.DumpJSON(filepath.Join(s.dataDir, "billing.json"), billingDoc); err != nil {
		return err
	}
	if err := store.DumpJSON(filepath.Join(s.dataDir, "telemetry.json"), telDoc); err != nil {
		return err
	}
	qs := normalizeQuotaState(doc.QuotaState)
	if err := store.DumpJSON(filepath.Join(s.dataDir, "quota_state.json"), qs); err != nil {
		return err
	}
	if err := store.DumpJSON(filepath.Join(s.dataDir, "traffic_history.json"), doc.TrafficHistory); err != nil {
		return err
	}
	usagePath := filepath.Join(s.dataDir, "usage.json")
	if len(doc.CloudUsage) > 0 {
		if err := store.DumpJSON(usagePath, doc.CloudUsage); err != nil {
			return err
		}
	} else {
		if err := os.Remove(usagePath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// ExportLegacyFiles materializes the 5 legacy state files atomically (0600) for
// rollback compatibility. When archiveFleetState is true, fleet_state.json is
// atomically renamed to fleet_state.json.rollback-<UTC-timestamp>.
func (s *FleetStateStore) ExportLegacyFiles(archiveFleetState bool) error {
	return store.WithFileLock(s.TransitionLockPath(), func(string) error {
		doc, err := s.LoadAll()
		if err != nil {
			return err
		}
		if err := s.writeLegacySnapshot(doc); err != nil {
			return err
		}
		if !archiveFleetState {
			return nil
		}
		var (
			archived bool
			latest   FleetStateDoc
		)
		if err := store.WithFileLock(s.path, func(abs string) error {
			cur, exists, rerr := store.ReadJSONExistingLocked(abs, FleetStateDoc{})
			if rerr != nil {
				return rerr
			}
			if !exists {
				return nil
			}
			if nerr := normalizeFleetState(&cur, time.Now().UTC(), false, false); nerr != nil {
				return nerr
			}
			latest = cur
			archived = true
			archivePath := fmt.Sprintf("%s.rollback-%s", abs, time.Now().UTC().Format("20060102T150405Z"))
			if _, serr := os.Stat(archivePath); serr == nil {
				archivePath = fmt.Sprintf("%s.rollback-%s", abs, time.Now().UTC().Format("20060102T150405.000000000Z"))
			}
			return store.RenameFileLocked(abs, archivePath)
		}); err != nil {
			return err
		}
		if archived {
			return s.writeLegacySnapshot(latest)
		}
		return nil
	})
}

func isFiniteCostDelta(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}
