package upgrader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPBT_P18_UpgradeAndRecoverFaultInjection(t *testing.T) {
	rng := rand.New(rand.NewSource(2026122918))
	newBin := []byte("#!/bin/sh\necho '{\"ok\":true,\"version\":\"v1.9.0\"}'\n")
	binSum := sha256.Sum256(newBin)
	bundle := makeMultiTarGz(t, map[string][]byte{
		"web/index.html": []byte("<html>v1.9.0</html>"),
	})
	bundleSum := sha256.Sum256(bundle)
	sumsWithBundle := fmt.Sprintf("%s  ownlined-linux-amd64\n%s  vpn-ownline-v1.9.0.tar.gz\n",
		hex.EncodeToString(binSum[:]), hex.EncodeToString(bundleSum[:]))
	sumsBinOnly := fmt.Sprintf("%s  ownlined-linux-amd64\n", hex.EncodeToString(binSum[:]))

	useBundle := false
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		withB := useBundle
		mu.Unlock()
		switch r.URL.Path {
		case "/v1.9.0/SHA256SUMS.txt":
			if withB {
				_, _ = w.Write([]byte(sumsWithBundle))
			} else {
				_, _ = w.Write([]byte(sumsBinOnly))
			}
		case "/v1.9.0/ownlined-linux-amd64":
			_, _ = w.Write(newBin)
		case "/v1.9.0/vpn-ownline-v1.9.0.tar.gz":
			_, _ = w.Write(bundle)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Randomized state matrix across (hadPrev, hasWebStage, hasOldStamp, probeOK).
	for iter := 0; iter < 16; iter++ {
		hadPrev := rng.Intn(2) == 0 || true // always provide previous binary when checking rollback symmetry
		hasWebStage := rng.Intn(2) == 0
		hasOldStamp := rng.Intn(2) == 0
		probeOK := rng.Intn(2) == 0
		mu.Lock()
		useBundle = hasWebStage
		mu.Unlock()

		td := t.TempDir()
		webDir := filepath.Join(td, "web")
		dataDir := filepath.Join(td, "data")
		_ = os.MkdirAll(webDir, 0o755)
		_ = os.MkdirAll(dataDir, 0o700)
		liveBin := filepath.Join(webDir, "ownlined")
		stampPath := filepath.Join(webDir, ".release.json")
		indexPath := filepath.Join(webDir, "index.html")
		journalPath := filepath.Join(td, "journal.json")

		oldStamp := `{"version":"v1.5.8","release_id":"old-rel"}`
		if hadPrev {
			_ = os.WriteFile(liveBin, []byte("OLD-V158"), 0o755)
		}
		if hasWebStage {
			_ = os.WriteFile(indexPath, []byte("<html>v1.5.8</html>"), 0o644)
		}
		if hasOldStamp {
			_ = os.WriteFile(stampPath, []byte(oldStamp), 0o644)
		}

		opts := UpgradeOptions{
			TargetVersion:   "v1.9.0",
			WebDir:          webDir,
			DataDir:         dataDir,
			Arch:            "amd64",
			JournalPath:     journalPath,
			StatusFile:      filepath.Join(td, "status.json"),
			BaseDownloadURL: srv.URL,
			AllowCustomHost: true,
			SkipRecoveryArm: true,
			Authorize:       func(context.Context) error { return nil },
			Runner: func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "--self-check" {
					return []byte(`{"ok":true,"version":"v1.9.0"}`), nil
				}
				return []byte("ok"), nil
			},
			ProbeFn: func(context.Context, string, string) bool { return probeOK },
		}

		res, err := UpgradeRelease(context.Background(), opts)
		if probeOK {
			if err != nil || !res.OK {
				t.Fatalf("iter %d: expected success, got res=%+v err=%v", iter, res, err)
			}
			if got, _ := os.ReadFile(liveBin); string(got) != string(newBin) {
				t.Fatalf("iter %d: live binary mismatch after success", iter)
			}
			if hasWebStage {
				if got, _ := os.ReadFile(indexPath); string(got) != "<html>v1.9.0</html>" {
					t.Fatalf("iter %d: web index mismatch after success: %q", iter, string(got))
				}
			}
		} else {
			if err == nil || !res.Recovered {
				t.Fatalf("iter %d: expected rollback, got res=%+v err=%v", iter, res, err)
			}
			if got, _ := os.ReadFile(liveBin); string(got) != "OLD-V158" {
				t.Fatalf("iter %d: binary not rolled back: %q", iter, string(got))
			}
			if hasWebStage {
				if got, _ := os.ReadFile(indexPath); string(got) != "<html>v1.5.8</html>" {
					t.Fatalf("iter %d: web index not rolled back: %q", iter, string(got))
				}
			}
			if hasOldStamp {
				if got, _ := os.ReadFile(stampPath); string(got) != oldStamp {
					t.Fatalf("iter %d: .release.json not restored: %q", iter, string(got))
				}
			} else if _, statErr := os.Stat(stampPath); !os.IsNotExist(statErr) {
				t.Fatalf("iter %d: .release.json should be removed when no old stamp existed", iter)
			}
		}
		if _, statErr := os.Stat(journalPath); !os.IsNotExist(statErr) {
			t.Fatalf("iter %d: journal must be removed after completion/rollback", iter)
		}
	}

	t.Run("RenameFailureDisarmsTimerAndRemovesJournal", func(t *testing.T) {
		mu.Lock()
		useBundle = false
		mu.Unlock()
		td := t.TempDir()
		webDir := filepath.Join(td, "web")
		dataDir := filepath.Join(td, "data")
		_ = os.MkdirAll(webDir, 0o755)
		_ = os.MkdirAll(dataDir, 0o700)
		// Make liveBin a non-empty directory so os.Rename(file, dir) reliably fails.
		liveBin := filepath.Join(webDir, "ownlined")
		_ = os.MkdirAll(filepath.Join(liveBin, "blocker"), 0o755)
		journalPath := filepath.Join(td, "journal.json")

		var stoppedTimer bool
		opts := UpgradeOptions{
			TargetVersion:   "v1.9.0",
			WebDir:          webDir,
			DataDir:         dataDir,
			Arch:            "amd64",
			JournalPath:     journalPath,
			StatusFile:      filepath.Join(td, "status.json"),
			BaseDownloadURL: srv.URL,
			AllowCustomHost: true,
			Authorize:       func(context.Context) error { return nil },
			Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "--self-check" {
					return []byte(`{"ok":true,"version":"v1.9.0"}`), nil
				}
				if name == "systemctl" && len(args) >= 2 && args[0] == "stop" && strings.Contains(args[1], "ownline-upgrade-recovery.timer") {
					stoppedTimer = true
				}
				return []byte("ok"), nil
			},
			ProbeFn: func(context.Context, string, string) bool { return true },
		}

		if _, err := UpgradeRelease(context.Background(), opts); err == nil {
			t.Fatal("expected rename failure error")
		}
		if !stoppedTimer {
			t.Fatal("expected disarmRecoveryTimer to stop ownline-upgrade-recovery.timer on rename failure")
		}
		if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
			t.Fatal("journal must be removed on rename failure")
		}
	})

	t.Run("ConcurrentUpgradeAndRecoverSerializeOnJournalLock", func(t *testing.T) {
		mu.Lock()
		useBundle = true
		mu.Unlock()
		td := t.TempDir()
		webDir := filepath.Join(td, "web")
		dataDir := filepath.Join(td, "data")
		_ = os.MkdirAll(webDir, 0o755)
		_ = os.MkdirAll(dataDir, 0o700)
		liveBin := filepath.Join(webDir, "ownlined")
		stampPath := filepath.Join(webDir, ".release.json")
		indexPath := filepath.Join(webDir, "index.html")
		journalPath := filepath.Join(td, "journal.json")

		oldStamp := `{"version":"v1.5.8","release_id":"old-rel"}`
		_ = os.WriteFile(liveBin, []byte("OLD-V158"), 0o755)
		_ = os.WriteFile(indexPath, []byte("<html>v1.5.8</html>"), 0o644)
		_ = os.WriteFile(stampPath, []byte(oldStamp), 0o644)

		opts := UpgradeOptions{
			TargetVersion:   "v1.9.0",
			WebDir:          webDir,
			DataDir:         dataDir,
			Arch:            "amd64",
			JournalPath:     journalPath,
			StatusFile:      filepath.Join(td, "status.json"),
			BaseDownloadURL: srv.URL,
			AllowCustomHost: true,
			SkipRecoveryArm: true,
			Authorize:       func(context.Context) error { return nil },
			Runner: func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "--self-check" {
					return []byte(`{"ok":true,"version":"v1.9.0"}`), nil
				}
				return []byte("ok"), nil
			},
			ProbeFn: func(context.Context, string, string) bool { return false },
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = UpgradeRelease(context.Background(), opts)
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				_, _ = RecoverRelease(context.Background(), opts)
			}
		}()
		wg.Wait()

		gotBin, _ := os.ReadFile(liveBin)
		gotIdx, _ := os.ReadFile(indexPath)
		gotStamp, _ := os.ReadFile(stampPath)
		var st map[string]any
		_ = json.Unmarshal(gotStamp, &st)
		if string(gotBin) != "OLD-V158" || string(gotIdx) != "<html>v1.5.8</html>" || st["version"] != "v1.5.8" {
			t.Fatalf("inconsistent converged state: bin=%q idx=%q stamp=%q", string(gotBin), string(gotIdx), string(gotStamp))
		}
		if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
			t.Fatal("journal must be removed after concurrent upgrade/recover")
		}
	})
}
