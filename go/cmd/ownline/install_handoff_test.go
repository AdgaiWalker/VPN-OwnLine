package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

func TestCLIInstallHandsOffToMCP(t *testing.T) {
	const (
		fixtureIP           = "203.0.113.42"
		fixturePanel        = "https://panel.ownline.invalid/"
		fixturePassword     = "synthetic-password-canary"
		fixtureInitPassword = "synthetic-init-dashboard-pw"
		fixtureSubToken     = "synthetic-subscription-canary"
		fixtureFingerprint  = "SHA256:SYNTHETIC-OWNLINE-CLI"
	)
	dir := t.TempDir()
	statePath := filepath.Join(dir, "daemon.json")
	diagPath := filepath.Join(dir, "diag.jsonl")
	t.Setenv("OWNLINE_LOCAL_STATE", statePath)
	t.Setenv("OWNLINE_DIAG_LOG", diagPath)
	pages := make(chan string, 8)
	release := make(chan struct{})
	var installs atomic.Int32
	session := localsetup.NewSession(
		func(_ context.Context, target sshkit.Target, creds sshkit.Credentials, _ bool) (agent.Fields, error) {
			if target.Host != fixtureIP || creds.Password != fixturePassword {
				return nil, errors.New("unexpected synthetic target")
			}
			if target.Fingerprint == "" {
				return nil, &sshkit.Problem{Code: "HOST_KEY_CONFIRMATION", Fingerprint: fixtureFingerprint, Status: 409}
			}
			return agent.Fields{"ready_for_install": true, "fingerprint": fixtureFingerprint, "architecture": "x86_64"}, nil
		},
		func(ctx context.Context, req sshkit.InstallRequest, _ func(string)) (sshkit.InstallResult, error) {
			installs.Add(1)
			if req.Target.Host != fixtureIP || req.Target.Fingerprint != fixtureFingerprint || req.Creds.Password != fixturePassword {
				return sshkit.InstallResult{}, errors.New("unexpected synthetic installer input")
			}
			select {
			case <-ctx.Done():
				return sshkit.InstallResult{}, ctx.Err()
			case <-release:
				return sshkit.InstallResult{Verified: true, Delivery: agent.Fields{
					"ip": fixtureIP, "dashboard_url": fixturePanel, "https_ok": true, "login_ok": true, "subscription_ok": true,
					"username": "admin", "password": fixtureInitPassword, "sub_token": fixtureSubToken,
				}}, nil
			}
		},
	)
	setup, err := localsetup.NewServer(localsetup.ServerOptions{
		Session: session, DiagLogPath: diagPath, InstallWorkflow: cliInstallWorkflow(statePath),
		OpenLocal: func(location string) { pages <- location },
	})
	if err != nil {
		t.Fatal(err)
	}
	go setup.Serve()
	t.Cleanup(func() { _ = setup.Close() })
	if err := localsetup.WriteStateFile(statePath, setup); err != nil {
		t.Fatal(err)
	}
	state := localsetup.StateInfo{Origin: setup.Guard.Origin, Port: setup.Port(), Token: setup.Guard.Token}
	checkOutput := func(out string) {
		t.Helper()
		for _, forbidden := range []string{fixturePassword, fixtureSubToken, state.Token, "approval_id", "check_token", "vault_handle"} {
			if strings.Contains(out, forbidden) {
				t.Fatal("unsafe fixture output")
			}
		}
	}
	cli := func(wantExit int, wantCode string, args ...string) agent.Result {
		t.Helper()
		exit, out := execCLI(args, "")
		checkOutput(out)
		var result agent.Result
		if err := json.Unmarshal([]byte(out), &result); err != nil || exit != wantExit || result.Code != wantCode {
			t.Fatalf("CLI got exit %d, code %s; want exit %d, code %s", exit, result.Code, wantExit, wantCode)
		}
		t.Logf("CLI: %s", wantCode)
		return result
	}
	page := func(path string) *url.URL {
		t.Helper()
		select {
		case location := <-pages:
			u, err := url.Parse(location)
			if err != nil || u.Scheme+"://"+u.Host != state.Origin || u.Path != path {
				t.Fatal("unexpected fixture page")
			}
			return u
		case <-time.After(2 * time.Second):
			t.Fatal("missing fixture page")
			return nil
		}
	}
	prepared := cli(2, "CREDENTIAL_PENDING", "install", "--step", "prepare")
	jobID, _ := prepared.State["job_id"].(string)
	digest, _ := prepared.State["plan_digest"].(string)
	if !agent.ValidJobID(jobID) || digest == "" || !prepared.Confirm {
		t.Fatal("CLI did not create the shared job")
	}
	if _, err := setup.Vault.SubmitRequest(page("/vault").Query().Get("req"), map[string]string{
		"host": fixtureIP, "username": "operator", "password": fixturePassword,
	}); err != nil {
		t.Fatal("synthetic vault input failed")
	}
	approve := func(action string) {
		t.Helper()
		id, proof, ok := strings.Cut(page("/approval").Fragment, ".")
		if !ok {
			t.Fatal("missing browser proof")
		}
		card := agent.Fields{"id": id, "proof": proof}
		code, view := agent.LocalRequest(t.Context(), &state, "/api/approval/view", card)
		if code != 200 || view["job_id"] != jobID || view["plan_digest"] != digest || view["action"] != action {
			t.Fatal("approval did not match CLI job and action")
		}
		card["decision"] = "approve"
		if code, _ := agent.LocalRequest(t.Context(), &state, "/api/approval/decide", card); code != 200 {
			t.Fatalf("synthetic approval failed, status %d", code)
		}
	}
	installStep := func(exit int, code, step string, extra ...string) agent.Result {
		t.Helper()
		return cli(exit, code, append([]string{"install", "--step", step, "--job-id", jobID}, extra...)...)
	}
	installStep(2, "FINGERPRINT_CONFIRMATION_REQUIRED", "check")
	approve("fingerprint")
	installStep(0, "SSH_READY", "check")
	installStep(2, "INSTALL_CONFIRMATION_REQUIRED", "start")
	installStep(1, "CLI_INVALID_ARGS", "start", "--confirm")
	if installs.Load() != 0 {
		t.Fatal("CLI skipped installation approval")
	}
	approve("install")
	installStep(0, "INSTALL_STARTED", "start")
	installStep(0, "INSTALL_RUNNING", "start")

	mcp := func(readOnly bool, tool, action, wantCode string) agent.Result {
		t.Helper()
		args := agent.Fields{"job_id": jobID}
		if action != "" {
			args["action"] = action
		}
		frame, err := json.Marshal(agent.Fields{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": agent.Fields{"name": tool, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"cli-handoff-test","version":"1"}}}` + "\n"
		ready := `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
		argv := []string{"mcp"}
		if readOnly {
			argv = append(argv, "--read-only")
		}
		exit, out := execCLI(argv, init+ready+string(frame)+"\n")
		checkOutput(out)
		lines := strings.Split(strings.TrimSpace(out), "\n")
		var response struct {
			Result struct{ StructuredContent agent.Result }
		}
		if exit != 0 || len(lines) != 2 || json.Unmarshal([]byte(lines[1]), &response) != nil {
			t.Fatal("missing MCP handoff response")
		}
		r := response.Result.StructuredContent
		if !r.OK || r.Mode != "live" || r.Code != wantCode || r.State["job_id"] != jobID || r.State["plan_digest"] != digest {
			t.Fatalf("MCP %s did not return %s for the CLI job, got %s", tool, wantCode, r.Code)
		}
		t.Logf("MCP %s: %s", tool, r.Code)
		return r
	}
	mcp(false, "apply", "resume", "INSTALL_RUNNING")
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for session.Status()["state"] != "done" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cliDelivery := cli(0, "DELIVERY_VERIFIED", "status", "--job-id", jobID)
	mcpDelivery := mcp(false, "status", "", "STATUS_READY")
	for _, r := range []agent.Result{cliDelivery, mcpDelivery} {
		delivery, _ := r.State["delivery"].(agent.Fields)
		if r.State["job_id"] != jobID || r.State["plan_digest"] != digest || r.State["phase"] != "delivery_verified" ||
			delivery["ip"] != fixtureIP || delivery["dashboard_url"] != fixturePanel ||
			delivery["username"] != "admin" || delivery["initial_password"] != fixtureInitPassword ||
			!r.Evidence.HTTPS || !r.Evidence.Login || !r.Evidence.Subscription {
			t.Fatal("incorrect CLI or MCP delivery receipt")
		}
	}
	mcpLogs := mcp(false, "logs", "", "LOGS_READY")
	if events, _ := mcpLogs.State["events"].([]any); len(events) == 0 || events[len(events)-1].(map[string]any)["phase"] != "delivery_verified" {
		t.Fatal("MCP did not retrieve CLI job history")
	}
	readOnly := mcp(true, "status", "", "STATUS_READY")
	if readOnly.State["delivery"] != nil || installs.Load() != 1 {
		t.Fatal("read-only receipt leaked or installer was run more than once")
	}
	checkpoint, err := os.ReadFile(filepath.Join(dir, "jobs", jobID+".json"))
	if err != nil || strings.Contains(string(checkpoint), fixtureIP) || strings.Contains(string(checkpoint), fixturePanel) || strings.Contains(string(checkpoint), fixtureInitPassword) {
		t.Fatal("checkpoint missing or contains network identifiers or initial password")
	}
	checkOutput(string(checkpoint))
	t.Logf("shared receipt: %s %s; synthetic installer runs: %d", fixtureIP, fixturePanel, installs.Load())
}
