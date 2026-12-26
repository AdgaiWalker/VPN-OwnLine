package localsetup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

const (
	maxBillingRespBytes = 2 << 20
	maxAttachScriptSize = 1 << 20
	maxAttachSessions   = 32
)

var (
	attachPathRe = regexp.MustCompile(`^/join/attach/[A-Za-z0-9_-]{16,128}$`)
	attachURLRe  = regexp.MustCompile(`https://[^\s'"|]+/join/attach/[A-Za-z0-9_-]{16,128}`)
	attachTokRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

	billingForbiddenKeys = map[string]bool{
		"password": true, "passwd": true, "passphrase": true, "private_key": true,
		"secret": true, "secret_id": true, "secret_key": true, "token": true,
		"agent_token": true, "join_token": true, "join-token": true, "sub_token": true,
		"sub_url": true, "authorization": true, "cookie": true, "vault_handle": true,
		"confirm": true,
	}
)

type attachAgentSession struct {
	mu               sync.Mutex
	jobID            string
	planDigest       string
	nodeName         string
	nodeHost         string
	masterOrigin     string
	panelHandle      string
	sshReqID         string
	sshHandle        string
	discoveredFP     string
	pinnedFP         string
	hostKeyType      string
	fpApprovalID     string
	fpApproved       bool
	attachApprovalID string
	attachApproved   bool
	sshTarget        string
	sshUser          string
	sshPort          int
	updatedAt        time.Time
}

func newAttachJobID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "job_" + hex.EncodeToString(b[:])
}

func attachPlanDigest(masterOrigin, nodeName string) string {
	sum := sha256.Sum256([]byte("attach_agent\x00" + masterOrigin + "\x00" + strings.ToLower(nodeName)))
	return hex.EncodeToString(sum[:])
}

func sudoWrap(cmd string, useSudo bool) string {
	if !useSudo {
		return cmd
	}
	return "sudo -n sh -c " + sshkit.ShellQuote(cmd)
}

func (s *Server) clearAttachSessionSSH(sess *attachAgentSession) string {
	h := strings.TrimSpace(sess.sshHandle)
	sess.sshHandle = ""
	sess.sshReqID = ""
	if h != "" {
		s.Vault.Delete(h)
	}
	return h
}

func (s *Server) getOrCreateAttachSession(jobID string) (*attachAgentSession, bool) {
	s.billingMu.Lock()
	defer s.billingMu.Unlock()
	if s.billingAttach == nil {
		s.billingAttach = make(map[string]*attachAgentSession)
	}
	if existing, ok := s.billingAttach[jobID]; ok {
		return existing, true
	}
	if len(s.billingAttach) >= maxAttachSessions {
		var oldestID string
		var oldestAt time.Time
		for id, entry := range s.billingAttach {
			if oldestID == "" || entry.updatedAt.Before(oldestAt) {
				oldestID = id
				oldestAt = entry.updatedAt
			}
		}
		if oldestID != "" {
			if old := s.billingAttach[oldestID]; old != nil && old.sshHandle != "" {
				s.Vault.Delete(old.sshHandle)
			}
			delete(s.billingAttach, oldestID)
		}
	}
	sess := &attachAgentSession{jobID: jobID, updatedAt: time.Now().UTC()}
	s.billingAttach[jobID] = sess
	return sess, false
}

func (s *Server) getAttachSession(jobID string) *attachAgentSession {
	s.billingMu.Lock()
	defer s.billingMu.Unlock()
	if s.billingAttach == nil {
		return nil
	}
	return s.billingAttach[jobID]
}

// resolveBillingPanelClient reuses an existing live panel_auth handle from the local vault.
// If none exists, it creates (or reuses) a browser /vault login request instead of asking the CLI for a password.
func (s *Server) resolveBillingPanelClient() (string, *sshkit.PanelClient, *map[string]any) {
	summaries := s.Vault.ListSummaries()
	var bestHandle string
	var bestExp int64
	for _, sm := range summaries {
		if sm.Slot != vault.SlotPanelAuth {
			continue
		}
		dash, _ := sm.Summary["dashboard_url"].(string)
		if strings.TrimSpace(dash) == "" {
			continue
		}
		if bestHandle == "" || sm.ExpiresAt >= bestExp {
			bestHandle = sm.Handle
			bestExp = sm.ExpiresAt
		}
	}
	if bestHandle != "" {
		if auth, err := s.Vault.Borrow(bestHandle, vault.SlotPanelAuth); err == nil {
			if pc, cerr := sshkit.NewPanelClient(auth, s.panelTransport); cerr == nil {
				return bestHandle, pc, nil
			}
		}
	}

	s.billingMu.Lock()
	reqID := s.billingAuthReqID
	s.billingMu.Unlock()

	if reqID != "" {
		st, err := s.Vault.RequestStatus(reqID)
		if err == nil {
			switch textField(st, "state") {
			case "submitted":
				if h := textField(st, "handle"); h != "" {
					if auth, berr := s.Vault.Borrow(h, vault.SlotPanelAuth); berr == nil {
						if pc, cerr := sshkit.NewPanelClient(auth, s.panelTransport); cerr == nil {
							s.billingMu.Lock()
							if s.billingAuthReqID == reqID {
								s.billingAuthReqID = ""
							}
							s.billingMu.Unlock()
							return h, pc, nil
						}
					}
				}
			case "pending":
				out := s.pendingVaultLoginResp(reqID, false)
				return "", nil, &out
			}
		}
		s.billingMu.Lock()
		if s.billingAuthReqID == reqID {
			s.billingAuthReqID = ""
		}
		s.billingMu.Unlock()
	}

	if s.openLocal == nil {
		out := map[string]any{
			"ok":      false,
			"code":    "PANEL_AUTH_REQUIRED",
			"message": "缺少本机总控面板授权，请在可打开本机 OwnLine 窗口的桌面会话中完成 /vault 登录。",
		}
		return "", nil, &out
	}

	req, err := s.Vault.CreateRequest(vault.SlotPanelAuth, "OwnLine · 总控面板授权", "请登录总控面板以查询或配置多节点计费", 600)
	if err != nil {
		out := map[string]any{
			"ok":      false,
			"code":    "VAULT_REQUEST_FAILED",
			"message": "无法创建本机面板登录请求。",
		}
		return "", nil, &out
	}
	newID := textField(req, "request_id")
	s.billingMu.Lock()
	s.billingAuthReqID = newID
	s.billingMu.Unlock()
	s.Diag.Emit("vault_request_created", map[string]any{"slot": vault.SlotPanelAuth})
	out := s.pendingVaultLoginResp(newID, true)
	return "", nil, &out
}

