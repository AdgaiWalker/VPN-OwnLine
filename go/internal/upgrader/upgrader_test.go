package upgrader

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
)

func makeTarGz(t *testing.T, member string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: member, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIsOfficialURLAllowlist(t *testing.T) {
	if !IsOfficialURL("https://objects.githubusercontent.com/a/b", false) {
		t.Fatal("expected objects.githubusercontent.com to be allowed")
	}
	if !IsOfficialURL("https://release-assets.githubusercontent.com/x", false) {
		t.Fatal("expected release-assets.githubusercontent.com to be allowed")
	}
	if IsOfficialURL("http://github.com/a/b", false) {
		t.Fatal("expected plain http to be rejected")
	}
	if IsOfficialURL("https://evil.example.com/a/b", false) {
		t.Fatal("expected third-party host to be rejected")
	}
}

func TestUpgradeReleaseSuccessAndProbeFailureRollback(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho '{\"ok\":true,\"version\":\"v1.0.1\"}'\n")
	sum := sha256.Sum256(newBin)
	hexSum := hex.EncodeToString(sum[:])
	sumsBody := fmt.Sprintf("%s  ownlined-linux-amd64\n", hexSum)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.1/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsBody))
		case "/v1.0.1/ownlined-linux-amd64":
			_, _ = w.Write(newBin)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	td := t.TempDir()
	webDir := filepath.Join(td, "web")
	dataDir := filepath.Join(td, "data")
	_ = os.MkdirAll(webDir, 0o755)
	_ = os.MkdirAll(dataDir, 0o700)
	liveBin := filepath.Join(webDir, "ownlined")
	_ = os.WriteFile(liveBin, []byte("OLD-BIN"), 0o755)

	// Case 1: probe fails -> must roll back to OLD-BIN automatically.
	res, err := UpgradeRelease(context.Background(), UpgradeOptions{
		TargetVersion:   "v1.0.1",
		WebDir:          webDir,
		DataDir:         dataDir,
		Arch:            "amd64",
		JournalPath:     filepath.Join(td, "journal.json"),
		StatusFile:      filepath.Join(td, "status.json"),
		BaseDownloadURL: srv.URL,
		AllowCustomHost: true,
		SkipRecoveryArm: true,
		Authorize:       func(context.Context) error { return nil },
		Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "--self-check" {
				return []byte(`{"ok":true,"version":"v1.0.1"}`), nil
			}
			return []byte("ok"), nil
		},
		ProbeFn: func(context.Context, string, string) bool { return false },
	})
	if err == nil || !res.Recovered {
		t.Fatalf("expected rollback on probe failure, res=%+v err=%v", res, err)
	}
	got, _ := os.ReadFile(liveBin)
	if string(got) != "OLD-BIN" {
		t.Fatalf("expected OLD-BIN restored, got %q", string(got))
	}

	// Case 2: probe succeeds -> liveBin replaced with newBin.
	res2, err2 := UpgradeRelease(context.Background(), UpgradeOptions{
		TargetVersion:   "v1.0.1",
		WebDir:          webDir,
		DataDir:         dataDir,
		Arch:            "amd64",
		JournalPath:     filepath.Join(td, "journal.json"),
		StatusFile:      filepath.Join(td, "status.json"),
		BaseDownloadURL: srv.URL,
		AllowCustomHost: true,
		SkipRecoveryArm: true,
		Authorize:       func(context.Context) error { return nil },
		Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "--self-check" {
				return []byte(`{"ok":true,"version":"v1.0.1"}`), nil
			}
			return []byte("ok"), nil
		},
		ProbeFn: func(context.Context, string, string) bool { return true },
	})
	if err2 != nil || !res2.OK || res2.Recovered {
		t.Fatalf("expected clean upgrade success, res=%+v err=%v", res2, err2)
	}
	got2, _ := os.ReadFile(liveBin)
	if !bytes.Equal(got2, newBin) {
		t.Fatalf("expected new binary installed")
	}
}

