package localsetup

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

func (s *Server) recordSubBaseline(origin, subToken string) {
	if origin == "" || subToken == "" {
		return
	}
	digest := shaDigest(subToken)
	s.nodeSubMu.Lock()
	if s.nodeSubBaselines == nil {
		s.nodeSubBaselines = make(map[string]string)
	}
	if _, exists := s.nodeSubBaselines[origin]; !exists {
		s.nodeSubBaselines[origin] = digest
	}
	s.nodeSubMu.Unlock()
}

func (s *Server) checkSubBaseline(origin, subToken string) (string, bool) {
	if subToken == "" {
		s.nodeSubMu.Lock()
		base := s.nodeSubBaselines[origin]
		s.nodeSubMu.Unlock()
		return "", base == ""
	}
	digest := shaDigest(subToken)
	s.nodeSubMu.Lock()
	base, exists := s.nodeSubBaselines[origin]
	if !exists {
		if s.nodeSubBaselines == nil {
			s.nodeSubBaselines = make(map[string]string)
		}
		s.nodeSubBaselines[origin] = digest
		s.nodeSubMu.Unlock()
		return digest, true
	}
	s.nodeSubMu.Unlock()
	return digest, base == digest
}

func (s *Server) borrowPanelClient(handle string) (*sshkit.PanelClient, int, string) {
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return nil, http.StatusForbidden, "PANEL_AUTH_REQUIRED"
	}
	auth, err := s.Vault.Borrow(handle, vault.SlotPanelAuth)
	if err != nil {
		return nil, http.StatusForbidden, "PANEL_AUTH_REQUIRED"
	}
	pc, err := sshkit.NewPanelClient(auth, s.panelTransport)
	if err != nil {
		return nil, http.StatusBadRequest, "INVALID_PANEL_ORIGIN"
	}
	return pc, 0, ""
}

func (s *Server) borrowNodeSSHTarget(handle, pinnedFP string) (sshkit.Target, sshkit.Credentials, int, string) {
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return sshkit.Target{}, sshkit.Credentials{}, http.StatusForbidden, "VAULT_HANDLE_NOT_FOUND"
	}
	p, err := s.Vault.Borrow(handle, vault.SlotSSH)
	if err != nil {
		return sshkit.Target{}, sshkit.Credentials{}, http.StatusNotFound, "VAULT_HANDLE_NOT_FOUND"
	}
	port := 22
	if raw := strings.TrimSpace(p["ssh_port"]); raw != "" {
		if n, perr := strconv.Atoi(raw); perr == nil && n > 0 && n <= 65535 {
			port = n
		}
	}
	fp := strings.TrimSpace(pinnedFP)
	target, err := sshkit.NormalizeTarget(sshkit.Target{
		Host:              p["host"],
		Port:              port,
		Username:          p["username"],
		Fingerprint:       fp,
		PinnedFingerprint: fp,
	})
	if err != nil {
		return sshkit.Target{}, sshkit.Credentials{}, http.StatusBadRequest, "INVALID_TARGET"
	}
	creds := sshkit.Credentials{
		Password:   p["password"],
		PrivateKey: p["private_key"],
		Passphrase: p["passphrase"],
	}
	return target, creds, 0, ""
}

func mapNodeSSHProblem(err error) (int, string, string) {
	var p *sshkit.Problem
	if errors.As(err, &p) {
		switch p.Code {
		case "HOST_KEY_CHANGED", "TARGET_CHANGED":
			return http.StatusConflict, "TARGET_CHANGED", "remote host fingerprint changed"
		case "NODE_CONFLICT":
			return http.StatusConflict, "NODE_CONFLICT", "existing service conflict on target"
		case "NODE_EXISTS":
			return http.StatusConflict, "NODE_CONFLICT", "node name already exists on master panel"
		case "JOIN_TOKEN_EXPIRED":
			return http.StatusNotFound, "JOIN_TOKEN_EXPIRED", "join token is invalid or expired"
		case "HOST_KEY_CONFIRMATION":
			return http.StatusConflict, "HOST_KEY_CONFIRMATION", "host key confirmation required"
		default:
			st := p.Status
			if st < 400 || st > 599 {
				st = http.StatusBadGateway
			}
			return st, p.Code, "node operation failed"
		}
	}
	return http.StatusBadGateway, "NODE_ADD_FAILED", "node operation failed"
}

