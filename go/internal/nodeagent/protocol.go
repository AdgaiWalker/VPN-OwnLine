package nodeagent

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	DefaultHeartbeatIntervalSec = 60
	MinHeartbeatIntervalSec     = 15
	MaxHeartbeatIntervalSec     = 300

	ServiceStateRunning = "running"
	ServiceStatePaused  = "paused"

	CapabilityConfigPullV1       = "config_pull_v1"
	CapabilityAgentSelfUpdateV1  = "agent_self_update_v1"
	RealityPrivateKeyPlaceholder = "__OWNLINE_PRESERVE_REALITY_PRIVATE_KEY__"
	MaxDesiredConfigBundleBytes  = 128 * 1024
	MaxAgentBinaryBytes          = 64 << 20
	DefaultReleaseRepository     = "AdgaiWalker/VPN-OwnLine"
	ApplyStatusApplied           = "applied"
	ApplyStatusStaged            = "staged"
	ApplyStatusRolledBack        = "rolled_back"
	ApplyStatusFailed            = "failed"
	UpgradeStatusApplied         = "applied"
	UpgradeStatusFailed          = "failed"
)

// DesiredAgentUpgrade instructs a capable remote nodeagent to self-upgrade its
// ownlined binary without touching sing-box or SSH.
type DesiredAgentUpgrade struct {
	Version      string `json:"version"`
	Arch         string `json:"arch"`
	SHA256       string `json:"sha256,omitempty"`
	DownloadPath string `json:"download_path,omitempty"`
	ReleaseRepo  string `json:"release_repo,omitempty"`
}

// UpgradeReport summarizes the edge node's latest agent_self_update_v1 attempt.
type UpgradeReport struct {
	TargetVersion string `json:"target_version"`
	BinarySHA256  string `json:"binary_sha256,omitempty"`
	Status        string `json:"status"` // applied | failed
	Error         string `json:"error,omitempty"`
	AttemptedAt   string `json:"attempted_at,omitempty"`
}

func parseStrictSemver(v string) (major, minor, patch int, ok bool) {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return 0, 0, 0, false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	vals := [3]int{}
	for i, p := range parts {
		if p == "" {
			return 0, 0, 0, false
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return 0, 0, 0, false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, 0, 0, false
		}
		vals[i] = n
	}
	return vals[0], vals[1], vals[2], true
}

// CompareSemver compares two strict MAJOR.MINOR.PATCH versions (optional leading 'v').
// Returns -1, 0, or 1 with ok=true when both strings are valid semver.
func CompareSemver(a, b string) (int, bool) {
	aMaj, aMin, aPat, aOK := parseStrictSemver(a)
	bMaj, bMin, bPat, bOK := parseStrictSemver(b)
	if !aOK || !bOK {
		return 0, false
	}
	if aMaj != bMaj {
		if aMaj < bMaj {
			return -1, true
		}
		return 1, true
	}
	if aMin != bMin {
		if aMin < bMin {
			return -1, true
		}
		return 1, true
	}
	if aPat != bPat {
		if aPat < bPat {
			return -1, true
		}
		return 1, true
	}
	return 0, true
}

// IsUpgradeNeeded reports whether target is a valid semver strictly greater than current.
func IsUpgradeNeeded(current, target string) bool {
	cmp, ok := CompareSemver(target, current)
	return ok && cmp > 0
}

// ApplyReport summarizes the edge node's latest config_pull_v1 reconciliation attempt.
type ApplyReport struct {
	ConfigSHA256          string `json:"config_sha256"`
	AppliedTemplateSHA256 string `json:"applied_template_sha256,omitempty"`
	Revision              int64  `json:"revision"`
	Status                string `json:"status"` // applied | staged | rolled_back | failed
	Error                 string `json:"error,omitempty"`
	ExitIP                string `json:"exit_ip,omitempty"`
	AppliedAt             string `json:"applied_at,omitempty"`
}

