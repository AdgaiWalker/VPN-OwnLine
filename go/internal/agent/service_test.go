package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

type fakeControl struct {
	responses map[string]struct {
		status int
		value  map[string]any
	}
	requests []string
}

func (f *fakeControl) Request(_ context.Context, path string, _ map[string]any) (int, map[string]any) {
	f.requests = append(f.requests, path)
	item, ok := f.responses[path]
	if !ok {
		return 404, map[string]any{"ok": false, "code": "NOT_FOUND"}
	}
	return item.status, item.value
}

func TestPlanIntentSkipsDeploymentForExistingDevice(t *testing.T) {
	p := PlanIntent("电脑已经能用，只给 iPhone 接入，不增加开销", false)
	if p.Goal != "pair_device" || p.Purchase || len(p.Steps) != 3 {
		t.Fatalf("unexpected existing-device plan: %+v", p)
	}
	if p.Digest == "" {
		t.Fatal("plan digest missing")
	}
	p = PlanIntent("帮我部署一台新 VPS", false)
	if p.Goal != "deploy_node" || len(p.Steps) == 0 {
		t.Fatalf("unexpected deployment plan: %+v", p)
	}
}

func TestSafeStatusDoesNotForwardDeliverySecrets(t *testing.T) {
	got := SafeStatus(map[string]any{
		"state": "done",
		"delivery": map[string]any{
			"https_ok": true, "login_ok": true, "subscription_ok": true,
			"username": "admin", "initial_password": "init-once-value",
			"password": "should-never-cross", "sub_url": "https://example.invalid/s/secret",
		},
	})
	if got["state"] != "done" {
		t.Fatalf("verified state unexpectedly changed: %+v", got)
	}
	delivery := got["delivery"].(map[string]any)
	if _, ok := delivery["password"]; ok {
		t.Fatal("password crossed safe status")
	}
	if _, ok := delivery["sub_url"]; ok {
		t.Fatal("subscription URL crossed safe status")
	}
	if delivery["username"] != "admin" || delivery["initial_password"] != "init-once-value" {
		t.Fatalf("expected initial credentials in live safe status, got %+v", delivery)
	}
}

func TestJobPersistsCheckpointWithNoSecrets(t *testing.T) {
	dir := t.TempDir()
	control := &fakeControl{responses: map[string]struct {
		status int
		value  map[string]any
	}{
		"/api/vault/request": {status: 201, value: map[string]any{"request_id": "vr_0123456789abcdef0123456789abcdef", "slot": "panel_auth", "state": "pending"}},
	}}
	s := NewService("test", control)
	s.Jobs.Dir = filepath.Join(dir, "jobs")
	result := s.Execute(context.Background(), "vault_request", Input{Slot: "panel_auth"})
	if result.Code != "CREDENTIAL_PENDING" || result.State["job_id"] == nil {
		t.Fatalf("unexpected vault request: %+v", result)
	}
	jobID := result.State["job_id"].(string)
	job, err := s.Jobs.read(jobID)
	if err != nil || job.Phase != "awaiting_panel_auth" {
		t.Fatalf("checkpoint missing: %v %+v", err, job)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "jobs", jobID+".json"))
	if bytes.Contains(data, []byte("password")) || bytes.Contains(data, []byte("panel_handle")) || bytes.Contains(data, []byte("vr_")) {
		t.Fatalf("job journal contains a credential reference: %s", data)
	}
}

func TestLiveDoctorDoesNotNeedDaemon(t *testing.T) {
	if got := Doctor("v-test"); got["version"] != "v-test" || got["runtime"] != "go" {
		t.Fatalf("unexpected doctor view: %+v", got)
	}
	_ = localsetup.DefaultStatePath()
}

