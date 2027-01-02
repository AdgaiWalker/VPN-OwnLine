package nodeagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompareSemverAndIsUpgradeNeeded(t *testing.T) {
	cases := []struct {
		current string
		target  string
		wantCmp int
		wantOK  bool
		upgrade bool
	}{
		{"v1.6.0", "v1.6.1", 1, true, true},
		{"1.6.0", "v1.6.1", 1, true, true},
		{"v1.6.0", "v2.0.0", 1, true, true},
		{"v1.6.1", "v1.6.1", 0, true, false},
		{"v1.6.2", "v1.6.1", -1, true, false},
		{"v1.5.2", "v1.6.1", 1, true, true},
		{"dev", "v1.6.1", 0, false, false},
		{"v1.6.0", "ci", 0, false, false},
		{"v1.6.0-rc1", "v1.6.1", 0, false, false},
		{"v1.6", "v1.6.1", 0, false, false},
	}
	for _, tc := range cases {
		cmp, ok := CompareSemver(tc.target, tc.current)
		if cmp != tc.wantCmp || ok != tc.wantOK {
			t.Fatalf("CompareSemver(%q, %q) = (%d, %v), want (%d, %v)", tc.target, tc.current, cmp, ok, tc.wantCmp, tc.wantOK)
		}
		if got := IsUpgradeNeeded(tc.current, tc.target); got != tc.upgrade {
			t.Fatalf("IsUpgradeNeeded(%q, %q) = %v, want %v", tc.current, tc.target, got, tc.upgrade)
		}
	}
}

func TestSystemdSelfUpdaterMasterDownloadAndAtomicSwap(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "ownlined")
	oldBytes := []byte("old-ownlined-v1.6.0")
	if err := os.WriteFile(binPath, oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	newBytes := []byte("new-ownlined-v1.6.1")
	sum := sha256.Sum256(newBytes)
	wantSHA := hex.EncodeToString(sum[:])

	var gotAuth, gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/join/agent/binary" || r.URL.Query().Get("arch") != "amd64" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		gotHost = r.Header.Get("X-OwnLine-Host")
		w.Header().Set("X-OwnLine-Version", "v1.6.1")
		w.Header().Set("X-OwnLine-SHA256", wantSHA)
		_, _ = w.Write(newBytes)
	}))
	defer srv.Close()

	var verifiedPath, verifiedVer string
	upd := &SystemdSelfUpdater{
		Config: Config{
			MasterURL:  srv.URL,
			Host:       "198.51.100.10",
			AgentToken: strings.Repeat("a", 64),
		},
		HTTPClient: srv.Client(),
		BinaryPath: binPath,
		Arch:       "amd64",
		VerifyBinaryFn: func(ctx context.Context, path, expectedVersion string) error {
			verifiedPath = path
			verifiedVer = expectedVersion
			return nil
		},
	}

	rep, restart := upd.Update(context.Background(), DesiredAgentUpgrade{
		Version:      "v1.6.1",
		Arch:         "amd64",
		SHA256:       wantSHA,
		DownloadPath: "/join/agent/binary?arch=amd64",
	})
	if !restart || rep.Status != UpgradeStatusApplied || rep.BinarySHA256 != wantSHA || rep.TargetVersion != "v1.6.1" {
		t.Fatalf("unexpected update result: restart=%v rep=%+v", restart, rep)
	}
	if gotAuth != "Bearer "+strings.Repeat("a", 64) || gotHost != "198.51.100.10" {
		t.Fatalf("missing auth headers on master download: auth=%q host=%q", gotAuth, gotHost)
	}
	if verifiedPath != binPath+".new" || verifiedVer != "v1.6.1" {
		t.Fatalf("verify hook got path=%q ver=%q", verifiedPath, verifiedVer)
	}
	gotDisk, err := os.ReadFile(binPath)
	if err != nil || string(gotDisk) != string(newBytes) {
		t.Fatalf("binary not swapped: err=%v data=%q", err, string(gotDisk))
	}
	gotBak, err := os.ReadFile(binPath + ".bak")
	if err != nil || string(gotBak) != string(oldBytes) {
		t.Fatalf("backup not preserved: err=%v data=%q", err, string(gotBak))
	}
	if _, err := os.Stat(binPath + ".new"); !os.IsNotExist(err) {
		t.Fatalf("expected staged .new file removed")
	}
}

