package nodeagent

import (
	"errors"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const (
	DefaultConfigPath = "/etc/ownline/agent.json"
	DefaultStatePath  = "/var/lib/ownline/agent-state.json"
)

// Config is stored on the remote node at /etc/ownline/agent.json (0600 root:root).
type Config struct {
	MasterURL            string `json:"master_url"`
	Host                 string `json:"host"`
	AgentToken           string `json:"agent_token"`
	MasterCACertPEM      string `json:"master_ca_cert_pem,omitempty"`
	StatePath            string `json:"state_path,omitempty"`
	QuotaSentinelPath    string `json:"quota_sentinel_path,omitempty"`
	ProvenancePath       string `json:"provenance_path,omitempty"`
	SingBoxConfigPath    string `json:"singbox_config_path,omitempty"`
	LockPath             string `json:"lock_path,omitempty"`
	HeartbeatIntervalSec int    `json:"heartbeat_interval_sec,omitempty"`
}

func (c *Config) ApplyDefaults() {
	c.MasterURL = strings.TrimRight(strings.TrimSpace(c.MasterURL), "/")
	c.Host = strings.TrimSpace(c.Host)
	c.AgentToken = strings.TrimSpace(c.AgentToken)
	if strings.TrimSpace(c.StatePath) == "" {
		c.StatePath = DefaultStatePath
	}
	if strings.TrimSpace(c.QuotaSentinelPath) == "" {
		c.QuotaSentinelPath = guard.QuotaPausedPath
	}
	if strings.TrimSpace(c.ProvenancePath) == "" {
		c.ProvenancePath = provenance.ProvenancePathLinux
	}
	if strings.TrimSpace(c.SingBoxConfigPath) == "" {
		c.SingBoxConfigPath = "/opt/sing-box/config.json"
	}
	if c.HeartbeatIntervalSec < MinHeartbeatIntervalSec || c.HeartbeatIntervalSec > MaxHeartbeatIntervalSec {
		c.HeartbeatIntervalSec = DefaultHeartbeatIntervalSec
	}
}

func (c Config) Validate() error {
	if c.MasterURL == "" || (!strings.HasPrefix(c.MasterURL, "https://") && !strings.HasPrefix(c.MasterURL, "http://127.0.0.1")) {
		return errors.New("master_url must use https://")
	}
	if c.Host == "" {
		return errors.New("host is required")
	}
	if len(c.AgentToken) < 32 {
		return errors.New("agent_token is missing or too short")
	}
	return nil
}

// NICTrackState persists rebound-safe RX and TX counter trackers per physical NIC.
type NICTrackState struct {
	Rx core.CounterTrackState `json:"rx"`
	Tx core.CounterTrackState `json:"tx"`
}

// PersistedState keeps unsent delta spools and offline local-guard budgets across
// agent restarts so zero traffic is lost during master downtime.
type PersistedState struct {
	BootID                 string                    `json:"boot_id,omitempty"`
	NextSeq                uint64                    `json:"next_seq"`
	PendingRxBytes         int64                     `json:"pending_rx_bytes"`
	PendingTxBytes         int64                     `json:"pending_tx_bytes"`
	OfflineRxBytes         int64                     `json:"offline_rx_bytes"`
	OfflineTxBytes         int64                     `json:"offline_tx_bytes"`
	Interfaces             map[string]*NICTrackState `json:"interfaces,omitempty"`
	LocalGuard             *LocalGuardPolicy         `json:"local_guard,omitempty"`
	LastError              string                    `json:"last_error,omitempty"`
	OfflineGuardTripped    bool                      `json:"offline_guard_tripped,omitempty"`
	LastAppliedRevision    int64                     `json:"last_applied_revision,omitempty"`
	LastAppliedTemplateSHA string                    `json:"last_applied_template_sha,omitempty"`
	AppliedTemplateSHA256  string                    `json:"applied_template_sha256,omitempty"`
	AppliedConfigSHA256    string                    `json:"applied_config_sha256,omitempty"`
	StagedConfig           bool                      `json:"staged_config,omitempty"`
	LastFailedSHA            string         `json:"last_failed_sha,omitempty"`
	LastFailedRevision       int64          `json:"last_failed_revision,omitempty"`
	PendingApplyReport       *ApplyReport   `json:"pending_apply_report,omitempty"`
	LastFailedUpgradeVersion string         `json:"last_failed_upgrade_version,omitempty"`
	LastFailedUpgradeAt      string         `json:"last_failed_upgrade_at,omitempty"`
	LastFailedUpgradeCount   int            `json:"last_failed_upgrade_count,omitempty"`
	PendingUpgradeReport     *UpgradeReport `json:"pending_upgrade_report,omitempty"`
}

func LoadConfig(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath
	}
	cfg, err := store.LoadJSON(path, Config{})
	if err != nil {
		return Config{}, err
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func SaveConfig(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return err
	}
	return store.DumpJSON(path, cfg)
}

func LoadState(path string) (PersistedState, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultStatePath
	}
	st, err := store.LoadJSON(path, PersistedState{NextSeq: 1})
	if err != nil {
		return PersistedState{NextSeq: 1}, err
	}
	if st.NextSeq == 0 {
		st.NextSeq = 1
	}
	if st.LastAppliedTemplateSHA == "" && st.AppliedTemplateSHA256 != "" {
		st.LastAppliedTemplateSHA = st.AppliedTemplateSHA256
	}
	if st.Interfaces == nil {
		st.Interfaces = map[string]*NICTrackState{}
	}
	return st, nil
}

func SaveState(path string, st PersistedState) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultStatePath
	}
	return store.DumpJSON(path, st)
}
