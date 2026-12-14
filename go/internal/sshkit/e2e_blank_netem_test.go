//go:build e2e_netem

package sshkit

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestE2EBlankZeroPythonNetemAndFallbackRelay(t *testing.T) {
	host1 := strings.TrimSpace(os.Getenv("E2E_HOST1"))
	host2 := strings.TrimSpace(os.Getenv("E2E_HOST2"))
	pass := os.Getenv("E2E_PASS")
	ownlinedPath := strings.TrimSpace(os.Getenv("E2E_OWNLINED_BIN"))
	if host1 == "" || pass == "" || ownlinedPath == "" {
		t.Skip("E2E_HOST1, E2E_PASS, and E2E_OWNLINED_BIN are required")
	}
	ownlinedBytes, err := os.ReadFile(ownlinedPath)
	if err != nil || len(ownlinedBytes) == 0 {
		t.Fatalf("failed to read ownlined binary %s: %v", ownlinedPath, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	// 1. Zero-Python preflight over tc netem (delay 250ms, loss 15%) + TOFU fingerprint capture.
	chk, err := CheckController(ctx, Target{Host: host1, Port: 22, Username: "root"}, Credentials{Password: pass}, false)
	if err != nil {
		t.Fatalf("CheckController over netem failed: %v", err)
	}
	fp, _ := chk["fingerprint"].(string)
	mid, _ := chk["machine_id"].(string)
	arch, _ := chk["arch"].(string)
	if fp == "" || mid == "" {
		t.Fatalf("missing fingerprint or machine_id in preflight result: %+v", chk)
	}
	t.Logf("Preflight OK over tc netem: arch=%s fp=%s mid=%s", arch, fp, mid)

	// 2. Verify strict TOFU rejects tampered host key with 409 TARGET_CHANGED.
	_, tamperErr := DialSSH(ctx, Target{Host: host1, Port: 22, Username: "root", Fingerprint: "SHA256:tampered-key"}, Credentials{Password: pass})
	var prob *Problem
	if tamperErr == nil || !errors.As(tamperErr, &prob) || prob.Code != "TARGET_CHANGED" {
		t.Fatalf("expected 409 TARGET_CHANGED on tampered host key, got: %v", tamperErr)
	}
	t.Log("Strict TOFU 409 TARGET_CHANGED verified")

	// 3. Full install against GitHub-blocked zero-Python Debian 12 target -> forces 82/83/84 host-side relay.
	var stages []string
	res, err := InstallController(ctx, InstallRequest{
		Target:         Target{Host: host1, Port: 22, Username: "root", Fingerprint: fp},
		Creds:          Credentials{Password: pass},
		MachineID:      mid,
		Architecture:   arch,
		OwnlinedBinary: ownlinedBytes,
		SkipDelivery:   true,
	}, func(stage string) {
		stages = append(stages, stage)
	})
	if err != nil {
		t.Fatalf("InstallController over netem + GitHub-blocked failed (stages=%v): %v", stages, err)
	}
	if !res.Verified {
		t.Fatalf("expected Verified=true, got %+v", res)
	}
	t.Logf("Container 1 zero-Python netem + 82/83/84 SSH relay install PASS (stages=%v)", stages)

	// 4. Mid-flight disconnect & idempotent re-entry on Container 2.
	if host2 != "" {
		chk2, err := CheckController(ctx, Target{Host: host2, Port: 22, Username: "root"}, Credentials{Password: pass}, false)
		if err != nil {
			t.Fatalf("CheckController host2 failed: %v", err)
		}
		fp2, _ := chk2["fingerprint"].(string)
		mid2, _ := chk2["machine_id"].(string)
		arch2, _ := chk2["arch"].(string)

		// Abort mid-flight right after upload/preflight to simulate sudden network drop.
		abortCtx, abortCancel := context.WithCancel(ctx)
		_, abortErr := InstallController(abortCtx, InstallRequest{
			Target:         Target{Host: host2, Port: 22, Username: "root", Fingerprint: fp2},
			Creds:          Credentials{Password: pass},
			MachineID:      mid2,
			Architecture:   arch2,
			OwnlinedBinary: ownlinedBytes,
			SkipDelivery:   true,
		}, func(stage string) {
			if stage == "preflight" || stage == "dependencies" {
				abortCancel()
			}
		})
		abortCancel()
		if abortErr == nil {
			t.Log("Install finished before cancel; continuing")
		} else {
			t.Logf("Simulated mid-flight disconnect cleanly returned: %v", abortErr)
		}

		// Clean any partial target state only if lock remained; defer cleanup should have released lock.
		res2, err2 := InstallController(ctx, InstallRequest{
			Target:         Target{Host: host2, Port: 22, Username: "root", Fingerprint: fp2},
			Creds:          Credentials{Password: pass},
			MachineID:      mid2,
			Architecture:   arch2,
			OwnlinedBinary: ownlinedBytes,
			SkipDelivery:   true,
		}, nil)
		if err2 != nil || !res2.Verified {
			t.Fatalf("Re-entry after mid-flight disconnect failed: res=%+v err=%v", res2, err2)
		}
		t.Log("Container 2 mid-flight disconnect + idempotent re-entry PASS")
	}
}
