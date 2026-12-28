package nodeagent

const (
	DefaultHeartbeatIntervalSec = 60
	MinHeartbeatIntervalSec     = 15
	MaxHeartbeatIntervalSec     = 300

	ServiceStateRunning = "running"
	ServiceStatePaused  = "paused"
)

// HeartbeatRequest is posted periodically by ownlined agent to master
// at POST /join/agent/heartbeat with Bearer authentication and X-OwnLine-Host.
type HeartbeatRequest struct {
	Host            string `json:"host"`
	Seq             uint64 `json:"seq"`
	RxDeltaBytes    int64  `json:"rx_delta_bytes"`
	TxDeltaBytes    int64  `json:"tx_delta_bytes"`
	SampleWindowSec int    `json:"sample_window_sec"`
	BootID          string `json:"boot_id,omitempty"`
	UptimeSec       int64  `json:"uptime_sec,omitempty"`
	SingBoxActive   bool   `json:"singbox_active"`
	QuotaPaused     bool   `json:"quota_paused"`
	ConfigSHA256        string `json:"config_sha256,omitempty"`
	AgentVersion        string `json:"agent_version,omitempty"`
	LastError           string `json:"last_error,omitempty"`
	OfflineGuardTripped bool   `json:"offline_guard_tripped,omitempty"`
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
// service control plus updated offline guard bounds.
type HeartbeatResponse struct {
	OK             bool              `json:"ok"`
	AckedSeq       uint64            `json:"acked_seq"`
	Deduped        bool              `json:"deduped,omitempty"`
	HeartbeatSec   int               `json:"heartbeat_sec,omitempty"`
	DesiredService string            `json:"desired_service,omitempty"` // running | paused
	PauseReason    string            `json:"pause_reason,omitempty"`
	LocalGuard     *LocalGuardPolicy `json:"local_guard,omitempty"`
	Error          string            `json:"error,omitempty"`
}