func TestStatusReconcilesPersistedInstallingJobAfterProcessRestart(t *testing.T) {
	dir := t.TempDir()
	jobs := Jobs{Dir: filepath.Join(dir, "jobs")}
	j := newJob("ssh")
	j.Started = true
	j.move("installing")
	if err := jobs.save(j); err != nil {
		t.Fatal(err)
	}
	control := &fakeControl{responses: map[string]struct {
		status int
		value  map[string]any
	}{
		"/api/agent/status": {status: 200, value: map[string]any{
			"job_id": j.ID, "plan_digest": j.PlanDigest, "state": "running", "stage": "core",
		}},
	}}
	service := NewService("test", control)
	service.Jobs.Dir = jobs.Dir
	result := service.Execute(context.Background(), "status", Input{JobID: j.ID})
	if !result.OK || result.Code != "INSTALL_RUNNING" || result.State["phase"] != "installing" || result.State["stage"] != "core" {
		t.Fatalf("unexpected recovered status: %+v", result)
	}
	if got, err := jobs.read(j.ID); err != nil || got.Phase != "installing" {
		t.Fatalf("checkpoint was not retained: %v %+v", err, got)
	}
}

func TestStatusReconcileMismatchStopsWithAttention(t *testing.T) {
	dir := t.TempDir()
	jobs := Jobs{Dir: filepath.Join(dir, "jobs")}
	j := newJob("ssh")
	j.Started = true
	j.move("installing")
	if err := jobs.save(j); err != nil {
		t.Fatal(err)
	}
	control := &fakeControl{responses: map[string]struct {
		status int
		value  map[string]any
	}{
		"/api/agent/status": {status: 200, value: map[string]any{
			"job_id": j.ID, "plan_digest": "different-plan", "state": "running",
		}},
	}}
	service := NewService("test", control)
	service.Jobs.Dir = jobs.Dir
	result := service.Execute(context.Background(), "status", Input{JobID: j.ID})
	if result.OK || result.Code != "RECONCILE_REQUIRED" || result.State["phase"] != "attention" || result.State["remote_may_have_changed"] != true {
		t.Fatalf("mismatch did not stop safely: %+v", result)
	}
	if got, err := jobs.read(j.ID); err != nil || got.Phase != "attention" {
		t.Fatalf("attention checkpoint missing: %v %+v", err, got)
	}
}

