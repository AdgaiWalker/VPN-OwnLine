package localsetup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

var stageLabels = map[string]string{
	"recheck":         "复核服务器身份和安装条件",
	"connect":         "建立安装连接",
	"upload":          "传输安装程序",
	"preflight":       "检查服务器运行环境",
	"dependencies":    "安装系统依赖和管理网关",
	"core":            "下载并校验代理核心",
	"deploy":          "部署后台程序和连接检查依赖",
	"address":         "确认公网地址和域名",
	"config":          "生成并校验代理配置",
	"tuning":          "配置网络参数",
	"firewall":        "配置服务器防火墙",
	"gateway":         "配置管理入口",
	"services":        "启动服务并申请 HTTPS 证书",
	"selfcheck":       "执行服务器安装自检",
	"server_verify":   "验收服务器双协议出网",
	"delivery_verify": "从本机校验 HTTPS、登录和订阅",
	"cleanup":         "清理临时安装文件",
}

var stageOrder = []string{
	"recheck", "connect", "upload", "preflight", "dependencies", "core", "deploy",
	"address", "config", "tuning", "firewall", "gateway", "services", "selfcheck",
	"server_verify", "delivery_verify", "cleanup",
}

type jobBinding struct {
	jobID, digest string
}

type checkedTarget struct {
	binding     jobBinding
	target      sshkit.Target
	creds       sshkit.Credentials
	hostKeyType string
	machineID   string
	arch        string
	createdAt   time.Time
}

type stageEntry struct {
	code    string
	started time.Time
}

type Session struct {
	binding jobBinding
	cancel  context.CancelFunc
	// The browser receipt is private, only a typed projection is sent in Status.
	receipt      map[string]any
	mu           sync.Mutex
	checker      func(context.Context, sshkit.Target, sshkit.Credentials, bool) (map[string]any, error)
	installer    func(context.Context, sshkit.InstallRequest, func(string)) (sshkit.InstallResult, error)
	targets      map[string]*checkedTarget
	trustedHosts map[string]string
	hostKeyType  string
	diag         *DiagLogger
	state        map[string]any
	history      []stageEntry
	finished     *time.Time
}

func hostTrustKey(t sshkit.Target) string {
	return strings.ToLower(t.Host) + "\x00" + strings.ToLower(t.Address) + "\x00" + strconv.Itoa(t.Port)
}

func hostKeyAccepted(err error) bool {
	if err == nil {
		return true
	}
	var p *sshkit.Problem
	if !errors.As(err, &p) {
		return false
	}
	switch p.Code {
	case "REMOTE_CHECK_FAILED", "REMOTE_RESPONSE_INVALID", "SSH_AUTH_FAILED":
		return true
	default:
		return false
	}
}

func (s *Session) SetDiag(d *DiagLogger) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.diag == nil {
		s.diag = d
	}
}

func NewSession(
	checker func(context.Context, sshkit.Target, sshkit.Credentials, bool) (map[string]any, error),
	installer func(context.Context, sshkit.InstallRequest, func(string)) (sshkit.InstallResult, error),
) *Session {
	if checker == nil {
		checker = sshkit.CheckController
	}
	if installer == nil {
		installer = sshkit.InstallController
	}
	return &Session{
		checker:      checker,
		installer:    installer,
		targets:      make(map[string]*checkedTarget),
		trustedHosts: make(map[string]string),
		state:        map[string]any{"state": "idle"},
	}
}

func stageIndex(code string) int {
	for i, c := range stageOrder {
		if c == code {
			return i
		}
	}
	return -1
}

func (s *Session) Report(stage string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state["state"] != "running" {
		return
	}
	idx := stageIndex(stage)
	if idx < 0 {
		return
	}
	if len(s.history) == 0 || idx > stageIndex(s.history[len(s.history)-1].code) {
		s.history = append(s.history, stageEntry{code: stage, started: time.Now()})
	}
}

func (s *Session) Check(ctx context.Context, target sshkit.Target, creds sshkit.Credentials, autoUser bool) (map[string]any, error) {
	return s.check(ctx, target, creds, autoUser, jobBinding{})
}