func readBootstrapMeta(ctx context.Context, pc *sshkit.PanelClient) (version, subToken string) {
	boot, status, err := pc.JSON(ctx, http.MethodGet, "/api/bootstrap", nil)
	if err != nil || status != http.StatusOK {
		return "", ""
	}
	settings, _ := boot["settings"].(map[string]any)
	version, _ = settings["version"].(string)
	subToken, _ = settings["sub_token"].(string)
	return version, subToken
}

func (s *Server) handleNodeCheckMaster(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	pc, status, code := s.borrowPanelClient(textField(body, "panel_handle"))
	if code != "" {
		s.reject(w, status, code)
		return
	}
	nodes, err := pc.ListNodes(ctx)
	if err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	nodeName := strings.TrimSpace(textField(body, "node_name"))
	conflict := false
	for _, n := range nodes {
		if n.Name == nodeName && nodeName != "" {
			conflict = true
			break
		}
	}
	ver, subToken := readBootstrapMeta(ctx, pc)
	var digest string
	if subToken != "" {
		s.recordSubBaseline(pc.Origin, subToken)
		digest = shaDigest(subToken)
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"master_origin":    pc.Origin,
		"version":          ver,
		"compatible":       true,
		"name_conflict":    conflict,
		"node_count":       len(nodes),
		"sub_token_digest": digest,
	})
}

func nodeJoinSpecFromBody(body map[string]any) (sshkit.JoinTokenRequest, int, string) {
	name := strings.TrimSpace(textField(body, "name"))
	role := strings.TrimSpace(textField(body, "role"))
	if role != "exit" && role != "relay" {
		return sshkit.JoinTokenRequest{}, http.StatusBadRequest, "INVALID_ROLE"
	}
	port := 443
	if role == "relay" {
		port = 8443
	}
	if rawPort, ok := body["port"].(float64); ok && rawPort != 0 {
		if rawPort < 1 || rawPort > 65535 {
			return sshkit.JoinTokenRequest{}, http.StatusBadRequest, "INVALID_PORT"
		}
		port = int(rawPort)
	}
	autoPair, _ := body["auto_pair"].(bool)
	landing := strings.TrimSpace(textField(body, "landing_host"))
	return sshkit.JoinTokenRequest{
		Name:        name,
		Role:        role,
		Port:        port,
		AutoPair:    autoPair,
		LandingHost: landing,
	}, 0, ""
}

func (s *Server) handleNodeJoinToken(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	pc, status, code := s.borrowPanelClient(textField(body, "panel_handle"))
	if code != "" {
		s.reject(w, status, code)
		return
	}
	req, st, errCode := nodeJoinSpecFromBody(body)
	if errCode != "" {
		s.reject(w, st, errCode)
		return
	}
	tokRes, err := pc.IssueJoinToken(ctx, req)
	if err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	// Omit raw token from the HTTP payload; reverse mode only needs the issued command.
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"command":       tokRes.Command,
		"expires_in":    tokRes.ExpiresIn,
		"expires_at":    tokRes.ExpiresAt,
		"master_origin": pc.Origin,
	})
}

func (s *Server) handleNodeSSHPreflight(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	pinnedFP := strings.TrimSpace(textField(body, "pinned_fingerprint"))
	target, creds, status, code := s.borrowNodeSSHTarget(textField(body, "ssh_handle"), pinnedFP)
	if code != "" {
		s.reject(w, status, code)
		return
	}
	res, err := s.Session.checker(ctx, target, creds, false)
	if err != nil {
		var p *sshkit.Problem
		if errors.As(err, &p) && p.Code == "HOST_KEY_CONFIRMATION" && pinnedFP == "" && p.Fingerprint != "" {
			s.writeJSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"target_host":       target.Host,
				"port":              target.Port,
				"username":          target.Username,
				"fingerprint":       p.Fingerprint,
				"host_key_type":     sshkit.FormatHostKeyType(p.HostKeyType),
				"ready":             true,
				"existing_conflict": false,
			})
			return
		}
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	existSB := res["existing_singbox"] == true
	existCtl := res["existing_controller"] == true
	conflict := existSB || existCtl
	conflictReason := ""
	if existCtl {
		conflictReason = "existing OwnLine panel or controller detected"
	} else if existSB {
		conflictReason = "existing sing-box installation detected"
	}
	ready := res["ready_for_install"] == true && !conflict
	fp := textField(res, "fingerprint")
	hkType := sshkit.FormatHostKeyType(textField(res, "host_key_type"))
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"target_host":       target.Host,
		"port":              target.Port,
		"username":          target.Username,
		"fingerprint":       fp,
		"host_key_type":     hkType,
		"ready":             ready,
		"existing_conflict": conflict,
		"conflict_reason":   conflictReason,
	})
}

