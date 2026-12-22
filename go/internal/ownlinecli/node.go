package ownlinecli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

type nodeAddControl struct {
	agent.LoopbackControl
}

func nodeErrFromResponse(code int, resp map[string]any, fallback string) error {
	errCode, _ := resp["code"].(string)
	msg, _ := resp["message"].(string)
	if errCode == "" {
		errCode = fallback
	}
	switch errCode {
	case "JOIN_TOKEN_EXPIRED":
		return agent.ErrJoinTokenExpired
	case "TARGET_CHANGED", "HOST_KEY_CHANGED":
		return agent.ErrTargetChanged
	case "NODE_CONFLICT", "NODE_EXISTS", "EXISTING_INSTALL":
		return agent.ErrNodeConflict
	}
	if code == http.StatusNotFound && errCode == "JOIN_TOKEN_EXPIRED" {
		return agent.ErrJoinTokenExpired
	}
	return &agent.NodeAddError{Code: errCode, Message: msg}
}

func intField(m map[string]any, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	default:
		return 0
	}
}

func int64Field(m map[string]any, k string) int64 {
	switch v := m[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	default:
		return 0
	}
}

func stringField(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func (c nodeAddControl) CheckMasterForNodeAdd(ctx context.Context, panelHandle, nodeName string) (agent.MasterCheckResult, error) {
	status, resp := agent.LocalRequest(ctx, &c.State, "/api/agent/node/check-master", agent.Fields{
		"panel_handle": panelHandle,
		"node_name":    nodeName,
	})
	if status != http.StatusOK || resp["ok"] != true {
		return agent.MasterCheckResult{}, nodeErrFromResponse(status, resp, "NODE_ADD_FAILED")
	}
	return agent.MasterCheckResult{
		MasterOrigin:   stringField(resp, "master_origin"),
		Version:        stringField(resp, "version"),
		Compatible:     resp["compatible"] == true,
		NameConflict:   resp["name_conflict"] == true,
		NodeCount:      intField(resp, "node_count"),
		SubTokenDigest: stringField(resp, "sub_token_digest"),
	}, nil
}

func (c nodeAddControl) IssueNodeJoinToken(ctx context.Context, panelHandle string, req agent.NodeJoinTokenSpec) (agent.NodeJoinTokenOutput, error) {
	status, resp := agent.LocalRequest(ctx, &c.State, "/api/agent/node/join-token", agent.Fields{
		"panel_handle": panelHandle,
		"name":         req.Name,
		"role":         req.Role,
		"port":         req.Port,
		"auto_pair":    req.AutoPair,
		"landing_host": req.LandingHost,
	})
	if status != http.StatusOK || resp["ok"] != true {
		return agent.NodeJoinTokenOutput{}, nodeErrFromResponse(status, resp, "NODE_ADD_FAILED")
	}
	return agent.NodeJoinTokenOutput{
		Command:      stringField(resp, "command"),
		ExpiresIn:    intField(resp, "expires_in"),
		ExpiresAt:    int64Field(resp, "expires_at"),
		MasterOrigin: stringField(resp, "master_origin"),
	}, nil
}

func (c nodeAddControl) PreflightNodeSSH(ctx context.Context, sshHandle, pinnedFP string) (agent.NodeSSHPreflightResult, error) {
	status, resp := agent.LocalRequest(ctx, &c.State, "/api/agent/node/ssh-preflight", agent.Fields{
		"ssh_handle":         sshHandle,
		"pinned_fingerprint": pinnedFP,
	})
	if status != http.StatusOK || resp["ok"] != true {
		return agent.NodeSSHPreflightResult{}, nodeErrFromResponse(status, resp, "SSH_PREFLIGHT_FAILED")
	}
	return agent.NodeSSHPreflightResult{
		TargetHost:       stringField(resp, "target_host"),
		Port:             intField(resp, "port"),
		Username:         stringField(resp, "username"),
		Fingerprint:      stringField(resp, "fingerprint"),
		HostKeyType:      stringField(resp, "host_key_type"),
		Ready:            resp["ready"] == true,
		ExistingConflict: resp["existing_conflict"] == true,
		ConflictReason:   stringField(resp, "conflict_reason"),
	}, nil
}

func (c nodeAddControl) ExecuteNodeSSHJoin(ctx context.Context, panelHandle, sshHandle, pinnedFP string, req agent.NodeJoinTokenSpec) (agent.NodeSSHJoinResult, error) {
	status, resp := agent.LocalRequest(ctx, &c.State, "/api/agent/node/ssh-join", agent.Fields{
		"panel_handle":       panelHandle,
		"ssh_handle":         sshHandle,
		"pinned_fingerprint": pinnedFP,
		"name":               req.Name,
		"role":               req.Role,
		"port":               req.Port,
		"auto_pair":          req.AutoPair,
		"landing_host":       req.LandingHost,
	})
	if status != http.StatusOK || resp["ok"] != true {
		return agent.NodeSSHJoinResult{}, nodeErrFromResponse(status, resp, "NODE_JOIN_FAILED")
	}
	return agent.NodeSSHJoinResult{
		Joined:             resp["joined"] == true,
		NodeName:           stringField(resp, "node_name"),
		NodeRole:           stringField(resp, "node_role"),
		PanelInstalled:     resp["panel_installed"] == true,
		ProvenanceVerified: resp["provenance_verified"] == true,
	}, nil
}

func (c nodeAddControl) PairRelayNode(ctx context.Context, panelHandle, nodeName, landingHost string) error {
	status, resp := agent.LocalRequest(ctx, &c.State, "/api/agent/node/relay-pair", agent.Fields{
		"panel_handle": panelHandle,
		"node_name":    nodeName,
		"landing_host": landingHost,
	})
	if status != http.StatusOK || resp["ok"] != true {
		return nodeErrFromResponse(status, resp, "RELAY_PAIR_FAILED")
	}
	return nil
}

func (c nodeAddControl) PollAndVerifyNode(ctx context.Context, panelHandle, nodeName string) (agent.NodeVerifyResult, error) {
	status, resp := agent.LocalRequest(ctx, &c.State, "/api/agent/node/verify", agent.Fields{
		"panel_handle": panelHandle,
		"node_name":    nodeName,
	})
	if status != http.StatusOK || resp["ok"] != true {
		return agent.NodeVerifyResult{}, nodeErrFromResponse(status, resp, "NODE_VERIFY_FAILED")
	}
	health, _ := resp["health"].(map[string]any)
	return agent.NodeVerifyResult{
		Joined:            resp["joined"] == true,
		Verified:          resp["verified"] == true,
		NodeName:          stringField(resp, "node_name"),
		NodeRole:          stringField(resp, "node_role"),
		NodeCount:         intField(resp, "node_count"),
		SubTokenUnchanged: resp["sub_token_unchanged"] == true,
		Health:            health,
	}, nil
}

func (c nodeAddControl) ClearVaultHandle(handle string) {
	if strings.TrimSpace(handle) == "" {
		return
	}
	agent.LocalRequest(context.Background(), &c.State, "/api/vault/clear", agent.Fields{"handle": handle})
}

// CLINodeWorkflow hosts the dual-slot add_node agent.Service inside the local daemon
// so session state (vault handles, pinned fingerprint, approval ID, running guards)
// persists across individual CLI invocations.
func CLINodeWorkflow(version, statePath string) localsetup.NodeWorkflowFactory {
	if statePath == "" {
		statePath = localsetup.DefaultStatePath()
	}
	return func(state localsetup.StateInfo, openBrowser func(string)) localsetup.NodeWorkflow {
		ctrl := nodeAddControl{LoopbackControl: agent.LoopbackControl{State: state, OpenBrowser: openBrowser}}
		service := agent.NewService(version, ctrl)
		service.Jobs.Dir = filepath.Join(filepath.Dir(statePath), "jobs")
		return func(ctx context.Context, body map[string]any) (int, any) {
			action := stringField(body, "action")
			if openBrowser == nil {
				return http.StatusOK, agent.NodeAddResult{
					OK:      false,
					Code:    "APPROVAL_UI_UNAVAILABLE",
					Message: "请在可打开本机 OwnLine 窗口的桌面会话中继续。",
				}
			}
			switch action {
			case "add":
				params := agent.NodeAddParams{
					Mode:        stringField(body, "mode"),
					Step:        stringField(body, "step"),
					JobID:       stringField(body, "job_id"),
					Name:        stringField(body, "name"),
					Role:        stringField(body, "role"),
					Port:        intField(body, "port"),
					LandingHost: stringField(body, "landing_host"),
					AutoPair:    body["auto_pair"] == true,
				}
				res := service.NodeAdd(ctx, params)
				if res.Mode == "ssh" {
					res.Command = ""
				}
				return http.StatusOK, res
			case "status":
				res := service.NodeStatus(ctx, stringField(body, "job_id"))
				return http.StatusOK, res
			default:
				return http.StatusBadRequest, agent.Fields{"ok": false, "code": "CLI_INVALID_ARGS"}
			}
		}
	}
}

func runNodeCommand(rest []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	prog := cfg.ProgramName
	if len(rest) == 0 || isHelpArg(rest[0]) {
		fmt.Fprintf(stdout, "usage: %s node <add|status> [flags]\n\n", prog)
		fmt.Fprintf(stdout, "subcommands:\n")
		fmt.Fprintf(stdout, "  add     Add a secondary exit or relay node (reverse join or local SSH)\n")
		fmt.Fprintf(stdout, "  status  Poll registration and health verification for an add-node job\n")
		return 0
	}
	subCmd := rest[0]
	subRest := rest[1:]
	switch subCmd {
	case "add":
		return runNodeAdd(subRest, cfg)
	case "status":
		return runNodeStatus(subRest, cfg)
	default:
		return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("unknown node subcommand: %s", subCmd))
	}
}