func (s *Server) pendingVaultLoginResp(reqID string, open bool) map[string]any {
	vaultURL := s.Guard.Origin + "/vault?req=" + url.QueryEscape(reqID)
	if open && s.openLocal != nil {
		s.openLocal(vaultURL)
	}
	if s.openLocal == nil {
		return map[string]any{
			"ok":      false,
			"code":    "PANEL_AUTH_REQUIRED",
			"message": "缺少本机总控面板授权，请在桌面会话中完成 /vault 登录。",
		}
	}
	return map[string]any{
		"ok":              true,
		"action_required": true,
		"code":            "CREDENTIAL_PENDING",
		"slot":            vault.SlotPanelAuth,
		"request_id":      reqID,
		"message":         "请在本机 OwnLine 安全输入页登录总控面板，切勿在命令行或对话中提供密码。",
	}
}

func hasBillingForbiddenKey(body map[string]any) bool {
	for k := range body {
		if billingForbiddenKeys[strings.ToLower(strings.TrimSpace(k))] {
			return true
		}
	}
	if rule, ok := body["rule"].(map[string]any); ok {
		for k := range rule {
			if billingForbiddenKeys[strings.ToLower(strings.TrimSpace(k))] {
				return true
			}
		}
	}
	return false
}

func finiteFloatField(body map[string]any, key string) (float64, bool, bool) {
	raw, exists := body[key]
	if !exists || raw == nil {
		return 0, false, true
	}
	v, ok := raw.(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, true, false
	}
	return v, true, true
}

func (s *Server) handleAgentNodeBilling(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	if hasBillingForbiddenKey(body) {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":      false,
			"code":    "INVALID_ARGS",
			"message": "禁止在请求中直接传入密码、私钥或令牌；请通过本机 /vault 授权。",
		})
		return
	}
	action := strings.TrimSpace(textField(body, "action"))
	switch action {
	case "status":
		_, pc, pending := s.resolveBillingPanelClient()
		if pending != nil {
			s.writeJSON(w, http.StatusOK, *pending)
			return
		}
		resp, status, err := pc.JSON(ctx, http.MethodGet, "/api/billing", nil)
		s.writeBillingMasterResult(w, pc.Origin, "status", resp, status, err)
	case "set":
		host := strings.TrimSpace(textField(body, "host"))
		rule, ok := body["rule"].(map[string]any)
		if host == "" || !ok || len(rule) == 0 {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "缺少 host 或 rule。"})
			return
		}
		_, pc, pending := s.resolveBillingPanelClient()
		if pending != nil {
			s.writeJSON(w, http.StatusOK, *pending)
			return
		}
		resp, status, err := pc.JSON(ctx, http.MethodPost, "/api/billing/rule", map[string]any{"host": host, "rule": rule})
		s.writeBillingMasterResult(w, pc.Origin, "set", resp, status, err)
	case "topup":
		host := strings.TrimSpace(textField(body, "host"))
		amt, hasAmt, okAmt := finiteFloatField(body, "amount")
		if host == "" || !hasAmt || !okAmt || amt <= 0 {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "请提供有效的 host 和正数 amount。"})
			return
		}
		payload := map[string]any{"host": host, "amount": amt}
		if note := strings.TrimSpace(textField(body, "note")); note != "" {
			payload["note"] = note
		}
		_, pc, pending := s.resolveBillingPanelClient()
		if pending != nil {
			s.writeJSON(w, http.StatusOK, *pending)
			return
		}
		resp, status, err := pc.JSON(ctx, http.MethodPost, "/api/billing/topup", payload)
		s.writeBillingMasterResult(w, pc.Origin, "topup", resp, status, err)
	case "calibrate":
		host := strings.TrimSpace(textField(body, "host"))
		if host == "" {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "缺少 host。"})
			return
		}
		payload := map[string]any{"host": host}
		found := false
		for _, k := range []string{"target_rx_gb", "target_tx_gb", "target_total_gb", "actual_balance"} {
			v, exists, okNum := finiteFloatField(body, k)
			if !okNum {
				s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "校准数值无效。"})
				return
			}
			if exists {
				payload[k] = v
				found = true
			}
		}
		if !found {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "请至少指定一项校准目标。"})
			return
		}
		if note := strings.TrimSpace(textField(body, "note")); note != "" {
			payload["note"] = note
		}
		_, pc, pending := s.resolveBillingPanelClient()
		if pending != nil {
			s.writeJSON(w, http.StatusOK, *pending)
			return
		}
		resp, status, err := pc.JSON(ctx, http.MethodPost, "/api/billing/calibrate", payload)
		s.writeBillingMasterResult(w, pc.Origin, "calibrate", resp, status, err)
	case "resume":
		host := strings.TrimSpace(textField(body, "host"))
		if host == "" {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "缺少 host。"})
			return
		}
		paused, _ := body["paused"].(bool)
		_, pc, pending := s.resolveBillingPanelClient()
		if pending != nil {
			s.writeJSON(w, http.StatusOK, *pending)
			return
		}
		resp, status, err := pc.JSON(ctx, http.MethodPost, "/api/billing/resume", map[string]any{"host": host, "paused": paused})
		s.writeBillingMasterResult(w, pc.Origin, "resume", resp, status, err)
	case "attach_agent":
		s.handleAttachAgent(w, ctx, body)
	default:
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "不支持的计费操作。"})
	}
}