// DesiredConfigBundle delivers a desired sing-box configuration and provenance
// manifest to a remote nodeagent. ConfigJSON and ManifestJSON are []byte so
// encoding/json uses Base64 for byte-exact SHA-256 verification.
type DesiredConfigBundle struct {
	Revision                  int64          `json:"revision"`
	TemplateSHA256            string         `json:"template_sha256"`
	ConfigSHA256              string         `json:"config_sha256,omitempty"` // exact disk hash when PreserveRealityKey == false
	PreserveRealityKey        bool           `json:"preserve_reality_key,omitempty"`
	ExpectedRealityPublicKeys map[int]string `json:"expected_reality_public_keys,omitempty"`
	ConfigJSON                []byte         `json:"config_json"`
	ManifestJSON              []byte         `json:"manifest_json"`
}

// ValidateSize verifies the JSON-encoded bundle stays within MaxDesiredConfigBundleBytes
// (comfortably below the agent's 256 KiB heartbeat response read limit).
func (b *DesiredConfigBundle) ValidateSize() error {
	if b == nil {
		return nil
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if len(raw) > MaxDesiredConfigBundleBytes {
		return fmt.Errorf("desired config bundle size %d exceeds max %d bytes", len(raw), MaxDesiredConfigBundleBytes)
	}
	return nil
}

// DiagTask reserves an optional master-to-agent diagnostic task slot for future
// node-local A/B probes without breaking existing heartbeat payloads.
type DiagTask struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

// HasCapability reports whether caps contains want.
func HasCapability(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

// HeartbeatRequest is posted periodically by ownlined agent to master
// at POST /join/agent/heartbeat with Bearer authentication and X-OwnLine-Host.
type HeartbeatRequest struct {
	Host                  string       `json:"host"`
	Seq                   uint64       `json:"seq"`
	RxDeltaBytes          int64        `json:"rx_delta_bytes"`
	TxDeltaBytes          int64        `json:"tx_delta_bytes"`
	SampleWindowSec       int          `json:"sample_window_sec"`
	BootID                string       `json:"boot_id,omitempty"`
	UptimeSec             int64        `json:"uptime_sec,omitempty"`
	SingBoxActive         bool         `json:"singbox_active"`
	QuotaPaused           bool         `json:"quota_paused"`
	ConfigSHA256          string       `json:"config_sha256,omitempty"`
	AgentVersion          string         `json:"agent_version,omitempty"`
	Arch                  string         `json:"arch,omitempty"`
	LastError             string         `json:"last_error,omitempty"`
	OfflineGuardTripped   bool           `json:"offline_guard_tripped,omitempty"`
	Capabilities          []string       `json:"capabilities,omitempty"`
	AppliedTemplateSHA256 string         `json:"applied_template_sha256,omitempty"`
	LastApply             *ApplyReport   `json:"last_apply,omitempty"`
	LastUpgrade           *UpgradeReport `json:"last_upgrade,omitempty"`
}

// LocalGuardPolicy translates any master billing rule (package or prepaid) into
// a single remaining-byte budget so the node can enforce offline overage stops
// without duplicating pricing or currency logic.
type LocalGuardPolicy struct {
	Enabled                 bool   `json:"enabled"`
	Direction               string `json:"direction"`
	RemainingAllowanceBytes int64  `json:"remaining_allowance_bytes"`
	CycleKey                string `json:"cycle_key,omitempty"`
	UpdatedAt               string `json:"updated_at,omitempty"`
}

// HeartbeatResponse is returned by master to acknowledge seq and dispatch
// service control plus updated offline guard bounds and optional desired config.
type HeartbeatResponse struct {
	OK             bool                 `json:"ok"`
	AckedSeq       uint64               `json:"acked_seq"`
	Deduped        bool                 `json:"deduped,omitempty"`
	HeartbeatSec   int                  `json:"heartbeat_sec,omitempty"`
	DesiredService string               `json:"desired_service,omitempty"` // running | paused
	PauseReason    string               `json:"pause_reason,omitempty"`
	LocalGuard     *LocalGuardPolicy    `json:"local_guard,omitempty"`
	DesiredConfig  *DesiredConfigBundle `json:"desired_config,omitempty"`
	DesiredUpgrade *DesiredAgentUpgrade `json:"desired_upgrade,omitempty"`
	PendingTask    *DiagTask            `json:"pending_task,omitempty"`
	Error          string               `json:"error,omitempty"`
}
