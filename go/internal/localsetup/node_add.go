package localsetup

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

// NodeOpError is a structured, secret-free error returned by in-process node-add operations.
type NodeOpError struct {
	Status  int
	Code    string
	Message string
}

func (e *NodeOpError) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

type (
	NodeMasterCheck   = agent.MasterCheckResult
	NodeJoinTokenSpec = agent.NodeJoinTokenSpec
	NodeJoinTokenOut  = agent.NodeJoinTokenOutput
	NodeSSHPreflight  = agent.NodeSSHPreflightResult
	NodeSSHJoinOut    = agent.NodeSSHJoinResult
	NodeVerifyOut     = agent.NodeVerifyResult
)

func toAgentNodeErr(err error, fallback string) error {
	if err == nil {
		return nil
	}
	var op *NodeOpError
	if errors.As(err, &op) {
		switch op.Code {
		case "JOIN_TOKEN_EXPIRED":
			return agent.ErrJoinTokenExpired
		case "TARGET_CHANGED", "HOST_KEY_CHANGED":
			return agent.ErrTargetChanged
		case "NODE_CONFLICT", "NODE_EXISTS", "EXISTING_INSTALL":
			return agent.ErrNodeConflict
		default:
			return &agent.NodeAddError{Code: op.Code, Message: op.Message}
		}
	}
	return &agent.NodeAddError{Code: fallback, Message: err.Error()}
}

// Direct agent.NodeAddExecutor implementation on *Server (eliminates nodeAddControl mirror adapter).
func (s *Server) CheckMasterForNodeAdd(ctx context.Context, panelHandle, nodeName string) (agent.MasterCheckResult, error) {
	res, err := s.NodeCheckMaster(ctx, panelHandle, nodeName)
	return res, toAgentNodeErr(err, "NODE_ADD_FAILED")
}

func (s *Server) IssueNodeJoinToken(ctx context.Context, panelHandle string, req agent.NodeJoinTokenSpec) (agent.NodeJoinTokenOutput, error) {
	res, err := s.NodeIssueJoinToken(ctx, panelHandle, req)
	return res, toAgentNodeErr(err, "NODE_ADD_FAILED")
}

func (s *Server) PreflightNodeSSH(ctx context.Context, sshHandle, pinnedFP string) (agent.NodeSSHPreflightResult, error) {
	res, err := s.NodeSSHPreflight(ctx, sshHandle, pinnedFP)
	return res, toAgentNodeErr(err, "SSH_PREFLIGHT_FAILED")
}

func (s *Server) ExecuteNodeSSHJoin(ctx context.Context, panelHandle, sshHandle, pinnedFP string, req agent.NodeJoinTokenSpec) (agent.NodeSSHJoinResult, error) {
	res, err := s.NodeSSHJoin(ctx, panelHandle, sshHandle, pinnedFP, req)
	return res, toAgentNodeErr(err, "NODE_JOIN_FAILED")
}

func (s *Server) PairRelayNode(ctx context.Context, panelHandle, nodeName, landingHost string) error {
	return toAgentNodeErr(s.NodeRelayPair(ctx, panelHandle, nodeName, landingHost), "RELAY_PAIR_FAILED")
}

func (s *Server) PollAndVerifyNode(ctx context.Context, panelHandle, nodeName string) (agent.NodeVerifyResult, error) {
	res, err := s.NodeVerify(ctx, panelHandle, nodeName)
	return res, toAgentNodeErr(err, "NODE_VERIFY_FAILED")
}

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

func (s *Server) borrowPanelClient(handle string) (*sshkit.PanelClient, error) {
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return nil, &NodeOpError{Status: http.StatusForbidden, Code: "PANEL_AUTH_REQUIRED", Message: "panel auth handle required"}
	}
	auth, err := s.Vault.Borrow(handle, vault.SlotPanelAuth)
	if err != nil {
		return nil, &NodeOpError{Status: http.StatusForbidden, Code: "PANEL_AUTH_REQUIRED", Message: "panel auth handle unavailable"}
	}
	pc, err := sshkit.NewPanelClient(auth, s.panelTransport)
	if err != nil {
		return nil, &NodeOpError{Status: http.StatusBadRequest, Code: "INVALID_PANEL_ORIGIN", Message: "invalid panel credentials"}
	}
	return pc, nil
}