func (s *Session) check(ctx context.Context, target sshkit.Target, creds sshkit.Credentials, autoUser bool, binding jobBinding) (map[string]any, error) {
	s.mu.Lock()
	if s.state["state"] == "running" {
		s.mu.Unlock()
		return nil, &InstallError{Message: "安装正在进行，请等待原任务结束"}
	}
	s.mu.Unlock()

	var trustKey, suppliedFP string
	if binding.jobID == "" {
		if norm, nerr := sshkit.NormalizeTarget(target); nerr == nil {
			trustKey = hostTrustKey(norm)
			if norm.Fingerprint == "" {
				s.mu.Lock()
				if saved := s.trustedHosts[trustKey]; saved != "" {
					target.Fingerprint = saved
				}
				s.mu.Unlock()
			} else {
				suppliedFP = norm.Fingerprint
			}
		}
	}

	res, err := s.checker(ctx, target, creds, autoUser)
	if binding.jobID == "" && trustKey != "" && suppliedFP != "" && hostKeyAccepted(err) {
		fpMatched := err != nil
		if err == nil {
			fpMatched = res["fingerprint"] == suppliedFP
		}
		if fpMatched {
			s.mu.Lock()
			if _, exists := s.trustedHosts[trustKey]; exists || len(s.trustedHosts) < 128 {
				s.trustedHosts[trustKey] = suppliedFP
			}
			s.mu.Unlock()
		}
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{"result": res}
	if res["ready_for_install"] == true {
		if binding.jobID != "" && (target.Fingerprint == "" || target.Fingerprint != res["fingerprint"]) {
			return nil, &InstallError{Message: "主机身份未确认"}
		}
		buf := make([]byte, 16)
		_, _ = rand.Read(buf)
		tok := hex.EncodeToString(buf)
		pinned := target
		if a, ok := res["address"].(string); ok && a != "" {
			pinned.Address = a
		}
		if u, ok := res["username"].(string); ok && u != "" {
			pinned.Username = u
		}
		if fp, ok := res["fingerprint"].(string); ok && fp != "" {
			pinned.Fingerprint = fp
		}
		rawHKType, _ := res["host_key_type"].(string)
		hkType := sshkit.FormatHostKeyType(rawHKType)
		mid, _ := res["machine_id"].(string)
		arch, _ := res["architecture"].(string)
		s.mu.Lock()
		if len(s.targets) >= 32 || s.state["state"] != "idle" {
			s.mu.Unlock()
			return nil, &InstallError{Message: "预检已达上限或安装任务已存在"}
		}
		s.targets[tok] = &checkedTarget{
			binding:     binding,
			target:      pinned,
			creds:       creds,
			hostKeyType: hkType,
			machineID:   mid,
			arch:        arch,
			createdAt:   time.Now(),
		}
		s.mu.Unlock()
		time.AfterFunc(15*time.Minute, func() { s.mu.Lock(); delete(s.targets, tok); s.mu.Unlock() })
		out["check_token"] = tok
	}
	return out, nil
}

func (s *Session) Start(token string) error {
	return s.start(token, jobBinding{})
}

func (s *Session) start(token string, binding jobBinding) error {
	s.mu.Lock()
	if s.state["state"] != "idle" {
		s.mu.Unlock()
		return &InstallError{Message: "已有安装任务，请查看原任务状态"}
	}
	ct, ok := s.targets[token]
	if ok && ct.binding != binding {
		s.mu.Unlock()
		return &InstallError{Message: "预检令牌不属于本任务"}
	}
	if !ok || time.Since(ct.createdAt) > 15*time.Minute {
		delete(s.targets, token)
		s.mu.Unlock()
		return &InstallError{Message: "安装令牌无效或已过期，请重新检查服务器"}
	}
	clear(s.targets)
	s.binding = binding
	s.hostKeyType = ct.hostKeyType
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
	s.cancel = cancel
	s.state = map[string]any{"state": "running"}
	s.history = []stageEntry{{code: "recheck", started: time.Now()}}
	s.finished = nil
	s.mu.Unlock()

	go s.runInstall(ctx, ct, cancel)
	return nil
}

func (s *Session) runInstall(ctx context.Context, ct *checkedTarget, cancel context.CancelFunc) {
	defer func() {
		ct.creds = sshkit.Credentials{}
	}()
	defer cancel()

	res, err := s.installer(ctx, sshkit.InstallRequest{
		Target:       ct.target,
		Creds:        ct.creds,
		MachineID:    ct.machineID,
		Architecture: ct.arch,
	}, s.Report)

	now := time.Now()
	s.mu.Lock()
	s.finished = &now
	s.cancel = nil
	s.receipt = res.Delivery
	s.state = map[string]any{"state": "attention", "remote_may_have_changed": true}
	lastCode := "recheck"
	elapsedSec := 0
	if len(s.history) > 0 {
		lastCode = s.history[len(s.history)-1].code
		elapsedSec = maxInt(0, int(now.Sub(s.history[0].started).Seconds()))
	}
	finalState := "attention"
	finalCode := ""
	switch {
	case ctx.Err() != nil:
		finalCode = "INSTALL_CANCELLED"
		if ctx.Err() == context.DeadlineExceeded {
			finalCode = "INSTALL_TIMEOUT"
		}
		s.state["error_code"] = finalCode
		s.state["message"] = "本地任务已停止。远端可能已发生变更，请先核对现有服务，不要重复安装。"
	case err != nil:
		finalCode = "INSTALL_FAILED"
		s.state["error_code"] = finalCode
		s.state["message"] = fmt.Sprintf("在“%s”阶段未完成，请核对服务器状态，不要重复安装。", stageLabels[lastCode])
	case !res.Verified || res.Delivery["https_ok"] != true || res.Delivery["login_ok"] != true || res.Delivery["subscription_ok"] != true:
		finalCode = "DELIVERY_UNVERIFIED"
		s.state["error_code"] = finalCode
		s.state["message"] = "服务器已启动，面板或订阅仍待验证。请先保存下方账号和初始密码，等待证书签发后点「重新验证」，不要重复安装。"
	default:
		finalState = "done"
		s.state = map[string]any{"state": "done"}
	}
	diag := s.diag
	s.mu.Unlock()
	if diag != nil {
		detail := map[string]any{
			"state":           finalState,
			"stage":           lastCode,
			"elapsed_seconds": elapsedSec,
		}
		if finalCode != "" {
			detail["code"] = finalCode
		}
		diag.Emit("install_done", detail)
	}
}

func (s *Session) privateReceipt() (jobBinding, map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.binding, s.receipt
}

func (s *Session) ReverifyDelivery(ctx context.Context, transport http.RoundTripper) (map[string]any, error) {
	s.mu.Lock()
	if s.state["state"] == "running" {
		s.mu.Unlock()
		return nil, &InstallError{Message: "INSTALL_RUNNING"}
	}
	v := s.receipt
	dashURL := textField(v, "dashboard_url")
	pw := textField(v, "password")
	if v == nil || dashURL == "" || pw == "" {
		s.mu.Unlock()
		return nil, &InstallError{Message: "RECEIPT_UNAVAILABLE"}
	}
	username := textField(v, "username")
	if username == "" {
		username = "admin"
	}
	subToken := textField(v, "sub_token")
	s.mu.Unlock()

	client, err := sshkit.NewPanelClient(map[string]string{
		"dashboard_url": dashURL,
		"username":      username,
		"password":      pw,
	}, transport)
	if err != nil {
		return nil, &InstallError{Message: "RECEIPT_UNAVAILABLE"}
	}
	vctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ev := client.Verify(vctx, subToken)

	s.mu.Lock()
	if s.state["state"] == "running" || s.receipt == nil || textField(s.receipt, "dashboard_url") != dashURL || textField(s.receipt, "password") != pw {
		status := s.statusLocked()
		s.mu.Unlock()
		return status, nil
	}
	s.receipt["https_ok"] = ev.HTTPS
	s.receipt["login_ok"] = ev.Login
	s.receipt["subscription_ok"] = ev.Subscription
	s.receipt["panel_change_required"] = ev.RequiresChange
	reverifiedDone := ev.HTTPS && ev.Login && ev.Subscription
	if reverifiedDone {
		s.state = map[string]any{"state": "done"}
	} else {
		s.state = map[string]any{
			"state":                   "attention",
			"remote_may_have_changed": true,
			"error_code":              "DELIVERY_UNVERIFIED",
			"message":                 "面板或订阅仍待验证，请稍等片刻再点「重新验证」，不要重复安装。",
		}
	}
	diag := s.diag
	status := s.statusLocked()
	s.mu.Unlock()
	if diag != nil && reverifiedDone {
		diag.Emit("install_done", map[string]any{"state": "done", "reverified": true})
	}
	return status, nil
}

func (s *Session) Status() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *Session) statusLocked() map[string]any {
	out := make(map[string]any, len(s.state)+5)
	for k, v := range s.state {
		out[k] = v
	}
	if s.binding.jobID != "" {
		out["job_id"] = s.binding.jobID
		out["plan_digest"] = s.binding.digest
	}
	if s.hostKeyType != "" {
		out["host_key_type"] = s.hostKeyType
	}
	if v := s.receipt; v != nil {
		d := map[string]any{}
		for _, k := range []string{"https_ok", "login_ok", "subscription_ok", "panel_change_required"} {
			d[k] = v[k] == true
		}
		if raw, ok := v["dashboard_url"].(string); ok {
			if origin, e := sshkit.PanelOrigin(raw); e == nil {
				d["dashboard_url"] = origin + "/"
			}
		}
		if ip, ok := v["ip"].(string); ok && net.ParseIP(ip) != nil {
			d["ip"] = ip
		}
		pw, _ := v["password"].(string)
		username, _ := v["username"].(string)
		if username == "" && (d["dashboard_url"] != nil || pw != "") {
			username = "admin"
		}
		if username != "" {
			d["username"] = username
		}
		if pw != "" {
			d["initial_password"] = pw
		}
		d["can_collect"] = pw != ""
		out["delivery"] = d
	}
	if len(s.history) > 0 {
		now := time.Now()
		if s.finished != nil {
			now = *s.finished
		}
		last := s.history[len(s.history)-1]
		out["stage"] = last.code
		out["stage_label"] = stageLabels[last.code]
		out["elapsed_seconds"] = maxInt(0, int(now.Sub(s.history[0].started).Seconds()))
		out["stage_elapsed_seconds"] = maxInt(0, int(now.Sub(last.started).Seconds()))
		stages := make([]map[string]any, 0, len(s.history))
		for i, st := range s.history {
			end := now
			if i+1 < len(s.history) {
				end = s.history[i+1].started
			}
			stState := out["state"]
			if i+1 < len(s.history) || out["state"] == "done" {
				stState = "done"
			}
			stages = append(stages, map[string]any{
				"code":            st.code,
				"label":           stageLabels[st.code],
				"elapsed_seconds": maxInt(0, int(end.Sub(st.started).Seconds())),
				"state":           stState,
			})
		}
		out["stages"] = stages
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

type InstallError struct {
	Message string
}

func (e *InstallError) Error() string { return e.Message }
