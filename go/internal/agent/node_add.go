package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// NodeAddParams describes inputs for Service.NodeAdd.
type NodeAddParams struct {
	Mode        string `json:"mode,omitempty"`
	Step        string `json:"step,omitempty"`
	JobID       string `json:"job_id,omitempty"`
	Name        string `json:"name,omitempty"`
	Role        string `json:"role,omitempty"`
	Port        int    `json:"port,omitempty"`
	LandingHost string `json:"landing_host,omitempty"`
	AutoPair    bool   `json:"auto_pair,omitempty"`
	ApprovalID  string `json:"approval_id,omitempty"`
	CheckToken  string `json:"check_token,omitempty"`
}

// NodeAddResult is the safe, non-secret response from Service.NodeAdd.
// JoinToken and raw credentials are never stored in Job checkpoints.
type NodeAddResult struct {
	OK                bool           `json:"ok"`
	ActionRequired    bool           `json:"action_required,omitempty"`
	Code              string         `json:"code"`
	Message           string         `json:"message"`
	JobID             string         `json:"job_id,omitempty"`
	Goal              string         `json:"goal,omitempty"`
	Phase             string         `json:"phase,omitempty"`
	Mode              string         `json:"mode,omitempty"`
	NodeName          string         `json:"node_name,omitempty"`
	NodeRole          string         `json:"node_role,omitempty"`
	NodePort          int            `json:"node_port,omitempty"`
	AutoPair          bool           `json:"auto_pair,omitempty"`
	LandingHost       string         `json:"landing_host,omitempty"`
	MasterOrigin      string         `json:"master_origin,omitempty"`
	TargetHost        string         `json:"target_host,omitempty"`
	Command           string         `json:"command,omitempty"`
	ExpiresIn         int            `json:"expires_in,omitempty"`
	ExpiresAt         int64          `json:"expires_at,omitempty"`
	NextStep          string         `json:"next_step,omitempty"`
	Slot              string         `json:"slot,omitempty"`
	Fingerprint       string         `json:"fingerprint,omitempty"`
	HostKeyType       string         `json:"host_key_type,omitempty"`
	NodeVerified      bool           `json:"node_verified,omitempty"`
	RelayPaired       bool           `json:"relay_paired,omitempty"`
	SubTokenUnchanged bool           `json:"sub_token_unchanged,omitempty"`
	NodeCount         int            `json:"node_count,omitempty"`
	Health            map[string]any `json:"health,omitempty"`
	Retryable         bool           `json:"retryable,omitempty"`
}

// NodeStatusResult is returned by Service.NodeStatus.
type NodeStatusResult struct {
	OK                bool           `json:"ok"`
	ActionRequired    bool           `json:"action_required,omitempty"`
	Code              string         `json:"code"`
	Message           string         `json:"message"`
	JobID             string         `json:"job_id,omitempty"`
	Goal              string         `json:"goal,omitempty"`
	Phase             string         `json:"phase,omitempty"`
	Mode              string         `json:"mode,omitempty"`
	NodeName          string         `json:"node_name,omitempty"`
	NodeRole          string         `json:"node_role,omitempty"`
	MasterOrigin      string         `json:"master_origin,omitempty"`
	TargetHost        string         `json:"target_host,omitempty"`
	Joined            bool           `json:"joined"`
	Verified          bool           `json:"verified"`
	RelayPaired       bool           `json:"relay_paired,omitempty"`
	SubTokenUnchanged bool           `json:"sub_token_unchanged,omitempty"`
	Health            map[string]any `json:"health,omitempty"`
	NextStep          string         `json:"next_step,omitempty"`
}

type NodeJoinTokenSpec struct {
	Name        string `json:"name"`
	Role        string `json:"role"`
	Port        int    `json:"port"`
	AutoPair    bool   `json:"auto_pair"`
	LandingHost string `json:"landing_host,omitempty"`
}

type NodeJoinTokenOutput struct {
	Token        string `json:"token,omitempty"`
	Command      string `json:"command"`
	ExpiresIn    int    `json:"expires_in"`
	ExpiresAt    int64  `json:"expires_at"`
	MasterOrigin string `json:"master_origin"`
}

type MasterCheckResult struct {
	MasterOrigin   string `json:"master_origin"`
	Version        string `json:"version"`
	Compatible     bool   `json:"compatible"`
	NameConflict   bool   `json:"name_conflict"`
	NodeCount      int    `json:"node_count"`
	SubTokenDigest string `json:"sub_token_digest,omitempty"`
}

type NodeSSHPreflightResult struct {
	TargetHost       string `json:"target_host"`
	Port             int    `json:"port"`
	Username         string `json:"username"`
	Fingerprint      string `json:"fingerprint"`
	HostKeyType      string `json:"host_key_type"`
	Ready            bool   `json:"ready"`
	ExistingConflict bool   `json:"existing_conflict"`
	ConflictReason   string `json:"conflict_reason,omitempty"`
}

type NodeSSHJoinResult struct {
	Joined             bool   `json:"joined"`
	NodeName           string `json:"node_name"`
	NodeRole           string `json:"node_role"`
	PanelInstalled     bool   `json:"panel_installed"`
	ProvenanceVerified bool   `json:"provenance_verified"`
}

type NodeVerifyResult struct {
	Joined            bool           `json:"joined"`
	Verified          bool           `json:"verified"`
	NodeName          string         `json:"node_name"`
	NodeRole          string         `json:"node_role"`
	NodeCount         int            `json:"node_count"`
	SubTokenUnchanged bool           `json:"sub_token_unchanged"`
	Health            map[string]any `json:"health,omitempty"`
}

