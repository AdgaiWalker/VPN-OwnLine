package localsetup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

func onlyKeys(body map[string]any, allowed ...string) bool {
	for k := range body {
		ok := false
		for _, name := range allowed {
			if name == k {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func shaDigest(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }

func (s *Server) handleAgentCheck(w http.ResponseWriter, r *http.Request, body map[string]any) {
	b, ok := bindingOf(body)
	if !ok || !onlyKeys(body, "vault_handle", "ssh_port", "job_id", "plan_digest", "expected_target_digest", "approval_id") {
		s.reject(w, 400, "INVALID_CHECK")
		return
	}
	handle := textField(body, "vault_handle")
	p, err := s.Vault.Borrow(handle, vault.SlotSSH)
	if err != nil {
		s.writeVaultErr(w, err)
		return
	}
	port, _ := strconv.Atoi(p["ssh_port"])
	if raw, exists := body["ssh_port"]; exists && raw != float64(port) {
		s.reject(w, 409, "TARGET_CHANGED")
		return
	}
	target, err := sshkit.NormalizeTarget(sshkit.Target{Host: p["host"], Port: port, Username: p["username"]})
	if err != nil {
		s.reject(w, 400, "INVALID_TARGET")
		return
	}
	creds := sshkit.Credentials{Password: p["password"], PrivateKey: p["private_key"], Passphrase: p["passphrase"]}
	subject := fmt.Sprintf("%s@%s:%d", target.Username, target.Host, target.Port)
	if textField(body, "approval_id") == "" {
		// Without a trusted fingerprint, DialSSH always stops in HostKeyCallback,
		// before sending credentials or opening a remote session.
		_, err = s.Session.checker(r.Context(), target, creds, false)
		var prob *sshkit.Problem
		if !errors.As(err, &prob) || prob.Code != "HOST_KEY_CONFIRMATION" || prob.Fingerprint == "" {
			s.checkFailure(w, err)
			return
		}
		if expected := textField(body, "expected_target_digest"); expected != "" && expected != shaDigest(subject+"\x00"+prob.Fingerprint) {
			s.reject(w, 409, "TARGET_CHANGED")
			return
		}
		s.approve(w, body, "fingerprint", subject, prob.Fingerprint, sshkit.FormatHostKeyType(prob.HostKeyType))
		return
	}
	fp, approved := s.approve(w, body, "fingerprint", subject, "", "")
	if !approved {
		return
	}
	target.Fingerprint = fp
	digest := shaDigest(subject + "\x00" + fp)
	if fp == "" || (textField(body, "expected_target_digest") != "" && textField(body, "expected_target_digest") != digest) {
		s.reject(w, 409, "TARGET_CHANGED")
		return
	}
	// A clear or expiry racing the browser confirmation invalidates the request.
	if !s.Vault.Clear(handle) {
		s.reject(w, 409, "VAULT_HANDLE_NOT_FOUND")
		return
	}
	checked, err := s.Session.check(r.Context(), target, creds, false, b)
	if err != nil {
		s.checkFailure(w, err)
		return
	}
	if textField(checked, "check_token") == "" {
		details, _ := checked["result"].(map[string]any)
		if details["existing_controller"] == true || details["existing_singbox"] == true {
			s.reject(w, 409, "EXISTING_INSTALL")
			return
		}
		s.reject(w, 409, "PREFLIGHT_NOT_READY")
		return
	}
	resp := map[string]any{"ok": true, "code": "SSH_READY", "check_token": checked["check_token"], "target_digest": digest, "fingerprint_verified": true, "ready_for_install": true}
	if details, ok := checked["result"].(map[string]any); ok {
		if hkType := sshkit.FormatHostKeyType(textField(details, "host_key_type")); hkType != "" {
			resp["host_key_type"] = hkType
		}
	}
	s.writeJSON(w, 200, resp)
}

func (s *Server) checkFailure(w http.ResponseWriter, err error) {
	var p *sshkit.Problem
	if errors.As(err, &p) {
		switch p.Code {
		case "HOST_KEY_CHANGED", "SSH_AUTH_FAILED", "SSH_TIMEOUT", "SSH_UNAVAILABLE", "REMOTE_CHECK_FAILED", "SSH_KEY_INVALID", "INVALID_HOST", "INVALID_USERNAME", "INVALID_PORT":
			s.Diag.Emit("ssh_check_failed", map[string]any{"code": p.Code})
			status := 409
			if p.Code == "SSH_KEY_INVALID" {
				status = 400
			}
			out := map[string]any{"ok": false, "code": p.Code}
			if p.Message != "" {
				out["message"] = p.Message
			}
			s.writeJSON(w, status, out)
			return
		}
	}
	s.Diag.Emit("ssh_check_failed", map[string]any{"code": "SSH_CHECK_FAILED"})
	s.reject(w, 409, "SSH_CHECK_FAILED")
}

func (s *Server) handleAgentInstall(w http.ResponseWriter, body map[string]any) {
	b, ok := bindingOf(body)
	if !ok || !onlyKeys(body, "job_id", "plan_digest", "check_token", "approval_id", "target_digest") {
		s.reject(w, 400, "INVALID_INSTALL")
		return
	}
	tok := textField(body, "check_token")
	sess := s.Session
	sess.mu.Lock()
	ct := sess.targets[tok]
	if ct == nil || ct.binding != b || time.Since(ct.createdAt) > 15*time.Minute {
		sess.mu.Unlock()
		s.reject(w, 409, "CHECK_TOKEN_INVALID")
		return
	}
	target := ct.target
	hostKeyType := ct.hostKeyType
	sess.mu.Unlock()
	subject := fmt.Sprintf("%s@%s:%d", target.Username, target.Host, target.Port)
	if expected := textField(body, "target_digest"); expected != "" && expected != shaDigest(subject+"\x00"+target.Fingerprint) {
		s.reject(w, 409, "TARGET_CHANGED")
		return
	}
	if !s.requireApproval(w, body, "install", subject, target.Fingerprint, hostKeyType) {
		return
	}
	if err := sess.start(tok, b); err != nil {
		s.reject(w, 409, "CHECK_TOKEN_INVALID")
		return
	}
	s.Diag.Emit("install_started", map[string]any{})
	if s.openLocal != nil {
		s.openLocal(s.Guard.Origin + "/")
	}
	s.writeJSON(w, 202, map[string]any{"ok": true, "code": "INSTALL_STARTED", "state": "running", "job_id": b.jobID, "plan_digest": b.digest})
}

func (s *Server) handleAgentCancel(w http.ResponseWriter, body map[string]any) {
	b, ok := bindingOf(body)
	if !ok {
		s.reject(w, 400, "INVALID_JOB")
		return
	}
	sess := s.Session
	sess.mu.Lock()
	running := sess.binding == b && sess.cancel != nil
	if running {
		sess.cancel()
	}
	for id, t := range sess.targets {
		if t.binding == b {
			delete(sess.targets, id)
		}
	}
	sess.mu.Unlock()
	s.approvals.mu.Lock()
	for id, x := range s.approvals.pending {
		if x.jobID == b.jobID && x.planDigest == b.digest {
			delete(s.approvals.pending, id)
		}
	}
	s.approvals.mu.Unlock()
	s.writeJSON(w, 202, map[string]any{"ok": true, "code": "CANCEL_REQUESTED", "remote_may_have_changed": running, "job_id": b.jobID})
}

func (s *Server) panelJSON(ctx context.Context, auth map[string]string, method, path string, payload any) (map[string]any, int, error) {
	p, err := sshkit.NewPanelClient(auth, s.panelTransport)
	if err != nil {
		return nil, 0, err
	}
	return p.JSON(ctx, method, path, payload)
}

func (s *Server) handleExecution(w http.ResponseWriter, r *http.Request, body map[string]any, capability bool) {
	var params map[string]any
	if capability {
		name := textField(body, "name")
		if name == "" {
			s.reject(w, 400, "CAPABILITY_NAME_REQUIRED")
			return
		}
		if name != "topology-verify" {
			s.reject(w, 422, "CAPABILITY_UNSUPPORTED")
			return
		}
		params, _ = body["params"].(map[string]any)
		if body["params"] != nil && params == nil {
			s.reject(w, 400, "INVALID_PARAMETERS")
			return
		}
	} else {
		plan, ok := body["plan"].(map[string]any)
		if !ok {
			s.reject(w, 400, "TOPOLOGY_PLAN_REQUIRED")
			return
		}
		if !onlyKeys(plan, "verify") || plan["verify"] == nil {
			s.reject(w, 422, "UNSUPPORTED_PLAN")
			return
		}
		params, ok = plan["verify"].(map[string]any)
		if !ok && plan["verify"] != true {
			s.reject(w, 400, "INVALID_PARAMETERS")
			return
		}
	}
	if body["dry_run"] != nil && body["dry_run"] != false && body["dry_run"] != true {
		s.reject(w, 400, "INVALID_PARAMETERS")
		return
	}
	if !onlyKeys(params, "panel_handle", "quick", "check_subscription") || (params["check_subscription"] != nil && params["check_subscription"] != true) || (params["quick"] != nil && params["quick"] != false) || !onlyKeys(body, "job_id", "plan_digest", "name", "params", "plan", "approval_id", "expected_panel_digest", "panel_handle", "dry_run") {
		s.reject(w, 400, "INVALID_PARAMETERS")
		return
	}
	if body["dry_run"] == true {
		s.writeJSON(w, 200, map[string]any{"ok": true, "dry_run": true, "capability": "topology-verify"})
		return
	}
	b, ok := bindingOf(body)
	if !ok {
		s.reject(w, 400, "INVALID_JOB")
		return
	}
	handle := textField(params, "panel_handle")
	if handle == "" {
		handle = textField(body, "panel_handle")
	}
	var auth map[string]string
	var subToken string
	if handle == "" {
		current, d := s.Session.privateReceipt()
		if current != b || textField(d, "password") == "" {
			s.reject(w, 403, "PANEL_AUTH_REQUIRED")
			return
		}
		subToken = textField(d, "sub_token")
		auth = map[string]string{"username": textField(d, "username"), "password": textField(d, "password"), "dashboard_url": textField(d, "dashboard_url")}
	} else {
		var err error
		auth, err = s.Vault.Borrow(handle, vault.SlotPanelAuth)
		if err != nil {
			s.reject(w, 403, "PANEL_AUTH_REQUIRED")
			return
		}
	}
	client, err := sshkit.NewPanelClient(auth, s.panelTransport)
	if err != nil {
		s.reject(w, 400, "INVALID_PANEL_ORIGIN")
		return
	}
	digest := shaDigest(client.Origin)
	if target := textField(body, "expected_panel_digest"); target != "" && target != digest {
		s.reject(w, 409, "PANEL_TARGET_CHANGED")
		return
	}
	if !s.requireApproval(w, body, "apply", client.Origin, "", "") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	ev := client.Verify(ctx, subToken)
	enabled := 0
	for _, n := range ev.Nodes {
		if n.Enabled {
			enabled++
		}
	}
	state, code, status := "verified", "PANEL_VERIFIED", 200
	switch {
	case !ev.HTTPS:
		state, code, status = "attention", "PANEL_TLS_FAILED", 502
	case !ev.Login:
		state, code, status = "attention", "PANEL_AUTH_REQUIRED", 403
	case ev.RequiresChange && subToken == "":
		state, code, status = "attention", "PANEL_PASSWORD_CHANGE_REQUIRED", 409
	case !ev.Subscription:
		state, code, status = "attention", "SUBSCRIPTION_UNVERIFIED", 502
	}
	s.writeJSON(w, status, map[string]any{
		"job_id": b.jobID, "plan_digest": b.digest, "panel_digest": digest,
		"ok": status == 200, "code": code, "state": state, "nodes": ev.Nodes, "enabled_nodes": enabled,
		"https_ok": ev.HTTPS, "login_ok": ev.Login, "subscription_ok": ev.Subscription, "panel_change_required": ev.RequiresChange,
	})
}