func (s *Server) borrowNodeSSHTarget(handle, pinnedFP string) (sshkit.Target, sshkit.Credentials, error) {
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return sshkit.Target{}, sshkit.Credentials{}, &NodeOpError{Status: http.StatusForbidden, Code: "VAULT_HANDLE_NOT_FOUND", Message: "ssh vault handle required"}
	}
	p, err := s.Vault.Borrow(handle, vault.SlotSSH)
	if err != nil {
		return sshkit.Target{}, sshkit.Credentials{}, &NodeOpError{Status: http.StatusNotFound, Code: "VAULT_HANDLE_NOT_FOUND", Message: "ssh vault handle unavailable"}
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
		return sshkit.Target{}, sshkit.Credentials{}, &NodeOpError{Status: http.StatusBadRequest, Code: "INVALID_TARGET", Message: "invalid ssh target"}
	}
	creds := sshkit.Credentials{
		Password:   p["password"],
		PrivateKey: p["private_key"],
		Passphrase: p["passphrase"],
	}
	return target, creds, nil
}

func mapNodeSSHProblem(err error) *NodeOpError {
	var op *NodeOpError
	if errors.As(err, &op) {
		return op
	}
	var p *sshkit.Problem
	if errors.As(err, &p) {
		switch p.Code {
		case "HOST_KEY_CHANGED", "TARGET_CHANGED":
			return &NodeOpError{Status: http.StatusConflict, Code: "TARGET_CHANGED", Message: "remote host fingerprint changed"}
		case "NODE_CONFLICT":
			return &NodeOpError{Status: http.StatusConflict, Code: "NODE_CONFLICT", Message: "existing service conflict on target"}
		case "NODE_EXISTS":
			return &NodeOpError{Status: http.StatusConflict, Code: "NODE_CONFLICT", Message: "node name already exists on master panel"}
		case "JOIN_TOKEN_EXPIRED":
			return &NodeOpError{Status: http.StatusNotFound, Code: "JOIN_TOKEN_EXPIRED", Message: "join token is invalid or expired"}
		case "HOST_KEY_CONFIRMATION":
			return &NodeOpError{Status: http.StatusConflict, Code: "HOST_KEY_CONFIRMATION", Message: "host key confirmation required"}
		default:
			st := p.Status
			if st < 400 || st > 599 {
				st = http.StatusBadGateway
			}
			return &NodeOpError{Status: st, Code: p.Code, Message: "node operation failed"}
		}
	}
	return &NodeOpError{Status: http.StatusBadGateway, Code: "NODE_ADD_FAILED", Message: "node operation failed"}
}

