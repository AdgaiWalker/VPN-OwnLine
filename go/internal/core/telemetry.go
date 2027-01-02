package core

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const (
	MaxClosedCycleSnapshots = 24
	DefaultAgentOfflineTTL  = 5 * time.Minute
	DefaultAgentTokenGrace  = 15 * time.Minute
)

var ErrInvalidAgentHost = errors.New("invalid agent host")

// AgentTokenRecord stores ONLY the SHA-256 digest of a node agent bearer token.
// Plaintext tokens are returned once on registration and never persisted on master.
type AgentTokenRecord struct {
	Host            string `json:"host"`
	TokenSHA256     string `json:"token_sha256"`
	PrevTokenSHA256 string `json:"prev_token_sha256,omitempty"`
	PrevExpiresAt   string `json:"prev_expires_at,omitempty"`
	CreatedAt       string `json:"created_at"`
	LastUsedAt      string `json:"last_used_at,omitempty"`
}

type AgentTokenDoc struct {
	Version int                         `json:"version"`
	Hosts   map[string]AgentTokenRecord `json:"hosts"`
}

// AgentTokenStore manages per-host agent credentials in agent_tokens.json (0600),
// strictly isolated from nodes.json, /api/bootstrap, and /api/backup.
type AgentTokenStore struct {
	path string
}

func NewAgentTokenStore(dataDir string) *AgentTokenStore {
	return &AgentTokenStore{path: filepath.Join(dataDir, "agent_tokens.json")}
}

func (s *AgentTokenStore) Path() string { return s.path }

func (s *AgentTokenStore) LoadAll() (AgentTokenDoc, error) {
	doc, err := store.LoadJSON(s.path, AgentTokenDoc{Version: 1, Hosts: map[string]AgentTokenRecord{}})
	if err != nil {
		return AgentTokenDoc{Version: 1, Hosts: map[string]AgentTokenRecord{}}, err
	}
	if doc.Hosts == nil {
		doc.Hosts = map[string]AgentTokenRecord{}
	}
	if doc.Version == 0 {
		doc.Version = 1
	}
	return doc, nil
}

func hashAgentToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// Issue generates a fresh 256-bit random token for host, persists its SHA-256 hash
// while keeping the previous digest valid for DefaultAgentTokenGrace, and returns
// the plaintext token once.
func (s *AgentTokenStore) Issue(host string, now time.Time) (string, error) {
	key := billingHostKey(host)
	if key == "" {
		return "", ErrInvalidAgentHost
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	plain := hex.EncodeToString(buf)
	digest := hashAgentToken(plain)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowUTC := now.UTC()
	_, err := store.UpdateJSON(s.path, AgentTokenDoc{Version: 1, Hosts: map[string]AgentTokenRecord{}}, func(cur AgentTokenDoc) (AgentTokenDoc, error) {
		if cur.Hosts == nil {
			cur.Hosts = map[string]AgentTokenRecord{}
		}
		rec := AgentTokenRecord{
			Host:        strings.TrimSpace(host),
			TokenSHA256: digest,
			CreatedAt:   nowUTC.Format(time.RFC3339),
		}
		if prev, exists := cur.Hosts[key]; exists && prev.TokenSHA256 != "" {
			rec.PrevTokenSHA256 = prev.TokenSHA256
			rec.PrevExpiresAt = nowUTC.Add(DefaultAgentTokenGrace).Format(time.RFC3339)
		}
		cur.Version = 1
		cur.Hosts[key] = rec
		return cur, nil
	})
	if err != nil {
		return "", err
	}
	return plain, nil
}

// Verify checks plainToken against the registered hash (and previous hash during
// its grace window) strictly bound to host.
func (s *AgentTokenStore) Verify(host, plainToken string) (bool, error) {
	key := billingHostKey(host)
	plainToken = strings.TrimSpace(plainToken)
	if key == "" || len(plainToken) < 32 {
		return false, nil
	}
	doc, err := s.LoadAll()
	if err != nil {
		return false, err
	}
	rec, ok := doc.Hosts[key]
	if !ok || rec.TokenSHA256 == "" {
		return false, nil
	}
	got := hashAgentToken(plainToken)
	if subtle.ConstantTimeCompare([]byte(got), []byte(rec.TokenSHA256)) == 1 {
		return true, nil
	}
	if rec.PrevTokenSHA256 != "" && rec.PrevExpiresAt != "" {
		if exp, perr := time.Parse(time.RFC3339, rec.PrevExpiresAt); perr == nil && !time.Now().UTC().After(exp) {
			return subtle.ConstantTimeCompare([]byte(got), []byte(rec.PrevTokenSHA256)) == 1, nil
		}
	}
	return false, nil
}

func (s *AgentTokenStore) HasToken(host string) bool {
	key := billingHostKey(host)
	if key == "" {
		return false
	}
	doc, err := s.LoadAll()
	if err != nil {
		return false
	}
	rec, ok := doc.Hosts[key]
	return ok && rec.TokenSHA256 != ""
}

func (s *AgentTokenStore) Revoke(host string) error {
	key := billingHostKey(host)
	if key == "" {
		return nil
	}
	_, err := store.UpdateJSON(s.path, AgentTokenDoc{Version: 1, Hosts: map[string]AgentTokenRecord{}}, func(cur AgentTokenDoc) (AgentTokenDoc, error) {
		delete(cur.Hosts, key)
		return cur, nil
	})
	return err
}

// PendingCycleSettlement durably records an unsettled cycle rollover inside
// telemetry.json so a crash before billing.json settles can replay safely.
type PendingCycleSettlement struct {
	CycleID         string  `json:"cycle_id"`
	ClosedCycleCost float64 `json:"closed_cycle_cost"`
}

// HostTelemetry tracks live agent/local heartbeat state and current-cycle byte totals.
type HostTelemetry struct {
	Host                  string                  `json:"host"`
	Source                string                  `json:"source"` // agent | local_nic
	AgentVersion          string                  `json:"agent_version,omitempty"`
	LastSeenAt            string                  `json:"last_seen_at,omitempty"`
	BootID                string                  `json:"boot_id,omitempty"`
	UptimeSec             int64                   `json:"uptime_sec,omitempty"`
	SingBoxActive         bool                    `json:"singbox_active"`
	QuotaPaused           bool                    `json:"quota_paused"`
	ConfigSHA256          string                  `json:"config_sha256,omitempty"`
	AppliedTemplateSHA256 string                  `json:"applied_template_sha256,omitempty"`
	Capabilities          []string                `json:"capabilities,omitempty"`
	LastSeq               uint64                  `json:"last_seq"`
	CycleStartAt          *time.Time              `json:"cycle_start_at,omitempty"`
	CycleEndAt            *time.Time              `json:"cycle_end_at,omitempty"`
	CycleRxBytes          int64                   `json:"cycle_rx_bytes"`
	CycleTxBytes          int64                   `json:"cycle_tx_bytes"`
	BreakerState          string                  `json:"breaker_state,omitempty"`  // ok | warning | tripped
	BreakerReason         string                  `json:"breaker_reason,omitempty"` // package_limit | low_balance | budget_cap | manual_pause
	ManualPaused          bool                    `json:"manual_paused,omitempty"`
	PendingSettlement     *PendingCycleSettlement `json:"pending_settlement,omitempty"`
	ClosedCycles          []ClosedCycleSnapshot   `json:"closed_cycles,omitempty"`
}

func (h HostTelemetry) Online(now time.Time, ttl time.Duration) bool {
	if h.LastSeenAt == "" {
		return false
	}
	if ttl <= 0 {
		ttl = DefaultAgentOfflineTTL
	}
	t, err := time.Parse(time.RFC3339, h.LastSeenAt)
	if err != nil {
		return false
	}
	delta := now.Sub(t)
	return delta >= -2*time.Minute && delta <= ttl
}

type TelemetryDoc struct {
	Version int                      `json:"version"`
	Hosts   map[string]HostTelemetry `json:"hosts"`
}

// HeartbeatApplyInput is the validated increment reported by ownlined agent or master local sampler.
type HeartbeatApplyInput struct {
	Host                  string
	Source                string // agent | local_nic
	Seq                   uint64
	RxDeltaBytes          int64
	TxDeltaBytes          int64
	BootID                string
	UptimeSec             int64
	SingBoxActive         bool
	QuotaPaused           bool
	ConfigSHA256          string
	AppliedTemplateSHA256 string
	Capabilities          []string
	AgentVersion          string
}

type HeartbeatApplyResult struct {
	Telemetry   HostTelemetry
	Deduped     bool
	ClosedCycle *ClosedCycleSnapshot
}

// applyHeartbeatState applies one heartbeat or local NIC delta with seq idempotency,
// automatic cycle boundary rollover, timezone-change protection, and cross-cycle
// offline gap re-baselining without performing any I/O.
func applyHeartbeatState(h HostTelemetry, in HeartbeatApplyInput, normRule HostBillingRule, now time.Time) (HostTelemetry, bool, *ClosedCycleSnapshot) {
	rxDelta := max(in.RxDeltaBytes, 0)
	txDelta := max(in.TxDeltaBytes, 0)
	h.Host = strings.TrimSpace(in.Host)
	if in.Source != "" {
		h.Source = in.Source
	} else if h.Source == "" {
		h.Source = "agent"
	}

	// Idempotency guard: retries of an already-applied seq never double-count.
	if in.Seq > 0 && in.Seq <= h.LastSeq {
		h.LastSeenAt = now.Format(time.RFC3339)
		h.SingBoxActive = in.SingBoxActive
		h.QuotaPaused = in.QuotaPaused
		if in.AgentVersion != "" {
			h.AgentVersion = in.AgentVersion
		}
		if in.Source == "agent" && in.Seq == h.LastSeq {
			h.Capabilities = append([]string(nil), in.Capabilities...)
			h.ConfigSHA256 = in.ConfigSHA256
			h.AppliedTemplateSHA256 = in.AppliedTemplateSHA256
		}
		return h, true, nil
	}

	// Evaluate automatic cycle rollover before attributing new deltas.
	var closedCycle *ClosedCycleSnapshot
	rebaselined := false
	if normRule.Cycle.Mode == CycleModeMonthly || normRule.Cycle.Mode == CycleModeFixedDays {
		start, end, cerr := CycleBounds(normRule.Cycle, now)
		if cerr == nil && start != nil && end != nil {
			if h.CycleStartAt == nil {
				h.CycleStartAt, h.CycleEndAt = start, end
			} else if start.After(h.CycleStartAt.UTC()) {
				if h.CycleEndAt != nil && now.Before(h.CycleEndAt.UTC()) {
					// Pure timezone shift within the same active cycle: preserve counters.
					h.CycleStartAt, h.CycleEndAt = start, end
				} else {
					// Real cycle rollover: snapshot previous cycle and reset counters.
					closeAt := start.UTC()
					if h.CycleEndAt != nil && h.CycleEndAt.Before(closeAt) {
						closeAt = h.CycleEndAt.UTC()
					}
					effRx := EffectiveBytes(h.CycleRxBytes, normRule.Calibration.OffsetRxBytes)
					effTx := EffectiveBytes(h.CycleTxBytes, normRule.Calibration.OffsetTxBytes)
					billed := ComputeDirectionalBytes(normRule.Direction, effRx, effTx)
					closedCost := ComputePrepaidCycleCost(normRule, h.CycleRxBytes, h.CycleTxBytes)
					snap := ClosedCycleSnapshot{
						Host:          h.Host,
						CycleStartAt:  h.CycleStartAt.UTC(),
						CycleEndAt:    closeAt,
						AccumulatedRx: h.CycleRxBytes,
						AccumulatedTx: h.CycleTxBytes,
						OffsetRx:      normRule.Calibration.OffsetRxBytes,
						OffsetTx:      normRule.Calibration.OffsetTxBytes,
						EffectiveRx:   effRx,
						EffectiveTx:   effTx,
						BilledBytes:   billed,
						CycleCost:     closedCost,
						Currency:      normRule.Currency,
						CloseReason:   "auto_rollover",
					}
					closedCycle = &snap
					h.PendingSettlement = &PendingCycleSettlement{
						CycleID:         snap.CycleStartAt.UTC().Format(time.RFC3339),
						ClosedCycleCost: closedCost,
					}
					h.ClosedCycles = append(h.ClosedCycles, snap)
					if len(h.ClosedCycles) > MaxClosedCycleSnapshots {
						h.ClosedCycles = h.ClosedCycles[len(h.ClosedCycles)-MaxClosedCycleSnapshots:]
					}
					h.CycleRxBytes = 0
					h.CycleTxBytes = 0
					h.CycleStartAt, h.CycleEndAt = start, end

					if lastSeen, perr := time.Parse(time.RFC3339, h.LastSeenAt); perr != nil || now.Sub(lastSeen) > CrossCycleGapLimit {
						rebaselined = true
					}
				}
			} else if !start.Equal(h.CycleStartAt.UTC()) || h.CycleEndAt == nil || !end.Equal(h.CycleEndAt.UTC()) {
				h.CycleStartAt, h.CycleEndAt = start, end
			}
		}
	} else if h.CycleStartAt == nil {
		t := now
		h.CycleStartAt = &t
		h.CycleEndAt = nil
	}

	if !rebaselined {
		h.CycleRxBytes = SaturatingAdd(h.CycleRxBytes, rxDelta)
		h.CycleTxBytes = SaturatingAdd(h.CycleTxBytes, txDelta)
	}
	if in.Seq > h.LastSeq {
		h.LastSeq = in.Seq
	}
	h.LastSeenAt = now.Format(time.RFC3339)
	if in.BootID != "" {
		h.BootID = in.BootID
	}
	if in.UptimeSec > 0 {
		h.UptimeSec = in.UptimeSec
	}
	h.SingBoxActive = in.SingBoxActive
	h.QuotaPaused = in.QuotaPaused
	if in.Source == "agent" {
		h.Capabilities = append([]string(nil), in.Capabilities...)
		h.ConfigSHA256 = in.ConfigSHA256
		h.AppliedTemplateSHA256 = in.AppliedTemplateSHA256
	} else {
		if in.ConfigSHA256 != "" {
			h.ConfigSHA256 = in.ConfigSHA256
		}
		if in.AppliedTemplateSHA256 != "" {
			h.AppliedTemplateSHA256 = in.AppliedTemplateSHA256
		}
	}
	if in.AgentVersion != "" {
		h.AgentVersion = in.AgentVersion
	}
	return h, false, closedCycle
}

// TelemetryStore manages per-host traffic telemetry atomically in fleet_state.json (0600).
type TelemetryStore struct {
	fleet *FleetStateStore
}

func NewTelemetryStore(dataDir string) *TelemetryStore {
	return &TelemetryStore{fleet: NewFleetStateStore(dataDir)}
}

func (s *TelemetryStore) Path() string { return s.fleet.Path() }

func (s *TelemetryStore) LoadAll() (TelemetryDoc, error) {
	doc, err := s.fleet.LoadAll()
	if err != nil {
		return TelemetryDoc{Version: 1, Hosts: map[string]HostTelemetry{}}, err
	}
	hosts := make(map[string]HostTelemetry, len(doc.Hosts))
	for k, entry := range doc.Hosts {
		if entry.Telemetry == nil {
			continue
		}
		hosts[k] = copyHostTelemetry(*entry.Telemetry)
	}
	return TelemetryDoc{Version: 1, Hosts: hosts}, nil
}

func (s *TelemetryStore) GetHost(host string) (HostTelemetry, bool, error) {
	key := billingHostKey(host)
	if key == "" {
		return HostTelemetry{}, false, nil
	}
	doc, err := s.fleet.LoadAll()
	if err != nil {
		return HostTelemetry{}, false, err
	}
	entry, ok := doc.Hosts[key]
	if !ok || entry.Telemetry == nil {
		return HostTelemetry{}, false, nil
	}
	return copyHostTelemetry(*entry.Telemetry), true, nil
}

// ApplyHeartbeat ingests one heartbeat or local NIC delta with seq idempotency,
// automatic cycle boundary rollover, timezone-change protection, and cross-cycle
// offline gap re-baselining (adapted from komari trafficledger).
func (s *TelemetryStore) ApplyHeartbeat(in HeartbeatApplyInput, rule HostBillingRule, now time.Time) (HeartbeatApplyResult, error) {
	return s.ApplyHeartbeatWithBreaker(in, rule, now, nil)
}

// ApplyHeartbeatWithBreaker ingests one heartbeat and optionally evaluates and
// persists breaker state in the same atomic fleet_state.json write.
func (s *TelemetryStore) ApplyHeartbeatWithBreaker(
	in HeartbeatApplyInput,
	rule HostBillingRule,
	now time.Time,
	evalBreaker func(prevTripped bool, h HostTelemetry, closed *ClosedCycleSnapshot) (state, reason string, apply bool),
) (HeartbeatApplyResult, error) {
	key := billingHostKey(in.Host)
	if key == "" {
		return HeartbeatApplyResult{}, ErrInvalidAgentHost
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	normRule := normalizeBillingRule(rule)

	var out HeartbeatApplyResult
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
		out = HeartbeatApplyResult{
			Telemetry:   copyHostTelemetry(cp),
			Deduped:     deduped,
			ClosedCycle: closed,
		}
		return nil
	})
	return out, err
}

