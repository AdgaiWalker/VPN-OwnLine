package localsetup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

type testObj = map[string]any

const testJob = "job_0123456789abcdef0123456789abcdef"
const testPlan = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const fpFixture = "SHA256:LOCAL-FIXTURE"
const hiddenMarker = "fixture-only-DO-NOT-ECHO"

type localFixture struct {
	*Server
	t    *testing.T
	open chan string
	log  string
}

func newLocalFixture(t *testing.T, sess *Session, transport http.RoundTripper) *localFixture {
	t.Helper()
	open := make(chan string, 16)
	log := filepath.Join(t.TempDir(), "diag.jsonl")
	s, err := NewServer(ServerOptions{Session: sess, DiagLogPath: log, PanelTransport: transport, OpenLocal: func(u string) { open <- u }})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(func() { _ = s.Close() })
	return &localFixture{s, t, open, log}
}
func (f *localFixture) request(path string, b testObj, status int) testObj {
	f.t.Helper()
	method := http.MethodPost
	var arg any = b
	if b == nil {
		method = http.MethodGet
		arg = nil
	}
	res, raw := doReq(f.t, f.Server, method, path, arg, true, true)
	if res.StatusCode != status {
		f.t.Fatalf("%s status %d, want %d", path, res.StatusCode, status)
	}
	if path != "/api/approval/decide" && strings.Contains(string(raw), hiddenMarker) {
		f.t.Fatal("private marker reached public response")
	}
	var out testObj
	if json.Unmarshal(raw, &out) != nil {
		f.t.Fatal("invalid response")
	}
	return out
}
func (f *localFixture) card() testObj {
	f.t.Helper()
	select {
	case dest := <-f.open:
		u, err := url.Parse(dest)
		if err != nil || u.Scheme != "http" || u.Host != f.Guard.Host || u.Path != "/approval" || u.RawQuery != "" {
			f.t.Fatal("invalid browser destination")
		}
		id, proof, ok := strings.Cut(u.Fragment, ".")
		if !ok || id == "" || proof == "" {
			f.t.Fatal("missing private capability")
		}
		return testObj{"id": id, "proof": proof}
	case <-time.After(time.Second):
		f.t.Fatal("approval page not opened")
	}
	return nil
}
func (f *localFixture) decide(card testObj, action string, status int) testObj {
	f.t.Helper()
	card["decision"] = action
	return f.request("/api/approval/decide", card, status)
}
func (f *localFixture) checkRequest() testObj {
	f.t.Helper()
	h, err := f.Vault.CreateHandle(vault.SlotSSH, map[string]string{"host": "node.invalid", "ssh_port": "2222", "username": "operator", "password": hiddenMarker})
	if err != nil {
		f.t.Fatal(err)
	}
	return testObj{"job_id": testJob, "plan_digest": testPlan, "vault_handle": h.Handle}
}

func syntheticCheck(_ context.Context, target sshkit.Target, creds sshkit.Credentials, _ bool) (testObj, error) {
	if target.Host != "node.invalid" || target.Username != "operator" || target.Port != 2222 || creds.Password != hiddenMarker {
		return nil, errors.New("wrong fixture target")
	}
	if target.Fingerprint == "" {
		return nil, &sshkit.Problem{Code: "HOST_KEY_CONFIRMATION", Fingerprint: fpFixture, HostKeyType: "ED25519", Status: 409}
	}
	if target.Fingerprint != fpFixture {
		return nil, &sshkit.Problem{Code: "HOST_KEY_CHANGED", HostKeyType: "ED25519", Status: 409}
	}
	return testObj{"ready_for_install": true, "fingerprint": fpFixture, "host_key_type": "ssh-ed25519", "machine_id": "test", "address": "node.invalid", "architecture": "x86_64"}, nil
}