func (s *Server) writeBillingMasterResult(w http.ResponseWriter, origin, action string, resp map[string]any, status int, err error) {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"code":    "PANEL_AUTH_FAILED",
			"message": "总控面板认证失败，请在本机 /vault 重新登录后重试。",
		})
		return
	}
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"code":    "PANEL_REQUEST_FAILED",
			"message": fmt.Sprintf("请求总控面板 %s 失败。", action),
		})
		return
	}
	if status != http.StatusOK || resp["ok"] == false {
		msg := textField(resp, "error")
		if msg == "" {
			msg = textField(resp, "message")
		}
		if msg == "" {
			msg = fmt.Sprintf("总控面板返回 HTTP %d。", status)
		}
		code := textField(resp, "code")
		if code == "" {
			code = "BILLING_REQUEST_FAILED"
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": code, "message": msg})
		return
	}
	out := make(map[string]any, len(resp)+2)
	for k, v := range resp {
		if billingForbiddenKeys[strings.ToLower(strings.TrimSpace(k))] {
			continue
		}
		out[k] = v
	}
	out["ok"] = true
	if _, exists := out["master_origin"]; !exists {
		out["master_origin"] = origin
	}
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAttachAgent(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	mode := strings.ToLower(strings.TrimSpace(textField(body, "mode")))
	if mode == "" {
		mode = "reverse"
	}
	if mode != "reverse" && mode != "ssh" {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "mode 必须是 reverse 或 ssh。"})
		return
	}
	if mode == "reverse" {
		s.handleAttachAgentReverse(w, ctx, body)
		return
	}
	s.handleAttachAgentSSH(w, ctx, body)
}

func (s *Server) handleAttachAgentReverse(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	name := strings.TrimSpace(textField(body, "name"))
	host := strings.TrimSpace(textField(body, "host"))
	if name == "" && host == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "请指定 --name。"})
		return
	}
	_, pc, pending := s.resolveBillingPanelClient()
	if pending != nil {
		s.writeJSON(w, http.StatusOK, *pending)
		return
	}
	req := map[string]any{}
	if name != "" {
		req["name"] = name
	}
	if host != "" {
		req["host"] = host
	}
	resp, status, err := pc.JSON(ctx, http.MethodPost, "/api/node/attach-agent", req)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "PANEL_AUTH_FAILED", "message": "总控面板认证失败，请在本机 /vault 重新登录。"})
		return
	}
	if status == http.StatusNotFound {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "NODE_NOT_FOUND", "message": "总控面板上未找到指定节点。"})
		return
	}
	if err != nil || status != http.StatusOK {
		msg := textField(resp, "error")
		if msg == "" {
			msg = textField(resp, "message")
		}
		if msg == "" {
			msg = "签发补装联络员命令失败。"
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "ATTACH_AGENT_REJECTED", "message": msg})
		return
	}
	cmd := textField(resp, "command")
	if cmd == "" {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"code":    "ATTACH_SCRIPT_UNAVAILABLE",
			"message": "总控面板未返回一次性补装命令，请确认总控已升级到支持 attach-agent 脚本的版本。",
		})
		return
	}
	out := map[string]any{
		"ok":               true,
		"code":             "ATTACH_AGENT_ISSUED",
		"mode":             "reverse",
		"node":             textField(resp, "node"),
		"host":             textField(resp, "host"),
		"master_url":       textField(resp, "master_url"),
		"agent_registered": resp["agent_registered"] == true,
		"command":          cmd,
		"message":          "已签发存量节点一次性补装命令，不会重装或中断 sing-box。",
	}
	if exp, ok := resp["expires_in"]; ok {
		out["expires_in"] = exp
	}
	if expAt, ok := resp["expires_at"]; ok {
		out["expires_at"] = expAt
	}
	s.Diag.Emit("node_attach_agent_issued", map[string]any{
		"master_origin": pc.Origin,
		"node_name":     textField(resp, "node"),
		"mode":          "reverse",
	})
	s.writeJSON(w, http.StatusOK, out)
}