// CommitBreakerAndSettlement atomically updates breaker state/manual pause and
// clears PendingSettlement when clearPendingCycleID matches (or equals "*").
func (s *TelemetryStore) CommitBreakerAndSettlement(host, state, reason string, manualPaused *bool, clearPendingCycleID string) error {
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

func (s *TelemetryStore) SetBreakerState(host, state, reason string, manualPaused *bool) error {
	key := billingHostKey(host)
	if key == "" {
		return nil
	}
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry := cur.Hosts[key]
		var h HostTelemetry
		if entry.Telemetry != nil {
			h = copyHostTelemetry(*entry.Telemetry)
		}
		if h.Host == "" {
			h.Host = strings.TrimSpace(host)
		}
		h.BreakerState = state
		h.BreakerReason = reason
		if manualPaused != nil {
			h.ManualPaused = *manualPaused
		}
		cp := copyHostTelemetry(h)
		entry.Telemetry = &cp
		cur.Hosts[key] = entry
		return nil
	})
	return err
}

func (s *TelemetryStore) DeleteHost(host string) error {
	key := billingHostKey(host)
	if key == "" {
		return nil
	}
	_, err := s.fleet.Update(func(cur *FleetStateDoc) error {
		entry, ok := cur.Hosts[key]
		if !ok {
			return nil
		}
		entry.Telemetry = nil
		if entry.Billing == nil {
			delete(cur.Hosts, key)
		} else {
			cur.Hosts[key] = entry
		}
		return nil
	})
	return err
}
