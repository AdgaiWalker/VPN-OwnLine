package localsetup

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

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
