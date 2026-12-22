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

func TestCLIInstallLifecycleAndZeroLeak(t *testing.T) {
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

	assertNoSecretLeak := func(label, raw string, allowInitPassword bool) {
		t.Helper()
		forbidden := []string{fixturePassword, fixtureSubToken, state.Token, "vault_handle", "check_token", "approval_id"}
		if !allowInitPassword {
			forbidden = append(forbidden, fixtureInitPassword)
		}
		for _, needle := range forbidden {
			if needle != "" && strings.Contains(raw, needle) {
				t.Fatalf("%s leaked forbidden value %q", label, needle)
			}
		}
	}

	cliResult := func(wantExit int, wantCode string, allowInitPassword bool, args ...string) agent.Result {
		t.Helper()
		exit, out := execCLI(args, "")
		assertNoSecretLeak("CLI "+strings.Join(args, " "), out, allowInitPassword)
		var result agent.Result
		if err := json.Unmarshal([]byte(out), &result); err != nil || exit != wantExit || result.Code != wantCode {
			t.Fatalf("CLI %v got exit %d, code %s; want exit %d, code %s (err=%v)", args, exit, result.Code, wantExit, wantCode, err)
		}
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

	prepared := cliResult(2, "CREDENTIAL_PENDING", false, "install", "--step", "prepare")
	jobID, _ := prepared.State["job_id"].(string)
	digest, _ := prepared.State["plan_digest"].(string)
	if !agent.ValidJobID(jobID) || digest == "" || !prepared.Confirm {
		t.Fatal("CLI did not create the install job")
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
		return cliResult(exit, code, false, append([]string{"install", "--step", step, "--job-id", jobID}, extra...)...)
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

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for session.Status()["state"] != "done" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	deliveryResult := cliResult(0, "DELIVERY_VERIFIED", true, "status", "--job-id", jobID)
	delivery, _ := deliveryResult.State["delivery"].(agent.Fields)
	if deliveryResult.State["job_id"] != jobID || deliveryResult.State["plan_digest"] != digest || deliveryResult.State["phase"] != "delivery_verified" ||
		delivery["ip"] != fixtureIP || delivery["dashboard_url"] != fixturePanel ||
		delivery["username"] != "admin" || delivery["initial_password"] != fixtureInitPassword ||
		!deliveryResult.Evidence.HTTPS || !deliveryResult.Evidence.Login || !deliveryResult.Evidence.Subscription {
		t.Fatal("incorrect CLI delivery receipt")
	}
	if installs.Load() != 1 {
		t.Fatalf("installer ran %d times, want 1", installs.Load())
	}

	logsExit, logsOut := execCLI([]string{"logs", "--limit", "20", "--json"}, "")
	assertNoSecretLeak("CLI logs", logsOut, false)
	var logsPayload struct {
		OK     bool             `json:"ok"`
		Events []map[string]any `json:"events"`
	}
	if logsExit != 0 || json.Unmarshal([]byte(logsOut), &logsPayload) != nil || !logsPayload.OK {
		t.Fatalf("CLI logs failed: exit=%d out=%q", logsExit, logsOut)
	}
	if len(logsPayload.Events) == 0 {
		t.Fatal("CLI logs returned no diagnostic events")
	}

	checkpoint, err := os.ReadFile(filepath.Join(dir, "jobs", jobID+".json"))
	if err != nil {
		t.Fatalf("missing job checkpoint: %v", err)
	}
	assertNoSecretLeak("job checkpoint", string(checkpoint), false)
	if strings.Contains(string(checkpoint), fixtureIP) || strings.Contains(string(checkpoint), fixturePanel) {
		t.Fatal("job checkpoint contains network identifiers")
	}

	diagBytes, err := os.ReadFile(diagPath)
	if err != nil {
		t.Fatalf("missing diag.jsonl: %v", err)
	}
	assertNoSecretLeak("diag.jsonl", string(diagBytes), false)
}
