package localsetup

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/redact"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

const maxBillingRespBytes = 2 << 20

func isBillingForbiddenKey(key string) bool {
	return redact.IsSecretKey(key) || strings.ToLower(strings.TrimSpace(key)) == "confirm"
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
		if pc, err := s.borrowPanelClient(bestHandle); err == nil {
			return bestHandle, pc, nil
		}
	}

	s.billingMu.Lock()
	reqID := s.billingAuthReqID
	s.billingMu.Unlock()

	if reqID != "" {
		if st, err := s.Vault.RequestStatus(reqID); err == nil {
			switch textField(st, "state") {
			case "submitted":
				if h := textField(st, "handle"); h != "" {
					if pc, berr := s.borrowPanelClient(h); berr == nil {
						s.clearBillingAuthReqID(reqID)
						return h, pc, nil
					}
				}
			case "pending":
				out := s.pendingVaultLoginResp(reqID, false)
				return "", nil, &out
			}
		}
		s.clearBillingAuthReqID(reqID)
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

func (s *Server) clearBillingAuthReqID(reqID string) {
	s.billingMu.Lock()
	if s.billingAuthReqID == reqID {
		s.billingAuthReqID = ""
	}
	s.billingMu.Unlock()
}

func (s *Server) pendingVaultResp(slot, reqID string, open bool, unavailCode, unavailMsg, pendingMsg string, extra map[string]any) map[string]any {
	vaultURL := s.Guard.Origin + "/vault?req=" + url.QueryEscape(reqID)
	if open && s.openLocal != nil {
		s.openLocal(vaultURL)
	}
	if s.openLocal == nil {
		out := map[string]any{"ok": false, "code": unavailCode, "message": unavailMsg}
		if jid, ok := extra["job_id"]; ok {
			out["job_id"] = jid
		}
		return out
	}
	out := map[string]any{
		"ok":              true,
		"action_required": true,
		"code":            "CREDENTIAL_PENDING",
		"slot":            slot,
		"request_id":      reqID,
		"message":         pendingMsg,
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func (s *Server) pendingVaultLoginResp(reqID string, open bool) map[string]any {
	return s.pendingVaultResp(
		vault.SlotPanelAuth, reqID, open,
		"PANEL_AUTH_REQUIRED",
		"缺少本机总控面板授权，请在桌面会话中完成 /vault 登录。",
		"请在本机 OwnLine 安全输入页登录总控面板，切勿在命令行或对话中提供密码。",
		nil,
	)
}

func (s *Server) writeBillingErr(w http.ResponseWriter, status int, code, msg string) {
	s.writeJSON(w, status, map[string]any{"ok": false, "code": code, "message": msg})
}

func billingErrorMsg(resp map[string]any, fallback string) string {
	if msg := textField(resp, "error"); msg != "" {
		return msg
	}
	if msg := textField(resp, "message"); msg != "" {
		return msg
	}
	return fallback
}

func (s *Server) proxyBillingMaster(w http.ResponseWriter, ctx context.Context, action, method, path string, payload map[string]any) {
	_, pc, pending := s.resolveBillingPanelClient()
	if pending != nil {
		s.writeJSON(w, http.StatusOK, *pending)
		return
	}
	resp, status, err := pc.JSON(ctx, method, path, payload)
	s.writeBillingMasterResult(w, pc.Origin, action, resp, status, err)
}

func hasBillingForbiddenValue(v any, depth int) bool {
	if depth > 8 {
		return true
	}
	switch tv := v.(type) {
	case map[string]any:
		for k, item := range tv {
			if isBillingForbiddenKey(k) || hasBillingForbiddenValue(item, depth+1) {
				return true
			}
		}
	case []any:
		for _, item := range tv {
			if hasBillingForbiddenValue(item, depth+1) {
				return true
			}
		}
	}
	return false
}

func hasBillingForbiddenKey(body map[string]any) bool {
	return hasBillingForbiddenValue(body, 0)
}

func stripBillingForbiddenValue(v any, depth int) any {
	if depth > 8 {
		return nil
	}
	switch tv := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, item := range tv {
			if isBillingForbiddenKey(k) {
				continue
			}
			out[k] = stripBillingForbiddenValue(item, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = stripBillingForbiddenValue(item, depth+1)
		}
		return out
	default:
		return v
	}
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
		s.writeBillingErr(w, http.StatusBadRequest, "INVALID_ARGS", "禁止在请求中直接传入密码、私钥或令牌；请通过本机 /vault 授权。")
		return
	}
	action := strings.TrimSpace(textField(body, "action"))
	switch action {
	case "status":
		s.proxyBillingMaster(w, ctx, "status", http.MethodGet, "/api/billing", nil)
	case "set":
		host := strings.TrimSpace(textField(body, "host"))
		rule, ok := body["rule"].(map[string]any)
		if host == "" || !ok || len(rule) == 0 {
			s.writeBillingErr(w, http.StatusBadRequest, "CLI_INVALID_ARGS", "缺少 host 或 rule。")
			return
		}
		s.proxyBillingMaster(w, ctx, "set", http.MethodPost, "/api/billing/rule", map[string]any{"host": host, "rule": rule})
	case "topup":
		host := strings.TrimSpace(textField(body, "host"))
		amt, hasAmt, okAmt := finiteFloatField(body, "amount")
		if host == "" || !hasAmt || !okAmt || amt <= 0 {
			s.writeBillingErr(w, http.StatusBadRequest, "CLI_INVALID_ARGS", "请提供有效的 host 和正数 amount。")
			return
		}
		payload := map[string]any{"host": host, "amount": amt}
		if note := strings.TrimSpace(textField(body, "note")); note != "" {
			payload["note"] = note
		}
		s.proxyBillingMaster(w, ctx, "topup", http.MethodPost, "/api/billing/topup", payload)
	case "calibrate":
		host := strings.TrimSpace(textField(body, "host"))
		if host == "" {
			s.writeBillingErr(w, http.StatusBadRequest, "CLI_INVALID_ARGS", "缺少 host。")
			return
		}
		payload := map[string]any{"host": host}
		found := false
		for _, k := range []string{"target_rx_gb", "target_tx_gb", "target_total_gb", "actual_balance"} {
			v, exists, okNum := finiteFloatField(body, k)
			if !okNum {
				s.writeBillingErr(w, http.StatusBadRequest, "CLI_INVALID_ARGS", "校准数值无效。")
				return
			}
			if exists {
				payload[k] = v
				found = true
			}
		}
		if !found {
			s.writeBillingErr(w, http.StatusBadRequest, "CLI_INVALID_ARGS", "请至少指定一项校准目标。")
			return
		}
		if note := strings.TrimSpace(textField(body, "note")); note != "" {
			payload["note"] = note
		}
		s.proxyBillingMaster(w, ctx, "calibrate", http.MethodPost, "/api/billing/calibrate", payload)
	case "resume":
		host := strings.TrimSpace(textField(body, "host"))
		if host == "" {
			s.writeBillingErr(w, http.StatusBadRequest, "CLI_INVALID_ARGS", "缺少 host。")
			return
		}
		paused, _ := body["paused"].(bool)
		s.proxyBillingMaster(w, ctx, "resume", http.MethodPost, "/api/billing/resume", map[string]any{"host": host, "paused": paused})
	case "attach_agent":
		s.handleAttachAgent(w, ctx, body)
	default:
		s.writeBillingErr(w, http.StatusBadRequest, "CLI_INVALID_ARGS", "不支持的计费操作。")
	}
}

func (s *Server) writeBillingMasterResult(w http.ResponseWriter, origin, action string, resp map[string]any, status int, err error) {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		s.writeBillingErr(w, http.StatusOK, "PANEL_AUTH_FAILED", "总控面板认证失败，请在本机 /vault 重新登录后重试。")
		return
	}
	if err != nil {
		s.writeBillingErr(w, http.StatusOK, "PANEL_REQUEST_FAILED", fmt.Sprintf("请求总控面板 %s 失败。", action))
		return
	}
	if status != http.StatusOK || resp["ok"] == false {
		code := textField(resp, "code")
		if code == "" {
			code = "BILLING_REQUEST_FAILED"
		}
		s.writeBillingErr(w, http.StatusOK, code, billingErrorMsg(resp, fmt.Sprintf("总控面板返回 HTTP %d。", status)))
		return
	}
	out, _ := stripBillingForbiddenValue(resp, 0).(map[string]any)
	if out == nil {
		out = make(map[string]any, 2)
	}
	out["ok"] = true
	if _, exists := out["master_origin"]; !exists {
		out["master_origin"] = origin
	}
	s.writeJSON(w, http.StatusOK, out)
}