func TestJobCheckpointRejectsExpiryAndDigestTampering(t *testing.T) {
	dir := t.TempDir()
	jobs := Jobs{Dir: filepath.Join(dir, "jobs")}
	j := newJob("panel_auth")
	if err := jobs.save(j); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(jobs.Dir, j.ID+".json")
	write := func(mut func(*Job)) {
		t.Helper()
		copy := j
		mut(&copy)
		data, err := json.Marshal(copy)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(func(copy *Job) { copy.Expires = time.Now().Add(-time.Minute).Unix() })
	if _, err := jobs.read(j.ID); err == nil {
		t.Fatal("expired checkpoint was accepted")
	}
	write(func(copy *Job) { copy.PlanDigest = digest("tampered") })
	if _, err := jobs.read(j.ID); err == nil {
		t.Fatal("tampered checkpoint was accepted")
	}
}

func TestReadOnlyStatusDoesNotReconcileOrWriteInstallingJob(t *testing.T) {
	dir := t.TempDir()
	jobs := Jobs{Dir: filepath.Join(dir, "jobs")}
	j := newJob("ssh")
	j.Started = true
	j.move("installing")
	if err := jobs.save(j); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(jobs.Dir, j.ID+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	control := &fakeControl{responses: map[string]struct {
		status int
		value  map[string]any
	}{
		"/api/agent/status": {status: 200, value: map[string]any{"state": "done"}},
	}}
	service := NewService("test", control)
	service.Jobs.Dir = jobs.Dir
	result := service.ReadOnlyExecutor().Execute(context.Background(), "status", Input{JobID: j.ID})
	if !result.OK || result.State["phase"] != "installing" || result.Code != "STATUS_READY" {
		t.Fatalf("unexpected read-only checkpoint: %+v", result)
	}
	if len(control.requests) != 0 {
		t.Fatalf("read-only status contacted control: %v", control.requests)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("read-only status changed the job checkpoint")
	}
}

func TestReadOnlyObservationsDoNotCreateJobsOrLeakDiagnosticSecrets(t *testing.T) {
	dir := t.TempDir()
	diag := filepath.Join(dir, "diag.jsonl")
	marker := "fixture-secret-must-not-cross"
	if err := os.WriteFile(diag, []byte(`{"ts":"2026-12-20T00:00:00Z","event":"local_ui_started","detail":{"password":"`+marker+`"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OWNLINE_DIAG_LOG", diag)
	control := &fakeControl{responses: map[string]struct {
		status int
		value  map[string]any
	}{
		"/api/agent/status": {status: 404, value: map[string]any{"code": "NOT_FOUND"}},
		"/api/status": {status: 200, value: map[string]any{
			"state": "idle", "delivery": map[string]any{
				"password": marker, "sub_url": marker, "dashboard_url": "https://panel.example.invalid/",
			},
		}},
	}}
	service := NewService("test", control)
	service.Jobs.Dir = filepath.Join(dir, "jobs")
	executor := service.ReadOnlyExecutor()
	for _, call := range []struct {
		name  string
		input Input
	}{
		{name: "plan_intent", input: Input{Intent: "检查已有连接，不修改任何东西"}},
		{name: "status"},
		{name: "logs", input: Input{Limit: 1}},
	} {
		result := executor.Execute(context.Background(), call.name, call.input)
		wire, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(wire, []byte(marker)) {
			t.Fatalf("%s leaked a diagnostic or delivery secret: %s", call.name, wire)
		}
	}
	if _, err := os.Stat(service.Jobs.Dir); !os.IsNotExist(err) {
		t.Fatalf("read-only observations created jobs directory: %v", err)
	}
	for _, path := range control.requests {
		if path != "/api/agent/status" && path != "/api/status" {
			t.Fatalf("unexpected control path from read-only observation: %s", path)
		}
	}
}

func TestReadOnlyStatusRedactsNetworkIdentifiers(t *testing.T) {
	control := &fakeControl{responses: map[string]struct {
		status int
		value  map[string]any
	}{
		"/api/agent/status": {status: 200, value: map[string]any{
			"state": "done", "delivery": map[string]any{
				"https_ok": true, "login_ok": true, "subscription_ok": true,
				"ip": "203.0.113.10", "dashboard_url": "https://panel.example.invalid/",
				"username": "admin", "initial_password": "should-not-cross-readonly",
			},
		}},
	}}
	service := NewService("test", control)
	result := service.ReadOnlyExecutor().Execute(context.Background(), "status", Input{})
	delivery, ok := result.State["delivery"].(Fields)
	if !ok || delivery["https_ok"] != true || delivery["login_ok"] != true || delivery["subscription_ok"] != true {
		t.Fatalf("unexpected read-only delivery evidence: %+v", result)
	}
	if _, ok := delivery["ip"]; ok {
		t.Fatal("read-only status exposed an IP address")
	}
	if _, ok := delivery["dashboard_url"]; ok {
		t.Fatal("read-only status exposed a panel origin")
	}
	if _, ok := delivery["username"]; ok {
		t.Fatal("read-only status exposed a username")
	}
	if _, ok := delivery["initial_password"]; ok {
		t.Fatal("read-only status exposed an initial password")
	}
}

type reopeningControl struct {
	fakeControl
	reopened []string
	canOpen  bool
	onReq    func(path string, body map[string]any) (int, map[string]any)
}

func (r *reopeningControl) Request(_ context.Context, path string, body map[string]any) (int, map[string]any) {
	r.requests = append(r.requests, path)
	if r.onReq != nil {
		return r.onReq(path, body)
	}
	item, ok := r.responses[path]
	if !ok {
		return 404, map[string]any{"ok": false, "code": "NOT_FOUND"}
	}
	return item.status, item.value
}

func (r *reopeningControl) OpenVault(requestID string) bool {
	if !r.canOpen {
		return false
	}
	r.reopened = append(r.reopened, requestID)
	return true
}

func TestResumeAfterDeliveryVerifiedReturnsStatusReady(t *testing.T) {
	const (
		fixtureIP    = "203.0.113.55"
		fixturePanel = "https://panel.ownline.invalid/"
		secretCanary = "must-not-leak-password"
	)
	for _, daemonUp := range []bool{true, false} {
		name := "daemon_down"
		if daemonUp {
			name = "daemon_up"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			jobs := Jobs{Dir: filepath.Join(dir, "jobs")}
			j := newJob("ssh")
			j.Started = true
			j.Panel = digest("https://panel.ownline.invalid")
			j.Evidence = Evidence{Fingerprint: true, HTTPS: true, Login: true, Subscription: true}
			j.move("delivery_verified")
			if err := jobs.save(j); err != nil {
				t.Fatal(err)
			}
			control := &fakeControl{responses: map[string]struct {
				status int
				value  map[string]any
			}{}}
			if daemonUp {
				control.responses["/api/agent/status"] = struct {
					status int
					value  map[string]any
				}{
					status: 200,
					value: map[string]any{
						"job_id": j.ID, "plan_digest": j.PlanDigest, "state": "done",
						"delivery": map[string]any{
							"https_ok": true, "login_ok": true, "subscription_ok": true,
							"ip": fixtureIP, "dashboard_url": fixturePanel,
							"password": secretCanary, "sub_url": "https://panel.ownline.invalid/s/" + secretCanary,
						},
					},
				}
			}
			// Fresh Service simulates a brand-new MCP session with empty in-memory session state.
			service := NewService("test", control)
			service.Jobs.Dir = jobs.Dir
			res := service.Execute(context.Background(), "apply", Input{JobID: j.ID, Action: "resume"})
			if !res.OK || res.Code != "STATUS_READY" || res.State["phase"] != "delivery_verified" {
				t.Fatalf("unexpected resume result: %+v", res)
			}
			if !res.Evidence.HTTPS || !res.Evidence.Login || !res.Evidence.Subscription {
				t.Fatalf("expected verified delivery evidence, got %+v", res.Evidence)
			}
			raw, _ := json.Marshal(res)
			if bytes.Contains(raw, []byte(secretCanary)) {
				t.Fatalf("resume leaked secret: %s", raw)
			}
			for _, req := range control.requests {
				if req == "/api/agent/install" {
					t.Fatal("resume after delivery_verified triggered duplicate install")
				}
			}
			if daemonUp {
				d, ok := res.State["delivery"].(Fields)
				if !ok || d["ip"] != fixtureIP || d["dashboard_url"] != fixturePanel {
					t.Fatalf("expected redacted delivery fields, got %+v", res.State["delivery"])
				}
			} else if res.State["delivery"] != nil {
				t.Fatalf("unexpected delivery payload when daemon unavailable: %+v", res.State["delivery"])
			}
		})
	}
}

func TestSSHKeyInvalidMappedClearlyAndClearsHandle(t *testing.T) {
	const (
		reqID1   = "vr_0123456789abcdef0123456789abcdef"
		reqID2   = "vr_fedcba9876543210fedcba9876543210"
		handleID = "vh_0123456789abcdef0123456789abcdef"
		keyText  = "-----BEGIN OPENSSH PRIVATE KEY-----SENSITIVE-CANARY"
	)
	dir := t.TempDir()
	reqCalls := 0
	control := &reopeningControl{
		onReq: func(path string, _ map[string]any) (int, map[string]any) {
			switch path {
			case "/api/vault/request":
				reqCalls++
				id := reqID1
				if reqCalls > 1 {
					id = reqID2
				}
				return 201, map[string]any{"request_id": id, "slot": "ssh", "state": "pending"}
			case "/api/vault/status?id=" + reqID1:
				return 200, map[string]any{"request_id": reqID1, "slot": "ssh", "state": "submitted", "handle": handleID}
			case "/api/agent/check":
				return 409, map[string]any{"code": "SSH_KEY_INVALID", "message": "bad key: " + keyText}
			default:
				return 404, map[string]any{"ok": false, "code": "NOT_FOUND"}
			}
		},
	}
	service := NewService("test", control)
	service.Jobs.Dir = filepath.Join(dir, "jobs")
	prep := service.Execute(context.Background(), "vault_request", Input{Slot: "ssh"})
	jobID := prep.State["job_id"].(string)

	res := service.Execute(context.Background(), "ssh_check", Input{JobID: jobID})
	if res.OK || res.Code != "SSH_KEY_INVALID" {
		t.Fatalf("expected SSH_KEY_INVALID, got %+v", res)
	}
	if !bytes.Contains([]byte(res.Message), []byte("SSH 私钥")) {
		t.Fatalf("expected actionable Chinese SSH private key message, got %q", res.Message)
	}
	raw, _ := json.Marshal(res)
	if bytes.Contains(raw, []byte(keyText)) || bytes.Contains(raw, []byte("SENSITIVE-CANARY")) {
		t.Fatalf("SSH_KEY_INVALID echoed key material: %s", raw)
	}
	if len(res.Next) == 0 || res.Next[0] != "vault_request" {
		t.Fatalf("expected vault_request next action, got %v", res.Next)
	}

	// Clearing m.handle allows the user to immediately request a replacement key.
	retry := service.Execute(context.Background(), "vault_request", Input{JobID: jobID, Slot: "ssh"})
	if !retry.OK || retry.Code != "CREDENTIAL_PENDING" || reqCalls != 2 {
		t.Fatalf("expected new vault request after SSH_KEY_INVALID, got %+v (reqCalls=%d)", retry, reqCalls)
	}
}

func TestSSHCheckForwardsHostKeyTypeWhenPresent(t *testing.T) {
	const (
		reqID      = "vr_0123456789abcdef0123456789abcdef"
		handleID   = "vh_0123456789abcdef0123456789abcdef"
		approvalID = "ap_0123456789abcdef0123456789"
		checkTok   = "chk_0123456789abcdef0123456789"
		fpDigest   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	)
	for _, tc := range []struct {
		name     string
		keyType  string
		wantKeep bool
	}{
		{name: "valid_ed25519", keyType: "ssh-ed25519", wantKeep: true},
		{name: "absent", keyType: "", wantKeep: false},
		{name: "invalid_chars", keyType: "ssh-ed25519\nINJECT", wantKeep: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			step := 0
			control := &reopeningControl{
				onReq: func(path string, _ map[string]any) (int, map[string]any) {
					switch path {
					case "/api/vault/request":
						return 201, map[string]any{"request_id": reqID, "slot": "ssh", "state": "pending"}
					case "/api/vault/status?id=" + reqID:
						return 200, map[string]any{"request_id": reqID, "slot": "ssh", "state": "submitted", "handle": handleID}
					case "/api/agent/check":
						step++
						if step == 1 {
							resp := map[string]any{"approval_id": approvalID}
							if tc.keyType != "" {
								resp["host_key_type"] = tc.keyType
							}
							return 202, resp
						}
						resp := map[string]any{"ok": true, "code": "SSH_READY", "check_token": checkTok, "target_digest": fpDigest}
						if tc.keyType != "" {
							resp["host_key_type"] = tc.keyType
						}
						return 200, resp
					default:
						return 404, map[string]any{"ok": false, "code": "NOT_FOUND"}
					}
				},
			}
			service := NewService("test", control)
			service.Jobs.Dir = filepath.Join(dir, "jobs")
			jobID := service.Execute(context.Background(), "vault_request", Input{Slot: "ssh"}).State["job_id"].(string)

			first := service.Execute(context.Background(), "ssh_check", Input{JobID: jobID})
			if !first.OK || first.Code != "FINGERPRINT_CONFIRMATION_REQUIRED" {
				t.Fatalf("unexpected approval response: %+v", first)
			}
			if tc.wantKeep && first.State["host_key_type"] != tc.keyType {
				t.Fatalf("expected host_key_type %q on approval, got %+v", tc.keyType, first.State["host_key_type"])
			}
			if !tc.wantKeep {
				if _, exists := first.State["host_key_type"]; exists {
					t.Fatalf("unexpected host_key_type on approval: %+v", first.State["host_key_type"])
				}
			}

			second := service.Execute(context.Background(), "ssh_check", Input{JobID: jobID})
			if !second.OK || second.Code != "SSH_READY" {
				t.Fatalf("unexpected check response: %+v", second)
			}
			if tc.wantKeep && second.State["host_key_type"] != tc.keyType {
				t.Fatalf("expected host_key_type %q on SSH_READY, got %+v", tc.keyType, second.State["host_key_type"])
			}
			if !tc.wantKeep {
				if _, exists := second.State["host_key_type"]; exists {
					t.Fatalf("unexpected host_key_type on SSH_READY: %+v", second.State["host_key_type"])
				}
			}
		})
	}
}

func TestInstallDoesNotRecordOptimisticInstallingBeforeApprovalCompletes(t *testing.T) {
	const (
		approvalID = "ap_0123456789abcdef0123456789"
		checkTok   = "chk_0123456789abcdef0123456789"
		fpDigest   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	)
	hasInstalling := func(h []Event) int {
		n := 0
		for _, ev := range h {
			if ev.Phase == "installing" {
				n++
			}
		}
		return n
	}

	dir := t.TempDir()
	jobs := Jobs{Dir: filepath.Join(dir, "jobs")}
	j := newJob("ssh")
	j.Target = fpDigest
	j.move("checked")
	if err := jobs.save(j); err != nil {
		t.Fatal(err)
	}

	var mode string
	var diskDuringCall Job
	control := &reopeningControl{
		onReq: func(path string, _ map[string]any) (int, map[string]any) {
			if path != "/api/agent/install" {
				return 404, map[string]any{"ok": false}
			}
			if cur, err := jobs.read(j.ID); err == nil {
				diskDuringCall = cur
			}
			switch mode {
			case "awaiting":
				return 202, map[string]any{"approval_id": approvalID}
			case "denied":
				return 403, map[string]any{"code": "APPROVAL_DENIED"}
			case "started":
				return 202, map[string]any{"code": "INSTALL_STARTED"}
			default:
				return 500, map[string]any{"code": "INTERNAL_ERROR"}
			}
		},
	}
	service := NewService("test", control)
	service.Jobs.Dir = jobs.Dir
	m := service.memory(j.ID)
	m.check = checkTok

	// First call returns approval prompt.
	mode = "awaiting"
	r1 := service.Execute(context.Background(), "install", Input{JobID: j.ID})
	if !r1.OK || r1.Code != "INSTALL_CONFIRMATION_REQUIRED" {
		t.Fatalf("unexpected first install result: %+v", r1)
	}
	// Second call while approval is still pending must persist crash-safety phase
	// during the call without appending installing to history.
	r2 := service.Execute(context.Background(), "install", Input{JobID: j.ID})
	if !r2.OK || r2.Code != "INSTALL_CONFIRMATION_REQUIRED" {
		t.Fatalf("unexpected pending install result: %+v", r2)
	}
	if !diskDuringCall.Started || diskDuringCall.Phase != "installing" {
		t.Fatalf("expected crash-safety checkpoint before dispatch, got %+v", diskDuringCall)
	}
	if hasInstalling(diskDuringCall.History) != 0 {
		t.Fatalf("history recorded premature installing during dispatch: %+v", diskDuringCall.History)
	}
	saved, _ := jobs.read(j.ID)
	if saved.Started || saved.Phase != "awaiting_install" || hasInstalling(saved.History) != 0 {
		t.Fatalf("unexpected checkpoint after pending approval: %+v", saved)
	}

	// Now simulate approval granted -> INSTALL_STARTED records installing exactly once.
	mode = "started"
	r3 := service.Execute(context.Background(), "install", Input{JobID: j.ID})
	if !r3.OK || r3.Code != "INSTALL_STARTED" {
		t.Fatalf("unexpected started result: %+v", r3)
	}
	saved, _ = jobs.read(j.ID)
	if !saved.Started || saved.Phase != "installing" || hasInstalling(saved.History) != 1 {
		t.Fatalf("expected single installing history entry after start, got %+v", saved)
	}

	// Denied approval also must never append installing to history.
	j2 := newJob("ssh")
	j2.Target = fpDigest
	j2.move("awaiting_install")
	if err := jobs.save(j2); err != nil {
		t.Fatal(err)
	}
	m2 := service.memory(j2.ID)
	m2.check = checkTok
	m2.approval = approvalID
	m2.action = "install"
	mode = "denied"
	rd := service.Execute(context.Background(), "install", Input{JobID: j2.ID})
	if rd.OK || rd.Code != "APPROVAL_DENIED" {
		t.Fatalf("expected APPROVAL_DENIED, got %+v", rd)
	}
	saved2, _ := jobs.read(j2.ID)
	if saved2.Started || saved2.Phase != "checked" || hasInstalling(saved2.History) != 0 {
		t.Fatalf("denied approval left premature installing state/history: %+v", saved2)
	}
}

func TestVaultRequestWhilePendingReopensAndGuidesNextStep(t *testing.T) {
	const reqID = "vr_0123456789abcdef0123456789abcdef"
	for _, canOpen := range []bool{true, false} {
		name := "without_opener"
		if canOpen {
			name = "with_opener"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			control := &reopeningControl{
				canOpen: canOpen,
				onReq: func(path string, _ map[string]any) (int, map[string]any) {
					switch path {
					case "/api/vault/request":
						return 201, map[string]any{"request_id": reqID, "slot": "ssh", "state": "pending"}
					case "/api/vault/status?id=" + reqID:
						return 200, map[string]any{"request_id": reqID, "slot": "ssh", "state": "pending"}
					default:
						return 404, map[string]any{"ok": false}
					}
				},
			}
			service := NewService("test", control)
			service.Jobs.Dir = filepath.Join(dir, "jobs")
			first := service.Execute(context.Background(), "vault_request", Input{Slot: "ssh"})
			jobID := first.State["job_id"].(string)

			second := service.Execute(context.Background(), "vault_request", Input{JobID: jobID, Slot: "ssh"})
			if !second.OK || second.Code != "CREDENTIAL_PENDING" || !second.Confirm || second.State["slot"] != "ssh" {
				t.Fatalf("unexpected pending repeat result: %+v", second)
			}
			if !bytes.Contains([]byte(second.Message), []byte("ssh_check")) {
				t.Fatalf("expected next-step guidance mentioning ssh_check, got %q", second.Message)
			}
			if canOpen {
				if len(control.reopened) != 1 || control.reopened[0] != reqID {
					t.Fatalf("expected pending vault URL to reopen once, got %v", control.reopened)
				}
				if !bytes.Contains([]byte(second.Message), []byte("重新唤起")) {
					t.Fatalf("expected reopen confirmation in message, got %q", second.Message)
				}
			} else if bytes.Contains([]byte(second.Message), []byte("已重新唤起")) {
				t.Fatalf("should not claim reopened when opener returned false: %q", second.Message)
			}
		})
	}
}