func resolveMasterAttachTarget(ctx context.Context, pc *sshkit.PanelClient, name, host string) (*sshkit.PanelNode, string, string) {
	nodes, err := pc.ListNodes(ctx)
	if err != nil {
		var p *sshkit.Problem
		if errors.As(err, &p) && (p.Status == http.StatusUnauthorized || p.Status == http.StatusForbidden) {
			return nil, "PANEL_AUTH_FAILED", "总控面板认证失败，请在本机 /vault 重新登录。"
		}
		return nil, "PANEL_REQUEST_FAILED", "读取总控节点列表失败。"
	}
	for i := range nodes {
		n := nodes[i]
		if (name != "" && strings.EqualFold(n.Name, name)) || (name == "" && host != "" && strings.EqualFold(n.Host, host)) {
			cp := n
			return &cp, "", ""
		}
	}
	return nil, "NODE_NOT_FOUND", "总控面板上未找到指定节点。"
}

func (s *Server) ensureAttachSSHSessionHandle(sess *attachAgentSession) (string, *map[string]any) {
	if h := strings.TrimSpace(sess.sshHandle); h != "" {
		if _, err := s.Vault.Borrow(h, vault.SlotSSH); err == nil {
			return h, nil
		}
		sess.sshHandle = ""
	}
	if sess.sshReqID != "" {
		st, err := s.Vault.RequestStatus(sess.sshReqID)
		if err == nil {
			switch textField(st, "state") {
			case "submitted":
				if h := textField(st, "handle"); h != "" {
					if _, berr := s.Vault.Borrow(h, vault.SlotSSH); berr == nil {
						sess.sshHandle = h
						return h, nil
					}
				}
			case "pending":
				out := s.pendingAttachSSHResp(sess, false)
				return "", &out
			case "cancelled":
				sess.sshReqID = ""
				out := map[string]any{"ok": false, "code": "CREDENTIAL_CANCELLED", "job_id": sess.jobID, "message": "用户已取消 SSH 凭据填写。"}
				return "", &out
			}
		}
		sess.sshReqID = ""
	}
	if s.openLocal == nil {
		out := map[string]any{"ok": false, "code": "APPROVAL_UI_UNAVAILABLE", "job_id": sess.jobID, "message": "请在可打开本机 OwnLine 窗口的桌面会话中完成 SSH 授权。"}
		return "", &out
	}
	req, err := s.Vault.CreateRequest(vault.SlotSSH, "OwnLine · 补装联络员 "+sess.nodeName, "仅用于执行一次性 ownline-agent 补装脚本，完成后立即清除", 600)
	if err != nil {
		out := map[string]any{"ok": false, "code": "VAULT_REQUEST_FAILED", "job_id": sess.jobID, "message": "无法创建本机 SSH 凭据请求。"}
		return "", &out
	}
	sess.sshReqID = textField(req, "request_id")
	s.Diag.Emit("vault_request_created", map[string]any{"slot": vault.SlotSSH})
	out := s.pendingAttachSSHResp(sess, true)
	return "", &out
}

func (s *Server) pendingAttachSSHResp(sess *attachAgentSession, open bool) map[string]any {
	vaultURL := s.Guard.Origin + "/vault?req=" + url.QueryEscape(sess.sshReqID)
	if open && s.openLocal != nil {
		s.openLocal(vaultURL)
	}
	if s.openLocal == nil {
		return map[string]any{"ok": false, "code": "APPROVAL_UI_UNAVAILABLE", "job_id": sess.jobID, "message": "请在桌面会话中完成 SSH 凭据填写。"}
	}
	return map[string]any{
		"ok":              true,
		"action_required": true,
		"code":            "CREDENTIAL_PENDING",
		"mode":            "ssh",
		"job_id":          sess.jobID,
		"node":            sess.nodeName,
		"slot":            vault.SlotSSH,
		"request_id":      sess.sshReqID,
		"next_step":       "prepare",
		"message":         "请在本机 OwnLine 安全输入页填写目标节点 SSH 凭据，完成后用同一 --job-id 重试。",
	}
}

