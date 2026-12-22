package mcpserver

import (
	"bytes"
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

const fixturePassword = "ownline-synthetic-only-canary"
const fixtureFingerprint = "SHA256:OWNLINE-SYNTHETIC-FIXTURE"

type approvalFixtureControl struct {
	state            localsetup.StateInfo
	requestID        string
	dropInstallReply bool
}

func (c *approvalFixtureControl) Request(ctx context.Context, path string, body agent.Fields) (int, agent.Fields) {
	status, output := agent.LocalRequest(ctx, &c.state, path, body)
	if path == "/api/vault/request" && status == 201 {
		c.requestID, _ = output["request_id"].(string)
	}
	if c.dropInstallReply && path == "/api/agent/install" && output["code"] == "INSTALL_STARTED" {
		c.dropInstallReply = false
		return 0, nil
	}
	return status, output
}

func fixtureSSHCheck(_ context.Context, target sshkit.Target, creds sshkit.Credentials, _ bool) (agent.Fields, error) {
	if target.Host != "ownline-approval.invalid" || creds.Password != fixturePassword {
		return nil, errors.New("unexpected SSH fixture input")
	}
	if target.Fingerprint == "" {
		return nil, &sshkit.Problem{Code: "HOST_KEY_CONFIRMATION", Fingerprint: fixtureFingerprint, Status: 409}
	}
	if target.Fingerprint != fixtureFingerprint {
		return nil, errors.New("unexpected confirmed fingerprint")
	}
	return agent.Fields{"ready_for_install": true, "fingerprint": fixtureFingerprint, "machine_id": "fixture", "architecture": "x86_64"}, nil
}

// Exercise full MCP framing and the real loopback approvals and job journal.
// The checker and installer are injected fixtures. No SSH or browser is used.
func TestFullMCPApprovalAndInterruptedRecovery(t *testing.T) {
	for _, decision := range []string{"deny", "approve"} {
		t.Run(decision, func(t *testing.T) {
			dir := t.TempDir()
			localPages := make(chan string, 8)
			release := make(chan struct{})
			var installs atomic.Int32
			session := localsetup.NewSession(fixtureSSHCheck, func(ctx context.Context, req sshkit.InstallRequest, report func(string)) (sshkit.InstallResult, error) {
				installs.Add(1)
				if req.Target.Host != "ownline-approval.invalid" || req.Target.Fingerprint != fixtureFingerprint || req.Creds.Password != fixturePassword {
					return sshkit.InstallResult{}, errors.New("unexpected installation fixture input")
				}
				report("core")
				select {
				case <-ctx.Done():
					return sshkit.InstallResult{}, ctx.Err()
				case <-release:
					return sshkit.InstallResult{Verified: true, Delivery: agent.Fields{
						"https_ok": true, "login_ok": true, "subscription_ok": true,
						"dashboard_url": "https://ownline-approval.invalid/", "username": "admin", "password": "synthetic-init-dashboard-pw",
					}}, nil
				}
			})
			setup, err := localsetup.NewServer(localsetup.ServerOptions{
				Session: session, DiagLogPath: filepath.Join(dir, "diag.jsonl"),
				OpenLocal: func(location string) { localPages <- location },
			})
			if err != nil {
				t.Fatal(err)
			}
			go setup.Serve()
			t.Cleanup(func() { _ = setup.Close() })
			control := &approvalFixtureControl{state: localsetup.StateInfo{Origin: setup.Guard.Origin, Port: setup.Port(), Token: setup.Guard.Token}}
			newConnector := func() *Server {
				service := agent.NewService("fixture", control)
				service.Jobs.Dir = filepath.Join(dir, "jobs")
				return NewLiveServer("fixture", service)
			}
			connector := newConnector()
			call := func(name string, args agent.Fields, code string) agent.Result {
				t.Helper()
				return callApprovalFixture(t, connector, name, args, code)
			}
			start := call("vault_request", agent.Fields{"slot": "ssh"}, "CREDENTIAL_PENDING")
			jobID, _ := start.State["job_id"].(string)
			planDigest, _ := start.State["plan_digest"].(string)
			if jobID == "" || planDigest == "" {
				t.Fatal("missing checkpoint binding")
			}
			if _, err := setup.Vault.SubmitRequest(control.requestID, map[string]string{
				"host": "ownline-approval.invalid", "username": "operator", "password": fixturePassword,
			}); err != nil {
				t.Fatal("fixture vault submission failed")
			}
			job := agent.Fields{"job_id": jobID}
			call("ssh_check", job, "FINGERPRINT_CONFIRMATION_REQUIRED")
			decideApprovalFixture(t, control.state, localPages, jobID, planDigest, "fingerprint", "approve")
			call("ssh_check", job, "SSH_READY")
			pending := call("install", job, "INSTALL_CONFIRMATION_REQUIRED")
			if !pending.Confirm || installs.Load() != 0 {
				t.Fatal("installer crossed the confirmation boundary")
			}
			decideApprovalFixture(t, control.state, localPages, jobID, planDigest, "install", decision)
			if decision == "deny" {
				call("install", job, "APPROVAL_DENIED")
				call("install", job, "SSH_CHECK_REQUIRED")
				if installs.Load() != 0 {
					t.Fatal("denied request reached the installer")
				}
				return
			}
			control.dropInstallReply = true
			call("install", job, "RECONCILE_REQUIRED")
			if control.dropInstallReply {
				t.Fatal("fixture did not interrupt the accepted response")
			}
			connector = newConnector()
			resume := call("apply", agent.Fields{"job_id": jobID, "action": "resume"}, "INSTALL_RUNNING")
			if resume.State["job_id"] != jobID || resume.State["plan_digest"] != planDigest {
				t.Fatal("resumed task did not preserve its binding")
			}
			call("install", job, "INSTALL_RUNNING")
			close(release)
			waitForFixtureDelivery(t, session)
			delivered := call("status", job, "DELIVERY_VERIFIED")
			del, _ := delivered.State["delivery"].(agent.Fields)
			if del["username"] != "admin" || del["initial_password"] != "synthetic-init-dashboard-pw" {
				t.Fatalf("expected direct initial credentials on DELIVERY_VERIFIED, got %+v", del)
			}
			if installs.Load() != 1 {
				t.Fatal("recovery dispatched the installer more than once")
			}
			checkpoint, err := os.ReadFile(filepath.Join(dir, "jobs", jobID+".json"))
			if err != nil || bytes.Contains(checkpoint, []byte(fixturePassword)) || bytes.Contains(checkpoint, []byte("synthetic-init-dashboard-pw")) || !bytes.Contains(checkpoint, []byte("delivery_verified")) {
				t.Fatal("missing or unsafe final checkpoint")
			}
		})
	}
}

func callApprovalFixture(t *testing.T, server *Server, name string, args agent.Fields, code string) agent.Result {
	t.Helper()
	frame, err := json.Marshal(object{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": object{"name": name, "arguments": args}})
	if err != nil {
		t.Fatal(err)
	}
	responses := exchange(t, server, initFrame, readyFrame, string(frame))
	if len(responses) != 2 || responses[1].Error != nil {
		t.Fatalf("%s: missing MCP result", name)
	}
	encoded, err := json.Marshal(responses[1].Result)
	if err != nil || bytes.Contains(encoded, []byte(fixturePassword)) {
		t.Fatalf("%s: unsafe MCP response", name)
	}
	var wire struct {
		Data agent.Result `json:"structuredContent"`
	}
	if json.Unmarshal(encoded, &wire) != nil || wire.Data.Mode != "live" || wire.Data.Code != code {
		t.Fatalf("%s: got %q, want %q", name, wire.Data.Code, code)
	}
	t.Logf("%s: %s", name, code)
	return wire.Data
}

func decideApprovalFixture(t *testing.T, state localsetup.StateInfo, pages <-chan string, jobID, plan, action, decision string) {
	t.Helper()
	select {
	case location := <-pages:
		u, err := url.Parse(location)
		if err != nil || u.Scheme+"://"+u.Host != state.Origin || u.Path != "/approval" {
			t.Fatal("approval did not use the loopback fixture")
		}
		id, proof, found := strings.Cut(u.Fragment, ".")
		if !found {
			t.Fatal("missing browser proof")
		}
		card := agent.Fields{"id": id, "proof": proof}
		status, view := agent.LocalRequest(t.Context(), &state, "/api/approval/view", card)
		if status != 200 || view["job_id"] != jobID || view["plan_digest"] != plan || view["action"] != action {
			t.Fatal("approval showed the wrong task or action")
		}
		card["decision"] = decision
		status, _ = agent.LocalRequest(t.Context(), &state, "/api/approval/decide", card)
		if status != 200 {
			t.Fatalf("fixture decision failed, HTTP %d", status)
		}
		status, _ = agent.LocalRequest(t.Context(), &state, "/api/approval/decide", card)
		if status != 403 {
			t.Fatalf("fixture approval replay returned HTTP %d", status)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing fixture approval prompt")
	}
}

func waitForFixtureDelivery(t *testing.T, session *localsetup.Session) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if session.Status()["state"] == "done" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("synthetic delivery did not finish")
}