func runNodeAdd(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	prog := cfg.ProgramName
	fs := flag.NewFlagSet("node add", flag.ContinueOnError)
	mode := fs.String("mode", "", "join mode: reverse or ssh")
	role := fs.String("role", "", "node role: exit or relay")
	name := fs.String("name", "", "node name")
	port := fs.Int("port", 0, "node listen port")
	landing := fs.String("landing", "", "optional landing host or node name for relay")
	autoPair := fs.Bool("auto-pair", false, "auto-pair relay node with an eligible exit node")
	step := fs.String("step", "", "step: prepare|issue (reverse) or prepare|check|start (ssh)")
	jobID := fs.String("job-id", "", "existing add-node job ID")
	_ = fs.String("approval-id", "", "optional approval reference (enforced server-side)")
	_ = fs.String("check-token", "", "optional check token (enforced server-side)")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node add [--mode reverse|ssh] --role <exit|relay> --name <name> [--port port] [--landing host] [--auto-pair] [--step prepare|issue|check|start] [--job-id id] [--approval-id id] [--check-token tok] [--json]", prog)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node add 参数无效。")
	}

	effMode := strings.TrimSpace(*mode)
	effStep := strings.TrimSpace(*step)
	st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	if st == nil && (effStep == "" || effStep == "prepare" || effStep == "issue") {
		var err error
		st, err = ensureLocalDaemon()
		if err != nil {
			return emitError(stdout, "DAEMON_START_FAILED", "本机服务启动失败。")
		}
	}
	if st == nil {
		return emitError(stdout, "DAEMON_NOT_RUNNING", "本机服务未运行。请先启动 OwnLine 或重新发起 prepare。")
	}
	code, resp := daemonPost(st, "/api/agent/node-workflow", agent.Fields{
		"action":       "add",
		"mode":         effMode,
		"step":         effStep,
		"job_id":       strings.TrimSpace(*jobID),
		"name":         strings.TrimSpace(*name),
		"role":         strings.TrimSpace(*role),
		"port":         *port,
		"landing_host": strings.TrimSpace(*landing),
		"auto_pair":    *autoPair,
	})
	if code != http.StatusOK {
		return emitError(stdout, "NODE_WORKFLOW_UNAVAILABLE", "本机节点扩容入口不可用，请核对守护进程版本。")
	}
	if effMode == "ssh" || resp["mode"] == "ssh" {
		delete(resp, "command")
	}
	if *asJSON {
		emitJSON(stdout, resp)
	} else {
		writeNodeText(stdout, resp)
	}
	if resp["ok"] != true {
		return 1
	}
	if resp["action_required"] == true {
		return 2
	}
	return 0
}

