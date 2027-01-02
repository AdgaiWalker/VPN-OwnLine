package ownlinecli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

const nodeWorkflowTimeout = 5 * time.Minute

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

func runNodeCommand(rest []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	prog := cfg.ProgramName
	if len(rest) == 0 || isHelpArg(rest[0]) {
		fmt.Fprintf(stdout, "usage: %s node <add|status|attach-agent|billing> [flags]\n\n", prog)
		fmt.Fprintf(stdout, "subcommands:\n")
		fmt.Fprintf(stdout, "  add           Add a secondary exit or relay node (reverse join or local SSH)\n")
		fmt.Fprintf(stdout, "  status        Show multi-node traffic/balance summary, or poll an add-node --job-id\n")
		fmt.Fprintf(stdout, "  attach-agent  Attach ownline-agent to an existing legacy remote node\n")
		fmt.Fprintf(stdout, "  billing       Inspect or configure multi-node traffic billing and balance rules\n")
		return 0
	}
	subCmd := rest[0]
	subRest := rest[1:]
	switch subCmd {
	case "add":
		return runNodeAdd(subRest, cfg)
	case "status":
		return runNodeStatus(subRest, cfg)
	case "attach-agent":
		return runNodeAttachAgent(subRest, cfg)
	case "billing":
		return runNodeBilling(subRest, cfg)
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
	jobID := fs.String("job-id", "", "optional add-node job ID (omit to show multi-node fleet traffic and balance)")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node status [--job-id <id>] [--json]", prog)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node status 参数无效。")
	}
	jid := strings.TrimSpace(*jobID)
	if jid == "" {
		resp, rc, code, msg := postNodeBilling(agent.Fields{"action": "status"}, true)
		if rc != 0 {
			return emitError(stdout, code, msg)
		}
		return finishNodeBillingOutput(stdout, resp, *asJSON, writeBillingStatusText)
	}
	if !agent.ValidJobID(jid) {
		return emitError(stdout, "CLI_INVALID_ARGS", "请指定有效的 --job-id。")
	}
	st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	if st == nil {
		return emitError(stdout, "DAEMON_NOT_RUNNING", "本机服务未运行。")
	}
	code, resp := daemonPost(st, "/api/agent/node-workflow", agent.Fields{
		"action": "status",
		"job_id": jid,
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
