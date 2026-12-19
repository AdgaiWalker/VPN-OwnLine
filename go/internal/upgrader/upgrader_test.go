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

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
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

	secret, err := provenance.LoadMasterSecret(td, true)
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(td, "manifest.json")
	signed := provenance.SignProvenance("test", provenance.ComputeConfigSHA256([]byte("{}")), secret, 1700000000, "test")
	raw, err := json.Marshal(signed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restarts := 0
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
		DataDir:         td,
		manifestPath:    manifest,
		Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "version" {
				return []byte("v2.10.2"), nil
			}
			if name == "systemctl" && len(args) > 0 && args[0] == "restart" {
				restarts++
				if restarts == 1 {
					return []byte("boom"), errors.New("restart failed")
				}
			}
			return []byte("ok"), nil
		},
	})
	if err == nil || restarts != 2 {
		t.Fatalf("expected verified restart and rollback, got %d attempts, error %v", restarts, err)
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

func makeMultiTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUpgradeReleaseWebBundleSyncAndRollbackAndRecoveryTimer(t *testing.T) {
	svc, tmr := buildRecoveryUnitText("/opt/web/.ownlined.prev", "/opt/web", "/opt/web-data")
	if !strings.Contains(svc, "ExecStart=/opt/web/.ownlined.prev upgrade --recover --web-dir /opt/web --data-dir /opt/web-data") {
		t.Fatalf("recovery service must execute .ownlined.prev: %s", svc)
	}
	if !strings.Contains(tmr, "OnActiveSec=20s") {
		t.Fatalf("recovery timer missing 20s timeout: %s", tmr)
	}

	newBin := []byte("#!/bin/sh\necho '{\"ok\":true,\"version\":\"v1.0.3\"}'\n")
	binSum := sha256.Sum256(newBin)
	bundle := makeMultiTarGz(t, map[string][]byte{
		"web/index.html":            []byte("<html>v1.0.3</html>"),
		"web/assets/icons/logo.svg": []byte("<svg>v1.0.3</svg>"),
		"deploy/upgrade.sh":         []byte("#!/usr/bin/env bash\nexec /opt/web/ownlined upgrade --prepare latest\n"),
	})
	bundleSum := sha256.Sum256(bundle)
	sumsBody := fmt.Sprintf("%s  ownlined-linux-amd64\n%s  vpn-ownline-v1.0.3.tar.gz\n",
		hex.EncodeToString(binSum[:]), hex.EncodeToString(bundleSum[:]))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.3/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsBody))
		case "/v1.0.3/ownlined-linux-amd64":
			_, _ = w.Write(newBin)
		case "/v1.0.3/vpn-ownline-v1.0.3.tar.gz":
			_, _ = w.Write(bundle)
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
	_ = os.WriteFile(filepath.Join(webDir, "ownlined"), []byte("OLD-BIN"), 0o755)
	_ = os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<html>v1.0.2</html>"), 0o644)

	// Probe fails -> BOTH binary AND index.html must roll back.
	_, err := UpgradeRelease(context.Background(), UpgradeOptions{
		TargetVersion:   "v1.0.3",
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
				return []byte(`{"ok":true,"version":"v1.0.3"}`), nil
			}
			return []byte("ok"), nil
		},
		ProbeFn: func(context.Context, string, string) bool { return false },
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}
	if got, _ := os.ReadFile(filepath.Join(webDir, "index.html")); string(got) != "<html>v1.0.2</html>" {
		t.Fatalf("expected index.html rolled back to v1.0.2, got %q", string(got))
	}

	// Probe succeeds -> BOTH binary AND index.html + assets updated.
	res, err := UpgradeRelease(context.Background(), UpgradeOptions{
		TargetVersion:   "v1.0.3",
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
				return []byte(`{"ok":true,"version":"v1.0.3"}`), nil
			}
			return []byte("ok"), nil
		},
		ProbeFn: func(context.Context, string, string) bool { return true },
	})
	if err != nil || !res.OK {
		t.Fatalf("expected upgrade success, res=%+v err=%v", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(webDir, "index.html")); string(got) != "<html>v1.0.3</html>" {
		t.Fatalf("expected index.html updated to v1.0.3, got %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(webDir, "assets", "icons", "logo.svg")); string(got) != "<svg>v1.0.3</svg>" {
		t.Fatalf("expected assets updated, got %q", string(got))
	}
}

func TestUpgradeReleaseAssetValidationAndPruning(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho '{\"ok\":true,\"version\":\"v2.0.0\"}'\n")
	binSum := sha256.Sum256(newBin)

	brokenBundle := makeMultiTarGz(t, map[string][]byte{
		"web/index.html": []byte(`<html><script type="module" src="/assets/missing-deadbeef.js"></script></html>`),
	})
	brokenSum := sha256.Sum256(brokenBundle)

	goodBundle := makeMultiTarGz(t, map[string][]byte{
		"web/index.html":               []byte(`<html><link rel="stylesheet" href="/assets/tokens-new123.css"><script type="module" src="/assets/vendor-new123.js"></script></html>`),
		"web/assets/tokens-new123.css": []byte(`body{color:#111}`),
		"web/assets/vendor-new123.js":  []byte(`console.log("ok")`),
		"web/assets/icons/logo.svg":    []byte(`<svg>v2</svg>`),
	})
	goodSum := sha256.Sum256(goodBundle)

	useGood := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2.0.0/SHA256SUMS.txt":
			sum := brokenSum
			if useGood {
				sum = goodSum
			}
			_, _ = fmt.Fprintf(w, "%s  ownlined-linux-amd64\n%s  vpn-ownline-v2.0.0.tar.gz\n",
				hex.EncodeToString(binSum[:]), hex.EncodeToString(sum[:]))
		case "/v2.0.0/ownlined-linux-amd64":
			_, _ = w.Write(newBin)
		case "/v2.0.0/vpn-ownline-v2.0.0.tar.gz":
			if useGood {
				_, _ = w.Write(goodBundle)
			} else {
				_, _ = w.Write(brokenBundle)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	td := t.TempDir()
	webDir := filepath.Join(td, "web")
	dataDir := filepath.Join(td, "data")
	_ = os.MkdirAll(filepath.Join(webDir, "assets", "icons"), 0o755)
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.WriteFile(filepath.Join(webDir, "ownlined"), []byte("OLD-BIN"), 0o755)
	_ = os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<html>old</html>"), 0o644)
	_ = os.WriteFile(filepath.Join(webDir, "assets", "vendor-old999.js"), []byte("old-js"), 0o644)
	_ = os.WriteFile(filepath.Join(webDir, "assets", "icons", "keep.svg"), []byte("<svg>keep</svg>"), 0o644)

	opts := UpgradeOptions{
		TargetVersion:   "v2.0.0",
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
				return []byte(`{"ok":true,"version":"v2.0.0"}`), nil
			}
			return []byte("ok"), nil
		},
		ProbeFn: func(context.Context, string, string) bool { return false },
	}

	// 1) Broken bundle referencing missing asset must fail BEFORE touching live binary or webDir.
	if _, err := UpgradeRelease(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "missing asset") {
		t.Fatalf("expected missing asset validation error, got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(webDir, "ownlined")); string(b) != "OLD-BIN" {
		t.Fatalf("broken bundle mutated live binary")
	}

	// 2) Valid bundle with probe failure must roll back AND remove new hashed asset.
	useGood = true
	if _, err := UpgradeRelease(context.Background(), opts); err == nil {
		t.Fatalf("expected rollback error on probe failure")
	}
	if _, err := os.Stat(filepath.Join(webDir, "assets", "vendor-old999.js")); err != nil {
		t.Fatalf("expected old asset restored on rollback: %v", err)
	}
	if _, err := os.Stat(filepath.Join(webDir, "assets", "vendor-new123.js")); !os.IsNotExist(err) {
		t.Fatalf("expected new asset pruned on rollback")
	}

	// 3) Valid bundle with probe success must install new assets, prune old hashed JS, and preserve icons/.
	opts.ProbeFn = func(context.Context, string, string) bool { return true }
	res, err := UpgradeRelease(context.Background(), opts)
	if err != nil || !res.OK {
		t.Fatalf("expected upgrade success, res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(filepath.Join(webDir, "assets", "vendor-old999.js")); !os.IsNotExist(err) {
		t.Fatalf("expected stale hashed asset vendor-old999.js pruned")
	}
	if _, err := os.Stat(filepath.Join(webDir, "assets", "vendor-new123.js")); err != nil {
		t.Fatalf("expected new asset vendor-new123.js present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(webDir, "assets", "icons", "keep.svg")); err != nil {
		t.Fatalf("expected assets/icons/keep.svg preserved: %v", err)
	}
}

func TestLegacyUpgradeWithoutWebTarballAndSelfSync(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho '{\"ok\":true,\"version\":\"v1.2.0\"}'\n")
	binSum := sha256.Sum256(newBin)
	// Minimal 6-asset SHA256SUMS.txt: intentionally omits vpn-ownline-*.tar.gz
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.2.0/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  ownlined-linux-amd64\n", hex.EncodeToString(binSum[:]))
		case "/v1.2.0/ownlined-linux-amd64":
			_, _ = w.Write(newBin)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	td := t.TempDir()
	webDir := filepath.Join(td, "web")
	dataDir := filepath.Join(td, "data")
	_ = os.MkdirAll(filepath.Join(webDir, "assets"), 0o755)
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.WriteFile(filepath.Join(webDir, "ownlined"), []byte("OLD-V110-BIN"), 0o755)
	_ = os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<html>old-v110</html>"), 0o644)
	_ = os.WriteFile(filepath.Join(webDir, "assets", "dashboard-OLD999.js"), []byte("stale"), 0o644)

	opts := UpgradeOptions{
		TargetVersion:   "v1.2.0",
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
				return []byte(`{"ok":true,"version":"v1.2.0","embedded_web":true}`), nil
			}
			return []byte("ok"), nil
		},
		ProbeFn: func(context.Context, string, string) bool { return true },
	}
	res, err := UpgradeRelease(context.Background(), opts)
	if err != nil || !res.OK {
		t.Fatalf("legacy upgrade without web tarball failed: res=%+v err=%v", res, err)
	}

	// Simulate new ownlined starting up and self-syncing embedded web/ from real payload.tar.gz.
	updated, err := SyncEmbeddedWeb(webDir, assets.DeployPayloadTarGz())
	if err != nil || !updated {
		t.Fatalf("SyncEmbeddedWeb first run failed: updated=%v err=%v", updated, err)
	}
	// Ownlined binary must NEVER be touched by web self-sync.
	if b, _ := os.ReadFile(filepath.Join(webDir, "ownlined")); string(b) != string(newBin) {
		t.Fatalf("ownlined binary was altered by SyncEmbeddedWeb")
	}
	// Stale hashed JS must be pruned, and real index.html must be present & valid.
	if _, err := os.Stat(filepath.Join(webDir, "assets", "dashboard-OLD999.js")); !os.IsNotExist(err) {
		t.Fatalf("expected stale dashboard-OLD999.js pruned")
	}
	if err := validateStagedWebAssets(webDir); err != nil {
		t.Fatalf("synced webDir failed asset validation: %v", err)
	}
	// Second startup call must be a fast no-op.
	updated2, err := SyncEmbeddedWeb(webDir, assets.DeployPayloadTarGz())
	if err != nil || updated2 {
		t.Fatalf("expected second SyncEmbeddedWeb to be no-op, got updated=%v err=%v", updated2, err)
	}
}