func (s *Server) handleAttachAgentSSH(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	step := strings.ToLower(strings.TrimSpace(textField(body, "step")))
	if step == "" {
		step = "prepare"
	}
	if step != "prepare" && step != "check" && step != "start" {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "ssh 模式仅支持 prepare、check 或 start。"})
		return
	}
	jobID := strings.TrimSpace(textField(body, "job_id"))
	if jobID != "" && !jobPattern.MatchString(jobID) {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "job_id 格式无效。"})
		return
	}
	if step != "prepare" && jobID == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "check 和 start 需要 --job-id。"})
		return
	}
	name := strings.TrimSpace(textField(body, "name"))
	host := strings.TrimSpace(textField(body, "host"))
	approvalID := strings.TrimSpace(textField(body, "approval_id"))

	var sess *attachAgentSession
	if jobID == "" {
		if name == "" && host == "" {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "CLI_INVALID_ARGS", "message": "请指定 --name。"})
			return
		}
		jobID = newAttachJobID()
		sess, _ = s.getOrCreateAttachSession(jobID)
	} else {
		sess = s.getAttachSession(jobID)
		if sess == nil {
			if step == "prepare" && (name != "" || host != "") {
				sess, _ = s.getOrCreateAttachSession(jobID)
			} else {
				s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "JOB_NOT_FOUND", "job_id": jobID, "message": "未找到对应的补装任务，请重新执行 prepare。"})
				return
			}
		}
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.updatedAt = time.Now().UTC()

	panelHandle, pc, pendingPanel := s.resolveBillingPanelClient()
	if pendingPanel != nil {
		out := *pendingPanel
		out["job_id"] = sess.jobID
		out["mode"] = "ssh"
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	sess.panelHandle = panelHandle
	sess.masterOrigin = pc.Origin

	lookupName := sess.nodeName
	if lookupName == "" {
		lookupName = name
	}
	lookupHost := sess.nodeHost
	if lookupHost == "" {
		lookupHost = host
	}
	node, errCode, errMsg := resolveMasterAttachTarget(ctx, pc, lookupName, lookupHost)
	if errCode != "" {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": errCode, "job_id": sess.jobID, "message": errMsg})
		return
	}
	// Reject local master node before prompting for SSH credentials.
	if bResp, bStatus, bErr := pc.JSON(ctx, http.MethodGet, "/api/billing", nil); bErr == nil && bStatus == http.StatusOK {
		if hostsMap, ok := bResp["hosts"].(map[string]any); ok {
			for hk, hv := range hostsMap {
				if strings.EqualFold(hk, node.Host) {
					if entry, ok := hv.(map[string]any); ok && entry["local"] == true {
						s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "LOCAL_NODE_NOT_SUPPORTED", "job_id": sess.jobID, "message": "主控本机无需补装远端联络员。"})
						return
					}
					break
				}
			}
		}
	}
	sess.nodeName = node.Name
	sess.nodeHost = node.Host
	sess.planDigest = attachPlanDigest(pc.Origin, node.Name)

	switch step {
	case "prepare":
		if _, pendingSSH := s.ensureAttachSSHSessionHandle(sess); pendingSSH != nil {
			s.writeJSON(w, http.StatusOK, *pendingSSH)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"code":          "ATTACH_AGENT_READY",
			"mode":          "ssh",
			"job_id":        sess.jobID,
			"node":          sess.nodeName,
			"host":          sess.nodeHost,
			"master_origin": sess.masterOrigin,
			"next_step":     "check",
			"message":       "总控面板与目标节点 SSH 凭据已就绪，请继续执行 check。",
		})
	case "check":
		s.runAttachAgentSSHCheck(w, ctx, sess, approvalID)
	case "start":
		s.runAttachAgentSSHStart(w, ctx, pc, sess, approvalID)
	}
}

func (s *Server) attachFingerprintBody(sess *attachAgentSession, fp, hkType string) map[string]any {
	return map[string]any{
		"job_id":        sess.jobID,
		"plan_digest":   sess.planDigest,
		"op":            "attach_agent",
		"master_origin": sess.masterOrigin,
		"target_host":   sess.sshTarget,
		"node_name":     sess.nodeName,
		"node_host":     sess.nodeHost,
		"fingerprint":   fp,
		"host_key_type": hkType,
	}
}

func (s *Server) attachConfirmBody(sess *attachAgentSession) map[string]any {
	return map[string]any{
		"job_id":        sess.jobID,
		"plan_digest":   sess.planDigest,
		"op":            "attach_agent",
		"master_origin": sess.masterOrigin,
		"target_host":   sess.sshTarget,
		"ssh_user":      sess.sshUser,
		"ssh_port":      sess.sshPort,
		"node_name":     sess.nodeName,
		"node_host":     sess.nodeHost,
		"fingerprint":   sess.pinnedFP,
		"host_key_type": sess.hostKeyType,
	}
}

