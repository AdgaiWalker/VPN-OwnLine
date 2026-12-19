package upgrader

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const maxExpandedBinaryBytes = 300 * 1024 * 1024

// KernelOptions configures transactional sing-box / caddy binary upgrades.
type KernelOptions struct {
	Component       string
	Arch            string
	SingBoxDir      string
	CaddyBin        string
	Caddyfile       string
	DataDir         string
	QuotaPauseFlag  string
	manifestPath    string
	StatusFile      string
	DryRun          bool
	OverrideURL     string // optional for httptest unit tests
	OverrideDigest  string
	OverrideAlg     string
	OverrideVersion string
	OverrideMember  string
	AllowCustomHost bool
	HTTPClient      *http.Client
	Runner          CommandRunner
}

// KernelResult captures the result of a kernel upgrade or dry-run.
type KernelResult struct {
	OK          bool   `json:"ok"`
	DryRun      bool   `json:"dry_run,omitempty"`
	Component   string `json:"component"`
	Version     string `json:"version"`
	Arch        string `json:"arch"`
	QuotaPaused bool   `json:"quota_paused,omitempty"`
	BackupPath  string `json:"backup_path,omitempty"`
}

func extractTarGzMember(archive []byte, memberName string) ([]byte, error) {
	want := path.Clean(strings.TrimPrefix(memberName, "./"))
	if strings.HasPrefix(want, "/") || strings.HasPrefix(want, "..") || want == "." {
		return nil, errors.New("unsafe archive member path")
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open gzip archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar header: %w", err)
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") {
			return nil, errors.New("unsafe tarball member")
		}
		if clean == want {
			if hdr.Typeflag != tar.TypeReg {
				return nil, errors.New("target binary member is not a regular file")
			}
			raw, err := io.ReadAll(io.LimitReader(tr, maxExpandedBinaryBytes+1))
			if err != nil {
				return nil, err
			}
			if len(raw) == 0 || int64(len(raw)) > maxExpandedBinaryBytes {
				return nil, errors.New("extracted binary size out of bounds")
			}
			return raw, nil
		}
	}
	return nil, fmt.Errorf("archive missing expected member: %s", memberName)
}