func (s *Server) handleNodeSSHJoin(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	pc, status, code := s.borrowPanelClient(textField(body, "panel_handle"))
	if code != "" {
		s.reject(w, status, code)
		return
	}
	pinnedFP := strings.TrimSpace(textField(body, "pinned_fingerprint"))
	if pinnedFP == "" {
		s.reject(w, http.StatusConflict, "HOST_KEY_CONFIRMATION")
		return
	}
	target, creds, status, code := s.borrowNodeSSHTarget(textField(body, "ssh_handle"), pinnedFP)
	if code != "" {
		s.reject(w, status, code)
		return
	}
	req, st, errCode := nodeJoinSpecFromBody(body)
	if errCode != "" {
		s.reject(w, st, errCode)
		return
	}
	// Never pass Node-2 SSH credentials to the master panel client.
	tokRes, err := pc.IssueJoinToken(ctx, req)
	if err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	script, err := pc.FetchJoinScript(ctx, tokRes.JoinPath)
	if err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	if err := sshkit.ExecuteJoinScriptViaSSH(ctx, target, creds, script); err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"joined":              true,
		"node_name":           req.Name,
		"node_role":           req.Role,
		"panel_installed":     false,
		"provenance_verified": true,
	})
}

func (s *Server) handleNodeRelayPair(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	pc, status, code := s.borrowPanelClient(textField(body, "panel_handle"))
	if code != "" {
		s.reject(w, status, code)
		return
	}
	nodeName := strings.TrimSpace(textField(body, "node_name"))
	landingHost := strings.TrimSpace(textField(body, "landing_host"))
	if landingHost != "" {
		nodes, err := pc.ListNodes(ctx)
		if err != nil {
			st, errCode, msg := mapNodeSSHProblem(err)
			s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
			return
		}
		landingName := ""
		for _, n := range nodes {
			if n.Role != "relay" && (n.Name == landingHost || n.Host == landingHost) {
				landingName = n.Name
				break
			}
		}
		if landingName == "" {
			s.reject(w, http.StatusNotFound, "LANDING_NODE_NOT_FOUND")
			return
		}
		if err := pc.RelayBind(ctx, nodeName, landingName); err != nil {
			st, errCode, msg := mapNodeSSHProblem(err)
			s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paired": true, "node_name": nodeName, "landing_name": landingName})
		return
	}
	res, err := pc.RelayAutoPair(ctx)
	if err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paired": res.Paired, "node_name": res.Node})
}

func (s *Server) handleNodeVerify(w http.ResponseWriter, ctx context.Context, body map[string]any) {
	pc, status, code := s.borrowPanelClient(textField(body, "panel_handle"))
	if code != "" {
		s.reject(w, status, code)
		return
	}
	nodeName := strings.TrimSpace(textField(body, "node_name"))
	nodes, err := pc.ListNodes(ctx)
	if err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	_, subToken := readBootstrapMeta(ctx, pc)
	_, subUnchanged := s.checkSubBaseline(pc.Origin, subToken)

	var matched *sshkit.PanelNode
	for i := range nodes {
		if nodes[i].Name == nodeName {
			matched = &nodes[i]
			break
		}
	}
	if matched == nil {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok":                  true,
			"joined":              false,
			"verified":            false,
			"node_name":           nodeName,
			"node_count":          len(nodes),
			"sub_token_unchanged": subUnchanged,
		})
		return
	}
	vr, err := pc.VerifyNodes(ctx)
	if err != nil {
		st, errCode, msg := mapNodeSSHProblem(err)
		s.writeJSON(w, st, map[string]any{"ok": false, "code": errCode, "message": msg})
		return
	}
	verified := false
	health := map[string]any{}
	for _, item := range vr.Results {
		if item.Name == matched.Name {
			verified = item.OK
			health = map[string]any{"status": item.Health, "detail": item.Detail, "ms": item.MS}
			break
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"joined":              true,
		"verified":            verified,
		"node_name":           matched.Name,
		"node_role":           matched.Role,
		"node_count":          len(nodes),
		"sub_token_unchanged": subUnchanged,
		"health":              health,
	})
}