func (s *Server) runAttachAgentSSHCheck(w http.ResponseWriter, ctx context.Context, sess *attachAgentSession, approvalID string) {
	sshHandle, pendingSSH := s.ensureAttachSSHSessionHandle(sess)
	if pendingSSH != nil {
		s.writeJSON(w, http.StatusOK, *pendingSSH)
		return
	}
	target, creds, err := s.borrowNodeSSHTarget(sshHandle, sess.pinnedFP)
	if err != nil {
		s.clearAttachSessionSSH(sess)
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "VAULT_HANDLE_NOT_FOUND", "job_id": sess.jobID, "message": "SSH 凭据句柄已失效，请重新 prepare。"})
		return
	}
	sess.sshTarget = target.Host
	sess.sshUser = target.Username
	sess.sshPort = target.Port

	if !sess.fpApproved && sess.fpApprovalID != "" {
		if approvalID != "" && approvalID != sess.fpApprovalID {
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "APPROVAL_MISMATCH", "job_id": sess.jobID, "message": "审批编号不匹配。"})
			return
		}
		fpBody := s.attachFingerprintBody(sess, sess.discoveredFP, sess.hostKeyType)
		fpBody["approval_id"] = sess.fpApprovalID
		fpSubject := fmt.Sprintf("补装联络员 SSH 指纹核对\n目标节点：%s\n节点名称：%s（总控登记地址：%s）\n总控面板：%s", target.Host, sess.nodeName, sess.nodeHost, sess.masterOrigin)
		st, out, approvedFP, ok := s.approveOutcome(fpBody, "trust_fingerprint", fpSubject, sess.discoveredFP, sess.hostKeyType)
		if !ok {
			if st == http.StatusAccepted {
				s.writeJSON(w, http.StatusOK, map[string]any{
					"ok":              true,
					"action_required": true,
					"code":            "TRUST_FINGERPRINT_CONFIRMATION_REQUIRED",
					"mode":            "ssh",
					"job_id":          sess.jobID,
					"approval_id":     sess.fpApprovalID,
					"fingerprint":     sess.discoveredFP,
					"host_key_type":   sess.hostKeyType,
					"next_step":       "check",
					"message":         "请在本机 OwnLine 确认页核对并信任 SSH 主机指纹，批准后重试 check。",
				})
				return
			}
			sess.fpApprovalID = ""
			s.clearAttachSessionSSH(sess)
			code := textField(out, "code")
			if code == "" {
				code = "APPROVAL_DENIED"
			}
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": code, "job_id": sess.jobID, "message": "SSH 指纹未获批准，已清除本机 SSH 凭据句柄。"})
			return
		}
		sess.fpApproved = true
		sess.pinnedFP = approvedFP
		sess.fpApprovalID = ""
		target.Fingerprint = approvedFP
		target.PinnedFingerprint = approvedFP
	}

	res, err := s.Session.checker(ctx, target, creds, false)
	if err != nil {
		var p *sshkit.Problem
		if errors.As(err, &p) && p.Code == "HOST_KEY_CONFIRMATION" && sess.pinnedFP == "" && p.Fingerprint != "" {
			sess.discoveredFP = p.Fingerprint
			sess.hostKeyType = sshkit.FormatHostKeyType(p.HostKeyType)
			fpBody := s.attachFingerprintBody(sess, sess.discoveredFP, sess.hostKeyType)
			fpSubject := fmt.Sprintf("补装联络员 SSH 指纹核对\n目标节点：%s\n节点名称：%s（总控登记地址：%s）\n总控面板：%s", target.Host, sess.nodeName, sess.nodeHost, sess.masterOrigin)
			st, out, _, _ := s.approveOutcome(fpBody, "trust_fingerprint", fpSubject, sess.discoveredFP, sess.hostKeyType)
			if st == http.StatusAccepted {
				sess.fpApprovalID = textField(out, "approval_id")
				s.writeJSON(w, http.StatusOK, map[string]any{
					"ok":              true,
					"action_required": true,
					"code":            "TRUST_FINGERPRINT_CONFIRMATION_REQUIRED",
					"mode":            "ssh",
					"job_id":          sess.jobID,
					"approval_id":     sess.fpApprovalID,
					"fingerprint":     sess.discoveredFP,
					"host_key_type":   sess.hostKeyType,
					"next_step":       "check",
					"message":         "请在本机 OwnLine 确认页核对并信任 SSH 主机指纹，批准后重试 check。",
				})
				return
			}
			s.clearAttachSessionSSH(sess)
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": textField(out, "code"), "job_id": sess.jobID, "message": "无法打开本机指纹确认页，已清除 SSH 凭据句柄。"})
			return
		}
		op := mapNodeSSHProblem(err)
		if op.Code == "TARGET_CHANGED" {
			s.clearAttachSessionSSH(sess)
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": op.Code, "job_id": sess.jobID, "message": "目标节点 SSH 预检失败。"})
		return
	}

	if res["existing_controller"] == true {
		s.clearAttachSessionSSH(sess)
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "NODE_CONFLICT", "job_id": sess.jobID, "message": "检测到主控面板服务，拒绝在总控机上补装远端联络员，已清除 SSH 句柄。"})
		return
	}
	if priv, ok := res["privileged"].(bool); ok && !priv {
		s.clearAttachSessionSSH(sess)
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "SSH_PRIVILEGE_REQUIRED", "job_id": sess.jobID, "message": "SSH 账号缺少 root 或免密 sudo 权限，已清除 SSH 句柄。"})
		return
	}
	if sysd, ok := res["systemd"].(bool); ok && !sysd {
		s.clearAttachSessionSSH(sess)
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "SYSTEMD_REQUIRED", "job_id": sess.jobID, "message": "目标节点未检测到 systemd，已清除 SSH 句柄。"})
		return
	}

	if sess.pinnedFP == "" {
		sess.pinnedFP = textField(res, "fingerprint")
		sess.hostKeyType = sshkit.FormatHostKeyType(textField(res, "host_key_type"))
	}
	if sess.attachApprovalID != "" {
		if approvalID != "" && approvalID != sess.attachApprovalID {
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "APPROVAL_MISMATCH", "job_id": sess.jobID, "message": "审批编号不匹配。"})
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"action_required": true,
			"code":            "NODE_ADD_CONFIRMATION_REQUIRED",
			"mode":            "ssh",
			"job_id":          sess.jobID,
			"approval_id":     sess.attachApprovalID,
			"fingerprint":     sess.pinnedFP,
			"host_key_type":   sess.hostKeyType,
			"next_step":       "start",
			"message":         "请在本机 OwnLine 确认页批准补装 ownline-agent，然后执行 start。",
		})
		return
	}

	confirmSubject := fmt.Sprintf("补装联络员（仅安装 ownline-agent，不重装 sing-box、不改 UUID、不断线）\n总控面板：%s\n节点名称：%s（节点地址：%s）\nSSH 目标：%s@%s:%d", sess.masterOrigin, sess.nodeName, sess.nodeHost, sess.sshUser, sess.sshTarget, sess.sshPort)
	confirmBody := s.attachConfirmBody(sess)
	st, out, _, _ := s.approveOutcome(confirmBody, "node_add", confirmSubject, sess.pinnedFP, sess.hostKeyType)
	if st == http.StatusAccepted {
		sess.attachApprovalID = textField(out, "approval_id")
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"action_required": true,
			"code":            "NODE_ADD_CONFIRMATION_REQUIRED",
			"mode":            "ssh",
			"job_id":          sess.jobID,
			"approval_id":     sess.attachApprovalID,
			"fingerprint":     sess.pinnedFP,
			"host_key_type":   sess.hostKeyType,
			"next_step":       "start",
			"message":         "请在本机 OwnLine 确认页批准补装 ownline-agent，然后执行 start。",
		})
		return
	}
	s.clearAttachSessionSSH(sess)
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": textField(out, "code"), "job_id": sess.jobID, "message": "无法发起本机补装审批，已清除 SSH 凭据句柄。"})
}