func normalizeNodeJoinSpec(req NodeJoinTokenSpec) (sshkit.JoinTokenRequest, error) {
	role := strings.TrimSpace(req.Role)
	if role != "exit" && role != "relay" {
		return sshkit.JoinTokenRequest{}, &NodeOpError{Status: http.StatusBadRequest, Code: "INVALID_ROLE", Message: "invalid role"}
	}
	port := req.Port
	if port == 0 {
		if role == "relay" {
			port = 8443
		} else {
			port = 443
		}
	}
	if port < 1 || port > 65535 {
		return sshkit.JoinTokenRequest{}, &NodeOpError{Status: http.StatusBadRequest, Code: "INVALID_PORT", Message: "invalid port"}
	}
	return sshkit.JoinTokenRequest{
		Name:        strings.TrimSpace(req.Name),
		Role:        role,
		Port:        port,
		AutoPair:    req.AutoPair,
		LandingHost: strings.TrimSpace(req.LandingHost),
	}, nil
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

func (s *Server) NodeCheckMaster(ctx context.Context, panelHandle, nodeName string) (NodeMasterCheck, error) {
	pc, err := s.borrowPanelClient(panelHandle)
	if err != nil {
		return NodeMasterCheck{}, err
	}
	nodes, err := pc.ListNodes(ctx)
	if err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_master_check_failed", map[string]any{"code": op.Code})
		return NodeMasterCheck{}, op
	}
	nodeName = strings.TrimSpace(nodeName)
	conflict := false
	for _, n := range nodes {
		if nodeName != "" && strings.EqualFold(n.Name, nodeName) {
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
	s.Diag.Emit("node_add_master_checked", map[string]any{
		"master_origin": pc.Origin,
		"node_name":     nodeName,
		"node_count":    len(nodes),
		"name_conflict": conflict,
	})
	return NodeMasterCheck{
		MasterOrigin:   pc.Origin,
		Version:        ver,
		Compatible:     true,
		NameConflict:   conflict,
		NodeCount:      len(nodes),
		SubTokenDigest: digest,
	}, nil
}

func (s *Server) NodeIssueJoinToken(ctx context.Context, panelHandle string, spec NodeJoinTokenSpec) (NodeJoinTokenOut, error) {
	pc, err := s.borrowPanelClient(panelHandle)
	if err != nil {
		return NodeJoinTokenOut{}, err
	}
	req, err := normalizeNodeJoinSpec(spec)
	if err != nil {
		return NodeJoinTokenOut{}, err
	}
	tokRes, err := pc.IssueJoinToken(ctx, req)
	if err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_join_token_failed", map[string]any{"code": op.Code, "role": req.Role})
		return NodeJoinTokenOut{}, op
	}
	s.Diag.Emit("node_add_join_token_issued", map[string]any{
		"master_origin": pc.Origin,
		"node_name":     req.Name,
		"role":          req.Role,
		"port":          req.Port,
		"auto_pair":     req.AutoPair,
	})
	return NodeJoinTokenOut{
		Command:      tokRes.Command,
		ExpiresIn:    int(tokRes.ExpiresIn),
		ExpiresAt:    tokRes.ExpiresAt,
		MasterOrigin: pc.Origin,
	}, nil
}

func (s *Server) NodeSSHPreflight(ctx context.Context, sshHandle, pinnedFP string) (NodeSSHPreflight, error) {
	pinnedFP = strings.TrimSpace(pinnedFP)
	target, creds, err := s.borrowNodeSSHTarget(sshHandle, pinnedFP)
	if err != nil {
		return NodeSSHPreflight{}, err
	}
	res, err := s.Session.checker(ctx, target, creds, false)
	if err != nil {
		var p *sshkit.Problem
		if errors.As(err, &p) && p.Code == "HOST_KEY_CONFIRMATION" && pinnedFP == "" && p.Fingerprint != "" {
			s.Diag.Emit("node_add_ssh_fingerprint_discovered", map[string]any{
				"target_host":   target.Host,
				"host_key_type": sshkit.FormatHostKeyType(p.HostKeyType),
			})
			return NodeSSHPreflight{
				TargetHost:       target.Host,
				Port:             target.Port,
				Username:         target.Username,
				Fingerprint:      p.Fingerprint,
				HostKeyType:      sshkit.FormatHostKeyType(p.HostKeyType),
				Ready:            true,
				ExistingConflict: false,
			}, nil
		}
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_ssh_preflight_failed", map[string]any{"target_host": target.Host, "code": op.Code})
		return NodeSSHPreflight{}, op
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
	s.Diag.Emit("node_add_ssh_preflight_done", map[string]any{
		"target_host": target.Host,
		"ready":       ready,
		"conflict":    conflict,
	})
	return NodeSSHPreflight{
		TargetHost:       target.Host,
		Port:             target.Port,
		Username:         target.Username,
		Fingerprint:      fp,
		HostKeyType:      hkType,
		Ready:            ready,
		ExistingConflict: conflict,
		ConflictReason:   conflictReason,
	}, nil
}

func (s *Server) NodeSSHJoin(ctx context.Context, panelHandle, sshHandle, pinnedFP string, spec NodeJoinTokenSpec) (NodeSSHJoinOut, error) {
	pc, err := s.borrowPanelClient(panelHandle)
	if err != nil {
		return NodeSSHJoinOut{}, err
	}
	pinnedFP = strings.TrimSpace(pinnedFP)
	if pinnedFP == "" {
		return NodeSSHJoinOut{}, &NodeOpError{Status: http.StatusConflict, Code: "HOST_KEY_CONFIRMATION", Message: "pinned fingerprint required"}
	}
	target, creds, err := s.borrowNodeSSHTarget(sshHandle, pinnedFP)
	if err != nil {
		return NodeSSHJoinOut{}, err
	}
	req, err := normalizeNodeJoinSpec(spec)
	if err != nil {
		return NodeSSHJoinOut{}, err
	}
	// Never pass Node-2 SSH credentials to the master panel client.
	tokRes, err := pc.IssueJoinToken(ctx, req)
	if err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_ssh_join_failed", map[string]any{"stage": "issue_token", "code": op.Code})
		return NodeSSHJoinOut{}, op
	}
	script, err := pc.FetchJoinScript(ctx, tokRes.JoinPath)
	if err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_ssh_join_failed", map[string]any{"stage": "fetch_script", "code": op.Code})
		return NodeSSHJoinOut{}, op
	}
	if err := sshkit.ExecuteJoinScriptViaSSH(ctx, target, creds, script); err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_ssh_join_failed", map[string]any{"stage": "ssh_exec", "code": op.Code, "target_host": target.Host})
		return NodeSSHJoinOut{}, op
	}
	s.Diag.Emit("node_add_ssh_joined", map[string]any{
		"master_origin": pc.Origin,
		"target_host":   target.Host,
		"node_name":     req.Name,
		"role":          req.Role,
	})
	return NodeSSHJoinOut{
		Joined:             true,
		NodeName:           req.Name,
		NodeRole:           req.Role,
		PanelInstalled:     false,
		ProvenanceVerified: true,
	}, nil
}

