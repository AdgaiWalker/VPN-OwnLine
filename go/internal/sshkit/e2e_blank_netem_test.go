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

func preflightWithTOFU(t *testing.T, ctx context.Context, host, pass string) (fp, mid, arch string) {
	t.Helper()
	// Step 1: First contact without fingerprint must return HOST_KEY_UNVERIFIED with the server's SHA256 fingerprint.
	_, err := CheckController(ctx, Target{Host: host, Port: 22, Username: "root"}, Credentials{Password: pass}, false)
	var prob *Problem
	if err == nil || !errors.As(err, &prob) || prob.Fingerprint == "" {
		t.Fatalf("expected TOFU HOST_KEY_UNVERIFIED with fingerprint on first contact, got: %v", err)
	}
	fp = prob.Fingerprint
	// Step 2: Re-run CheckController pinned to the verified TOFU fingerprint over tc netem.
	chk, err := CheckController(ctx, Target{Host: host, Port: 22, Username: "root", Fingerprint: fp}, Credentials{Password: pass}, false)
	if err != nil {
		t.Fatalf("CheckController with pinned TOFU fingerprint over netem failed: %v", err)
	}
	mid, _ = chk["machine_id"].(string)
	arch, _ = chk["architecture"].(string)
	if mid == "" || arch == "" {
		t.Fatalf("missing machine_id or arch in preflight result: %+v", chk)
	}
	return fp, mid, arch
}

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

	// 1. Strict TOFU capture + zero-Python preflight over tc netem (delay 250ms, loss 15%).
	fp, mid, arch := preflightWithTOFU(t, ctx, host1, pass)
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
		fp2, mid2, arch2 := preflightWithTOFU(t, ctx, host2, pass)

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
