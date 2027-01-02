package core

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func cloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneAnyValue(v)
	}
	return dst
}

func cloneAnyValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneAnyMap(tv)
	case []any:
		cp := make([]any, len(tv))
		for i := range tv {
			cp[i] = cloneAnyValue(tv[i])
		}
		return cp
	default:
		return v
	}
}

func cloneTrafficHistory(src TrafficHistoryDoc) TrafficHistoryDoc {
	var out TrafficHistoryDoc
	if src.Days != nil {
		out.Days = make(map[string]float64, len(src.Days))
		for k, v := range src.Days {
			out.Days[k] = v
		}
	}
	if src.Hosts != nil {
		out.Hosts = make(map[string]map[string]BillingSample, len(src.Hosts))
		for d, hosts := range src.Hosts {
			inner := make(map[string]BillingSample, len(hosts))
			for h, s := range hosts {
				inner[h] = s
			}
			out.Hosts[d] = inner
		}
	}
	if src.Partial != nil {
		out.Partial = make(map[string]bool, len(src.Partial))
		for k, v := range src.Partial {
			out.Partial[k] = v
		}
	}
	return out
}

func cloneFleetStateDoc(src FleetStateDoc) FleetStateDoc {
	out := FleetStateDoc{
		Version:        src.Version,
		Hosts:          make(map[string]FleetStateHost, len(src.Hosts)),
		QuotaState:     normalizeQuotaState(src.QuotaState),
		CloudUsage:     cloneAnyMap(src.CloudUsage),
		TrafficHistory: cloneTrafficHistory(src.TrafficHistory),
	}
	for k, entry := range src.Hosts {
		var cp FleetStateHost
		if entry.Billing != nil {
			b := copyBillingRule(*entry.Billing)
			cp.Billing = &b
		}
		if entry.Telemetry != nil {
			t := copyHostTelemetry(*entry.Telemetry)
			cp.Telemetry = &t
		}
		out.Hosts[k] = cp
	}
	if src.Migration != nil {
		m := fleetStateMigrationMeta{
			SchemaVersion: src.Migration.SchemaVersion,
			MigratedAt:    src.Migration.MigratedAt,
		}
		if src.Migration.Sources != nil {
			m.Sources = make(map[string]string, len(src.Migration.Sources))
			for k, v := range src.Migration.Sources {
				m.Sources[k] = v
			}
		}
		out.Migration = &m
	}
	return out
}

const fleetStateSchemaVersion = 1