func (s *Server) NodeRelayPair(ctx context.Context, panelHandle, nodeName, landingHost string) error {
	pc, err := s.borrowPanelClient(panelHandle)
	if err != nil {
		return err
	}
	nodeName = strings.TrimSpace(nodeName)
	landingHost = strings.TrimSpace(landingHost)
	if landingHost != "" {
		nodes, err := pc.ListNodes(ctx)
		if err != nil {
			op := mapNodeSSHProblem(err)
			s.Diag.Emit("node_add_relay_pair_failed", map[string]any{"code": op.Code, "node_name": nodeName})
			return op
		}
		landingName := ""
		for _, n := range nodes {
			if n.Role != "relay" && (strings.EqualFold(n.Name, landingHost) || n.Host == landingHost) {
				landingName = n.Name
				break
			}
		}
		if landingName == "" {
			return &NodeOpError{Status: http.StatusNotFound, Code: "LANDING_NODE_NOT_FOUND", Message: "landing node not found"}
		}
		if err := pc.RelayBind(ctx, nodeName, landingName); err != nil {
			op := mapNodeSSHProblem(err)
			s.Diag.Emit("node_add_relay_pair_failed", map[string]any{"code": op.Code, "node_name": nodeName})
			return op
		}
		s.Diag.Emit("node_add_relay_paired", map[string]any{"node_name": nodeName, "landing_name": landingName, "mode": "bind"})
		return nil
	}
	res, err := pc.RelayAutoPair(ctx, nodeName)
	if err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_relay_pair_failed", map[string]any{"code": op.Code, "node_name": nodeName})
		return op
	}
	if !res.Paired {
		s.Diag.Emit("node_add_relay_pair_failed", map[string]any{"code": "RELAY_AUTO_PAIR_UNAVAILABLE", "node_name": nodeName})
		return &NodeOpError{Status: http.StatusConflict, Code: "RELAY_AUTO_PAIR_UNAVAILABLE", Message: "no eligible exit node available for relay auto-pair"}
	}
	s.Diag.Emit("node_add_relay_paired", map[string]any{"node_name": res.Node, "mode": "auto_pair"})
	return nil
}

func (s *Server) NodeVerify(ctx context.Context, panelHandle, nodeName string) (NodeVerifyOut, error) {
	pc, err := s.borrowPanelClient(panelHandle)
	if err != nil {
		return NodeVerifyOut{}, err
	}
	nodeName = strings.TrimSpace(nodeName)
	nodes, err := pc.ListNodes(ctx)
	if err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_verify_failed", map[string]any{"code": op.Code, "node_name": nodeName})
		return NodeVerifyOut{}, op
	}
	_, subToken := readBootstrapMeta(ctx, pc)
	_, subUnchanged := s.checkSubBaseline(pc.Origin, subToken)

	var matched *sshkit.PanelNode
	for i := range nodes {
		if strings.EqualFold(nodes[i].Name, nodeName) {
			matched = &nodes[i]
			break
		}
	}
	if matched == nil {
		return NodeVerifyOut{
			Joined:            false,
			Verified:          false,
			NodeName:          nodeName,
			NodeCount:         len(nodes),
			SubTokenUnchanged: subUnchanged,
		}, nil
	}
	item, err := pc.VerifyNode(ctx, matched.Name)
	if err != nil {
		op := mapNodeSSHProblem(err)
		s.Diag.Emit("node_add_verify_failed", map[string]any{"code": op.Code, "node_name": matched.Name})
		return NodeVerifyOut{}, op
	}
	health := map[string]any{"status": item.Health, "detail": item.Detail, "ms": item.MS}
	s.Diag.Emit("node_add_verified", map[string]any{
		"node_name":           matched.Name,
		"role":                matched.Role,
		"verified":            item.OK,
		"sub_token_unchanged": subUnchanged,
	})
	return NodeVerifyOut{
		Joined:            true,
		Verified:          item.OK,
		NodeName:          matched.Name,
		NodeRole:          matched.Role,
		NodeCount:         len(nodes),
		SubTokenUnchanged: subUnchanged,
		Health:            health,
	}, nil
}

func (s *Server) ClearVaultHandle(handle string) {
	if h := strings.TrimSpace(handle); h != "" {
		s.Vault.Delete(h)
	}
}