func (f *localFixture) checked() testObj {
	f.t.Helper()
	body := f.checkRequest()
	pending := f.request("/api/agent/check", body, 202)
	card := f.card()
	if pending["approval_id"] != card["id"] || pending["proof"] != nil || pending["requires_confirmation"] != true || pending["code"] != "FINGERPRINT_CONFIRMATION_REQUIRED" || pending["host_key_type"] != "ED25519" {
		f.t.Fatal("unsafe approval response")
	}
	view := f.request("/api/approval/view", card, 200)
	if view["subject"] != "operator@node.invalid:2222" || view["fingerprint"] != fpFixture || view["host_key_type"] != "ED25519" {
		f.t.Fatal("confirmation is missing identity")
	}
	body["approval_id"] = card["id"]
	f.request("/api/agent/check", body, 202)
	f.decide(testObj{"id": card["id"], "proof": card["id"]}, "approve", 403)
	f.decide(card, "approve", 200)
	f.decide(card, "approve", 403)
	body["plan_digest"] = strings.Repeat("a", 64)
	f.request("/api/agent/check", body, 409)
	body["plan_digest"] = testPlan
	result := f.request("/api/agent/check", body, 200)
	if result["code"] != "SSH_READY" || result["host_key_type"] != "ED25519" || result["target_digest"] != shaDigest("operator@node.invalid:2222\x00"+fpFixture) {
		f.t.Fatal("preflight missing target binding")
	}
	if len(f.Vault.ListSummaries()) != 0 {
		f.t.Fatal("SSH handle not consumed")
	}
	return testObj{"check_token": result["check_token"], "job_id": testJob, "plan_digest": testPlan}
}

func (f *localFixture) start(b testObj) {
	f.t.Helper()
	// The general-purpose UI route cannot consume an agent's check token.
	f.request("/api/install", testObj{"check_token": b["check_token"], "confirm": true}, 409)
	b["confirm"] = true
	f.request("/api/agent/install", b, 400)
	delete(b, "confirm")
	b["target_digest"] = strings.Repeat("0", 64)
	f.request("/api/agent/install", b, 409)
	delete(b, "target_digest")
	res := f.request("/api/agent/install", b, 202)
	if res["code"] != "INSTALL_CONFIRMATION_REQUIRED" {
		f.t.Fatal("approval missing")
	}
	card := f.card()
	f.decide(card, "approve", 200)
	b["approval_id"] = card["id"]
	if f.request("/api/agent/install", b, 202)["code"] != "INSTALL_STARTED" {
		f.t.Fatal("install not started")
	}
	if <-f.open != f.Guard.Origin+"/" {
		f.t.Fatal("missing local handover")
	}
	f.request("/api/agent/install", b, 409)
}

func (f *localFixture) wait() testObj {
	f.t.Helper()
	for i := 0; i < 100; i++ {
		s := f.request("/api/agent/status", nil, 200)
		if s["state"] != "running" {
			return s
		}
		time.Sleep(time.Millisecond * 5)
	}
	f.t.Fatal("installer did not finish")
	return nil
}

func TestAgentApprovalReceiptAndDelivery(t *testing.T) {
	for _, failed := range []string{"", "https_ok", "login_ok", "subscription_ok"} {
		t.Run("failure-"+failed, func(t *testing.T) {
			const initPW = "synthetic-init-dashboard-pw"
			var calls atomic.Int32
			f := newLocalFixture(t, NewSession(syntheticCheck, func(_ context.Context, req sshkit.InstallRequest, _ func(string)) (sshkit.InstallResult, error) {
				calls.Add(1)
				if req.Target.Fingerprint != fpFixture || req.Target.Port != 2222 || req.Creds.Password != hiddenMarker {
					return sshkit.InstallResult{}, errors.New("invalid pinned identity")
				}
				d := testObj{"username": "admin", "password": initPW, "sub_url": hiddenMarker, "sub_token": hiddenMarker, "dashboard_url": "https://example.invalid:8443/", "https_ok": true, "login_ok": true, "subscription_ok": true}
				if failed != "" {
					d[failed] = false
				}
				return sshkit.InstallResult{Verified: true, Delivery: d}, nil
			}), nil)
			f.start(f.checked())
			state := f.wait()
			if calls.Load() != 1 || state["job_id"] != testJob || state["plan_digest"] != testPlan || (failed == "" && state["state"] != "done") || (failed != "" && (state["state"] != "attention" || state["error_code"] != "DELIVERY_UNVERIFIED")) {
				t.Fatal("incorrect handling of delivery evidence")
			}
			st := f.request("/api/status", nil, 200)
			if del, _ := st["delivery"].(map[string]any); del["username"] != "admin" || del["initial_password"] != initPW {
				t.Fatalf("expected direct initial credentials in status delivery, got %+v", del)
			}
			f.request("/api/delivery/open", testObj{}, 202)
			card := f.card()
			f.request("/api/approval/view", card, 200)
			f.decide(testObj{"id": card["id"], "proof": "wrong"}, "approve", 403)
			decided := f.decide(card, "approve", 200)
			if decided["initial"] != initPW || decided["username"] != "admin" {
				t.Fatalf("missing browser-only receipt: %+v", decided)
			}
			f.decide(card, "approve", 403)
			raw, _ := os.ReadFile(f.log)
			if strings.Contains(string(raw), hiddenMarker) || strings.Contains(string(raw), initPW) {
				t.Fatal("diagnostic log contains sensitive content")
			}
			if !strings.Contains(string(raw), `"event":"install_done"`) {
				t.Fatalf("missing install_done diag event: %s", raw)
			}
		})
	}
}