func TestSystemdSelfUpdaterRejectsTamperedSHA256AndFailedSelfCheck(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "ownlined")
	orig := []byte("orig-v1.6.0")
	if err := os.WriteFile(binPath, orig, 0o755); err != nil {
		t.Fatal(err)
	}
	candidate := []byte("cand-v1.6.1")
	sum := sha256.Sum256(candidate)
	goodSHA := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-OwnLine-Version", "v1.6.1")
		_, _ = w.Write(candidate)
	}))
	defer srv.Close()

	upd := &SystemdSelfUpdater{
		Config: Config{
			MasterURL:  srv.URL,
			Host:       "198.51.100.11",
			AgentToken: strings.Repeat("b", 64),
		},
		HTTPClient: srv.Client(),
		BinaryPath: binPath,
		Arch:       "amd64",
		VerifyBinaryFn: func(ctx context.Context, path, expectedVersion string) error {
			return errors.New("self-check failed")
		},
	}

	// 1. Bad SHA256
	rep, restart := upd.Update(context.Background(), DesiredAgentUpgrade{
		Version:      "v1.6.1",
		Arch:         "amd64",
		SHA256:       strings.Repeat("0", 64),
		DownloadPath: "/join/agent/binary?arch=amd64",
	})
	if restart || rep.Status != UpgradeStatusFailed || !strings.Contains(rep.Error, "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch failure, got restart=%v rep=%+v", restart, rep)
	}

	// 2. Bad DownloadPath
	rep2, restart2 := upd.Update(context.Background(), DesiredAgentUpgrade{
		Version:      "v1.6.1",
		Arch:         "amd64",
		SHA256:       goodSHA,
		DownloadPath: "/evil/binary",
	})
	if restart2 || rep2.Status != UpgradeStatusFailed || !strings.Contains(rep2.Error, "download_path") {
		t.Fatalf("expected download_path rejection, got restart=%v rep=%+v", restart2, rep2)
	}

	// 3. VerifyBinaryFn fails -> binary untouched and .new removed
	rep3, restart3 := upd.Update(context.Background(), DesiredAgentUpgrade{
		Version:      "v1.6.1",
		Arch:         "amd64",
		SHA256:       goodSHA,
		DownloadPath: "/join/agent/binary?arch=amd64",
	})
	if restart3 || rep3.Status != UpgradeStatusFailed || !strings.Contains(rep3.Error, "self-check failed") {
		t.Fatalf("expected self-check failure, got restart=%v rep=%+v", restart3, rep3)
	}
	gotDisk, _ := os.ReadFile(binPath)
	if string(gotDisk) != string(orig) {
		t.Fatalf("binary modified on failed update: %q", string(gotDisk))
	}
	if _, err := os.Stat(binPath + ".new"); !os.IsNotExist(err) {
		t.Fatalf("expected .new cleaned up after failed self-check")
	}
}

func TestSystemdSelfUpdaterCrossArchReleaseFallback(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "ownlined")
	if err := os.WriteFile(binPath, []byte("old-arm64"), 0o755); err != nil {
		t.Fatal(err)
	}
	newBytes := []byte("new-arm64-v1.6.1")
	sum := sha256.Sum256(newBytes)
	wantSHA := hex.EncodeToString(sum[:])

	relSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.6.1/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  ownlined-linux-arm64\n", wantSHA)
		case "/v1.6.1/ownlined-linux-arm64":
			_, _ = w.Write(newBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer relSrv.Close()

	upd := &SystemdSelfUpdater{
		BinaryPath:     binPath,
		Arch:           "arm64",
		ReleaseBaseURL: relSrv.URL,
		VerifyBinaryFn: func(ctx context.Context, path, expectedVersion string) error { return nil },
	}
	rep, restart := upd.Update(context.Background(), DesiredAgentUpgrade{
		Version:     "v1.6.1",
		Arch:        "arm64",
		ReleaseRepo: DefaultReleaseRepository,
	})
	if !restart || rep.Status != UpgradeStatusApplied || rep.BinarySHA256 != wantSHA {
		t.Fatalf("expected cross-arch release fallback success, got restart=%v rep=%+v", restart, rep)
	}
	gotDisk, _ := os.ReadFile(binPath)
	if string(gotDisk) != string(newBytes) {
		t.Fatalf("arm64 binary mismatch: %q", string(gotDisk))
	}

	// Non-official URL must be rejected when ReleaseBaseURL is empty.
	if isOfficialReleaseURL("https://evil.example.com/v1.6.1/SHA256SUMS.txt", false) {
		t.Fatal("expected non-official host rejected")
	}
	if isOfficialReleaseURL("http://github.com/AdgaiWalker/VPN-OwnLine/releases/download/v1.6.1/SHA256SUMS.txt", false) {
		t.Fatal("expected plaintext http rejected")
	}
	if !isOfficialReleaseURL("https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/v1.6.1/SHA256SUMS.txt", false) {
		t.Fatal("expected official github https accepted")
	}
}

