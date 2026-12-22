package localsetup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/providers"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/skillreg"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

type Server struct {
	installWorkflow  InstallWorkflow
	nodeWorkflow     NodeWorkflow
	approvals        approvalStore
	openLocal        func(string)
	noBrowser        bool
	panelTransport   http.RoundTripper
	nodeSubMu        sync.Mutex
	nodeSubBaselines map[string]string
	skillOpts        skillreg.Options
	skillReady      chan struct{}
	Guard           *Guard
	Session         *Session
	Vault           *vault.BlindVault
	Diag            *DiagLogger
	Version         string
	UpdateChecker   func(force bool) map[string]any
	Capabilities    func() []map[string]any
	OnQuit          func()
	httpSrv         *http.Server
	listener        net.Listener
}

type InstallWorkflow func(context.Context, map[string]any) (int, any)
type InstallWorkflowFactory func(StateInfo, func(string)) InstallWorkflow
type NodeWorkflow func(context.Context, map[string]any) (int, any)
type NodeWorkflowFactory func(StateInfo, func(string)) NodeWorkflow

type ServerOptions struct {
	// Test fixtures inject an isolated browser and a local TLS trust root.
	OpenLocal         func(string)
	NoBrowser         bool
	PanelTransport    http.RoundTripper
	Port              int
	Token             string
	Version           string
	DiagLogPath       string
	Session           *Session
	Vault             *vault.BlindVault
	UpdateChecker     func(force bool) map[string]any
	Capabilities      func() []map[string]any
	OnQuit            func()
	InstallWorkflow   InstallWorkflowFactory
	NodeWorkflow      NodeWorkflowFactory
	AutoRegisterSkill bool
	SkillOptions      *skillreg.Options
}

func DefaultCapabilitySpecs() []map[string]any {
	return []map[string]any{
		{"name": "panel-password", "title": "面板初始改密与凭据接管", "required_slots": []string{"panel_auth"}, "supports_dry_run": true},
		{"name": "relay-expand", "title": "国内中继/海外节点扩容与专线配对", "required_slots": []string{"panel_auth"}, "supports_dry_run": true},
		{"name": "residential-isp", "title": "Webshare 静态住宅 IP 挂载与解绑", "required_slots": []string{"panel_auth", "webshare_isp"}, "supports_dry_run": true},
		{"name": "topology-verify", "title": "全链路拓扑漂移、节点出网与订阅验真", "required_slots": []string{"panel_auth"}, "supports_dry_run": true},
	}
}

