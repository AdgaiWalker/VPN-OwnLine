package agent

import (
	"context"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

func (s *Service) advance(ctx context.Context, name string, in Input, j *Job, m *session) Result {
	switch name {
	case "vault_request":
		return s.vault(ctx, j, m, in.Slot)
	case "ssh_check":
		return s.check(ctx, j, m)
	case "install":
		return s.install(ctx, j, m)
	case "apply":
		switch in.Action {
		case "cancel":
			return s.cancel(ctx, j, m)
		case "resume":
			if j.Phase == "installing" || j.Phase == "cancel_pending" {
				return s.reconcile(ctx, j)
			}
			if j.Phase == "delivery_verified" {
				return s.deliverySnapshot(ctx, *j)
			}
			if j.Phase == "attention" {
				return attention()
			}
			if m.check == "" && m.handle == "" && m.request == "" {
				return needAuth()
			}
			return snapshot(*j)
		case "", "verify":
			return s.verify(ctx, j, m)
		}
	case "create_device_pairing", "verify_device":
		return s.device(ctx, j, m, name == "create_device_pairing")
	}
	return invalid()
}

func (s *Service) vault(ctx context.Context, j *Job, m *session, slot string) Result {
	if j.Phase == "installing" || j.Phase == "cancel_pending" {
		return s.reconcile(ctx, j)
	}
	if slot == "ssh" && (j.Goal != "deploy_node" || j.Started || j.Device != "" || j.Panel != "") {
		return reply(false, "DEPLOYMENT_NOT_ALLOWED", "当前任务不能再次安装，请先核实已有面板。", "status")
	}
	if slot == "panel_auth" && j.Goal == "deploy_node" && !j.Started {
		return reply(false, "JOB_SCOPE_MISMATCH", "请使用独立的已有面板任务。")
	}
	if m.slot == slot && m.request != "" {
		if r := s.collect(ctx, j, m, slot); r.Code != "CREDENTIAL_REQUIRED" {
			if r.Code == "CREDENTIAL_PENDING" {
				reopened := false
				if opener, ok := s.Control.(interface{ OpenVault(string) bool }); ok {
					reopened = opener.OpenVault(m.request)
				}
				nextStep := "ssh_check"
				if slot == "panel_auth" {
					nextStep = "apply"
				}
				if reopened {
					r.Message = "已有待填写的本机凭据请求，已重新唤起本机安全输入页面。请在浏览器中完成填写并提交（切勿在对话中发送凭据），提交后请继续调用 " + nextStep + " 或再次调用 vault_request 查询状态。"
				} else {
					r.Message = "已有待填写的本机凭据请求。请返回已打开的本机安全输入页面完成填写并提交（切勿在对话中发送凭据），提交后请继续调用 " + nextStep + " 或再次调用 vault_request 查询状态；如需放弃请取消当前任务。"
				}
				r.State["slot"] = slot
			}
			return r
		}
	}
	if m.slot == slot && m.handle != "" && j.Phase != "attention" {
		return snapshot(*j)
	}
	status, v := s.Control.Request(ctx, "/api/vault/request", Fields{"slot": slot, "label": "OwnLine · " + j.ID, "ttl": 600})
	id := text(v, "request_id")
	if status != 201 || !validRequest.MatchString(id) {
		return unavailable()
	}
	m.slot, m.request, m.handle, m.check, m.approval, m.action = slot, id, "", "", "", ""
	j.move("awaiting_" + slot)
	r := pending("CREDENTIAL_PENDING", "已请求本机凭据输入。由用户在本机填写，切勿在对话中提供。", "vault_request")
	r.State["slot"] = slot
	return r
}

func (s *Service) collect(ctx context.Context, j *Job, m *session, slot string) Result {
	if m.slot != slot {
		return needAuth()
	}
	if m.handle != "" {
		return snapshot(*j)
	}
	if !validRequest.MatchString(m.request) {
		return needAuth()
	}
	status, v := s.Control.Request(ctx, "/api/vault/status?id="+m.request, nil)
	if status == 0 {
		return unavailable()
	}
	if status != 200 || text(v, "slot") != slot {
		m.request = ""
		return needAuth()
	}
	switch text(v, "state") {
	case "pending":
		return pending("CREDENTIAL_PENDING", "等待用户在本机完成输入。", "vault_request")
	case "submitted":
		h := text(v, "handle")
		if !validHandle.MatchString(h) {
			return needAuth()
		}
		m.handle = h
		m.request = ""
		if slot == "ssh" {
			j.move("ssh_ready")
		} else {
			j.move("panel_ready")
		}
		r := snapshot(*j)
		r.Code = "CREDENTIAL_READY"
		r.Message = "本机已取得临时授权，凭据不会返回给模型。"
		return r
	case "cancelled":
		m.request = ""
		return reply(false, "CREDENTIAL_CANCELLED", "用户取消了输入，本次操作已停止。")
	}
	m.request = ""
	return needAuth()
}

func binding(j *Job, m *session, action string) Fields {
	b := Fields{"job_id": j.ID, "plan_digest": j.PlanDigest}
	if m.action == action && m.approval != "" {
		b["approval_id"] = m.approval
	}
	return b
}

func approval(m *session, j *Job, action, phase, code string, v Fields) Result {
	id := text(v, "approval_id")
	if !validRef.MatchString(id) {
		return unavailable()
	}
	m.approval, m.action = id, action
	j.move(phase)
	return pending(code, "请在本机 OwnLine 窗口核对目标和操作。批准后用相同的任务编号继续。", action)
}

func remoteFailure(m *session, v Fields, status int) Result {
	m.approval, m.action = "", ""
	code := text(v, "code")
	switch code {
	case "PANEL_AUTH_REQUIRED", "VAULT_HANDLE_NOT_FOUND", "VAULT_SLOT_MISMATCH", "CHECK_TOKEN_INVALID", "VAULT_REQUEST_NOT_FOUND", "CHECK_EXPIRED":
		m.handle, m.check, m.request = "", "", ""
		return needAuth()
	case "SSH_KEY_INVALID":
		m.handle, m.check, m.request = "", "", ""
		return reply(false, "SSH_KEY_INVALID", "SSH 私钥无法解析，请核对私钥格式（需完整多行 PEM/OpenSSH 私钥）或口令后在本机重新输入，切勿在对话中发送私钥。", "vault_request")
	case "APPROVAL_DENIED", "APPROVAL_REJECTED", "APPROVAL_CANCELLED":
		return reply(false, "APPROVAL_DENIED", "用户未授权，停止操作。")
	case "PANEL_TARGET_CHANGED", "TARGET_CHANGED", "HOST_KEY_CHANGED", "APPROVAL_MISMATCH", "TARGET_MISMATCH", "DEVICE_MISMATCH":
		return reply(false, "TARGET_MISMATCH", "目标身份或计划不一致，操作已停止。请重新核对。")
	case "DEVICE_API_UNAVAILABLE":
		return reply(false, code, "当前面板缺少设备接口，或找不到该设备。请核对面板版本和设备状态。")
	case "APPROVAL_EXPIRED", "APPROVAL_NOT_FOUND", "APPROVAL_INVALID_OR_EXPIRED":
		return reply(false, code, "授权已过期，请重新发起本机确认。")
	case "LOCAL_BROWSER_REQUIRED", "PANEL_TLS_FAILED", "SUBSCRIPTION_UNVERIFIED", "EXISTING_INSTALL", "PREFLIGHT_NOT_READY", "SSH_TIMEOUT", "SSH_UNAVAILABLE", "INSTALL_CANCELLED", "INSTALL_TIMEOUT", "INSTALL_FAILED", "DELIVERY_UNVERIFIED", "INSTALL_IN_PROGRESS", "SSH_CHECK_FAILED", "SSH_AUTH_FAILED", "PANEL_VERIFY_FAILED", "DEVICE_REQUEST_FAILED", "DEVICE_EVIDENCE_MISSING", "NO_GUI", "APPROVAL_UI_UNAVAILABLE", "GUI_REQUIRED", "HOST_KEY_MISMATCH", "NO_ENABLED_NODES", "PANEL_PASSWORD_CHANGE_REQUIRED":
		return reply(false, code, "操作未通过，请在本机核对当前阶段和授权。", "status")
	}
	if status == 0 || status == 404 {
		return unavailable()
	}
	return reply(false, "OPERATION_REJECTED", "服务未完成本次操作，请检查本机授权和任务状态。", "status")
}

func (s *Service) check(ctx context.Context, j *Job, m *session) Result {
	if j.Goal != "deploy_node" || j.Started || j.Panel != "" {
		return reply(false, "DEPLOYMENT_NOT_ALLOWED", "此任务无需再次部署。", "status")
	}
	if m.check != "" && j.Phase == "checked" {
		return snapshot(*j)
	}
	if v := s.collect(ctx, j, m, "ssh"); m.handle == "" || m.slot != "ssh" {
		return v
	}
	b := binding(j, m, "ssh_check")
	b["vault_handle"] = m.handle
	if j.Target != "" {
		b["expected_target_digest"] = j.Target
	}
	status, v := s.Control.Request(ctx, "/api/agent/check", b)
	if status == 202 {
		r := approval(m, j, "ssh_check", "awaiting_fingerprint", "FINGERPRINT_CONFIRMATION_REQUIRED", v)
		if hkt := text(v, "host_key_type"); r.OK && validHostKeyType.MatchString(hkt) {
			r.State["host_key_type"] = hkt
		}
		return r
	}
	fp := text(v, "target_digest")
	if status != 200 || text(v, "code") != "SSH_READY" || !validRef.MatchString(text(v, "check_token")) || !hexDigest.MatchString(fp) || (j.Target != "" && fp != j.Target) {
		return remoteFailure(m, v, status)
	}
	m.check, m.handle, m.approval = text(v, "check_token"), "", ""
	j.Target = fp
	j.Evidence.Fingerprint = true
	j.move("checked")
	r := reply(true, "SSH_READY", "主机指纹与系统条件已核验，安装仍需本人确认。", "install")
	if hkt := text(v, "host_key_type"); validHostKeyType.MatchString(hkt) {
		r.State["host_key_type"] = hkt
	}
	return r
}

func (s *Service) install(ctx context.Context, j *Job, m *session) Result {
	if j.Started {
		if j.Phase == "installing" || j.Phase == "cancel_pending" {
			return s.reconcile(ctx, j)
		}
		return snapshot(*j)
	}
	if j.Goal != "deploy_node" || j.Target == "" || m.check == "" || (j.Phase != "checked" && j.Phase != "awaiting_install") {
		return reply(false, "SSH_CHECK_REQUIRED", "需要本机凭据和匹配的主机预检。", "vault_request", "ssh_check")
	}
	b := binding(j, m, "install")
	b["check_token"] = m.check
	b["target_digest"] = j.Target
	// Persist before the request that could consume the one-shot approval,
	// without appending an optimistic installing event to history until started.
	prevPhase := j.Phase
	if m.approval != "" {
		j.Started = true
		j.Phase = "installing"
		if s.Jobs.save(*j) != nil {
			return storeFailure()
		}
	}
	status, v := s.Control.Request(ctx, "/api/agent/install", b)
	if status == 202 && text(v, "code") == "INSTALL_STARTED" {
		j.Started = true
		j.commitPhase("installing")
		m.approval, m.check = "", ""
		return reply(true, "INSTALL_STARTED", "远程安装已开始。请在本机查看进度，完成后将直接返回登录地址、用户名和初始密码。", "status")
	}
	if status == 202 {
		j.Started = false
		j.Phase = prevPhase
		return approval(m, j, "install", "awaiting_install", "INSTALL_CONFIRMATION_REQUIRED", v)
	}
	if j.Started && (status == 0 || status >= 500) {
		return attention()
	}
	j.Started = false
	j.Phase = prevPhase
	j.move("checked")
	m.check = ""
	return remoteFailure(m, v, status)
}

func (s *Service) installStatus(ctx context.Context, j Job) (Fields, bool) {
	status, v := s.Control.Request(ctx, "/api/agent/status", nil)
	return v, status == 200 && text(v, "job_id") == j.ID && text(v, "plan_digest") == j.PlanDigest
}

func (s *Service) reconcile(ctx context.Context, j *Job) Result {
	v, matches := s.installStatus(ctx, *j)
	if !matches {
		j.move("attention")
		r := attention()
		r.State["remote_may_have_changed"] = true
		return r
	}
	if sessionState(v) == "running" {
		r := reply(true, "INSTALL_RUNNING", "安装仍在运行，请稍后查询原任务。", "status")
		if stage := text(v, "stage"); validStage.MatchString(stage) {
			r.State["stage"] = stage
		}
		return r
	}
	d, _ := v["delivery"].(Fields)
	ev := deliveryEvidence(d)
	ev.Fingerprint = j.Evidence.Fingerprint
	j.Evidence = ev
	if origin, err := sshkit.PanelOrigin(text(d, "dashboard_url")); err == nil {
		j.Panel = digest(origin)
	}
	if sessionState(v) == "done" && ev.delivered() && j.Panel != "" {
		j.move("delivery_verified")
		r := reply(true, "DELIVERY_VERIFIED", "已核对 HTTPS、面板登录和订阅。请直接把登录入口、用户名、初始密码（如已返回）及提醒（登录后立即修改初始密码，勿截图外传）回复给用户。", "vault_request")
		r.State["delivery"] = SafeStatus(v)["delivery"]
		return r
	}
	j.move("attention")
	r := attention()
	if v["error_code"] == "INSTALL_CANCELLED" {
		j.move("cancelled")
		r.Code = "INSTALL_CANCELLED"
	}
	r.State["remote_may_have_changed"] = true
	if safe := SafeStatus(v)["delivery"]; safe != nil {
		r.State["delivery"] = safe
	}
	return r
}

func (s *Service) cancel(ctx context.Context, j *Job, m *session) Result {
	if j.Phase == "installing" || j.Phase == "cancel_pending" {
		status, data := s.Control.Request(ctx, "/api/agent/cancel", Fields{"job_id": j.ID, "plan_digest": j.PlanDigest})
		if status != 202 {
			return remoteFailure(m, data, status)
		}
		j.move("cancel_pending")
		r := reply(true, "CANCEL_PENDING", "已请求停止安装。远端可能已有变更，请等待核查。", "status")
		r.State["remote_may_have_changed"] = true
		return r
	}
	s.Control.Request(ctx, "/api/agent/cancel", Fields{"job_id": j.ID, "plan_digest": j.PlanDigest})
	if m.request != "" {
		s.Control.Request(ctx, "/api/vault/cancel", Fields{"request_id": m.request})
	}
	if m.handle != "" {
		s.Control.Request(ctx, "/api/vault/clear", Fields{"handle": m.handle})
	}
	m.request, m.handle, m.check, m.approval = "", "", "", ""
	j.move("cancelled")
	j.Evidence.Egress = false
	return reply(true, "CANCELLED", "已停止本地任务。已发生的远端操作和设备授权不会自动撤销。")
}

func (s *Service) verify(ctx context.Context, j *Job, m *session) Result {
	if j.Phase == "installing" || j.Phase == "cancel_pending" {
		return s.reconcile(ctx, j)
	}
	if r := s.collect(ctx, j, m, "panel_auth"); m.handle == "" || m.slot != "panel_auth" {
		return r
	}
	b := binding(j, m, "apply")
	b["plan"] = Fields{"verify": Fields{"panel_handle": m.handle}}
	if j.Panel != "" {
		b["expected_panel_digest"] = j.Panel
	}
	status, v := s.Control.Request(ctx, "/api/topology/apply", b)
	if status == 202 {
		return approval(m, j, "apply", "awaiting_verify", "PANEL_CONFIRMATION_REQUIRED", v)
	}
	panel := text(v, "panel_digest")
	if status != 200 || v["ok"] != true || text(v, "job_id") != j.ID || text(v, "plan_digest") != j.PlanDigest || !hexDigest.MatchString(panel) || j.Panel != "" && j.Panel != panel {
		j.Evidence.HTTPS, j.Evidence.Login, j.Evidence.Subscription, j.Evidence.Egress = false, false, false, false
		j.move("attention")
		if status == 401 || status == 403 || text(v, "code") == "PANEL_PASSWORD_CHANGE_REQUIRED" {
			m.handle = ""
		}
		return remoteFailure(m, v, status)
	}
	ev := deliveryEvidence(v)
	if !ev.delivered() {
		j.move("attention")
		j.Evidence = ev
		return reply(false, "DELIVERY_UNVERIFIED", "登录、证书或订阅尚未全部通过，请核对面板。", "vault_request")
	}
	m.approval = ""
	ev.Fingerprint = j.Evidence.Fingerprint
	j.Evidence = ev
	j.Panel = panel
	j.move("delivery_verified")
	next := "create_device_pairing"
	if j.Device != "" {
		j.move("challenge_pending")
		next = "verify_device"
	}
	r := reply(true, "PANEL_VERIFIED", "已验证自有面板、登录和订阅。还需在设备上验证出网。", next)
	r.State["nodes"] = safeNodes(v)
	return r
}

func safeNodes(v Fields) []SafeNodeView {
	nodes, _ := v["nodes"].([]any)
	out := []SafeNodeView{}
	for _, raw := range nodes {
		n, _ := raw.(Fields)
		id := text(n, "id")
		if !deviceID.MatchString(id) {
			continue
		}
		p, role := text(n, "protocol"), text(n, "role")
		switch p {
		case "vless", "hysteria2":
		default:
			p = "other"
		}
		switch role {
		case "exit", "relay", "standalone":
		default:
			role = "other"
		}
		out = append(out, SafeNodeView{ID: id, Protocol: p, Role: role, Enabled: n["enabled"] == true})
		if len(out) >= 64 {
			break
		}
	}
	return out
}

func (s *Service) device(ctx context.Context, j *Job, m *session, pair bool) Result {
	if pair && j.Device != "" {
		return snapshot(*j)
	}
	if !pair && j.Device == "" {
		return reply(false, "PAIRING_REQUIRED", "还没有配对记录。", "create_device_pairing")
	}
	if m.handle == "" || m.slot != "panel_auth" {
		return needAuth()
	}
	if j.Panel == "" || !j.Evidence.delivered() || j.Phase == "panel_ready" || j.Phase == "awaiting_panel_auth" {
		return reply(false, "PANEL_VERIFICATION_REQUIRED", "需要先核验面板和可用订阅。", "apply")
	}
	action, path := "verify_device", "/api/agent/devices/status"
	if pair {
		action, path = "create_device_pairing", "/api/agent/devices/pair"
	}
	b := binding(j, m, action)
	b["panel_handle"], b["expected_panel_digest"] = m.handle, j.Panel
	if !pair {
		b["device_id"] = j.Device
	}
	status, v := s.Control.Request(ctx, path, b)
	if pair && status == 202 {
		return approval(m, j, action, "awaiting_pair", "PAIR_CONFIRMATION_REQUIRED", v)
	}
	id := text(v, "device_id")
	if status != 200 || v["ok"] != true || !deviceID.MatchString(id) || text(v, "job_id") != j.ID || (!pair && id != j.Device) {
		if text(v, "code") == "PANEL_AUTH_REQUIRED" {
			m.handle = ""
		}
		return remoteFailure(m, v, status)
	}
	m.approval = ""
	phase := text(v, "phase")
	switch phase {
	case "pairing_created", "paired", "subscription_fetched", "challenge_pending", "egress_verified", "revoked", "expired":
	default:
		return reply(false, "INVALID_EVIDENCE", "未收到可核实的设备状态。", "verify_device")
	}
	j.Device = id
	j.Evidence.Fetched = v["subscription_fetched"] == true
	j.Evidence.VerifiedAt = number(v, "verified_at")
	now := time.Now().Unix()
	j.Evidence.Egress = phase == "egress_verified" && j.Evidence.Fetched && v["egress_verified"] == true && j.Evidence.VerifiedAt > now-300 && j.Evidence.VerifiedAt <= now+5
	if phase == "egress_verified" && !j.Evidence.Egress {
		phase = "challenge_pending"
	}
	j.move(phase)
	if j.Evidence.Egress {
		return reply(true, "EGRESS_VERIFIED", "配对浏览器已通过本次线路出口验证。")
	}
	if phase == "expired" || phase == "revoked" {
		return reply(false, "PAIRING_CLOSED", "配对已失效，需另建任务。", "vault_request")
	}
	r := reply(true, "DEVICE_PENDING", "请在本人面板中扫码，在手机上导入并授权连接，再返回配对页面完成验证。", "verify_device")
	r.State["client_confirmed"] = v["client_confirmed"] == true
	r.State["route_available"] = v["route_available"] == true
	return r
}