// UpgradeKernel downloads, hash-verifies, offline-validates, and atomically swaps sing-box or caddy.
func UpgradeKernel(ctx context.Context, opts KernelOptions) (KernelResult, error) {
	comp := strings.ToLower(strings.TrimSpace(opts.Component))
	if comp != "sing-box" && comp != "caddy" {
		return KernelResult{}, fmt.Errorf("unsupported component: %s", opts.Component)
	}
	arch := strings.ToLower(strings.TrimSpace(opts.Arch))
	if arch == "" {
		arch = runtime.GOARCH
	}
	if opts.SingBoxDir == "" {
		opts.SingBoxDir = "/opt/sing-box"
	}
	if opts.CaddyBin == "" {
		opts.CaddyBin = "/usr/local/bin/caddy"
	}
	if opts.Caddyfile == "" {
		opts.Caddyfile = "/etc/caddy/Caddyfile"
	}
	if opts.DataDir == "" {
		opts.DataDir = "/opt/web-data"
	}
	if opts.QuotaPauseFlag == "" {
		opts.QuotaPauseFlag = "/var/lib/ownline/quota-paused"
	}
	if opts.Runner == nil {
		opts.Runner = defaultRunner
	}

	version := opts.OverrideVersion
	dlURL := opts.OverrideURL
	expectedDigest := opts.OverrideDigest
	alg := opts.OverrideAlg
	member := opts.OverrideMember
	serviceName := comp

	if dlURL == "" {
		deps, err := contracts.LoadDependencies()
		if err != nil {
			return KernelResult{}, err
		}
		spec, ok := deps.Components[comp]
		if !ok {
			return KernelResult{}, fmt.Errorf("component %s missing from dependencies.json", comp)
		}
		version = spec.Version
		expectedDigest = spec.Checksums[arch]
		alg = spec.HashAlgorithm
		dlURL = strings.ReplaceAll(strings.ReplaceAll(spec.URLTemplate, "{version}", version), "{arch}", arch)
		member = strings.ReplaceAll(strings.ReplaceAll(spec.ArchiveMemberTemplate, "{version}", version), "{arch}", arch)
		if spec.ServiceName != "" {
			serviceName = spec.ServiceName
		}
	}

	writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": true, "status": "running", "component": comp, "version": version})

	archiveBytes, err := sshkit.OfficialDownload(ctx, dlURL, expectedDigest, alg, sshkit.DownloadOptions{
		Client:          opts.HTTPClient,
		AllowCustomHost: opts.AllowCustomHost,
		MaxAttempts:     3,
	})
	if err != nil {
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
		return KernelResult{}, fmt.Errorf("download %s: %w", comp, err)
	}

	binBytes, err := extractTarGzMember(archiveBytes, member)
	if err != nil {
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
		return KernelResult{}, err
	}

	var livePath, nextPath, prevPath string
	if comp == "sing-box" {
		livePath = filepath.Join(opts.SingBoxDir, "sing-box")
		nextPath = filepath.Join(opts.SingBoxDir, ".sing-box.next")
		prevPath = filepath.Join(opts.SingBoxDir, ".sing-box.prev")
	} else {
		livePath = opts.CaddyBin
		nextPath = filepath.Join(filepath.Dir(livePath), ".caddy.next")
		prevPath = filepath.Join(filepath.Dir(livePath), ".caddy.prev")
	}

	if err := os.MkdirAll(filepath.Dir(livePath), 0o755); err != nil {
		return KernelResult{}, err
	}
	if err := store.AtomicWriteFile(nextPath, binBytes, 0o755); err != nil {
		return KernelResult{}, err
	}
	if comp == "sing-box" && os.Geteuid() == 0 {
		if grp, gerr := user.LookupGroup("sing-box"); gerr == nil {
			if gid, perr := strconv.Atoi(grp.Gid); perr == nil {
				_ = os.Chown(nextPath, 0, gid)
			}
		}
	}
	defer os.Remove(nextPath)

	// Offline validation of candidate binary + live config before any swap.
	verOut, err := opts.Runner(ctx, nextPath, "version")
	if err != nil || !strings.Contains(string(verOut), version) {
		err = fmt.Errorf("%s candidate version check failed: %s", comp, strings.TrimSpace(string(verOut)))
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
		return KernelResult{}, err
	}
	if comp == "sing-box" {
		cfg := filepath.Join(opts.SingBoxDir, "config.json")
		if _, statErr := os.Stat(cfg); statErr == nil {
			if out, cerr := opts.Runner(ctx, nextPath, "check", "-c", cfg); cerr != nil {
				err = fmt.Errorf("sing-box config check failed: %s", strings.TrimSpace(string(out)))
				writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
				return KernelResult{}, err
			}
		}
	} else {
		if _, statErr := os.Stat(opts.Caddyfile); statErr == nil {
			if out, cerr := opts.Runner(ctx, nextPath, "validate", "--config", opts.Caddyfile, "--adapter", "caddyfile"); cerr != nil {
				err = fmt.Errorf("caddy config validate failed: %s", strings.TrimSpace(string(out)))
				writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
				return KernelResult{}, err
			}
		}
	}

	if opts.DryRun {
		res := KernelResult{OK: true, DryRun: true, Component: comp, Version: version, Arch: arch}
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": true, "status": "succeeded", "dry_run": true, "component": comp, "version": version})
		return res, nil
	}

	manifest := opts.manifestPath
	if manifest == "" {
		manifest = provenance.ProvenancePathLinux
	}
	config := ""
	if comp == "sing-box" {
		config = filepath.Join(opts.SingBoxDir, "config.json")
	}
	authorize := func() error { return provenance.VerifyLocal(opts.DataDir, manifest, config) }
	if err := authorize(); err != nil {
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
		return KernelResult{}, fmt.Errorf("provenance authorization failed: %w", err)
	}
	restart := func() ([]byte, error) {
		if err := authorize(); err != nil {
			return []byte("provenance check failed"), err
		}
		return opts.Runner(ctx, "systemctl", "restart", serviceName)
	}

	hadPrev := false
	if existing, rerr := os.ReadFile(livePath); rerr == nil && len(existing) > 0 {
		if err := store.AtomicWriteFile(prevPath, existing, 0o755); err != nil {
			return KernelResult{}, err
		}
		hadPrev = true
	}

	if err := os.Rename(nextPath, livePath); err != nil {
		return KernelResult{}, err
	}

	quotaPaused := false
	if comp == "sing-box" {
		if _, err := os.Stat(opts.QuotaPauseFlag); err == nil {
			quotaPaused = true
		}
	}

	if !quotaPaused {
		if out, rerr := restart(); rerr != nil {
			if hadPrev {
				_ = os.Rename(prevPath, livePath)
				_, _ = restart()
			}
			err = fmt.Errorf("kernel upgrade failed; previous %s restored: %s", comp, strings.TrimSpace(string(out)))
			writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
			return KernelResult{}, err
		}
		if out, aerr := opts.Runner(ctx, "systemctl", "is-active", "--quiet", serviceName); aerr != nil {
			if hadPrev {
				_ = os.Rename(prevPath, livePath)
				_, _ = restart()
			}
			err = fmt.Errorf("service %s not active after upgrade; previous binary restored: %s", serviceName, strings.TrimSpace(string(out)))
			writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "component": comp, "error": err.Error()})
			return KernelResult{}, err
		}
	}

	backupPath := ""
	if hadPrev {
		backupPath = prevPath
	}
	res := KernelResult{OK: true, Component: comp, Version: version, Arch: arch, QuotaPaused: quotaPaused, BackupPath: backupPath}
	writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": true, "status": "succeeded", "component": comp, "version": version, "quota_paused": quotaPaused})
	return res, nil
}