func NewServer(opts ServerOptions) (*Server, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", opts.Port))
	if err != nil {
		return nil, err
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	guard, err := NewGuard(actualPort, opts.Token)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	ver := opts.Version
	if ver == "" {
		ver = "v1.3.14"
	}
	sess := opts.Session
	if sess == nil {
		sess = NewSession(nil, nil)
	}
	v := opts.Vault
	if v == nil {
		v = vault.New()
	}
	upd := opts.UpdateChecker
	if upd == nil {
		upd = func(force bool) map[string]any {
			return map[string]any{"ok": true, "current_version": ver, "latest_version": ver, "has_update": false}
		}
	}
	caps := opts.Capabilities
	if caps == nil {
		caps = DefaultCapabilitySpecs
	}
	openLocal := opts.OpenLocal
	if openLocal == nil && IsGUIAvailable() {
		openLocal = OpenBrowser
	}
	diag := NewDiagLogger(opts.DiagLogPath)
	sess.SetDiag(diag)
	var skillOpts skillreg.Options
	if opts.SkillOptions != nil {
		skillOpts = *opts.SkillOptions
	}
	s := &Server{
		approvals:      approvalStore{pending: make(map[string]*approval), now: time.Now},
		openLocal:      openLocal,
		noBrowser:      opts.NoBrowser,
		panelTransport: opts.PanelTransport,
		skillOpts:      skillOpts,
		Guard:          guard,
		Session:        sess,
		Vault:          v,
		Diag:           diag,
		Version:        ver,
		UpdateChecker:  upd,
		Capabilities:   caps,
		OnQuit:         opts.OnQuit,
		listener:       ln,
	}
	if opts.AutoRegisterSkill {
		ready := make(chan struct{})
		s.skillReady = ready
		go func() {
			defer close(ready)
			res := skillreg.Ensure(s.skillOpts)
			s.Diag.Emit("skill_auto_registered", map[string]any{
				"ok":            res.OK,
				"registered":    res.Registered,
				"managed_count": res.ManagedCount,
				"translocated":  res.Translocated,
				"skipped":       res.Skipped,
			})
		}()
	}
	if opts.InstallWorkflow != nil {
		state := StateInfo{Origin: guard.Origin, Port: actualPort, Token: guard.Token}
		s.installWorkflow = opts.InstallWorkflow(state, openLocal)
	}
	if opts.NodeWorkflow != nil {
		state := StateInfo{Origin: guard.Origin, Port: actualPort, Token: guard.Token}
		s.nodeWorkflow = opts.NodeWorkflow(state, openLocal)
	}
	s.httpSrv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s, nil
}

func (s *Server) Port() int {
	return s.listener.Addr().(*net.TCPAddr).Port
}

func (s *Server) Serve() error {
	err := s.httpSrv.Serve(s.listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) waitSkillReady(ctx context.Context) {
	if s.skillReady == nil {
		return
	}
	select {
	case <-s.skillReady:
	case <-ctx.Done():
	case <-time.After(1500 * time.Millisecond):
	}
}

func (s *Server) Close() error {
	s.waitSkillReady(context.Background())
	s.Vault.ClearAll()
	s.Session.mu.Lock()
	if s.Session.cancel != nil {
		s.Session.cancel()
	}
	clear(s.Session.targets)
	clear(s.Session.trustedHosts)
	s.Session.receipt = nil
	s.Session.mu.Unlock()
	s.approvals.mu.Lock()
	clear(s.approvals.pending)
	s.approvals.mu.Unlock()
	s.nodeSubMu.Lock()
	clear(s.nodeSubBaselines)
	s.nodeSubMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.httpSrv.Shutdown(ctx)
}

func (s *Server) writeHTML(w http.ResponseWriter, r *http.Request, data []byte, setCookie bool) {
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Vary", "Accept-Encoding")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", CSPHeader)
	h.Set("Cache-Control", "no-cache, private")
	if setCookie {
		h.Set("Set-Cookie", s.Guard.CookieName()+"="+s.Guard.Token+"; HttpOnly; SameSite=Strict; Path=/")
	}
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	body := data
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		if _, err := gz.Write(data); err == nil && gz.Close() == nil {
			h.Set("Content-Encoding", "gzip")
			body = buf.Bytes()
		}
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) writeResp(w http.ResponseWriter, status int, data []byte, contentType string, setCookie bool) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", CSPHeader)
	if setCookie {
		h.Set("Set-Cookie", s.Guard.CookieName()+"="+s.Guard.Token+"; HttpOnly; SameSite=Strict; Path=/")
	}
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	s.writeResp(w, status, b, "application/json; charset=utf-8", false)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleGet(w, r)
	case http.MethodPost:
		s.handlePost(w, r)
	default:
		s.writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"message": "method not allowed"})
	}
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	protected := path != "/" && path != "/vault" && path != "/approval"
	if !s.Guard.Allowed(r, false, protected) {
		s.writeJSON(w, http.StatusForbidden, map[string]any{"message": "本地会话校验失败，请从启动入口重新打开。"})
		return
	}
	switch path {
	case "/":
		s.writeHTML(w, r, assets.LocalSetupHTML(), true)
	case "/vault":
		s.writeHTML(w, r, assets.LocalVaultHTML(), true)
	case "/approval":
		s.writeResp(w, 200, []byte(approvalPage), "text/html; charset=utf-8", true)
	case "/api/status", "/api/agent/status":
		s.writeJSON(w, http.StatusOK, s.Session.Status())
	case "/api/update":
		forceStr := strings.ToLower(r.URL.Query().Get("force"))
		info := s.UpdateChecker(forceStr == "1" || forceStr == "true" || forceStr == "yes")
		s.Diag.Emit("local_update_checked", map[string]any{"ok": info["ok"], "has_update": info["has_update"]})
		s.writeJSON(w, http.StatusOK, info)
	case "/api/diag/events":
		lim, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || lim <= 0 {
			lim = 50
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"events": s.Diag.ReadRecent(lim)})
	case "/api/ux/summary":
		report := SummarizeUXEpisodes(s.Diag.ReadRecent(200))
		fmtParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
		acc := strings.ToLower(r.Header.Get("Accept"))
		if fmtParam == "html" || (fmtParam != "json" && strings.Contains(acc, "text/html") && !strings.Contains(acc, "application/json")) {
			s.writeResp(w, http.StatusOK, []byte(RenderUXSummaryHTML(report)), "text/html; charset=utf-8", false)
			return
		}
		s.writeJSON(w, http.StatusOK, report)
	case "/api/vault/status":
		rid := strings.TrimSpace(r.URL.Query().Get("id"))
		if rid == "" {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"code": "VAULT_REQUEST_ID_REQUIRED", "message": "缺少凭据请求编号。"})
			return
		}
		st, err := s.Vault.RequestStatus(rid)
		if err != nil {
			s.writeVaultErr(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, st)
	case "/api/vault/handles":
		s.writeJSON(w, http.StatusOK, map[string]any{"handles": s.Vault.ListSummaries()})
	case "/api/capabilities":
		s.writeJSON(w, http.StatusOK, map[string]any{"capabilities": s.Capabilities()})
	case "/api/skill/status":
		s.waitSkillReady(r.Context())
		s.writeJSON(w, http.StatusOK, skillreg.Status(s.skillOpts))
	default:
		s.writeJSON(w, http.StatusNotFound, map[string]any{"message": "接口不存在。"})
	}
}

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if !s.Guard.Allowed(r, true, true) {
		s.writeJSON(w, http.StatusForbidden, map[string]any{"message": "请求来源不属于本地安装页面。"})
		return
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	validCT := ct == "application/json" || (path == "/api/ux/episode" && ct == "text/plain")
	if !validCT {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 150001))
	if err != nil || len(raw) > 150000 {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
		return
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
		return
	}

	switch path {
	case "/api/agent/install-workflow":
		if s.installWorkflow == nil {
			s.reject(w, http.StatusNotFound, "INSTALL_WORKFLOW_UNAVAILABLE")
			return
		}
		status, result := s.installWorkflow(r.Context(), body)
		s.writeJSON(w, status, result)
	case "/api/agent/node-workflow":
		if s.nodeWorkflow == nil {
			s.reject(w, http.StatusNotFound, "NODE_WORKFLOW_UNAVAILABLE")
			return
		}
		status, result := s.nodeWorkflow(r.Context(), body)
		s.writeJSON(w, status, result)
	case "/api/agent/node/check-master":
		s.handleNodeCheckMaster(w, r.Context(), body)
	case "/api/agent/node/join-token":
		s.handleNodeJoinToken(w, r.Context(), body)
	case "/api/agent/node/ssh-preflight":
		s.handleNodeSSHPreflight(w, r.Context(), body)
	case "/api/agent/node/ssh-join":
		s.handleNodeSSHJoin(w, r.Context(), body)
	case "/api/agent/node/relay-pair":
		s.handleNodeRelayPair(w, r.Context(), body)
	case "/api/agent/node/verify":
		s.handleNodeVerify(w, r.Context(), body)
	case "/api/agent/check":
		s.handleAgentCheck(w, r, body)
	case "/api/agent/install":
		s.handleAgentInstall(w, body)
	case "/api/agent/cancel":
		s.handleAgentCancel(w, body)
	case "/api/agent/devices/pair", "/api/agent/devices/status":
		s.handleDeviceBridge(w, r, body)
	case "/api/approval/request":
		s.handleApprovalRequest(w, body)
	case "/api/approval/view", "/api/approval/decide":
		s.handleDecision(w, body, path == "/api/approval/decide")
	case "/api/delivery/open":
		s.openDelivery(w)
	case "/api/delivery/verify":
		status, err := s.Session.ReverifyDelivery(r.Context(), s.panelTransport)
		if err != nil {
			code := "RECEIPT_UNAVAILABLE"
			msg := "当前没有可重新验证的安装结果。"
			if err.Error() == "INSTALL_RUNNING" {
				code = "INSTALL_RUNNING"
				msg = "安装仍在进行，请等待完成后再验证。"
			}
			s.writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "code": code, "message": msg})
			return
		}
		s.writeJSON(w, http.StatusOK, status)
	case "/api/ux/episode":
		det, err := ValidateUXEpisode(body)
		if err != nil {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
			return
		}
		s.Diag.Emit("ux_episode_recorded", det)
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "/api/probe-ports":
		s.handlePostProbePorts(w, r.Context(), body)
	case "/api/check":
		s.handlePostCheck(w, r.Context(), body)
	case "/api/tencent/instances":
		s.handlePostTencent(w, r.Context(), body)
	case "/api/install":
		if body["confirm"] != true {
			s.writeJSON(w, http.StatusConflict, map[string]any{"message": "请先确认安装目标"})
			return
		}
		tok, _ := body["check_token"].(string)
		if err := s.Session.Start(tok); err != nil {
			s.writeJSON(w, http.StatusConflict, map[string]any{"message": err.Error()})
			return
		}
		s.Diag.Emit("install_started", map[string]any{})
		s.writeJSON(w, http.StatusAccepted, map[string]any{"state": "running"})
	case "/api/vault/request":
		slot, _ := body["slot"].(string)
		label, _ := body["label"].(string)
		hint, _ := body["target_hint"].(string)
		ttl := 0
		if f, ok := body["ttl"].(float64); ok {
			ttl = int(f)
		}
		req, err := s.Vault.CreateRequest(slot, label, hint, ttl)
		if err != nil {
			s.writeVaultErr(w, err)
			return
		}
		req["vault_url"] = s.Guard.Origin + "/vault?req=" + url.QueryEscape(req["request_id"].(string))
		s.Diag.Emit("vault_request_created", map[string]any{"slot": slot})
		s.writeJSON(w, http.StatusCreated, req)
	case "/api/vault/submit":
		rid, _ := body["request_id"].(string)
		if strings.TrimSpace(rid) == "" {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"code": "VAULT_REQUEST_ID_REQUIRED", "message": "缺少凭据请求编号。"})
			return
		}
		rawP, ok := body["payload"].(map[string]any)
		if !ok {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
			return
		}
		payload := make(map[string]string, len(rawP))
		for k, v := range rawP {
			if sv, ok := v.(string); ok {
				payload[k] = sv
			} else if fv, ok := v.(float64); ok && k == "ssh_port" && fv == float64(int(fv)) {
				payload[k] = strconv.Itoa(int(fv))
			} else if k == "ssh_port" {
				s.writeJSON(w, 400, map[string]any{"code": "VAULT_SSH_PORT_INVALID"})
				return
			}
		}
		res, err := s.Vault.SubmitRequest(rid, payload)
		if err != nil {
			s.writeVaultErr(w, err)
			return
		}
		s.Diag.Emit("vault_submitted", map[string]any{"slot": res["slot"]})
		s.writeJSON(w, http.StatusOK, res)
	case "/api/vault/cancel":
		rid, _ := body["request_id"].(string)
		if strings.TrimSpace(rid) == "" {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"code": "VAULT_REQUEST_ID_REQUIRED", "message": "缺少凭据请求编号。"})
			return
		}
		res, err := s.Vault.CancelRequest(rid)
		if err != nil {
			s.writeVaultErr(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, res)
	case "/api/vault/clear":
		handle, _ := body["handle"].(string)
		cleared := 0
		if strings.TrimSpace(handle) != "" {
			if s.Vault.Delete(strings.TrimSpace(handle)) {
				cleared = 1
			}
		} else {
			cleared = s.Vault.ClearAll()
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"cleared": cleared})
	case "/api/capabilities/run", "/api/topology/apply":
		s.handleExecution(w, r, body, path == "/api/capabilities/run")
	case "/api/skill/setup":
		res := skillreg.Setup(s.skillOpts)
		s.Diag.Emit("skill_auto_registered", map[string]any{
			"ok":            res.OK,
			"registered":    res.Registered,
			"managed_count": res.ManagedCount,
			"translocated":  res.Translocated,
		})
		code := http.StatusOK
		if res.Translocated {
			code = http.StatusConflict
		} else if !res.OK {
			code = http.StatusInternalServerError
		}
		s.writeJSON(w, code, res)
	case "/api/skill/remove":
		res := skillreg.Remove(s.skillOpts)
		code := http.StatusOK
		if !res.OK {
			code = http.StatusInternalServerError
		}
		s.writeJSON(w, code, res)
	case "/api/quit":
		if s.Session.Status()["state"] == "running" {
			s.writeJSON(w, http.StatusConflict, map[string]any{"message": "安装正在进行，请保持启动窗口运行"})
			return
		}
		s.Vault.ClearAll()
		s.Diag.Emit("local_ui_stopped", map[string]any{})
		s.writeJSON(w, http.StatusOK, map[string]any{"message": "本地服务已关闭。"})
		go func() {
			if s.OnQuit != nil {
				s.OnQuit()
			}
			_ = s.Close()
		}()
	default:
		s.writeJSON(w, http.StatusNotFound, map[string]any{"message": "接口不存在。"})
	}
}