func TestUpgradeKernelDryRunQuotaAndRollback(t *testing.T) {
	archive := makeTarGz(t, "caddy", []byte("NEW-CADDY"))
	h512 := sha512.Sum512(archive)
	hex512 := hex.EncodeToString(h512[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	td := t.TempDir()
	caddyBin := filepath.Join(td, "caddy")
	caddyfile := filepath.Join(td, "Caddyfile")
	_ = os.WriteFile(caddyBin, []byte("OLD-CADDY"), 0o755)
	_ = os.WriteFile(caddyfile, []byte(":8443 {}\n"), 0o640)

	// Dry-run must leave OLD-CADDY untouched.
	res, err := UpgradeKernel(context.Background(), KernelOptions{
		Component:       "caddy",
		Arch:            "amd64",
		CaddyBin:        caddyBin,
		Caddyfile:       caddyfile,
		DryRun:          true,
		OverrideURL:     srv.URL + "/caddy.tar.gz",
		OverrideDigest:  hex512,
		OverrideAlg:     "sha512",
		OverrideVersion: "2.10.2",
		OverrideMember:  "caddy",
		AllowCustomHost: true,
		Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "version" {
				return []byte("v2.10.2"), nil
			}
			return []byte("Valid"), nil
		},
	})
	if err != nil || !res.DryRun {
		t.Fatalf("dry-run failed: res=%+v err=%v", res, err)
	}
	if b, _ := os.ReadFile(caddyBin); string(b) != "OLD-CADDY" {
		t.Fatalf("dry-run mutated live binary: %q", string(b))
	}

	// Restart failure must restore OLD-CADDY.
	_, err = UpgradeKernel(context.Background(), KernelOptions{
		Component:       "caddy",
		Arch:            "amd64",
		CaddyBin:        caddyBin,
		Caddyfile:       caddyfile,
		OverrideURL:     srv.URL + "/caddy.tar.gz",
		OverrideDigest:  hex512,
		OverrideAlg:     "sha512",
		OverrideVersion: "2.10.2",
		OverrideMember:  "caddy",
		AllowCustomHost: true,
		Authorize:       func(context.Context) error { return nil },
		Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "version" {
				return []byte("v2.10.2"), nil
			}
			if name == "systemctl" && len(args) > 0 && args[0] == "restart" {
				return []byte("boom"), errors.New("restart failed")
			}
			return []byte("ok"), nil
		},
	})
	if err == nil {
		t.Fatal("expected error on restart failure")
	}
	if b, _ := os.ReadFile(caddyBin); string(b) != "OLD-CADDY" {
		t.Fatalf("expected OLD-CADDY restored after restart failure, got %q", string(b))
	}
}

func TestUninstallRequiresProvenanceAndSupportsDryRun(t *testing.T) {
	td := t.TempDir()
	dataDir := filepath.Join(td, "opt", "web-data")
	sbDir := filepath.Join(td, "opt", "sing-box")
	etcSB := filepath.Join(td, "etc", "sing-box")
	unitDir := filepath.Join(td, "etc", "systemd", "system")
	for _, d := range []string{dataDir, sbDir, etcSB, unitDir, filepath.Join(td, "run")} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(dataDir, "nodes.json"), []byte(`[{"name":"local","host":"198.51.100.1","local":true,"source":"builtin","provenance_id":"198.51.100.1"}]`), 0o600)
	sec, err := provenance.LoadMasterSecret(dataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	cfgBytes := []byte(`{"log":{"level":"warn"}}`)
	_ = os.WriteFile(filepath.Join(sbDir, "config.json"), cfgBytes, 0o640)
	man := provenance.SignProvenance("198.51.100.1", provenance.ComputeConfigSHA256(cfgBytes), sec, 1700000000, "m1")
	manBytes, _ := json.Marshal(man)
	_ = os.WriteFile(filepath.Join(etcSB, ".evergreen-provenance.json"), manBytes, 0o600)
	for _, u := range []string{"admin.service", "caddy.service", "sing-box.service"} {
		_ = os.WriteFile(filepath.Join(unitDir, u), []byte("[Service]\nExecStart=/bin/true\n"), 0o644)
	}

	res, err := Uninstall(context.Background(), UninstallOptions{Root: td, DryRun: true})
	if err != nil || !res.DryRun || len(res.Services) != 3 {
		t.Fatalf("dry-run uninstall failed: res=%+v err=%v", res, err)
	}

	// Tamper config -> provenance check must reject uninstall.
	_ = os.WriteFile(filepath.Join(sbDir, "config.json"), []byte(`{"tampered":true}`), 0o640)
	if _, err := Uninstall(context.Background(), UninstallOptions{Root: td, DryRun: true}); err == nil || !strings.Contains(err.Error(), "provenance") {
		t.Fatalf("expected provenance error on tampered config, got %v", err)
	}
}