func TestAgentApprovalExpiryDenialAndCancellation(t *testing.T) {
	for _, scenario := range []string{"timeout", "denied", "cancel", "bound", "target-change", "vault-expiry", "preflight-refused", "changed-after-approval", "wrong-port"} {
		t.Run(scenario, func(t *testing.T) {
			check := func(ctx context.Context, target sshkit.Target, creds sshkit.Credentials, auto bool) (testObj, error) {
				if target.Fingerprint != "" {
					if scenario == "preflight-refused" {
						return testObj{"ready_for_install": false, "existing_controller": true}, nil
					}
					if scenario == "changed-after-approval" {
						return nil, &sshkit.Problem{Code: "HOST_KEY_CHANGED", Status: 409}
					}
				}
				return syntheticCheck(ctx, target, creds, auto)
			}
			f := newLocalFixture(t, NewSession(check, nil), nil)
			b := f.checkRequest()
			if scenario == "wrong-port" {
				b["ssh_port"] = 2223
				f.request("/api/agent/check", b, 409)
				return
			}
			if scenario == "target-change" {
				b["expected_target_digest"] = strings.Repeat("f", 64)
				f.request("/api/agent/check", b, 409)
				return
			}
			f.request("/api/agent/check", b, 202)
			card := f.card()
			b["approval_id"] = card["id"]
			switch scenario {
			case "denied":
				f.decide(card, "deny", 200)
				f.request("/api/agent/check", b, 403)
			case "cancel":
				f.request("/api/agent/cancel", testObj{"job_id": testJob, "plan_digest": testPlan}, 202)
				f.decide(card, "approve", 403)
				f.request("/api/agent/check", b, 409)
			case "timeout":
				f.approvals.mu.Lock()
				f.approvals.now = func() time.Time { return time.Now().Add(10 * time.Minute) }
				f.approvals.mu.Unlock()
				f.decide(card, "approve", 403)
				f.request("/api/agent/check", b, 409)
			case "bound":
				f.decide(card, "approve", 200)
				b["job_id"] = "job_" + strings.Repeat("6", 32)
				f.request("/api/agent/check", b, 409)
			case "vault-expiry":
				f.decide(card, "approve", 200)
				f.Vault.ClearAll()
				f.request("/api/agent/check", b, 404)
			default:
				f.decide(card, "approve", 200)
				got := f.request("/api/agent/check", b, 409)
				if scenario == "preflight-refused" && got["code"] != "EXISTING_INSTALL" || scenario == "changed-after-approval" && got["code"] != "HOST_KEY_CHANGED" {
					t.Fatal("preflight protection did not hold")
				}
			}
			if f.Session.Status()["state"] != "idle" {
				t.Fatal("unexpected state change")
			}
		})
	}
}

func TestAgentCancelRunning(t *testing.T) {
	f := newLocalFixture(t, NewSession(syntheticCheck, func(ctx context.Context, _ sshkit.InstallRequest, _ func(string)) (sshkit.InstallResult, error) {
		<-ctx.Done()
		return sshkit.InstallResult{}, ctx.Err()
	}), nil)
	f.start(f.checked())
	f.request("/api/agent/cancel", testObj{"job_id": testJob, "plan_digest": testPlan}, 202)
	status := f.wait()
	if status["state"] != "attention" || status["error_code"] != "INSTALL_CANCELLED" || status["remote_may_have_changed"] != true {
		t.Fatal("wrong cancellation evidence")
	}
}