func (s *Server) handlePostProbePorts(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	host, _ := body["host"].(string)
	host = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if host == "" || len(host) > 253 || strings.ContainsAny(host, "/\\@ ") {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
		return
	}
	timeoutSec := 1.5
	if rawT, exists := body["timeout"]; exists {
		f, ok := rawT.(float64)
		if !ok {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
			return
		}
		timeoutSec = f
	}
	if timeoutSec < 0.1 {
		timeoutSec = 0.1
	}
	if timeoutSec > 5.0 {
		timeoutSec = 5.0
	}
	var specs []sshkit.PortSpec
	if rawPorts, exists := body["ports"]; exists && rawPorts != nil {
		arr, ok := rawPorts.([]any)
		if !ok || len(arr) == 0 || len(arr) > 16 {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
			return
		}
		for _, item := range arr {
			switch it := item.(type) {
			case float64:
				p := int(it)
				if p < 1 || p > 65535 {
					s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
					return
				}
				specs = append(specs, sshkit.PortSpec{Port: p, Proto: "tcp"})
			case map[string]any:
				pf, ok := it["port"].(float64)
				p := int(pf)
				proto, _ := it["proto"].(string)
				if proto == "" {
					proto = "tcp"
				}
				proto = strings.ToLower(strings.TrimSpace(proto))
				if !ok || p < 1 || p > 65535 || (proto != "tcp" && proto != "udp") {
					s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
					return
				}
				specs = append(specs, sshkit.PortSpec{Port: p, Proto: proto})
			default:
				s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "请求内容无效。"})
				return
			}
		}
	}
	rep := sshkit.ProbePortsReport(ctx, host, specs, time.Duration(timeoutSec*float64(time.Second)))
	s.writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handlePostCheck(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	merged := map[string]string{}
	if vh, ok := body["vault_handle"].(string); ok && strings.TrimSpace(vh) != "" {
		borrowed, err := s.Vault.Borrow(vh, vault.SlotSSH)
		if err != nil {
			s.writeVaultErr(w, err)
			return
		}
		for _, k := range []string{"host", "username", "password", "private_key", "passphrase"} {
			if value, exists := body[k]; exists && value != "" && (k != "host" && k != "username" || value != borrowed[k]) {
				s.reject(w, 400, "VAULT_TARGET_OVERRIDE")
				return
			}
		}
		if raw, exists := body["ssh_port"]; exists {
			p, _ := strconv.Atoi(borrowed["ssh_port"])
			if raw != float64(p) {
				s.reject(w, 409, "VAULT_TARGET_OVERRIDE")
				return
			}
		}
		for k, v := range borrowed {
			merged[k] = v
		}
	}
	for _, k := range []string{"host", "username", "fingerprint", "password", "private_key", "passphrase"} {
		if sv, ok := body[k].(string); ok && sv != "" {
			merged[k] = sv
		}
	}
	port := 22
	if pf, ok := body["ssh_port"].(float64); ok && int(pf) > 0 {
		port = int(pf)
	} else if ps := merged["ssh_port"]; ps != "" {
		if n, err := strconv.Atoi(ps); err == nil && n > 0 {
			port = n
		}
	}
	autoUser, _ := body["auto_user"].(bool)
	s.Diag.Emit("ssh_check_started", map[string]any{"host": merged["host"]})
	res, err := s.Session.Check(ctx, sshkit.Target{
		Host:        merged["host"],
		Port:        port,
		Username:    merged["username"],
		Fingerprint: merged["fingerprint"],
	}, sshkit.Credentials{
		Password:   merged["password"],
		PrivateKey: merged["private_key"],
		Passphrase: merged["passphrase"],
	}, autoUser)
	if err != nil {
		var p *sshkit.Problem
		if errors.As(err, &p) {
			resp := map[string]any{"code": p.Code, "message": p.Message}
			if p.Code == "HOST_KEY_CONFIRMATION" {
				resp["fingerprint"] = p.Fingerprint
				if hk := sshkit.FormatHostKeyType(p.HostKeyType); hk != "" {
					resp["host_key_type"] = hk
				}
			} else {
				if p.Code == "HOST_KEY_CHANGED" {
					if hk := sshkit.FormatHostKeyType(p.HostKeyType); hk != "" {
						resp["host_key_type"] = hk
					}
				}
				s.Diag.Emit("ssh_check_failed", map[string]any{"code": p.Code})
			}
			s.writeJSON(w, p.Status, resp)
			return
		}
		var ie *InstallError
		if errors.As(err, &ie) {
			s.Diag.Emit("ssh_check_failed", map[string]any{"code": "SSH_CHECK_BUSY"})
			s.writeJSON(w, http.StatusConflict, map[string]any{"message": ie.Message})
			return
		}
		s.Diag.Emit("ssh_check_failed", map[string]any{"code": "SSH_CHECK_FAILED"})
		s.writeJSON(w, http.StatusInternalServerError, map[string]any{"message": "连接或检查未完成，请核对服务器信息。"})
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePostTencent(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	if s.Session.Status()["state"] != "idle" {
		s.writeJSON(w, http.StatusConflict, map[string]any{"message": "已有安装任务，请查看原任务状态"})
		return
	}
	var sid, skey string
	if vh, ok := body["vault_handle"].(string); ok && strings.TrimSpace(vh) != "" {
		borrowed, err := s.Vault.Borrow(vh, vault.SlotTencentAPI)
		if err != nil {
			s.writeVaultErr(w, err)
			return
		}
		sid = borrowed["secret_id"]
		skey = borrowed["secret_key"]
	} else {
		sid, _ = body["secret_id"].(string)
		skey, _ = body["secret_key"].(string)
	}
	product, _ := body["product"].(string)
	cli, err := providers.NewTencentClient(sid, skey, providers.TencentOptions{Product: product})
	if err != nil {
		var pe *providers.ProviderError
		if errors.As(err, &pe) {
			s.writeJSON(w, pe.Status, map[string]any{"code": pe.Code, "message": pe.Message})
			return
		}
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "腾讯云凭据无效。"})
		return
	}
	defer cli.Close()
	instances, err := cli.ListInstances(ctx)
	if err != nil {
		var pe *providers.ProviderError
		if errors.As(err, &pe) {
			s.writeJSON(w, pe.Status, map[string]any{"code": pe.Code, "message": pe.Message})
			return
		}
		s.writeJSON(w, http.StatusBadGateway, map[string]any{"message": "读取腾讯云实例列表失败。"})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "instances": instances})
}

func (s *Server) writeVaultErr(w http.ResponseWriter, err error) {
	var ve *vault.VaultError
	if errors.As(err, &ve) {
		s.writeJSON(w, ve.Status, map[string]any{"code": ve.Code, "message": ve.Message})
		return
	}
	s.writeJSON(w, http.StatusBadRequest, map[string]any{"message": "凭据请求无效。"})
}
