package agent

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

type Fields = map[string]any

type Result struct {
	OK       bool     `json:"ok"`
	Mode     string   `json:"mode"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	State    Fields   `json:"state"`
	Next     []string `json:"next_actions"`
	Confirm  bool     `json:"requires_confirmation"`
	Evidence Evidence `json:"evidence"`
}

type Input struct {
	JobID  string
	Slot   string
	Action string
	Intent string
	Limit  int
}

func reply(ok bool, code, msg string, next ...string) Result {
	if next == nil {
		next = []string{}
	}
	return Result{OK: ok, Mode: "live", Code: code, Message: msg, State: Fields{}, Next: next}
}
func invalid() Result {
	return reply(false, "CLI_INVALID_ARGS", "参数无效，请按命令定义填写。")
}
func missing() Result {
	return reply(false, "JOB_NOT_FOUND", "任务不存在、已过期或校验失败。请核对任务编号。", "status")
}
func storeFailure() Result {
	return reply(false, "JOB_STORE_FAILED", "无法可靠保存任务进度，请核查本机状态再继续。", "status")
}
func unavailable() Result {
	return reply(false, "LOCAL_SERVICE_UNAVAILABLE", "本机服务不可用或不兼容，请检查本机 OwnLine 版本。", "doctor")
}
func needAuth() Result {
	return reply(false, "CREDENTIAL_REQUIRED", "请在本机安全输入页重新授权。不要在对话中发送凭据。", "vault_request")
}
func attention() Result {
	return reply(false, "RECONCILE_REQUIRED", "远端可能已经变更。请核对原任务和面板，禁止自动重复安装。", "status", "vault_request")
}
func pending(code, msg, next string) Result {
	res := reply(true, code, msg, next)
	res.Confirm = true
	return res
}
func attach(r Result, j Job) Result {
	r.State["job_id"] = j.ID
	r.State["phase"] = j.Phase
	r.State["goal"] = j.Goal
	r.State["expires_at"] = j.Expires
	r.State["plan_digest"] = j.PlanDigest
	if j.Device != "" {
		r.State["device_id"] = j.Device
	}
	r.Evidence = j.Evidence
	if r.Evidence.VerifiedAt > 0 && (r.Evidence.VerifiedAt < time.Now().Unix()-300 || r.Evidence.VerifiedAt > time.Now().Unix()+5) {
		r.Evidence.Egress = false
		if j.Phase == "egress_verified" {
			r.State["phase"] = "challenge_pending"
			r.Next = []string{"verify_device"}
		}
	}
	return r
}

// No credentials, handles, raw tool inputs or panel URLs in the job journal.
type slotState struct {
	request string
	handle  string
}

type session struct {
	mu                                             sync.Mutex
	slot, request, handle, check, approval, action string
	slots                                          map[string]*slotState
	pinnedFP                                       string
	hostKeyType                                    string
	fpApproved                                     bool
	nodeCheck                                      string
	nodeApproval                                   string
	nodeAction                                     string
	updated                                        time.Time
}

func (m *session) ensureSlotLocked(slot string) *slotState {
	if m.slots == nil {
		m.slots = map[string]*slotState{}
	}
	st := m.slots[slot]
	if st == nil {
		st = &slotState{}
		m.slots[slot] = st
	}
	return st
}

func (m *session) slotHandle(slot string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.slots != nil {
		if st := m.slots[slot]; st != nil && st.handle != "" {
			return st.handle
		}
	}
	if m.slot == slot {
		return m.handle
	}
	return ""
}

func (m *session) slotRequest(slot string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.slots != nil {
		if st := m.slots[slot]; st != nil && st.request != "" {
			return st.request
		}
	}
	if m.slot == slot {
		return m.request
	}
	return ""
}

func (m *session) setSlotRequest(slot, reqID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.ensureSlotLocked(slot)
	st.request = reqID
	st.handle = ""
	if m.slot == slot {
		m.request = ""
		m.handle = ""
	}
}

func (m *session) setSlotHandle(slot, handle string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.ensureSlotLocked(slot)
	st.handle = handle
	st.request = ""
	if m.slot == slot {
		m.handle = ""
		m.request = ""
	}
}

func (m *session) clearSlot(slot string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var handle string
	if m.slots != nil {
		if st := m.slots[slot]; st != nil {
			handle = st.handle
		}
		delete(m.slots, slot)
	}
	if handle == "" && m.slot == slot {
		handle = m.handle
	}
	if m.slot == slot {
		m.slot, m.request, m.handle = "", "", ""
	}
	return handle
}

type Service struct {
	Jobs            Jobs
	Control         Control
	Version         string
	mu              sync.Mutex
	sessions        map[string]*session
	runningNodeAdds map[string]bool
}

func NewService(version string, control Control) *Service {
	return &Service{
		Version:         version,
		Control:         control,
		Jobs:            Jobs{Dir: filepath.Join(filepath.Dir(localsetup.DefaultStatePath()), "jobs")},
		sessions:        map[string]*session{},
		runningNodeAdds: map[string]bool{},
	}
}

func (s *Service) claimNodeAdd(jobID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runningNodeAdds == nil {
		s.runningNodeAdds = map[string]bool{}
	}
	if s.runningNodeAdds[jobID] {
		return false
	}
	s.runningNodeAdds[jobID] = true
	return true
}

func (s *Service) releaseNodeAdd(jobID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.runningNodeAdds, jobID)
}

func Doctor(version string) Fields {
	ob, e1 := contracts.LoadOnboarding()
	cat, e2 := contracts.LoadErrors()
	deps, e3 := contracts.LoadDependencies()
	bundle := len(assets.LocalSetupHTML()) > 0 && len(assets.LocalVaultHTML()) > 0 && len(assets.DeployPayloadTarGz()) > 0 && len(assets.OwnLineSkillMD()) > 0
	valid := e1 == nil && e2 == nil && e3 == nil && len(ob.VPSOptions) > 0 && len(cat.Errors) > 0 && len(deps.Components) >= 2
	return Fields{"ok": bundle && valid, "checked": true, "bundle_ready": bundle, "contracts_ready": valid, "version": version, "arch": runtime.GOARCH, "platform": runtime.GOOS, "go_version": runtime.Version(), "runtime": "go", "frozen": true, "ca_bundle_ready": true, "gui_available": localsetup.IsGUIAvailable(), "daemon_running": localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath()) != nil, "linux_servers_bundled": sshkit.HasBundledServers()}
}

var (
	validRequest     = regexp.MustCompile(`^vr_[0-9a-f]{32}$`)
	validHandle      = regexp.MustCompile(`^vh_[0-9a-f]{32}$`)
	validRef         = regexp.MustCompile(`^[a-zA-Z0-9_-]{12,128}$`)
	validHostKeyType = regexp.MustCompile(`^[A-Za-z0-9._@-]{2,64}$`)
	validStage       = regexp.MustCompile(`^(recheck|connect|upload|preflight|dependencies|core|deploy|address|config|tuning|firewall|gateway|services|selfcheck|server_verify|delivery_verify|cleanup)$`)
)

func text(v Fields, k string) string  { x, _ := v[k].(string); return x }
func number(v Fields, k string) int64 { x, _ := v[k].(float64); return int64(x) }

func sessionState(v Fields) string {
	switch state := text(v, "state"); state {
	case "idle", "running", "attention", "done", "cancelled":
		return state
	}
	return "unknown"
}

func deliveryEvidence(d Fields) Evidence {
	return Evidence{HTTPS: d["https_ok"] == true, Login: d["login_ok"] == true, Subscription: d["subscription_ok"] == true}
}
func (e Evidence) delivered() bool { return e.HTTPS && e.Login && e.Subscription }

// SafeStatus also protects callers running against an older local daemon.
// Build a new object rather than trying to blacklist private fields.
func SafeStatus(v Fields) Fields {
	state := sessionState(v)
	safe := Fields{"state": state, "ok": state != "unknown", "daemon_running": true}
	if stage := text(v, "stage"); validStage.MatchString(stage) {
		safe["stage"] = stage
	}
	if id := text(v, "job_id"); ValidJobID(id) {
		safe["job_id"] = id
	}
	d, _ := v["delivery"].(Fields)
	e := deliveryEvidence(d)
	if state == "done" && !e.delivered() {
		safe["state"] = "attention"
		safe["error_code"] = "DELIVERY_UNVERIFIED"
	}
	if d != nil {
		view := Fields{"https_ok": e.HTTPS, "login_ok": e.Login, "subscription_ok": e.Subscription}
		if raw := text(d, "ip"); net.ParseIP(raw) != nil {
			view["ip"] = raw
		}
		if origin, err := sshkit.PanelOrigin(text(d, "dashboard_url")); err == nil {
			view["dashboard_url"] = origin + "/"
		}
		if user := text(d, "username"); user != "" && len(user) <= 64 && !strings.ContainsAny(user, ":\r\n") {
			view["username"] = user
		}
		if initPW := text(d, "initial_password"); initPW != "" && len(initPW) <= 128 && !strings.ContainsAny(initPW, "\r\n") {
			view["initial_password"] = initPW
		}
		safe["delivery"] = view
	}
	return safe
}

func (s *Service) state(ctx context.Context) Fields {
	status, data := s.Control.Request(ctx, "/api/agent/status", nil)
	if status == 404 {
		status, data = s.Control.Request(ctx, "/api/status", nil)
	}
	if status != 200 {
		return Fields{"state": "idle", "daemon_running": false}
	}
	return SafeStatus(data)
}

func (s *Service) Execute(ctx context.Context, name string, in Input) Result {
	if ctx.Err() != nil {
		return reply(false, "CANCELLED", "本次请求已取消。")
	}
	switch name {
	case "doctor":
		data := Doctor(s.Version)
		r := reply(true, "DOCTOR_READY", "本地环境已检查。", "status")
		if data["ok"] != true {
			r = reply(false, "DOCTOR_FAILED", "本地安装包或契约不完整。")
		}
		r.State = data
		return r
	case "status", "logs", "plan_intent":
		return s.observe(ctx, name, in)
	case "vault_request", "ssh_check", "install", "apply", "create_device_pairing", "verify_device":
	default:
		return invalid()
	}
	if name != "vault_request" && !ValidJobID(in.JobID) {
		return invalid()
	}
	if name == "vault_request" && in.Slot != "ssh" && in.Slot != "panel_auth" {
		return invalid()
	}
	return s.Jobs.update(in.JobID, in.Slot, func(j *Job) Result {
		if ctx.Err() != nil {
			return attach(reply(false, "CANCELLED", "本次请求已取消。"), *j)
		}
		if j.Phase == "cancelled" || j.Phase == "revoked" || j.Phase == "expired" {
			return attach(reply(false, "JOB_CLOSED", "任务已结束，请检查已有状态。"), *j)
		}
		m := s.memory(j.ID)
		r := s.advance(ctx, name, in, j, m)
		return attach(r, *j)
	})
}

// The per-job file lock in Jobs.update also serializes access to a session.
func (s *Service) memory(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, m := range s.sessions {
		if now.Sub(m.updated) > 30*time.Minute {
			delete(s.sessions, k)
		}
	}
	m := s.sessions[id]
	if m == nil {
		m = &session{}
		s.sessions[id] = m
	}
	m.updated = now
	return m
}

func (s *Service) observe(ctx context.Context, name string, in Input) Result {
	var j Job
	var err error
	if in.JobID != "" {
		j, err = s.Jobs.read(in.JobID)
		if err != nil {
			return missing()
		}
	}
	switch name {
	case "plan_intent":
		if strings.TrimSpace(in.Intent) == "" {
			return invalid()
		}
		verified := j.Panel != "" && j.Evidence.delivered() && j.Phase != "cancelled"
		if j.ID == "" {
			snap := s.state(ctx)
			if d, ok := snap["delivery"].(Fields); ok {
				verified = snap["state"] == "done" && deliveryEvidence(d).delivered()
			}
		}
		plan := PlanIntent(in.Intent, verified)
		r := reply(true, "PLAN_READY", "只读建议。先确认已有资源，不会购买或修改服务器。", "vault_request")
		if plan.Goal == "clarify_resources" {
			r.Next = []string{}
			r.Message = "请先确认是使用现有面板还是接入空白服务器。"
		}
		if plan.Goal == "inspect" {
			r.Next = []string{"doctor", "status"}
		}
		r.State = Fields{"plan": plan, "step_count": len(plan.Steps)}
		return r
	case "logs":
		if in.Limit == 0 {
			in.Limit = 20
		}
		if in.Limit < 1 || in.Limit > 50 {
			return invalid()
		}
		r := reply(true, "LOGS_READY", "只返回已知事件及阶段，不包含原始日志。")
		if j.ID != "" {
			events := j.History[max(0, len(j.History)-in.Limit):]
			r.State = Fields{"events": events, "event_count": len(events)}
			return attach(r, j)
		}
		events := SafeEvents(localsetup.NewDiagLogger(localsetup.DefaultDiagLogPath()).ReadRecent(in.Limit))
		r.State = Fields{"events": events, "event_count": len(events)}
		return r
	}
	if j.ID == "" {
		r := reply(true, "STATUS_READY", "已读取本地安装服务状态。", "plan_intent")
		r.State = s.state(ctx)
		if d, ok := r.State["delivery"].(Fields); ok {
			r.Evidence = deliveryEvidence(d)
		}
		r.State["jobs"] = s.recent()
		return r
	}
	if j.Phase == "installing" || j.Phase == "cancel_pending" {
		return s.Jobs.update(j.ID, "", func(cur *Job) Result {
			if cur.Phase != "installing" && cur.Phase != "cancel_pending" {
				return attach(snapshot(*cur), *cur)
			}
			return attachAfter(s.reconcile(ctx, cur), cur)
		})
	}
	r := snapshot(j)
	if j.Started && j.Phase == "delivery_verified" {
		r = s.deliverySnapshot(ctx, j)
	}
	return attach(r, j)
}

func (s *Service) deliverySnapshot(ctx context.Context, j Job) Result {
	r := snapshot(j)
	if j.Started && j.Phase == "delivery_verified" {
		// The daemon still owns the receipt. Expose its safe fields only for
		// the verified job and panel, without copying addresses to disk.
		if v, matches := s.installStatus(ctx, j); matches && sessionState(v) == "done" {
			d, _ := v["delivery"].(Fields)
			origin, err := sshkit.PanelOrigin(text(d, "dashboard_url"))
			if err == nil && digest(origin) == j.Panel && deliveryEvidence(d).delivered() {
				r.State["delivery"] = SafeStatus(v)["delivery"]
			}
		}
	}
	return r
}

func attachAfter(r Result, j *Job) Result { return attach(r, *j) }
func snapshot(j Job) Result {
	var next string
	switch j.Phase {
	case "created":
		next = "vault_request"
	case "awaiting_ssh", "awaiting_panel_auth":
		next = "vault_request"
	case "ssh_ready", "awaiting_fingerprint":
		next = "ssh_check"
	case "checked", "awaiting_install":
		next = "install"
	case "panel_ready", "awaiting_verify", "verifying":
		next = "apply"
	case "delivery_verified", "awaiting_pair":
		next = "create_device_pairing"
	case "pairing_created", "paired", "subscription_fetched", "challenge_pending", "egress_verified":
		next = "verify_device"
	case "attention":
		return attention()
	case "installing", "cancel_pending":
		next = "status"
	case "awaiting_ssh_vault":
		next = "vault_request"
	case "awaiting_node_join", "joining_node", "pairing_relay", "verifying_node":
		next = "node_status"
	case "awaiting_fingerprint_approval", "awaiting_node_add_approval":
		next = "node_add"
	}
	r := reply(true, "STATUS_READY", "已读取任务检查点。")
	if next != "" {
		r.Next = []string{next}
	}
	r.Confirm = strings.HasPrefix(j.Phase, "awaiting_")
	return r
}

func (s *Service) recent() []Fields {
	entries, _ := os.ReadDir(s.Jobs.Dir)
	jobs := []Fields{}
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		j, err := s.Jobs.read(strings.TrimSuffix(f.Name(), ".json"))
		if err == nil {
			jobs = append(jobs, Fields{"job_id": j.ID, "phase": attach(snapshot(j), j).State["phase"], "created_at": j.Created, "goal": j.Goal})
		}
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i]["created_at"].(int64) > jobs[k]["created_at"].(int64) })
	return jobs[:min(10, len(jobs))]
}

func SafeEvents(in []Fields) []Fields {
	out := []Fields{}
	for _, v := range in {
		event := text(v, "event")
		switch event {
		case "local_ui_started", "local_ui_stopped", "local_cli_doctor", "local_update_checked", "skill_auto_registered", "vault_request_created", "vault_submitted", "vault_cancelled", "vault_consumed", "vault_expired", "vault_cleared", "ssh_check_started", "ssh_check_passed", "ssh_check_failed", "ssh_fingerprint_prompted", "install_started", "install_stage_changed", "install_done", "install_attention", "ux_episode_recorded", "topology_plan_started", "topology_plan_completed", "topology_plan_failed", "capability_started", "capability_succeeded", "capability_failed":
		default:
			continue
		}
		entry := Fields{"event": event}
		if ts, err := time.Parse(time.RFC3339, text(v, "ts")); err == nil {
			entry["ts"] = ts.UTC().Format(time.RFC3339)
		}
		out = append(out, entry)
	}
	return out
}
