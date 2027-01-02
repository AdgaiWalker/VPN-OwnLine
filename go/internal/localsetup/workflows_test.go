package localsetup

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

func TestWorkflowControlInProcessWithoutTCPListener(t *testing.T) {
	var opened []string
	srv, err := NewServer(ServerOptions{
		StatePath:   filepath.Join(t.TempDir(), "state.json"),
		DiagLogPath: filepath.Join(t.TempDir(), "diag.jsonl"),
		OpenLocal:   func(u string) { opened = append(opened, u) },
	})
	if err != nil {
		t.Fatal(err)
	}
	// Close the listener without calling srv.Serve() so any accidental TCP loopback
	// dial to srv.Guard.Origin would fail with connection refused.
	if err := srv.listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	ctrl := workflowControl{srv: srv}

	// Non-/api/ paths are rejected.
	if status, data := ctrl.Request(context.Background(), "/vault", nil); status != 0 || data != nil {
		t.Fatalf("expected (0, nil) for non-/api/ path, got (%d, %v)", status, data)
	}

	// POST /api/vault/request runs in-process, passes Guard checks, returns 201,
	// and opens the vault URL for valid request_id.
	status, created := ctrl.Request(context.Background(), "/api/vault/request", map[string]any{"slot": vault.SlotSSH})
	if status != http.StatusCreated {
		t.Fatalf("expected 201 from in-process /api/vault/request, got %d %v", status, created)
	}
	reqID, _ := created["request_id"].(string)
	if !validVaultRequestID.MatchString(reqID) {
		t.Fatalf("expected valid vault request_id, got %q", reqID)
	}
	wantURL := srv.Guard.Origin + "/vault?req=" + url.QueryEscape(reqID)
	if len(opened) != 1 || opened[0] != wantURL {
		t.Fatalf("expected OpenLocal called with [%s], got %v", wantURL, opened)
	}

	// GET with query string passes Guard checks and returns live vault status.
	status, st := ctrl.Request(context.Background(), "/api/vault/status?id="+url.QueryEscape(reqID), nil)
	if status != http.StatusOK || st["state"] != "pending" {
		t.Fatalf("expected 200 pending from in-process /api/vault/status, got %d %v", status, st)
	}

	// Canceled context returns (0, nil) without creating a vault request or opening UI.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if status, data := ctrl.Request(cctx, "/api/vault/request", map[string]any{"slot": vault.SlotSSH}); status != 0 || data != nil {
		t.Fatalf("expected (0, nil) for canceled context, got (%d, %v)", status, data)
	}
	if len(opened) != 1 {
		t.Fatalf("canceled request must not open browser, got %v", opened)
	}

	// OpenVault validates request ID format.
	if ctrl.OpenVault("not-a-valid-id") {
		t.Fatal("expected OpenVault to reject invalid request_id")
	}
	if !ctrl.OpenVault(reqID) || len(opened) != 2 || opened[1] != wantURL {
		t.Fatalf("expected OpenVault to open valid request_id, got %v", opened)
	}

	// Full agent.Service install workflow works without srv.Serve().
	installSvc := srv.installWorkflowService()
	reqRes := installSvc.Execute(context.Background(), "vault_request", agent.Input{Slot: vault.SlotSSH})
	jobID, _ := reqRes.State["job_id"].(string)
	if !reqRes.OK || jobID == "" {
		t.Fatalf("expected install workflow vault_request to succeed without TCP listener, got %+v", reqRes)
	}
	if len(opened) != 3 || !strings.HasPrefix(opened[2], srv.Guard.Origin+"/vault?req=vr_") {
		t.Fatalf("expected install workflow to open vault URL, got %v", opened)
	}
	if stRes := installSvc.Execute(context.Background(), "status", agent.Input{JobID: jobID}); !stRes.OK {
		t.Fatalf("expected install workflow status to succeed without TCP listener, got %+v", stRes)
	}
}

func TestCanceledNodeAddDoesNotDisruptInstallWorkflow(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	srv, err := NewServer(ServerOptions{
		StatePath:   statePath,
		DiagLogPath: filepath.Join(t.TempDir(), "diag.jsonl"),
		OpenLocal:   func(string) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })

	// Create a real live vault handle and a real install job.
	vh, err := srv.Vault.CreateHandle(vault.SlotSSH, map[string]string{
		"host": "198.51.100.1", "ssh_port": "22", "username": "root", "password": "secret-password",
	})
	if err != nil {
		t.Fatal(err)
	}
	installSvc := srv.installWorkflowService()
	nodeSvc := srv.nodeWorkflowService()
	if installSvc == nodeSvc {
		t.Fatal("install and node workflows must use isolated agent.Service instances")
	}

	reqRes := installSvc.Execute(context.Background(), "vault_request", agent.Input{Slot: "ssh"})
	installJobID, _ := reqRes.State["job_id"].(string)
	if installJobID == "" {
		t.Fatalf("expected non-empty install job id from vault_request, got %+v", reqRes)
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Canceled node-add referencing the install job ID must not clear the vault handle or disrupt the install job.
	_ = nodeSvc.NodeAdd(cctx, agent.NodeAddParams{Mode: "ssh", Step: "start", JobID: installJobID, Name: "n1", Role: "exit"})
	if _, err := srv.Vault.Borrow(vh.Handle, vault.SlotSSH); err != nil {
		t.Fatalf("canceled node-add disrupted live install vault handle: %v", err)
	}
	if status := installSvc.Execute(context.Background(), "status", agent.Input{JobID: installJobID}); !status.OK {
		t.Fatalf("canceled node-add disrupted install job status: %+v", status)
	}
}