type fakeSelfUpdater struct {
	calls   atomic.Int32
	succeed atomic.Bool
	seenVer string
}

func (f *fakeSelfUpdater) Update(ctx context.Context, desired DesiredAgentUpgrade) (UpgradeReport, bool) {
	f.calls.Add(1)
	f.seenVer = desired.Version
	if f.succeed.Load() {
		return UpgradeReport{
			TargetVersion: desired.Version,
			BinarySHA256:  strings.Repeat("f", 64),
			Status:        UpgradeStatusApplied,
			AttemptedAt:   time.Now().UTC().Format(time.RFC3339),
		}, true
	}
	return UpgradeReport{
		TargetVersion: desired.Version,
		Status:        UpgradeStatusFailed,
		Error:         "transient download error",
		AttemptedAt:   time.Now().UTC().Format(time.RFC3339),
	}, false
}

func TestAgentSelfUpdateCircuitBreakerAndRunExit(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	var targetVer atomic.Value
	targetVer.Store("v1.6.1")

	var gotReq atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req HeartbeatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotReq.Store(req)
		_ = json.NewEncoder(w).Encode(HeartbeatResponse{
			OK:             true,
			AckedSeq:       req.Seq,
			DesiredService: ServiceStateRunning,
			DesiredUpgrade: &DesiredAgentUpgrade{
				Version:      targetVer.Load().(string),
				Arch:         "amd64",
				SHA256:       strings.Repeat("a", 64),
				DownloadPath: "/join/agent/binary?arch=amd64",
			},
		})
	}))
	defer srv.Close()

	fu := &fakeSelfUpdater{}
	ag := &Agent{
		Config: Config{
			MasterURL:            srv.URL,
			Host:                 "198.51.100.20",
			AgentToken:           strings.Repeat("c", 64),
			StatePath:            filepath.Join(dir, "state.json"),
			HeartbeatIntervalSec: 60,
		},
		Version:    "v1.6.0",
		Sampler:    &fakeSampler{},
		Service:    &fakeService{active: true},
		Updater:    fu,
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return now },
	}

	// Attempt 1 fails and records report.
	res1 := ag.TickOnce(context.Background())
	if !res1.OK || res1.RestartRequired || fu.calls.Load() != 1 {
		t.Fatalf("unexpected tick1: %+v calls=%d", res1, fu.calls.Load())
	}
	// Immediate retry within 5m cooldown is skipped.
	_ = ag.TickOnce(context.Background())
	if fu.calls.Load() != 1 {
		t.Fatalf("expected cooldown to skip immediate retry, calls=%d", fu.calls.Load())
	}
	// Last heartbeat must have reported the failed upgrade.
	if req := gotReq.Load().(HeartbeatRequest); req.LastUpgrade == nil || req.LastUpgrade.Status != UpgradeStatusFailed {
		t.Fatalf("expected failed LastUpgrade reported on next heartbeat, got %+v", req.LastUpgrade)
	}

	// Advance past cooldown for attempt 2 and 3.
	now = now.Add(6 * time.Minute)
	_ = ag.TickOnce(context.Background())
	now = now.Add(6 * time.Minute)
	_ = ag.TickOnce(context.Background())
	if fu.calls.Load() != 3 {
		t.Fatalf("expected 3 attempts total, got %d", fu.calls.Load())
	}
	// 4th attempt for same version stays tripped even after cooldown.
	now = now.Add(30 * time.Minute)
	_ = ag.TickOnce(context.Background())
	if fu.calls.Load() != 3 {
		t.Fatalf("expected circuit breaker tripped after 3 failures, got %d", fu.calls.Load())
	}

	// Newer target version resets breaker and Agent.Run exits nil on RestartRequired.
	targetVer.Store("v1.6.2")
	fu.succeed.Store(true)
	if err := ag.Run(context.Background()); err != nil {
		t.Fatalf("expected Agent.Run to exit nil on successful self-update, got %v", err)
	}
	if fu.calls.Load() != 4 || fu.seenVer != "v1.6.2" {
		t.Fatalf("expected v1.6.2 update attempt, calls=%d seen=%q", fu.calls.Load(), fu.seenVer)
	}
	st, err := LoadState(ag.Config.StatePath)
	if err != nil || st.PendingUpgradeReport == nil || st.PendingUpgradeReport.Status != UpgradeStatusApplied {
		t.Fatalf("expected PendingUpgradeReport persisted as applied, err=%v rep=%+v", err, st.PendingUpgradeReport)
	}
}