func fleetStatePath(dataDir string) string {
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

// fleetStateMigrationMeta records one-time legacy import provenance.
type fleetStateMigrationMeta struct {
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
	Migration      *fleetStateMigrationMeta  `json:"migration,omitempty"`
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
	ClosedCycle      *closedCycleSnapshot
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
	dataDir    string
	path       string
	cacheMu    sync.RWMutex
	cacheValid bool
	cacheEpoch uint64
	cacheMeta  store.FileMeta
	cacheDoc   FleetStateDoc
}

func (s *FleetStateStore) storeFleetCache(meta store.FileMeta, doc FleetStateDoc) {
	if !store.RawCacheSupported() {
		return
	}
	if !meta.Exists {
		s.invalidateFleetCache()
		return
	}
	epoch := store.PathEpoch(s.path)
	cp := cloneFleetStateDoc(doc)
	s.cacheMu.Lock()
	s.cacheValid = true
	s.cacheEpoch = epoch
	s.cacheMeta = meta
	s.cacheDoc = cp
	s.cacheMu.Unlock()
}

func (s *FleetStateStore) loadFleetCache() (FleetStateDoc, bool) {
	if !store.RawCacheSupported() {
		return emptyFleetStateDoc(), false
	}
	meta := store.StatMeta(s.path)
	if !meta.Exists {
		s.invalidateFleetCache()
		return emptyFleetStateDoc(), false
	}
	epoch := store.PathEpoch(s.path)
	s.cacheMu.RLock()
	valid := s.cacheValid && s.cacheEpoch == epoch && s.cacheMeta == meta
	var cp FleetStateDoc
	if valid {
		cp = cloneFleetStateDoc(s.cacheDoc)
	}
	s.cacheMu.RUnlock()
	if !valid {
		return emptyFleetStateDoc(), false
	}
	return cp, true
}

func (s *FleetStateStore) invalidateFleetCache() {
	s.cacheMu.Lock()
	s.cacheValid = false
	s.cacheEpoch = 0
	s.cacheMeta = store.FileMeta{}
	s.cacheDoc = FleetStateDoc{}
	s.cacheMu.Unlock()
}

func NewFleetStateStore(dataDir string) *FleetStateStore {
	return &FleetStateStore{
		dataDir: dataDir,
		path:    fleetStatePath(dataDir),
	}
}

func (s *FleetStateStore) dataDirPath() string        { return s.dataDir }
func (s *FleetStateStore) Path() string               { return s.path }
func (s *FleetStateStore) TransitionLockPath() string { return s.path + ".transition" }
func (s *FleetStateStore) HasFleetStateFile() bool    { return store.StatMeta(s.path).Exists }

func emptyFleetStateDoc() FleetStateDoc {
	return FleetStateDoc{
		Version: fleetStateSchemaVersion,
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
		cp := make([]topupRecord, len(r.Topups))
		copy(cp, r.Topups)
		r.Topups = cp
	}
	return r
}

func copyHostTelemetry(t HostTelemetry) HostTelemetry {
	if len(t.ClosedCycles) > 0 {
		cp := make([]closedCycleSnapshot, len(t.ClosedCycles))
		copy(cp, t.ClosedCycles)
		t.ClosedCycles = cp
	}
	if len(t.Capabilities) > 0 {
		cp := make([]string, len(t.Capabilities))
		copy(cp, t.Capabilities)
		t.Capabilities = cp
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

// SyncHostQuotaState atomically adds or removes host in a FleetQuotaState struct.
func SyncHostQuotaState(qs *FleetQuotaState, host string, shouldPause bool, reason string) bool {
	return syncHostQuotaStateInDoc(qs, host, shouldPause, reason)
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
	rule.Calibration = trafficCalibration{}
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
		doc.Version = fleetStateSchemaVersion
	}
	if doc.Version != fleetStateSchemaVersion {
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
				if err := validateBillingRule(rule); err != nil {
					return fmt.Errorf("host %s: %w", k, err)
				}
			}
			if len(rule.Topups) > maxTopupHistory {
				rule.Topups = rule.Topups[len(rule.Topups)-maxTopupHistory:]
			}
			outEntry.Billing = &rule
		}
		if entry.Telemetry != nil {
			tel := copyHostTelemetry(*entry.Telemetry)
			if strings.TrimSpace(tel.Host) == "" {
				tel.Host = strings.TrimSpace(rawKey)
			}
			if len(tel.ClosedCycles) > maxClosedCycleSnapshots {
				tel.ClosedCycles = tel.ClosedCycles[len(tel.ClosedCycles)-maxClosedCycleSnapshots:]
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
	doc.Migration = &fleetStateMigrationMeta{
		SchemaVersion: fleetStateSchemaVersion,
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
			meta, werr := store.WriteJSONLockedWithMeta(abs, migrated)
			if werr != nil {
				return werr
			}
			if meta.Exists {
				s.storeFleetCache(meta, migrated)
			} else {
				s.invalidateFleetCache()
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

// ensureMigrated idempotently imports any existing legacy state files into
// fleet_state.json without altering legacy files on disk.
func (s *FleetStateStore) ensureMigrated() error {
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

// LoadAll returns the fleet state using a StatMeta-validated decoded snapshot cache
// when fleet_state.json exists, or double-checked locking with auto-migration when absent.
func (s *FleetStateStore) LoadAll() (FleetStateDoc, error) {
	if cached, hit := s.loadFleetCache(); hit {
		return cached, nil
	}
	doc, meta, exists, err := store.LoadJSONExistingWithMeta(s.path, FleetStateDoc{})
	if err != nil {
		return emptyFleetStateDoc(), err
	}
	if exists {
		if nerr := normalizeFleetState(&doc, time.Now().UTC(), false, false); nerr != nil {
			return emptyFleetStateDoc(), nerr
		}
		if meta.Exists && store.StatMeta(s.path) == meta {
			s.storeFleetCache(meta, doc)
		}
		return doc, nil
	}
	s.invalidateFleetCache()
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
		meta, werr := store.WriteJSONLockedWithMeta(abs, cur)
		if werr != nil {
			return werr
		}
		if meta.Exists {
			s.storeFleetCache(meta, cur)
		} else {
			s.invalidateFleetCache()
		}
		out = cloneFleetStateDoc(cur)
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
		meta, werr := store.WriteJSONLockedWithMeta(abs, doc)
		if werr != nil {
			return werr
		}
		if meta.Exists {
			s.storeFleetCache(meta, doc)
		} else {
			s.invalidateFleetCache()
		}
		return nil
	})
	if err != nil {
		return emptyFleetStateDoc(), err
	}
	return cloneFleetStateDoc(doc), nil
}

// GetBillingHost returns the normalized billing rule for one host directly from
// fleet_state.json without going through a wrapper store.
func (s *FleetStateStore) GetBillingHost(host string) (HostBillingRule, bool, error) {
	key := billingHostKey(host)
	if key == "" {
		return DefaultBillingRule(), false, nil
	}
	doc, err := s.LoadAll()
	if err != nil {
		return DefaultBillingRule(), false, err
	}
	entry, ok := doc.Hosts[key]
	if !ok || entry.Billing == nil {
		return DefaultBillingRule(), false, nil
	}
	return normalizeBillingRule(copyBillingRule(*entry.Billing)), true, nil
}

// GetTelemetryHost returns the telemetry snapshot for one host directly from
// fleet_state.json without going through a wrapper store.
func (s *FleetStateStore) GetTelemetryHost(host string) (HostTelemetry, bool, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostTelemetry{}, false, nil
	}
	doc, err := s.LoadAll()
	if err != nil {
		return HostTelemetry{}, false, err
	}
	entry, ok := doc.Hosts[key]
	if !ok || entry.Telemetry == nil {
		return HostTelemetry{}, false, nil
	}
	return copyHostTelemetry(*entry.Telemetry), true, nil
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
		meta, werr := store.WriteJSONLockedWithMeta(abs, cur)
		if werr != nil {
			return werr
		}
		if meta.Exists {
			s.storeFleetCache(meta, cur)
		} else {
			s.invalidateFleetCache()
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

func (s *FleetStateStore) updateCloudUsage(fn func(cur map[string]any) (map[string]any, error)) (map[string]any, error) {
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
		return HeartbeatTransactionResult{}, errInvalidAgentHost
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
			s.invalidateFleetCache()
			return s.writeLegacySnapshot(latest)
		}
		return nil
	})
}

func settleHostPendingIfPresent(doc *FleetStateDoc, key string, now time.Time) bool {
	entry, ok := doc.Hosts[key]
	if !ok || entry.Telemetry == nil || entry.Telemetry.PendingSettlement == nil {
		return false
	}
	tel := copyHostTelemetry(*entry.Telemetry)
	ps := *tel.PendingSettlement
	if entry.Billing != nil {
		rule := normalizeBillingRule(copyBillingRule(*entry.Billing))
		settleRuleClosedCycle(&rule, ps.CycleID, ps.ClosedCycleCost, now)
		entry.Billing = &rule
	}
	tel.PendingSettlement = nil
	entry.Telemetry = &tel
	doc.Hosts[key] = entry
	return true
}

func evalAndSyncEntry(doc *FleetStateDoc, key, host string, entry FleetStateHost, resetHysteresis bool) (HostBillingRule, BillingStatus, bool) {
	rule := DefaultBillingRule()
	if entry.Billing != nil {
		rule = normalizeBillingRule(copyBillingRule(*entry.Billing))
	}
	var tel HostTelemetry
	if entry.Telemetry != nil {
		tel = copyHostTelemetry(*entry.Telemetry)
	} else {
		tel.Host = strings.TrimSpace(host)
	}
	prevTripped := false
	if !resetHysteresis {
		prevTripped = tel.BreakerState == "tripped" || tel.QuotaPaused
	}
	eval := EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
	tel.BreakerState = eval.State
	tel.BreakerReason = eval.Reason
	entry.Telemetry = &tel
	doc.Hosts[key] = entry
	quotaChanged := syncHostQuotaStateInDoc(&doc.QuotaState, host, eval.ShouldPause, eval.Reason)
	return rule, eval, quotaChanged
}

// UpsertBillingRuleTransaction atomically settles any pending rollover, applies
// optional cloud-usage auto-anchoring, preserves calibration/topups/SettledCycleID,
// re-anchors prepaid spend on rate/direction change against locked telemetry,
// evaluates the breaker, and syncs quota_state in a single fsync.
func (s *FleetStateStore) UpsertBillingRuleTransaction(host string, rule HostBillingRule, autoAnchorFromUsage bool, now time.Time) (HostBillingRule, BillingStatus, bool, error) {
	host = strings.TrimSpace(host)
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, BillingStatus{}, false, ErrBillingHostMissing
	}
	norm := normalizeBillingRule(copyBillingRule(rule))
	if err := validateBillingRule(norm); err != nil {
		return HostBillingRule{}, BillingStatus{}, false, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var (
		saved        HostBillingRule
		eval         BillingStatus
		quotaChanged bool
	)
	_, err := s.Update(func(doc *FleetStateDoc) error {
		settled := settleHostPendingIfPresent(doc, key, now)
		entry := doc.Hosts[key]
		ts := now.UTC().Format(time.RFC3339)
		var cycleRx, cycleTx int64
		if entry.Telemetry != nil {
			cycleRx = entry.Telemetry.CycleRxBytes
			cycleTx = entry.Telemetry.CycleTxBytes
		}
		if entry.Billing == nil && autoAnchorFromUsage && norm.Calibration == (trafficCalibration{}) && doc.CloudUsage != nil {
			row, ok := doc.CloudUsage[host].(map[string]any)
			if !ok {
				if r, ok2 := doc.CloudUsage[key].(map[string]any); ok2 {
					row = r
				}
			}
			if row != nil {
				uVal, uOK := row["used"].(float64)
				tVal, tOK := row["total"].(float64)
				if uOK && tOK &&
					!math.IsNaN(uVal) && !math.IsInf(uVal, 0) && uVal > 0 &&
					!math.IsNaN(tVal) && !math.IsInf(tVal, 0) && tVal > 0 {
					norm.Calibration = autoAnchorCalibrationFromUsage(norm, cycleRx, cycleTx, uVal, now)
				}
			}
		}
		cp := copyBillingRule(applyBillingRuleUpsert(entry.Billing, norm, cycleRx, cycleTx, ts))
		entry.Billing = &cp
		doc.Hosts[key] = entry
		saved = copyBillingRule(cp)
		_, eval, quotaChanged = evalAndSyncEntry(doc, key, host, entry, settled)
		return nil
	})
	if err != nil {
		return HostBillingRule{}, BillingStatus{}, false, err
	}
	return saved, eval, quotaChanged, nil
}

// CalibrateBillingTransaction atomically calibrates traffic offsets and/or prepaid
// balance against locked telemetry (preserving SettledCycleID), evaluates the
// breaker, and syncs quota_state in a single fsync.
func (s *FleetStateStore) CalibrateBillingTransaction(host string, targetRx, targetTx, targetTotal *int64, actualBalance *float64, note string, now time.Time) (HostBillingRule, BillingStatus, bool, error) {
	host = strings.TrimSpace(host)
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, BillingStatus{}, false, ErrBillingHostMissing
	}
	hasTraffic := targetRx != nil || targetTx != nil || targetTotal != nil
	hasBalance := actualBalance != nil
	if !hasTraffic && !hasBalance {
		return HostBillingRule{}, BillingStatus{}, false, fmt.Errorf("%w: calibration target required", ErrInvalidBillingRule)
	}
	if (targetRx != nil && *targetRx < 0) || (targetTx != nil && *targetTx < 0) || (targetTotal != nil && *targetTotal < 0) {
		return HostBillingRule{}, BillingStatus{}, false, fmt.Errorf("%w: calibration targets must be non-negative", ErrInvalidBillingRule)
	}
	if hasBalance && !isFinite(*actualBalance) {
		return HostBillingRule{}, BillingStatus{}, false, fmt.Errorf("%w: invalid balance calibration values", ErrInvalidBillingRule)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var (
		saved        HostBillingRule
		eval         BillingStatus
		quotaChanged bool
	)
	_, err := s.Update(func(doc *FleetStateDoc) error {
		settled := settleHostPendingIfPresent(doc, key, now)
		entry := doc.Hosts[key]
		var cycleRx, cycleTx int64
		if entry.Telemetry != nil {
			cycleRx = entry.Telemetry.CycleRxBytes
			cycleTx = entry.Telemetry.CycleTxBytes
		}
		var rule HostBillingRule
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
			rule = DefaultBillingRule()
			if hasBalance && !hasTraffic {
				rule.Mode = BillingModePrepaid
			}
		}
		ts := now.UTC().Format(time.RFC3339)
		if hasTraffic {
			applyTrafficCalibration(&rule, targetRx, targetTx, targetTotal, cycleRx, cycleTx, note, ts)
		}
		if hasBalance {
			curEval := EvaluateBilling(rule, cycleRx, cycleTx, false, false)
			applyBalanceCalibration(&rule, *actualBalance, curEval.CycleCost, note, ts)
		}
		cp := copyBillingRule(rule)
		entry.Billing = &cp
		doc.Hosts[key] = entry
		saved = copyBillingRule(cp)
		_, eval, quotaChanged = evalAndSyncEntry(doc, key, host, entry, settled)
		return nil
	})
	if err != nil {
		return HostBillingRule{}, BillingStatus{}, false, err
	}
	return saved, eval, quotaChanged, nil
}

// TopupBillingTransaction atomically settles any pending rollover, re-anchors the
// prepaid balance against locked telemetry before crediting amount, appends the
// topup record, evaluates the breaker, and syncs quota_state in a single fsync.
func (s *FleetStateStore) TopupBillingTransaction(host string, amount float64, note string, now time.Time) (HostBillingRule, BillingStatus, bool, error) {
	host = strings.TrimSpace(host)
	key := billingHostKey(host)
	if key == "" {
		return HostBillingRule{}, BillingStatus{}, false, ErrBillingHostMissing
	}
	if !isFinite(amount) || amount <= 0 {
		return HostBillingRule{}, BillingStatus{}, false, fmt.Errorf("%w: topup amount must be > 0", ErrInvalidBillingRule)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var (
		saved        HostBillingRule
		eval         BillingStatus
		quotaChanged bool
	)
	_, err := s.Update(func(doc *FleetStateDoc) error {
		settled := settleHostPendingIfPresent(doc, key, now)
		entry := doc.Hosts[key]
		var cycleRx, cycleTx int64
		if entry.Telemetry != nil {
			cycleRx = entry.Telemetry.CycleRxBytes
			cycleTx = entry.Telemetry.CycleTxBytes
		}
		var rule HostBillingRule
		if entry.Billing != nil {
			rule = copyBillingRule(*entry.Billing)
		} else {
			rule = DefaultBillingRule()
			rule.Mode = BillingModePrepaid
		}
		curEval := EvaluateBilling(rule, cycleRx, cycleTx, false, false)
		ts := now.UTC().Format(time.RFC3339)
		applyTopupAnchored(&rule, amount, curEval.CycleCost, note, ts)
		cp := copyBillingRule(rule)
		entry.Billing = &cp
		doc.Hosts[key] = entry
		saved = copyBillingRule(cp)
		_, eval, quotaChanged = evalAndSyncEntry(doc, key, host, entry, settled)
		return nil
	})
	if err != nil {
		return HostBillingRule{}, BillingStatus{}, false, err
	}
	return saved, eval, quotaChanged, nil
}

func isFiniteCostDelta(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}
