package ownlinecli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

func localAgent(version string) *agent.Service {
	return agent.NewService(version, agent.LocalControl{Ensure: ensureLocalDaemon})
}

func installStep(step, jobID string) string {
	if jobID != "" && !agent.ValidJobID(jobID) {
		return ""
	}
	switch step {
	case "prepare":
		return "vault_request"
	case "check":
		if jobID != "" {
			return "ssh_check"
		}
	case "start":
		if jobID != "" {
			return "install"
		}
	}
	return ""
}

// CLIInstallWorkflow keeps transient approval state in the daemon so each CLI invocation can exit.
func CLIInstallWorkflow(version, statePath string) localsetup.InstallWorkflowFactory {
	if statePath == "" {
		statePath = localsetup.DefaultStatePath()
	}
	return func(state localsetup.StateInfo, openBrowser func(string)) localsetup.InstallWorkflow {
		control := agent.LoopbackControl{State: state, OpenBrowser: openBrowser}
		service := agent.NewService(version, control)
		service.Jobs.Dir = filepath.Join(filepath.Dir(statePath), "jobs")
		return func(ctx context.Context, body map[string]any) (int, any) {
			step, stepOK := body["step"].(string)
			jobID, jobOK := body["job_id"].(string)
			tool := installStep(step, jobID)
			if len(body) != 2 || !stepOK || !jobOK || tool == "" {
				return http.StatusBadRequest, agent.Fields{"ok": false, "code": "CLI_INVALID_ARGS"}
			}
			if openBrowser == nil {
				return http.StatusOK, agent.Fields{
					"ok": false, "code": "APPROVAL_UI_UNAVAILABLE", "message": "请在可打开本机 OwnLine 窗口的桌面会话中继续。",
				}
			}
			return http.StatusOK, service.Execute(ctx, tool, agent.Input{JobID: jobID, Slot: "ssh"})
		}
	}
}

func runTrackedInstall(stdout io.Writer, step, jobID string) int {
	if installStep(step, jobID) == "" {
		return emitError(stdout, "CLI_INVALID_ARGS", "使用 --step prepare|check|start。check 和 start 需要 --job-id。")
	}
	st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	if st == nil && step == "prepare" {
		var err error
		st, err = ensureLocalDaemon()
		if err != nil {
			return emitError(stdout, "DAEMON_START_FAILED", "本机安装服务启动失败。")
		}
	}
	if st == nil {
		return emitError(stdout, "DAEMON_NOT_RUNNING", "本机安装服务未运行。请先查询原任务，再决定是否重新授权。")
	}
	code, result := daemonPost(st, "/api/agent/install-workflow", agent.Fields{"step": step, "job_id": jobID})
	if code != http.StatusOK {
		return emitError(stdout, "INSTALL_WORKFLOW_UNAVAILABLE", "本机任务安装入口不可用。请查询原任务并核对守护进程版本。")
	}
	emitJSON(stdout, result)
	if result["ok"] != true {
		return 1
	}
	if result["requires_confirmation"] == true {
		return 2
	}
	return 0
}

func applyPanel(stdout io.Writer, plan map[string]any, job, approval string) int {
	if len(plan) != 1 || plan["verify"] == nil {
		return emitError(stdout, "UNSUPPORTED_PLAN", "仅支持面板、登录及订阅验收。其他拓扑操作请在自有面板内确认。")
	}
	if job != "" && !agent.ValidJobID(job) || approval != "" && !regexp.MustCompile("^[a-zA-Z0-9_-]{12,128}$").MatchString(approval) {
		return emitError(stdout, "CLI_INVALID_ARGS", "请核对任务与本机确认编号。")
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return emitError(stdout, "INVALID_PLAN", "计划无法编码。")
	}
	sum := sha256.Sum256(raw)
	if job == "" {
		job = fmt.Sprintf("job_%x", sum[:16])
	}
	digest := fmt.Sprintf("%x", sum)
	st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	if st == nil {
		return emitError(stdout, "DAEMON_NOT_RUNNING", "请先启动本机 OwnLine 服务并在本机安全输入页授权。")
	}
	body := agent.Fields{"job_id": job, "plan_digest": digest, "plan": plan}
	if approval != "" {
		body["approval_id"] = approval
	}
	code, resp := agent.LocalRequest(context.Background(), st, "/api/topology/apply", body)
	label, _ := resp["code"].(string)
	if !regexp.MustCompile("^[A-Z][A-Z0-9_]{2,60}$").MatchString(label) {
		label = "PANEL_CHECK_FAILED"
	}
	out := agent.Fields{"job_id": job, "plan_digest": digest, "ok": false, "code": label}
	switch code {
	case 202:
		ref, _ := resp["approval_id"].(string)
		if !regexp.MustCompile("^[A-Za-z0-9_-]{12,128}$").MatchString(ref) {
			return emitError(stdout, "INVALID_APPROVAL", "本机确认请求无效。")
		}
		out["requires_confirmation"] = true
		out["approval_id"] = ref
		out["message"] = "请本人在本机核对授权页，然后以相同计划和 --approval-id 重试。"
		emitJSON(stdout, out)
		return 2
	case 200:
		ok := resp["ok"] == true && resp["job_id"] == job && resp["plan_digest"] == digest &&
			resp["https_ok"] == true && resp["login_ok"] == true && resp["subscription_ok"] == true
		out["ok"] = ok
		for _, key := range []string{"https_ok", "login_ok", "subscription_ok"} {
			out[key] = resp[key] == true
		}
		if ok {
			emitJSON(stdout, out)
			return 0
		}
		out["code"] = "DELIVERY_UNVERIFIED"
	}
	emitJSON(stdout, out)
	return 1
}

func daemonGet(st *localsetup.StateInfo, path string) (int, map[string]any) {
	return agent.LocalRequest(context.Background(), st, path, nil)
}

func daemonPost(st *localsetup.StateInfo, path string, body map[string]any) (int, map[string]any) {
	return agent.LocalRequest(context.Background(), st, path, body)
}

func ensureLocalDaemon() (*localsetup.StateInfo, error) {
	statePath := localsetup.DefaultStatePath()
	if st := localsetup.ProbeRunningDaemon(statePath); st != nil {
		return st, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "serve", "--state-file", statePath, "--diag-log", localsetup.DefaultDiagLogPath())
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if st := localsetup.ProbeRunningDaemon(statePath); st != nil {
			return st, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("timed out waiting for local daemon")
}
