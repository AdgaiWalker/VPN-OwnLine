package ownlinecli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

const nodeWorkflowTimeout = 5 * time.Minute

type nodeAddControl struct {
	agent.LoopbackControl
	host localsetup.NodeHost
}

func mapNodeHostErr(err error, fallback string) error {
	if err == nil {
		return nil
	}
	var op *localsetup.NodeOpError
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

func stringField(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func (c nodeAddControl) CheckMasterForNodeAdd(ctx context.Context, panelHandle, nodeName string) (agent.MasterCheckResult, error) {
	res, err := c.host.NodeCheckMaster(ctx, panelHandle, nodeName)
	if err != nil {
		return agent.MasterCheckResult{}, mapNodeHostErr(err, "NODE_ADD_FAILED")
	}
	return agent.MasterCheckResult{
		MasterOrigin:   res.MasterOrigin,
		Version:        res.Version,
		Compatible:     res.Compatible,
		NameConflict:   res.NameConflict,
		NodeCount:      res.NodeCount,
		SubTokenDigest: res.SubTokenDigest,
	}, nil
}

func (c nodeAddControl) IssueNodeJoinToken(ctx context.Context, panelHandle string, req agent.NodeJoinTokenSpec) (agent.NodeJoinTokenOutput, error) {
	res, err := c.host.NodeIssueJoinToken(ctx, panelHandle, localsetup.NodeJoinTokenSpec{
		Name:        req.Name,
		Role:        req.Role,
		Port:        req.Port,
		AutoPair:    req.AutoPair,
		LandingHost: req.LandingHost,
	})
	if err != nil {
		return agent.NodeJoinTokenOutput{}, mapNodeHostErr(err, "NODE_ADD_FAILED")
	}
	return agent.NodeJoinTokenOutput{
		Command:      res.Command,
		ExpiresIn:    res.ExpiresIn,
		ExpiresAt:    res.ExpiresAt,
		MasterOrigin: res.MasterOrigin,
	}, nil
}

func (c nodeAddControl) PreflightNodeSSH(ctx context.Context, sshHandle, pinnedFP string) (agent.NodeSSHPreflightResult, error) {
	res, err := c.host.NodeSSHPreflight(ctx, sshHandle, pinnedFP)
	if err != nil {
		return agent.NodeSSHPreflightResult{}, mapNodeHostErr(err, "SSH_PREFLIGHT_FAILED")
	}
	return agent.NodeSSHPreflightResult{
		TargetHost:       res.TargetHost,
		Port:             res.Port,
		Username:         res.Username,
		Fingerprint:      res.Fingerprint,
		HostKeyType:      res.HostKeyType,
		Ready:            res.Ready,
		ExistingConflict: res.ExistingConflict,
		ConflictReason:   res.ConflictReason,
	}, nil
}

func (c nodeAddControl) ExecuteNodeSSHJoin(ctx context.Context, panelHandle, sshHandle, pinnedFP string, req agent.NodeJoinTokenSpec) (agent.NodeSSHJoinResult, error) {
	res, err := c.host.NodeSSHJoin(ctx, panelHandle, sshHandle, pinnedFP, localsetup.NodeJoinTokenSpec{
		Name:        req.Name,
		Role:        req.Role,
		Port:        req.Port,
		AutoPair:    req.AutoPair,
		LandingHost: req.LandingHost,
	})
	if err != nil {
		return agent.NodeSSHJoinResult{}, mapNodeHostErr(err, "NODE_JOIN_FAILED")
	}
	return agent.NodeSSHJoinResult{
		Joined:             res.Joined,
		NodeName:           res.NodeName,
		NodeRole:           res.NodeRole,
		PanelInstalled:     res.PanelInstalled,
		ProvenanceVerified: res.ProvenanceVerified,
	}, nil
}

func (c nodeAddControl) PairRelayNode(ctx context.Context, panelHandle, nodeName, landingHost string) error {
	return mapNodeHostErr(c.host.NodeRelayPair(ctx, panelHandle, nodeName, landingHost), "RELAY_PAIR_FAILED")
}

func (c nodeAddControl) PollAndVerifyNode(ctx context.Context, panelHandle, nodeName string) (agent.NodeVerifyResult, error) {
	res, err := c.host.NodeVerify(ctx, panelHandle, nodeName)
	if err != nil {
		return agent.NodeVerifyResult{}, mapNodeHostErr(err, "NODE_VERIFY_FAILED")
	}
	return agent.NodeVerifyResult{
		Joined:            res.Joined,
		Verified:          res.Verified,
		NodeName:          res.NodeName,
		NodeRole:          res.NodeRole,
		NodeCount:         res.NodeCount,
		SubTokenUnchanged: res.SubTokenUnchanged,
		Health:            res.Health,
	}, nil
}

func (c nodeAddControl) ClearVaultHandle(handle string) {
	c.host.ClearVaultHandle(handle)
}

// CLINodeWorkflow hosts the dual-slot add_node agent.Service inside the local daemon
// with direct in-process execution on localsetup.NodeHost (no intra-process HTTP hop).
func CLINodeWorkflow(version, statePath string) localsetup.NodeWorkflowFactory {
	if statePath == "" {
		statePath = localsetup.DefaultStatePath()
	}
	return func(state localsetup.StateInfo, host localsetup.NodeHost, openBrowser func(string)) localsetup.NodeWorkflow {
		ctrl := nodeAddControl{
			LoopbackControl: agent.LoopbackControl{State: state, OpenBrowser: openBrowser},
			host:            host,
		}
		service := agent.NewService(version, ctrl)
		service.Jobs.Dir = filepath.Join(filepath.Dir(statePath), "jobs")
		return func(ctx context.Context, body map[string]any) (int, any) {
			action := stringField(body, "action")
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
					ApprovalID:  stringField(body, "approval_id"),
					CheckToken:  stringField(body, "check_token"),
				}
				res := service.NodeAdd(ctx, params)
				if res.ActionRequired && openBrowser == nil {
					return http.StatusOK, agent.NodeAddResult{
						OK:      false,
						Code:    "APPROVAL_UI_UNAVAILABLE",
						Message: "请在可打开本机 OwnLine 窗口的桌面会话中完成凭据填写或确认。",
						JobID:   res.JobID,
					}
				}
				if res.Mode == "ssh" {
					res.Command = ""
				}
				return http.StatusOK, res
			case "status":
				res := service.NodeStatus(ctx, stringField(body, "job_id"))
				if res.ActionRequired && openBrowser == nil {
					return http.StatusOK, agent.NodeStatusResult{
						OK:      false,
						Code:    "APPROVAL_UI_UNAVAILABLE",
						Message: "缺少本机总控面板授权，请在可打开本机 OwnLine 窗口的桌面会话中先完成登录。",
						JobID:   res.JobID,
					}
				}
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
	approvalID := fs.String("approval-id", "", "optional approval reference (validated against pending session)")
	checkToken := fs.String("check-token", "", "optional check token (validated against pending session)")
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
	code, resp := agent.LocalRequestWithTimeout(context.Background(), st, "/api/agent/node-workflow", agent.Fields{
		"action":       "add",
		"mode":         effMode,
		"step":         effStep,
		"job_id":       strings.TrimSpace(*jobID),
		"name":         strings.TrimSpace(*name),
		"role":         strings.TrimSpace(*role),
		"port":         *port,
		"landing_host": strings.TrimSpace(*landing),
		"auto_pair":    *autoPair,
		"approval_id":  strings.TrimSpace(*approvalID),
		"check_token":  strings.TrimSpace(*checkToken),
	}, nodeWorkflowTimeout)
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
