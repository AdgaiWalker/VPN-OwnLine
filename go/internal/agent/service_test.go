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
}