// NodeAddExecutor is an optional capability resolved via type assertion on
// Service.Control so Wave 1 does not alter Control or break existing callers.
type NodeAddExecutor interface {
	CheckMasterForNodeAdd(ctx context.Context, panelHandle, nodeName string) (MasterCheckResult, error)
	IssueNodeJoinToken(ctx context.Context, panelHandle string, req NodeJoinTokenSpec) (NodeJoinTokenOutput, error)
	PreflightNodeSSH(ctx context.Context, sshHandle, pinnedFP string) (NodeSSHPreflightResult, error)
	ExecuteNodeSSHJoin(ctx context.Context, panelHandle, sshHandle, pinnedFP string, req NodeJoinTokenSpec) (NodeSSHJoinResult, error)
	PairRelayNode(ctx context.Context, panelHandle, nodeName, landingHost string) error
	PollAndVerifyNode(ctx context.Context, panelHandle, nodeName string) (NodeVerifyResult, error)
	ClearVaultHandle(handle string)
}

type NodeAddError struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *NodeAddError) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

var (
	ErrJoinTokenExpired = &NodeAddError{Code: "JOIN_TOKEN_EXPIRED", Message: "join token expired", Retryable: true}
	ErrTargetChanged    = &NodeAddError{Code: "TARGET_CHANGED", Message: "remote host fingerprint changed"}
	ErrNodeConflict     = &NodeAddError{Code: "NODE_CONFLICT", Message: "node name or remote service conflict"}

	nodeNamePattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	landingHostPattern = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,253}$`)
	checkTokenPattern  = regexp.MustCompile(`^chk_[0-9a-f]{32}$`)
)

func (s *Service) nodeAddExecutor() (NodeAddExecutor, bool) {
	ex, ok := s.Control.(NodeAddExecutor)
	return ex, ok
}

func (s *Service) withSession(id string, fn func(*session)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sessions[id]
	if m == nil {
		m = &session{}
		s.sessions[id] = m
	}
	fn(m)
}

func (s *Service) clearSlotAndVault(ctx context.Context, jobID, slot string, ex NodeAddExecutor) {
	var handle string
	s.withSession(jobID, func(m *session) {
		handle = m.clearSlot(slot)
	})
	if handle == "" {
		return
	}
	if ex != nil {
		ex.ClearVaultHandle(handle)
		return
	}
	if s.Control != nil {
		s.Control.Request(ctx, "/api/vault/clear", Fields{"handle": handle})
	}
}

func randomCheckToken() string {
	var b [16]byte
	rand.Read(b[:])
	return "chk_" + hex.EncodeToString(b[:])
}

func attachJobMeta(r NodeAddResult, j Job) NodeAddResult {
	r.JobID = j.ID
	r.Goal = j.Goal
	r.Phase = j.Phase
	r.Mode = j.NodeAddMode
	r.NodeName = j.NodeName
	r.NodeRole = j.NodeRole
	r.NodePort = j.NodePort
	r.AutoPair = j.AutoPair
	r.LandingHost = j.LandingHost
	r.MasterOrigin = j.MasterOrigin
	r.TargetHost = j.TargetHost
	r.NodeVerified = j.NodeVerified
	r.RelayPaired = j.RelayPaired
	if j.JoinExpiresAt > 0 && r.ExpiresAt == 0 {
		r.ExpiresAt = j.JoinExpiresAt
	}
	return r
}

func nodeAddErrCode(err error) (string, bool) {
	var ae *NodeAddError
	if errors.As(err, &ae) {
		return ae.Code, ae.Retryable
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "JOIN_TOKEN_EXPIRED"):
		return "JOIN_TOKEN_EXPIRED", true
	case strings.Contains(msg, "TARGET_CHANGED"), strings.Contains(msg, "HOST_KEY_CHANGED"):
		return "TARGET_CHANGED", false
	case strings.Contains(msg, "NODE_CONFLICT"), strings.Contains(msg, "EXISTING_INSTALL"):
		return "NODE_CONFLICT", false
	case strings.Contains(msg, "PANEL_AUTH_REQUIRED"):
		return "CREDENTIAL_REQUIRED", false
	}
	return "NODE_ADD_FAILED", false
}

func validateNodeAddParams(p NodeAddParams) (NodeAddParams, *NodeAddResult) {
	p.Mode = strings.TrimSpace(p.Mode)
	p.Step = strings.TrimSpace(p.Step)
	p.JobID = strings.TrimSpace(p.JobID)
	p.Name = strings.TrimSpace(p.Name)
	p.Role = strings.TrimSpace(p.Role)
	p.LandingHost = strings.TrimSpace(p.LandingHost)
	p.ApprovalID = strings.TrimSpace(p.ApprovalID)
	p.CheckToken = strings.TrimSpace(p.CheckToken)

	if p.ApprovalID != "" && !validRef.MatchString(p.ApprovalID) {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "approval_id 格式无效。"}
	}
	if p.CheckToken != "" && !checkTokenPattern.MatchString(p.CheckToken) {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "check_token 格式无效。"}
	}

	if p.Mode == "" {
		p.Mode = "reverse"
	}
	if p.Mode != "reverse" && p.Mode != "ssh" {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "mode 必须是 reverse 或 ssh。"}
	}
	if p.JobID != "" && !ValidJobID(p.JobID) {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "job_id 格式无效。"}
	}
	if p.Role != "exit" && p.Role != "relay" {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "role 必须是 exit 或 relay。"}
	}
	if !nodeNamePattern.MatchString(p.Name) {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "节点名称无效，仅支持字母、数字、点、下划线和短横线。"}
	}
	if p.Port == 0 {
		if p.Role == "relay" {
			p.Port = 8443
		} else {
			p.Port = 443
		}
	}
	if p.Port < 1 || p.Port > 65535 {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "port 必须在 1 到 65535 之间。"}
	}
	if p.LandingHost != "" && !landingHostPattern.MatchString(p.LandingHost) {
		return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "landing_host 格式无效。"}
	}
	if p.Mode == "reverse" {
		if p.Step == "" {
			p.Step = "issue"
		}
		if p.Step != "prepare" && p.Step != "issue" {
			return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "reverse 模式仅支持 prepare 或 issue 步骤。"}
		}
	} else {
		if p.Step == "" {
			p.Step = "prepare"
		}
		if p.Step != "prepare" && p.Step != "check" && p.Step != "start" {
			return p, &NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "ssh 模式仅支持 prepare、check 或 start 步骤。"}
		}
	}
	return p, nil
}

func (s *Service) ensureNodeAddJobParams(p NodeAddParams) (NodeAddParams, *NodeAddResult) {
	if p.JobID != "" {
		if existing, err := s.Jobs.read(p.JobID); err == nil && existing.Goal == "add_node" {
			if p.Mode == "" {
				p.Mode = existing.NodeAddMode
			}
			if p.Name == "" {
				p.Name = existing.NodeName
			}
			if p.Role == "" {
				p.Role = existing.NodeRole
			}
			if p.Port == 0 {
				p.Port = existing.NodePort
			}
			if p.LandingHost == "" {
				p.LandingHost = existing.LandingHost
			}
			if !p.AutoPair {
				p.AutoPair = existing.AutoPair
			}
		}
	}
	return validateNodeAddParams(p)
}

func (s *Service) ensureSlotReady(ctx context.Context, j *Job, m *session, slot string) (string, *NodeAddResult) {
	if h := m.slotHandle(slot); h != "" {
		return h, nil
	}
	if reqID := m.slotRequest(slot); validRequest.MatchString(reqID) {
		status, v := s.Control.Request(ctx, "/api/vault/status?id="+reqID, nil)
		if status == 0 {
			return "", &NodeAddResult{OK: false, Code: "LOCAL_SERVICE_UNAVAILABLE", Message: "本机服务不可用，请检查 OwnLine 状态。"}
		}
		if status == 200 && text(v, "slot") == slot {
			switch text(v, "state") {
			case "pending":
				phase := "awaiting_panel_auth"
				if slot == "ssh" {
					phase = "awaiting_ssh_vault"
				}
				j.move(phase)
				return "", &NodeAddResult{
					OK:             true,
					ActionRequired: true,
					Code:           "CREDENTIAL_PENDING",
					Message:        "请在本机安全输入页完成填写并提交，切勿在对话中发送凭据。",
					Slot:           slot,
					NextStep:       "node_add",
				}
			case "submitted":
				h := text(v, "handle")
				if validHandle.MatchString(h) {
					m.setSlotHandle(slot, h)
					return h, nil
				}
			case "cancelled":
				m.clearSlot(slot)
				return "", &NodeAddResult{OK: false, Code: "CREDENTIAL_CANCELLED", Message: "用户取消了输入，本次操作已停止。", Slot: slot}
			}
		}
		m.clearSlot(slot)
	}
	status, v := s.Control.Request(ctx, "/api/vault/request", Fields{"slot": slot, "label": "OwnLine · " + j.ID, "ttl": 600})
	id := text(v, "request_id")
	if status != 201 || !validRequest.MatchString(id) {
		return "", &NodeAddResult{OK: false, Code: "LOCAL_SERVICE_UNAVAILABLE", Message: "无法创建本机安全输入请求。"}
	}
	m.setSlotRequest(slot, id)
	phase := "awaiting_panel_auth"
	if slot == "ssh" {
		phase = "awaiting_ssh_vault"
	}
	j.move(phase)
	return "", &NodeAddResult{
		OK:             true,
		ActionRequired: true,
		Code:           "CREDENTIAL_PENDING",
		Message:        "已请求本机凭据输入。由用户在本机填写，切勿在对话中提供。",
		Slot:           slot,
		NextStep:       "node_add",
	}
}

func (s *Service) checkNodeAddApproval(ctx context.Context, j *Job, m *session, action, phase, code string, summary Fields) (bool, *NodeAddResult) {
	body := Fields{"job_id": j.ID, "plan_digest": j.PlanDigest, "action": action}
	for k, v := range summary {
		body[k] = v
	}
	if m.nodeAction == action && m.nodeApproval != "" {
		body["approval_id"] = m.nodeApproval
	}
	status, v := s.Control.Request(ctx, "/api/approval/request", body)
	if status == 200 && (v["approved"] == true || text(v, "decision") == "approve" || text(v, "code") == "APPROVED") {
		m.nodeApproval, m.nodeAction = "", ""
		return true, nil
	}
	if status == 202 {
		id := text(v, "approval_id")
		if validRef.MatchString(id) {
			m.nodeApproval, m.nodeAction = id, action
		} else if m.nodeAction != action || m.nodeApproval == "" {
			return false, &NodeAddResult{OK: false, Code: "LOCAL_SERVICE_UNAVAILABLE", Message: "审批服务未返回有效确认编号。"}
		}
		j.move(phase)
		return false, &NodeAddResult{
			OK:             true,
			ActionRequired: true,
			Code:           code,
			Message:        "请在本机 OwnLine 窗口核对总控面板与目标节点信息，批准后继续。",
			NextStep:       "node_add",
		}
	}
	m.nodeApproval, m.nodeAction = "", ""
	if status == 403 || text(v, "code") == "APPROVAL_DENIED" || text(v, "code") == "APPROVAL_REJECTED" {
		return false, &NodeAddResult{OK: false, Code: "APPROVAL_DENIED", Message: "用户未授权，已停止扩容操作。"}
	}
	if status == 0 || status == 404 {
		return false, &NodeAddResult{OK: false, Code: "LOCAL_SERVICE_UNAVAILABLE", Message: "本机审批服务不可用。"}
	}
	return false, &NodeAddResult{OK: false, Code: "APPROVAL_INVALID", Message: "审批状态无效或已过期，请重新核对。"}
}

func nodeAddApprovalSummary(j *Job, m *session) Fields {
	return Fields{
		"master_origin": j.MasterOrigin,
		"target_host":   j.TargetHost,
		"node_name":     j.NodeName,
		"node_role":     j.NodeRole,
		"node_port":     j.NodePort,
		"auto_pair":     j.AutoPair,
		"landing_host":  j.LandingHost,
		"fingerprint":   m.pinnedFP,
		"host_key_type": m.hostKeyType,
	}
}

func needsRelayPairing(j Job) bool {
	return j.NodeRole == "relay" && (j.AutoPair || j.LandingHost != "")
}

func (s *Service) NodeAdd(ctx context.Context, raw NodeAddParams) NodeAddResult {
	if ctx.Err() != nil {
		if ValidJobID(raw.JobID) {
			ex, _ := s.nodeAddExecutor()
			s.clearSlotAndVault(context.Background(), raw.JobID, "ssh", ex)
		}
		return NodeAddResult{OK: false, Code: "CANCELLED", Message: "本次请求已取消。"}
	}
	p, errRes := s.ensureNodeAddJobParams(raw)
	if errRes != nil {
		return *errRes
	}
	ex, ok := s.nodeAddExecutor()
	if !ok {
		return NodeAddResult{OK: false, Code: "LOCAL_SERVICE_UNAVAILABLE", Message: "当前本机服务不支持 node add 扩容。"}
	}
	if p.Mode == "reverse" {
		return s.nodeAddReverse(ctx, p, ex)
	}
	switch p.Step {
	case "prepare":
		return s.nodeAddSSHPrepare(ctx, p)
	case "check":
		return s.nodeAddSSHCheck(ctx, p, ex)
	case "start":
		return s.nodeAddSSHStart(ctx, p, ex)
	default:
		return NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "未知步骤。"}
	}
}

func (s *Service) nodeAddReverse(ctx context.Context, p NodeAddParams, ex NodeAddExecutor) NodeAddResult {
	return s.Jobs.updateAddNode(p.JobID, p, func(j *Job) NodeAddResult {
		if j.Goal != "add_node" {
			return attachJobMeta(NodeAddResult{OK: false, Code: "JOB_SCOPE_MISMATCH", Message: "该任务编号不是节点扩容任务。"}, *j)
		}
		m := s.memory(j.ID)
		panelHandle, pendingRes := s.ensureSlotReady(ctx, j, m, "panel_auth")
		if pendingRes != nil {
			return attachJobMeta(*pendingRes, *j)
		}
		master, err := ex.CheckMasterForNodeAdd(ctx, panelHandle, j.NodeName)
		if err != nil {
			code, retry := nodeAddErrCode(err)
			return attachJobMeta(NodeAddResult{OK: false, Code: code, Message: "总控面板预检失败。", Retryable: retry}, *j)
		}
		if !master.Compatible {
			return attachJobMeta(NodeAddResult{OK: false, Code: "MASTER_INCOMPATIBLE", Message: "总控面板版本不兼容。"}, *j)
		}
		if master.NameConflict {
			return attachJobMeta(NodeAddResult{OK: false, Code: "NODE_CONFLICT", Message: "总控面板已存在同名节点。"}, *j)
		}
		spec := NodeJoinTokenSpec{
			Name:        j.NodeName,
			Role:        j.NodeRole,
			Port:        j.NodePort,
			AutoPair:    j.AutoPair,
			LandingHost: j.LandingHost,
		}
		tok, err := ex.IssueNodeJoinToken(ctx, panelHandle, spec)
		if err != nil {
			code, retry := nodeAddErrCode(err)
			return attachJobMeta(NodeAddResult{OK: false, Code: code, Message: "签发一次性入网命令失败。", Retryable: retry}, *j)
		}
		j.MasterOrigin = tok.MasterOrigin
		if j.MasterOrigin == "" {
			j.MasterOrigin = master.MasterOrigin
		}
		j.JoinExpiresAt = tok.ExpiresAt
		j.move("awaiting_node_join")
		res := NodeAddResult{
			OK:        true,
			Code:      "NODE_JOIN_TOKEN_ISSUED",
			Message:   "已签发一次性入网命令。请在目标空白机以 root 执行，然后用 node status 轮询验收。",
			Command:   tok.Command,
			ExpiresIn: tok.ExpiresIn,
			ExpiresAt: tok.ExpiresAt,
			NextStep:  "node_status",
			NodeCount: master.NodeCount,
		}
		return attachJobMeta(res, *j)
	})
}

func (s *Service) nodeAddSSHPrepare(ctx context.Context, p NodeAddParams) NodeAddResult {
	return s.Jobs.updateAddNode(p.JobID, p, func(j *Job) NodeAddResult {
		if j.Goal != "add_node" {
			return attachJobMeta(NodeAddResult{OK: false, Code: "JOB_SCOPE_MISMATCH", Message: "该任务编号不是节点扩容任务。"}, *j)
		}
		m := s.memory(j.ID)
		if _, pendingRes := s.ensureSlotReady(ctx, j, m, "panel_auth"); pendingRes != nil {
			return attachJobMeta(*pendingRes, *j)
		}
		if _, pendingRes := s.ensureSlotReady(ctx, j, m, "ssh"); pendingRes != nil {
			return attachJobMeta(*pendingRes, *j)
		}
		return attachJobMeta(NodeAddResult{
			OK:       true,
			Code:     "NODE_ADD_READY",
			Message:  "总控面板与目标节点凭据均已就绪，请继续执行 check 步骤。",
			NextStep: "check",
		}, *j)
	})
}

func (s *Service) nodeAddSSHCheck(ctx context.Context, p NodeAddParams, ex NodeAddExecutor) NodeAddResult {
	return s.Jobs.updateAddNode(p.JobID, p, func(j *Job) NodeAddResult {
		if j.Goal != "add_node" || j.NodeAddMode != "ssh" {
			return attachJobMeta(NodeAddResult{OK: false, Code: "JOB_SCOPE_MISMATCH", Message: "该任务不是 ssh 节点扩容任务。"}, *j)
		}
		m := s.memory(j.ID)
		panelHandle, pendingRes := s.ensureSlotReady(ctx, j, m, "panel_auth")
		if pendingRes != nil {
			return attachJobMeta(*pendingRes, *j)
		}
		sshHandle, pendingRes := s.ensureSlotReady(ctx, j, m, "ssh")
		if pendingRes != nil {
			return attachJobMeta(*pendingRes, *j)
		}
		master, err := ex.CheckMasterForNodeAdd(ctx, panelHandle, j.NodeName)
		if err != nil {
			code, retry := nodeAddErrCode(err)
			return attachJobMeta(NodeAddResult{OK: false, Code: code, Message: "总控面板预检失败。", Retryable: retry}, *j)
		}
		if !master.Compatible {
			return attachJobMeta(NodeAddResult{OK: false, Code: "MASTER_INCOMPATIBLE", Message: "总控面板版本不兼容。"}, *j)
		}
		j.MasterOrigin = master.MasterOrigin
		if master.NameConflict {
			if h := m.clearSlot("ssh"); h != "" {
				ex.ClearVaultHandle(h)
			}
			j.move("attention")
			return attachJobMeta(NodeAddResult{OK: false, Code: "NODE_CONFLICT", Message: "总控面板已存在同名节点，已清理目标节点 SSH 句柄。"}, *j)
		}
		pf, err := ex.PreflightNodeSSH(ctx, sshHandle, m.pinnedFP)
		if err != nil {
			code, retry := nodeAddErrCode(err)
			if code == "TARGET_CHANGED" {
				if h := m.clearSlot("ssh"); h != "" {
					ex.ClearVaultHandle(h)
				}
			}
			return attachJobMeta(NodeAddResult{OK: false, Code: code, Message: "目标节点 SSH 预检失败。", Retryable: retry}, *j)
		}
		j.TargetHost = pf.TargetHost
		if pf.ExistingConflict {
			if h := m.clearSlot("ssh"); h != "" {
				ex.ClearVaultHandle(h)
			}
			j.move("attention")
			return attachJobMeta(NodeAddResult{OK: false, Code: "NODE_CONFLICT", Message: "目标节点已存在服务或配置冲突，已中止并清理 SSH 句柄。"}, *j)
		}
		if !pf.Ready || pf.Fingerprint == "" {
			return attachJobMeta(NodeAddResult{OK: false, Code: "PREFLIGHT_NOT_READY", Message: "目标节点环境尚未满足入网条件。"}, *j)
		}
		if !m.fpApproved || m.pinnedFP == "" || m.pinnedFP != pf.Fingerprint {
			if errRes := s.trustNodeFingerprint(ctx, j, m, p, pf, sshHandle, ex); errRes != nil {
				return attachJobMeta(*errRes, *j)
			}
		} else if m.hostKeyType == "" && pf.HostKeyType != "" {
			m.hostKeyType = pf.HostKeyType
		}
		if m.nodeCheck == "" {
			m.nodeCheck = randomCheckToken()
		}
		if p.CheckToken != "" && p.CheckToken != m.nodeCheck {
			return attachJobMeta(NodeAddResult{OK: false, Code: "CHECK_TOKEN_MISMATCH", Message: "预检令牌与当前会话不匹配，请重新执行 check。"}, *j)
		}
		if m.nodeAction == "node_add" && m.nodeApproval != "" {
			if p.ApprovalID != "" && p.ApprovalID != m.nodeApproval {
				return attachJobMeta(NodeAddResult{OK: false, Code: "APPROVAL_MISMATCH", Message: "审批编号与当前待确认请求不匹配。"}, *j)
			}
			return attachJobMeta(NodeAddResult{
				OK:             true,
				ActionRequired: true,
				Code:           "NODE_ADD_CONFIRMATION_REQUIRED",
				Message:        "请在本机 OwnLine 窗口核对总控面板与目标节点信息，批准后继续。",
				Fingerprint:    m.pinnedFP,
				HostKeyType:    m.hostKeyType,
				NextStep:       "start",
			}, *j)
		}
		approved, res := s.checkNodeAddApproval(ctx, j, m, "node_add", "awaiting_node_add_approval", "NODE_ADD_CONFIRMATION_REQUIRED", nodeAddApprovalSummary(j, m))
		if !approved {
			if res.Code == "APPROVAL_DENIED" {
				if h := m.clearSlot("ssh"); h != "" {
					ex.ClearVaultHandle(h)
				}
				m.nodeCheck = ""
			}
			res.Fingerprint = m.pinnedFP
			res.HostKeyType = m.hostKeyType
			res.NextStep = "start"
			return attachJobMeta(*res, *j)
		}
		return attachJobMeta(NodeAddResult{
			OK:          true,
			Code:        "NODE_ADD_CHECK_READY",
			Message:     "总控与目标节点预检及授权已通过，请继续执行 start 步骤。",
			Fingerprint: m.pinnedFP,
			HostKeyType: m.hostKeyType,
			NextStep:    "start",
		}, *j)
	})
}

func (s *Service) trustNodeFingerprint(ctx context.Context, j *Job, m *session, p NodeAddParams, pf NodeSSHPreflightResult, sshHandle string, ex NodeAddExecutor) *NodeAddResult {
	if p.ApprovalID != "" && m.nodeAction == "trust_fingerprint" && m.nodeApproval != "" && p.ApprovalID != m.nodeApproval {
		return &NodeAddResult{OK: false, Code: "APPROVAL_MISMATCH", Message: "审批编号与当前指纹确认请求不匹配。"}
	}
	fpSummary := Fields{
		"master_origin": j.MasterOrigin,
		"target_host":   pf.TargetHost,
		"fingerprint":   pf.Fingerprint,
		"host_key_type": pf.HostKeyType,
		"node_name":     j.NodeName,
		"node_role":     j.NodeRole,
	}
	approved, res := s.checkNodeAddApproval(ctx, j, m, "trust_fingerprint", "awaiting_fingerprint_approval", "FINGERPRINT_CONFIRMATION_REQUIRED", fpSummary)
	if !approved {
		if res.Code == "APPROVAL_DENIED" {
			if h := m.clearSlot("ssh"); h != "" {
				ex.ClearVaultHandle(h)
			}
		}
		res.Fingerprint = pf.Fingerprint
		res.HostKeyType = pf.HostKeyType
		return res
	}
	m.pinnedFP = pf.Fingerprint
	m.hostKeyType = pf.HostKeyType
	m.fpApproved = true

	// Immediately run authenticated POSIX preflight with the newly pinned host key
	// so SSH auth errors, unsupported OS, or /etc/sing-box conflicts fail in check
	// before prompting the user for node_add confirmation.
	pinnedPF, err := ex.PreflightNodeSSH(ctx, sshHandle, m.pinnedFP)
	if err != nil {
		code, retry := nodeAddErrCode(err)
		if code == "TARGET_CHANGED" {
			if h := m.clearSlot("ssh"); h != "" {
				ex.ClearVaultHandle(h)
			}
			m.fpApproved, m.pinnedFP = false, ""
		}
		return &NodeAddResult{OK: false, Code: code, Message: "已信任指纹，但目标节点 SSH 预检失败。", Retryable: retry}
	}
	if pinnedPF.TargetHost != "" {
		j.TargetHost = pinnedPF.TargetHost
	}
	if pinnedPF.ExistingConflict {
		if h := m.clearSlot("ssh"); h != "" {
			ex.ClearVaultHandle(h)
		}
		j.move("attention")
		return &NodeAddResult{OK: false, Code: "NODE_CONFLICT", Message: "目标节点已存在服务或配置冲突，已中止并清理 SSH 句柄。"}
	}
	if !pinnedPF.Ready || pinnedPF.Fingerprint == "" || pinnedPF.Fingerprint != m.pinnedFP {
		return &NodeAddResult{OK: false, Code: "PREFLIGHT_NOT_READY", Message: "目标节点环境尚未满足入网条件。"}
	}
	return nil
}

func (s *Service) nodeAddSSHStart(ctx context.Context, p NodeAddParams, ex NodeAddExecutor) NodeAddResult {
	if p.JobID == "" {
		return NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "start 步骤必须指定 job_id。"}
	}
	if !s.claimNodeAdd(p.JobID) {
		return NodeAddResult{
			OK:        false,
			Code:      "NODE_ADD_RUNNING",
			Message:   "当前扩容任务正在执行中，请勿重复提交，请使用 node status 查询进度。",
			JobID:     p.JobID,
			Retryable: true,
		}
	}
	defer s.releaseNodeAdd(p.JobID)

	var (
		jobSnap     Job
		panelHandle string
		sshHandle   string
		pinnedFP    string
	)
	prepRes := s.Jobs.updateAddNode(p.JobID, p, func(j *Job) NodeAddResult {
		if j.Goal != "add_node" || j.NodeAddMode != "ssh" {
			return attachJobMeta(NodeAddResult{OK: false, Code: "JOB_SCOPE_MISMATCH", Message: "该任务不是 ssh 节点扩容任务。"}, *j)
		}
		if j.Phase == "node_verified" && j.NodeVerified {
			return attachJobMeta(NodeAddResult{OK: true, Code: "NODE_VERIFIED", Message: "新节点已完成入网与验收。"}, *j)
		}
		m := s.memory(j.ID)
		if m.nodeCheck == "" || !m.fpApproved || m.pinnedFP == "" {
			return attachJobMeta(NodeAddResult{OK: false, Code: "SSH_CHECK_REQUIRED", Message: "请先完成 check 预检与指纹确认。", NextStep: "check"}, *j)
		}
		if p.CheckToken != "" && p.CheckToken != m.nodeCheck {
			return attachJobMeta(NodeAddResult{OK: false, Code: "CHECK_TOKEN_MISMATCH", Message: "预检令牌与当前会话不匹配，请重新执行 check。", NextStep: "check"}, *j)
		}
		if p.ApprovalID != "" && m.nodeAction == "node_add" && m.nodeApproval != "" && p.ApprovalID != m.nodeApproval {
			return attachJobMeta(NodeAddResult{OK: false, Code: "APPROVAL_MISMATCH", Message: "审批编号与当前扩容确认请求不匹配。"}, *j)
		}
		var pendingRes *NodeAddResult
		panelHandle, pendingRes = s.ensureSlotReady(ctx, j, m, "panel_auth")
		if pendingRes != nil {
			return attachJobMeta(*pendingRes, *j)
		}
		sshHandle, pendingRes = s.ensureSlotReady(ctx, j, m, "ssh")
		if pendingRes != nil {
			return attachJobMeta(*pendingRes, *j)
		}
		approved, res := s.checkNodeAddApproval(ctx, j, m, "node_add", "awaiting_node_add_approval", "NODE_ADD_CONFIRMATION_REQUIRED", nodeAddApprovalSummary(j, m))
		if !approved {
			if res.Code == "APPROVAL_DENIED" {
				if h := m.clearSlot("ssh"); h != "" {
					ex.ClearVaultHandle(h)
				}
				m.nodeCheck = ""
			}
			return attachJobMeta(*res, *j)
		}
		pinnedFP = m.pinnedFP
		j.move("joining_node")
		jobSnap = *j
		return NodeAddResult{OK: true, Code: "PROCEED"}
	})
	if prepRes.Code != "PROCEED" {
		return prepRes
	}
	return s.executeNodeAddJoin(ctx, jobSnap, panelHandle, sshHandle, pinnedFP, ex)
}

func (s *Service) executeNodeAddJoin(ctx context.Context, j Job, panelHandle, sshHandle, pinnedFP string, ex NodeAddExecutor) NodeAddResult {
	defer s.clearSlotAndVault(context.Background(), j.ID, "ssh", ex)
	resetCheck := func() {
		s.withSession(j.ID, func(m *session) {
			m.nodeCheck, m.nodeApproval, m.nodeAction = "", "", ""
		})
	}

	if ctx.Err() != nil {
		resetCheck()
		return attachJobMeta(NodeAddResult{OK: false, Code: "CANCELLED", Message: "本次扩容任务已取消。"}, j)
	}
	pf, err := ex.PreflightNodeSSH(ctx, sshHandle, pinnedFP)
	if err != nil || pf.Fingerprint == "" || pf.Fingerprint != pinnedFP {
		resetCheck()
		return attachJobMeta(NodeAddResult{OK: false, Code: "TARGET_CHANGED", Message: "目标节点主机指纹已变更，已中止入网且未执行安装。"}, j)
	}
	if pf.ExistingConflict {
		resetCheck()
		return attachJobMeta(NodeAddResult{OK: false, Code: "NODE_CONFLICT", Message: "目标节点已存在服务冲突，已中止入网。"}, j)
	}
	spec := NodeJoinTokenSpec{
		Name:        j.NodeName,
		Role:        j.NodeRole,
		Port:        j.NodePort,
		AutoPair:    j.AutoPair,
		LandingHost: j.LandingHost,
	}
	joinRes, err := ex.ExecuteNodeSSHJoin(ctx, panelHandle, sshHandle, pinnedFP, spec)
	if err != nil {
		resetCheck()
		code, retry := nodeAddErrCode(err)
		msg := "目标节点入网执行失败。"
		if code == "JOIN_TOKEN_EXPIRED" {
			msg = "一次性入网令牌已过期，请从 prepare/check 步骤重新发起重试。"
			retry = true
		}
		return attachJobMeta(NodeAddResult{OK: false, Code: code, Message: msg, Retryable: retry}, j)
	}
	if joinRes.PanelInstalled {
		resetCheck()
		return attachJobMeta(NodeAddResult{OK: false, Code: "SECOND_PANEL_FORBIDDEN", Message: "严禁在第 2 台节点安装第二个管理面板。"}, j)
	}
	if !joinRes.Joined {
		resetCheck()
		return attachJobMeta(NodeAddResult{OK: false, Code: "NODE_JOIN_FAILED", Message: "目标节点未完成注册。"}, j)
	}
	return s.finalizeNodeAdd(ctx, j, panelHandle, ex)
}

func (s *Service) finalizeNodeAdd(ctx context.Context, j Job, panelHandle string, ex NodeAddExecutor) NodeAddResult {
	if needsRelayPairing(j) && !j.RelayPaired {
		s.Jobs.updateAddNode(j.ID, NodeAddParams{}, func(cur *Job) NodeAddResult {
			cur.move("pairing_relay")
			return NodeAddResult{OK: true}
		})
		if err := ex.PairRelayNode(ctx, panelHandle, j.NodeName, j.LandingHost); err != nil {
			code, retry := nodeAddErrCode(err)
			return attachJobMeta(NodeAddResult{OK: false, Code: code, Message: "中继节点自动配对失败。", Retryable: retry}, j)
		}
		j.RelayPaired = true
	}
	s.Jobs.updateAddNode(j.ID, NodeAddParams{}, func(cur *Job) NodeAddResult {
		if j.RelayPaired {
			cur.RelayPaired = true
		}
		cur.move("verifying_node")
		return NodeAddResult{OK: true}
	})
	v, err := ex.PollAndVerifyNode(ctx, panelHandle, j.NodeName)
	if err != nil {
		code, retry := nodeAddErrCode(err)
		return attachJobMeta(NodeAddResult{OK: false, Code: code, Message: "新节点验收失败。", Retryable: retry}, j)
	}
	if !v.Joined {
		return attachJobMeta(NodeAddResult{OK: false, Code: "NODE_NOT_JOINED", Message: "总控面板尚未查到新节点，请稍后用 node status 查询。", NextStep: "node_status"}, j)
	}
	if !v.SubTokenUnchanged {
		return attachJobMeta(NodeAddResult{OK: false, Code: "SUB_TOKEN_CHANGED", Message: "总控原有订阅令牌发生变化，验收未通过。"}, j)
	}
	if !v.Verified {
		return attachJobMeta(NodeAddResult{OK: false, Code: "NODE_UNVERIFIED", Message: "新节点尚未通过健康验收。", NextStep: "node_status"}, j)
	}
	return s.Jobs.updateAddNode(j.ID, NodeAddParams{}, func(cur *Job) NodeAddResult {
		cur.RelayPaired = j.RelayPaired
		cur.NodeVerified = true
		cur.move("node_verified")
		s.withSession(cur.ID, func(m *session) {
			m.nodeCheck, m.nodeApproval, m.nodeAction = "", "", ""
		})
		return attachJobMeta(NodeAddResult{
			OK:                true,
			Code:              "NODE_VERIFIED",
			Message:           "新节点已注册到总控面板并通过健康验收。",
			SubTokenUnchanged: v.SubTokenUnchanged,
			NodeCount:         v.NodeCount,
			Health:            v.Health,
		}, *cur)
	})
}

func nodeStatusFromJob(j Job, code, msg, phase, next string) NodeStatusResult {
	return NodeStatusResult{
		OK:           true,
		Code:         code,
		Message:      msg,
		JobID:        j.ID,
		Goal:         j.Goal,
		Phase:        phase,
		Mode:         j.NodeAddMode,
		NodeName:     j.NodeName,
		NodeRole:     j.NodeRole,
		MasterOrigin: j.MasterOrigin,
		TargetHost:   j.TargetHost,
		RelayPaired:  j.RelayPaired,
		NextStep:     next,
	}
}

func (s *Service) resolvePanelHandleForStatus(ctx context.Context, j Job) (string, *NodeStatusResult) {
	var panelHandle string
	s.withSession(j.ID, func(m *session) {
		panelHandle = m.slotHandle("panel_auth")
	})
	if panelHandle != "" {
		return panelHandle, nil
	}
	res := s.Jobs.updateAddNode(j.ID, NodeAddParams{}, func(cur *Job) NodeAddResult {
		m := s.memory(cur.ID)
		h, pRes := s.ensureSlotReady(ctx, cur, m, "panel_auth")
		if pRes != nil {
			return attachJobMeta(*pRes, *cur)
		}
		panelHandle = h
		return NodeAddResult{OK: true, Code: "PROCEED"}
	})
	if res.Code == "PROCEED" {
		return panelHandle, nil
	}
	out := nodeStatusFromJob(j, res.Code, res.Message, res.Phase, res.NextStep)
	out.OK = res.OK
	out.ActionRequired = res.ActionRequired
	return "", &out
}

func (s *Service) NodeStatus(ctx context.Context, jobID string) NodeStatusResult {
	if ctx.Err() != nil {
		return NodeStatusResult{OK: false, Code: "CANCELLED", Message: "本次请求已取消。"}
	}
	if !ValidJobID(jobID) {
		return NodeStatusResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "job_id 格式无效。"}
	}
	j, err := s.Jobs.read(jobID)
	if err != nil || j.Goal != "add_node" {
		return NodeStatusResult{OK: false, Code: "JOB_NOT_FOUND", Message: "节点扩容任务不存在或已过期。"}
	}
	ex, ok := s.nodeAddExecutor()
	if !ok {
		return NodeStatusResult{OK: false, Code: "LOCAL_SERVICE_UNAVAILABLE", Message: "当前本机服务不支持 node status。"}
	}
	panelHandle, pendingRes := s.resolvePanelHandleForStatus(ctx, j)
	if pendingRes != nil {
		return *pendingRes
	}
	v, err := ex.PollAndVerifyNode(ctx, panelHandle, j.NodeName)
	if err != nil {
		code, _ := nodeAddErrCode(err)
		out := nodeStatusFromJob(j, code, "轮询总控面板失败。", j.Phase, "")
		out.OK = false
		return out
	}
	if !v.Joined {
		s.Jobs.updateAddNode(j.ID, NodeAddParams{}, func(cur *Job) NodeAddResult {
			cur.move("awaiting_node_join")
			j = *cur
			return NodeAddResult{OK: true}
		})
		return nodeStatusFromJob(j, "AWAITING_NODE_JOIN", "新节点尚未回连总控面板，请稍后重试。", "awaiting_node_join", "node_status")
	}
	if needsRelayPairing(j) && !j.RelayPaired {
		if err := ex.PairRelayNode(ctx, panelHandle, j.NodeName, j.LandingHost); err != nil {
			code, _ := nodeAddErrCode(err)
			out := nodeStatusFromJob(j, code, "中继节点自动配对失败。", j.Phase, "")
			out.OK, out.Joined = false, true
			return out
		}
		j.RelayPaired = true
		s.Jobs.updateAddNode(j.ID, NodeAddParams{}, func(cur *Job) NodeAddResult {
			cur.RelayPaired = true
			cur.move("pairing_relay")
			return NodeAddResult{OK: true}
		})
	}
	if !v.SubTokenUnchanged {
		out := nodeStatusFromJob(j, "SUB_TOKEN_CHANGED", "总控原有订阅令牌发生变化，验收未通过。", j.Phase, "")
		out.OK, out.Joined, out.Health = false, true, v.Health
		return out
	}
	if !v.Verified {
		out := nodeStatusFromJob(j, "VERIFYING_NODE", "新节点已注册，正在等待健康验收。", "verifying_node", "node_status")
		out.Joined, out.SubTokenUnchanged, out.Health = true, v.SubTokenUnchanged, v.Health
		return out
	}
	s.Jobs.updateAddNode(j.ID, NodeAddParams{}, func(cur *Job) NodeAddResult {
		cur.RelayPaired = j.RelayPaired
		cur.NodeVerified = true
		cur.move("node_verified")
		j = *cur
		return NodeAddResult{OK: true}
	})
	out := nodeStatusFromJob(j, "NODE_VERIFIED", "新节点已完成注册并通过健康验收。", "node_verified", "")
	out.Joined, out.Verified, out.SubTokenUnchanged, out.Health = true, true, v.SubTokenUnchanged, v.Health
	return out
}