func (s *Server) runAttachAgentSSHStart(w http.ResponseWriter, ctx context.Context, pc *sshkit.PanelClient, sess *attachAgentSession, approvalID string) {
	if !sess.fpApproved || sess.pinnedFP == "" {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "HOST_KEY_CONFIRMATION", "job_id": sess.jobID, "message": "请先完成 check 并确认 SSH 主机指纹。"})
		return
	}
	if !sess.attachApproved {
		if sess.attachApprovalID == "" {
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "APPROVAL_REQUIRED", "job_id": sess.jobID, "message": "请先执行 check 并完成本机授权确认。"})
			return
		}
		if approvalID != "" && approvalID != sess.attachApprovalID {
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "APPROVAL_MISMATCH", "job_id": sess.jobID, "message": "审批编号与当前待确认请求不匹配。"})
			return
		}
		confirmSubject := fmt.Sprintf("补装联络员（仅安装 ownline-agent，不重装 sing-box、不改 UUID、不断线）\n总控面板：%s\n节点名称：%s（节点地址：%s）\nSSH 目标：%s@%s:%d", sess.masterOrigin, sess.nodeName, sess.nodeHost, sess.sshUser, sess.sshTarget, sess.sshPort)
		confirmBody := s.attachConfirmBody(sess)
		confirmBody["approval_id"] = sess.attachApprovalID
		st, out, _, ok := s.approveOutcome(confirmBody, "node_add", confirmSubject, sess.pinnedFP, sess.hostKeyType)
		if !ok {
			if st == http.StatusAccepted {
				s.writeJSON(w, http.StatusOK, map[string]any{
					"ok":              true,
					"action_required": true,
					"code":            "NODE_ADD_CONFIRMATION_REQUIRED",
					"mode":            "ssh",
					"job_id":          sess.jobID,
					"approval_id":     sess.attachApprovalID,
					"next_step":       "start",
					"message":         "请先在本机 OwnLine 确认页批准本次补装操作。",
				})
				return
			}
			sess.attachApprovalID = ""
			s.clearAttachSessionSSH(sess)
			code := textField(out, "code")
			if code == "" {
				code = "APPROVAL_DENIED"
			}
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": code, "job_id": sess.jobID, "message": "补装操作未获授权，已清除本机 SSH 凭据句柄。"})
			return
		}
		sess.attachApproved = true
		sess.attachApprovalID = ""
	}

	sshHandle := sess.sshHandle
	// Always zeroize and remove the SSH vault handle immediately once start runs.
	defer s.clearAttachSessionSSH(sess)

	target, creds, err := s.borrowNodeSSHTarget(sshHandle, sess.pinnedFP)
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "VAULT_HANDLE_NOT_FOUND", "job_id": sess.jobID, "ssh_handle_cleared": true, "message": "SSH 凭据句柄已失效，请重新 prepare。"})
		return
	}

	// Never send SSH credentials to the master panel.
	resp, status, err := pc.JSON(ctx, http.MethodPost, "/api/node/attach-agent", map[string]any{"name": sess.nodeName})
	if err != nil || status != http.StatusOK {
		code := "ATTACH_AGENT_FAILED"
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			code = "PANEL_AUTH_FAILED"
		} else if status == http.StatusNotFound {
			code = "NODE_NOT_FOUND"
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": code, "job_id": sess.jobID, "ssh_handle_cleared": true, "message": "向总控面板申请补装凭证失败，已清除 SSH 凭据句柄。"})
		return
	}

	attachPath, ok := extractAttachPath(pc.Origin, resp)
	if !ok {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "ATTACH_SCRIPT_UNAVAILABLE", "job_id": sess.jobID, "ssh_handle_cleared": true, "message": "总控面板未返回有效的 /join/attach/ 一次性脚本路径，已清除 SSH 凭据句柄。"})
		return
	}

	script, err := s.fetchAttachScript(ctx, pc.Origin, attachPath)
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": "ATTACH_SCRIPT_FETCH_FAILED", "job_id": sess.jobID, "ssh_handle_cleared": true, "message": "拉取一次性补装脚本失败，已清除 SSH 凭据句柄。"})
		return
	}

	if err := s.executeAttachScriptViaSSH(ctx, target, creds, script); err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_attach_agent_failed", map[string]any{"node_name": sess.nodeName, "code": op.Code})
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "code": op.Code, "job_id": sess.jobID, "ssh_handle_cleared": true, "message": "远端执行补装脚本失败，已清除 SSH 凭据句柄。"})
		return
	}

	s.Diag.Emit("node_attach_agent_completed", map[string]any{
		"master_origin": pc.Origin,
		"node_name":     sess.nodeName,
		"mode":          "ssh",
	})
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"code":               "ATTACH_AGENT_COMPLETED",
		"mode":               "ssh",
		"job_id":             sess.jobID,
		"node":               sess.nodeName,
		"host":               sess.nodeHost,
		"master_origin":      pc.Origin,
		"ssh_handle_cleared": true,
		"message":            "已通过本机 SSH 完成 ownline-agent 补装（未修改或重启 sing-box），并已清除 SSH 凭据句柄。",
	})
}

