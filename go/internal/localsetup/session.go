package localsetup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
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

type checkedTarget struct {
	target    sshkit.Target
	creds     sshkit.Credentials
	machineID string
	arch      string
	createdAt time.Time
}

type stageEntry struct {
	code    string
	started time.Time
}

type Session struct {
	mu       sync.Mutex
	checker  func(context.Context, sshkit.Target, sshkit.Credentials, bool) (map[string]any, error)
	installer func(context.Context, sshkit.InstallRequest, func(string)) (sshkit.InstallResult, error)
	targets  map[string]*checkedTarget
	state    map[string]any
	history  []stageEntry
	finished *time.Time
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
		checker:   checker,
		installer: installer,
		targets:   make(map[string]*checkedTarget),
		state:     map[string]any{"state": "idle"},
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
	s.mu.Lock()
	if s.state["state"] == "running" {
		s.mu.Unlock()
		return nil, &InstallError{Message: "安装正在进行，请等待原任务结束"}
	}
	s.mu.Unlock()

	res, err := s.checker(ctx, target, creds, autoUser)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"result": res}
	if res["ready_for_install"] == true {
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
		mid, _ := res["machine_id"].(string)
		arch, _ := res["architecture"].(string)
		s.mu.Lock()
		s.targets[tok] = &checkedTarget{
			target:    pinned,
			creds:     creds,
			machineID: mid,
			arch:      arch,
			createdAt: time.Now(),
		}
		s.mu.Unlock()
		out["check_token"] = tok
	}
	return out, nil
}

func (s *Session) Start(token string) error {
	s.mu.Lock()
	if s.state["state"] != "idle" {
		s.mu.Unlock()
		return &InstallError{Message: "已有安装任务，请查看原任务状态"}
	}
	ct, ok := s.targets[token]
	if !ok || time.Since(ct.createdAt) > 15*time.Minute {
		delete(s.targets, token)
		s.mu.Unlock()
		return &InstallError{Message: "安装令牌无效或已过期，请重新检查服务器"}
	}
	delete(s.targets, token)
	s.state = map[string]any{"state": "running"}
	s.history = []stageEntry{{code: "recheck", started: time.Now()}}
	s.finished = nil
	s.mu.Unlock()

	go s.runInstall(ct)
	return nil
}

func (s *Session) runInstall(ct *checkedTarget) {
	defer func() {
		ct.creds = sshkit.Credentials{}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
	defer cancel()

	res, err := s.installer(ctx, sshkit.InstallRequest{
		Target:       ct.target,
		Creds:        ct.creds,
		MachineID:    ct.machineID,
		Architecture: ct.arch,
	}, s.Report)

	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || !res.Verified {
		lastCode := "recheck"
		if len(s.history) > 0 {
			lastCode = s.history[len(s.history)-1].code
		}
		s.state = map[string]any{
			"state":      "attention",
			"error_code": "INSTALL_FAILED",
			"message":    fmt.Sprintf("在“%s”阶段未完成：执行或验收未通过。请检查服务器原任务；不要重复安装。", stageLabels[lastCode]),
		}
		s.finished = &now
		return
	}
	s.state = map[string]any{
		"state":    "done",
		"delivery": res.Delivery,
	}
	s.finished = &now
}

func (s *Session) Status() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any, len(s.state)+5)
	for k, v := range s.state {
		out[k] = v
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