func TestAgentApplyUsesApprovedPanelAndRestrictsPlan(t *testing.T) {
	var calls atomic.Int32
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/s/0123456789abcdef/shadowrocket" {
			fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte("vless://fixture@example.invalid:443")))
			return
		}
		if _, pw, ok := r.BasicAuth(); !ok || pw != hiddenMarker {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/password/state":
			fmt.Fprint(w, `{"ok":true,"required":false}`)
		case "/":
			fmt.Fprint(w, "<!doctype html><html></html>")
		case "/api/bootstrap":
			fmt.Fprintf(w, `{"ok":true,"nodes":[{"type":"vless","role":"exit","name":"%s","enabled":true,"private_key":"%s"}],"settings":{"sub_token":"0123456789abcdef"}}`, hiddenMarker, hiddenMarker)
		default:
			w.WriteHeader(404)
		}
	}))
	defer panel.Close()
	f := newLocalFixture(t, nil, panel.Client().Transport)
	h, err := f.Vault.CreateHandle(vault.SlotPanelAuth, map[string]string{"dashboard_url": panel.URL, "password": hiddenMarker})
	if err != nil {
		t.Fatal(err)
	}
	plan := testObj{"verify": testObj{"panel_handle": h.Handle}}
	b := testObj{"plan": plan, "job_id": testJob, "plan_digest": testPlan}
	f.request("/api/topology/apply", testObj{"plan": plan, "dry_run": true}, 200)
	f.request("/api/topology/apply", testObj{"plan": testObj{"relay": testObj{}}}, 422)
	f.request("/api/topology/apply", testObj{"plan": testObj{"verify": testObj{"insecure_tls": true}}}, 400)
	f.request("/api/topology/apply", testObj{"plan": testObj{"verify": true}, "job_id": testJob, "plan_digest": testPlan}, 403)
	b["expected_panel_digest"] = strings.Repeat("0", 64)
	f.request("/api/topology/apply", b, 409)
	delete(b, "expected_panel_digest")
	for _, path := range []string{"/api/topology/apply", "/api/capabilities/run"} {
		prev := calls.Load()
		if path == "/api/capabilities/run" {
			delete(b, "plan")
			b["name"] = "topology-verify"
			b["params"] = plan["verify"]
		}
		delete(b, "approval_id")
		f.request(path, b, 202)
		if calls.Load() != prev {
			t.Fatal("panel contacted before approval")
		}
		card := f.card()
		f.decide(card, "approve", 200)
		b["approval_id"] = card["id"]
		out := f.request(path, b, 200)
		if out["ok"] != true || out["panel_digest"] != shaDigest(panel.URL) || out["subscription_ok"] != true || out["enabled_nodes"] != float64(1) {
			t.Fatal("missing panel evidence")
		}
		f.request(path, b, 409)
	}
}

func TestAgentSSHKeyInvalidPropagationAndDiag(t *testing.T) {
	sess := NewSession(func(_ context.Context, _ sshkit.Target, _ sshkit.Credentials, _ bool) (testObj, error) {
		return nil, &sshkit.Problem{Code: "SSH_KEY_INVALID", Message: "SSH 私钥解析失败，请核对私钥格式或口令。", Status: 400}
	}, nil)
	f := newLocalFixture(t, sess, nil)
	b := f.checkRequest()
	got := f.request("/api/agent/check", b, 400)
	if got["code"] != "SSH_KEY_INVALID" || got["ok"] != false || !strings.Contains(fmt.Sprint(got["message"]), "私钥") {
		t.Fatalf("expected SSH_KEY_INVALID propagation with Chinese message, got %+v", got)
	}
	raw, _ := os.ReadFile(f.log)
	if !strings.Contains(string(raw), `"event":"ssh_check_failed"`) || !strings.Contains(string(raw), `"SSH_KEY_INVALID"`) {
		t.Fatalf("expected ssh_check_failed diag event, got %s", raw)
	}
}