func extractAttachPath(masterOrigin string, resp map[string]any) (string, bool) {
	if p := strings.TrimSpace(textField(resp, "attach_path")); attachPathRe.MatchString(p) {
		return p, true
	}
	if tok := strings.TrimSpace(textField(resp, "token")); attachTokRe.MatchString(tok) {
		return "/join/attach/" + tok, true
	}
	if cmd := textField(resp, "command"); cmd != "" {
		for _, m := range attachURLRe.FindAllString(cmd, 4) {
			u, err := url.Parse(m)
			if err != nil || u.Scheme != "https" || u.User != nil {
				continue
			}
			origin := "https://" + strings.ToLower(u.Host)
			if origin != masterOrigin {
				continue
			}
			if attachPathRe.MatchString(u.Path) {
				return u.Path, true
			}
		}
	}
	return "", false
}

func (s *Server) fetchAttachScript(ctx context.Context, masterOrigin, attachPath string) (string, error) {
	if !attachPathRe.MatchString(attachPath) {
		return "", errors.New("invalid attach path")
	}
	tr := s.panelTransport
	if tr == nil {
		tr = &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second}
	}
	cli := http.Client{
		Transport:     tr,
		Timeout:       12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, masterOrigin+attachPath, nil)
	if err != nil {
		return "", err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("attach script returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachScriptSize+1))
	if err != nil || len(raw) == 0 || len(raw) > maxAttachScriptSize {
		return "", errors.New("invalid attach script body")
	}
	return string(raw), nil
}

func (s *Server) executeAttachScriptViaSSH(ctx context.Context, target sshkit.Target, creds sshkit.Credentials, script string) error {
	pinned := strings.TrimSpace(target.PinnedFingerprint)
	if pinned == "" {
		pinned = strings.TrimSpace(target.Fingerprint)
	}
	if pinned == "" {
		return &sshkit.Problem{Code: "HOST_KEY_CONFIRMATION", Message: "pinned fingerprint required", Status: 409}
	}
	norm, err := sshkit.NormalizeTarget(target)
	if err != nil {
		return err
	}
	norm.Fingerprint = pinned
	norm.PinnedFingerprint = pinned

	cli, err := sshkit.DialSSH(ctx, norm, creds)
	if err != nil {
		var p *sshkit.Problem
		if errors.As(err, &p) && p.Code == "HOST_KEY_CHANGED" {
			return &sshkit.Problem{Code: "TARGET_CHANGED", Message: "SSH host key fingerprint changed", Status: 409}
		}
		return err
	}
	defer cli.Close()

	useSudo := norm.Username != "root"
	pfRes, err := cli.Run(ctx, sudoWrap("sh -c "+sshkit.ShellQuote(sshkit.PosixPreflightScript), useSudo), nil, nil)
	if err != nil || pfRes.ExitCode != 0 {
		return &sshkit.Problem{Code: "PREFLIGHT_FAILED", Message: "remote preflight failed", Status: 502}
	}
	pfInfo, err := sshkit.ParsePosixPreflight(pfRes.Stdout)
	if err != nil {
		return err
	}
	// Legacy nodes intentionally already have sing-box; only refuse if a master panel/controller exists.
	if pfInfo.ExistingController {
		return &sshkit.Problem{Code: "NODE_CONFLICT", Message: "existing controller detected on target", Status: 409}
	}

	cmd := sudoWrap("DEBIAN_FRONTEND=noninteractive bash -s", useSudo)
	res, err := cli.Run(ctx, cmd, []byte(script), nil)
	if err != nil {
		return &sshkit.Problem{Code: "ATTACH_AGENT_FAILED", Message: "remote attach script execution failed", Status: 502}
	}
	if res.ExitCode != 0 {
		if strings.Contains(res.Stderr, "JOIN_TOKEN_EXPIRED") || strings.Contains(res.Stdout, "JOIN_TOKEN_EXPIRED") {
			return &sshkit.Problem{Code: "JOIN_TOKEN_EXPIRED", Message: "attach token expired", Status: 404}
		}
		return &sshkit.Problem{Code: "ATTACH_AGENT_FAILED", Message: "remote attach script returned " + strconv.Itoa(res.ExitCode), Status: 502}
	}
	return nil
}