func runNodeStatus(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	prog := cfg.ProgramName
	fs := flag.NewFlagSet("node status", flag.ContinueOnError)
	jobID := fs.String("job-id", "", "add-node job ID")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node status --job-id <id> [--json]", prog)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 || !agent.ValidJobID(strings.TrimSpace(*jobID)) {
		return emitError(stdout, "CLI_INVALID_ARGS", "请指定有效的 --job-id。")
	}
	st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	if st == nil {
		return emitError(stdout, "DAEMON_NOT_RUNNING", "本机服务未运行。")
	}
	code, resp := daemonPost(st, "/api/agent/node-workflow", agent.Fields{
		"action": "status",
		"job_id": strings.TrimSpace(*jobID),
	})
	if code != http.StatusOK {
		return emitError(stdout, "NODE_WORKFLOW_UNAVAILABLE", "本机节点状态查询入口不可用。")
	}
	if *asJSON {
		emitJSON(stdout, resp)
	} else {
		writeNodeText(stdout, resp)
	}
	if resp["ok"] != true {
		return 1
	}
	if resp["action_required"] == true {
		return 2
	}
	return 0
}

func writeNodeText(w io.Writer, resp map[string]any) {
	code := stringField(resp, "code")
	msg := stringField(resp, "message")
	jobID := stringField(resp, "job_id")
	phase := stringField(resp, "phase")
	fmt.Fprintf(w, "%s: %s\n", code, msg)
	if jobID != "" {
		fmt.Fprintf(w, "job_id: %s\n", jobID)
	}
	if phase != "" {
		fmt.Fprintf(w, "phase: %s\n", phase)
	}
	if cmd := stringField(resp, "command"); cmd != "" && stringField(resp, "mode") != "ssh" {
		fmt.Fprintf(w, "command: %s\n", cmd)
	}
	if next := stringField(resp, "next_step"); next != "" {
		fmt.Fprintf(w, "next_step: %s\n", next)
	}
}
