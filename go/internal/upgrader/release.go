package upgrader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const DefaultRepository = "AdgaiWalker/VPN-OwnLine"

var officialHosts = map[string]bool{
	"github.com":                           true,
	"api.github.com":                       true,
	"codeload.github.com":                  true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
}

var (
	validRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)
	shaLineRe  = regexp.MustCompile(`^\s*([0-9a-fA-F]{64})\s+\*?(\S+)\s*$`)
)

// CommandRunner executes an external command and returns combined output + error.
type CommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

func defaultRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// IsOfficialURL verifies HTTPS + port 443 + no credentials + official GitHub host allowlist.
func IsOfficialURL(raw string, allowCustom bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	if allowCustom {
		return u.Scheme == "http" || u.Scheme == "https"
	}
	if u.Scheme != "https" {
		return false
	}
	if u.Port() != "" && u.Port() != "443" {
		return false
	}
	return officialHosts[strings.ToLower(u.Hostname())]
}

// ParseSHA256Sums parses a SHA256SUMS.txt file into filename -> lowercase hex digest.
func ParseSHA256Sums(text string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		m := shaLineRe.FindStringSubmatch(line)
		if len(m) == 3 {
			name := strings.TrimPrefix(m[2], "./")
			out[name] = strings.ToLower(m[1])
		}
	}
	return out
}

func fetchOfficialText(ctx context.Context, rawURL string, maxBytes int64, cli *http.Client, allowCustom bool) (string, error) {
	if !IsOfficialURL(rawURL, allowCustom) {
		return "", errors.New("URL outside official HTTPS hosts")
	}
	if cli == nil {
		cli = &http.Client{Timeout: 30 * time.Second}
	}
	c := *cli
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if !IsOfficialURL(req.URL.String(), allowCustom) {
			return errors.New("redirect outside official HTTPS hosts")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "OwnLine-Updater")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if !IsOfficialURL(resp.Request.URL.String(), allowCustom) {
		return "", errors.New("final URL outside official HTTPS hosts")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
	}
	if maxBytes <= 0 {
		maxBytes = 262144
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > maxBytes {
		return "", errors.New("response exceeds size limit")
	}
	return string(raw), nil
}

// UpgradeOptions configures transactional ownlined binary upgrades.
type UpgradeOptions struct {
	TargetVersion   string
	Repository      string
	WebDir          string
	DataDir         string
	Arch            string
	StatusFile      string
	JournalPath     string
	BaseDownloadURL string // optional override for httptest unit tests
	AllowCustomHost bool
	HTTPClient      *http.Client
	Runner          CommandRunner
	Authorize       func(ctx context.Context) error
	ProbeFn         func(ctx context.Context, expectedVersion, expectedReleaseID string) bool
	SkipRecoveryArm bool
}

// UpgradeResult captures the outcome of an ownlined upgrade.
type UpgradeResult struct {
	OK        bool   `json:"ok"`
	Status    string `json:"status"`
	Version   string `json:"version"`
	ReleaseID string `json:"release_id"`
	Recovered bool   `json:"recovered"`
	Asset     string `json:"asset"`
}

func (o *UpgradeOptions) defaults() {
	if o.Repository == "" {
		o.Repository = DefaultRepository
	}
	if o.WebDir == "" {
		o.WebDir = "/opt/web"
	}
	if o.DataDir == "" {
		o.DataDir = "/opt/web-data"
	}
	if o.Arch == "" {
		o.Arch = runtime.GOARCH
	}
	if o.JournalPath == "" {
		o.JournalPath = "/opt/.web-upgrade-journal.json"
	}
	if o.Runner == nil {
		o.Runner = defaultRunner
	}
}

func writeUpgradeStatus(path string, payload map[string]any) {
	if strings.TrimSpace(path) == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = store.DumpJSON(path, payload)
}

func resolveLatestTag(ctx context.Context, opts UpgradeOptions) (string, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", opts.Repository)
	if opts.BaseDownloadURL != "" {
		apiURL = strings.TrimRight(opts.BaseDownloadURL, "/") + "/latest.json"
	}
	txt, err := fetchOfficialText(ctx, apiURL, 262144, opts.HTTPClient, opts.AllowCustomHost)
	if err != nil {
		return "", err
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal([]byte(txt), &payload); err != nil {
		return "", err
	}
	tag := strings.TrimSpace(payload.TagName)
	if tag == "" || !validRefRe.MatchString(tag) {
		return "", errors.New("invalid release tag from latest API")
	}
	return tag, nil
}

func defaultProbeRuntime(ctx context.Context, expectedVersion, expectedReleaseID string) bool {
	cli := &http.Client{Timeout: 3 * time.Second}
	for attempt := 0; attempt < 5; attempt++ {
		for _, port := range []int{8099, 8000} {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/system/version", port), nil)
			if err != nil {
				continue
			}
			resp, err := cli.Do(req)
			if err != nil {
				continue
			}
			var info struct {
				OK        bool   `json:"ok"`
				Version   string `json:"version"`
				ReleaseID string `json:"release_id"`
			}
			_ = json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&info)
			_ = resp.Body.Close()
			if info.OK && info.Version == expectedVersion && (expectedReleaseID == "" || info.ReleaseID == expectedReleaseID) {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(1 * time.Second):
		}
	}
	return false
}

func armRecoveryTimer(ctx context.Context, runner CommandRunner, ownlinedPath string) {
	svc := fmt.Sprintf("[Unit]\nDescription=OwnLine Upgrade Recovery\n[Service]\nType=oneshot\nExecStart=%s upgrade --recover\n", ownlinedPath)
	tmr := "[Unit]\nDescription=OwnLine 20s Upgrade Recovery Timer\n[Timer]\nOnActiveSec=20s\nAccuracySec=1s\nUnit=ownline-upgrade-recovery.service\n"
	_ = store.AtomicWriteFile("/etc/systemd/system/ownline-upgrade-recovery.service", []byte(svc), 0o644)
	_ = store.AtomicWriteFile("/etc/systemd/system/ownline-upgrade-recovery.timer", []byte(tmr), 0o644)
	_, _ = runner(ctx, "systemctl", "daemon-reload")
	_, _ = runner(ctx, "systemctl", "start", "ownline-upgrade-recovery.timer")
}

func disarmRecoveryTimer(ctx context.Context, runner CommandRunner) {
	_, _ = runner(ctx, "systemctl", "stop", "ownline-upgrade-recovery.timer")
	_ = os.Remove("/etc/systemd/system/ownline-upgrade-recovery.timer")
	_ = os.Remove("/etc/systemd/system/ownline-upgrade-recovery.service")
	_, _ = runner(ctx, "systemctl", "daemon-reload")
}

// UpgradeRelease performs a verified, transactional ownlined upgrade with self-check and automatic rollback.
func UpgradeRelease(ctx context.Context, opts UpgradeOptions) (UpgradeResult, error) {
	opts.defaults()
	target := strings.TrimSpace(opts.TargetVersion)
	if target == "" || target == "latest" {
		resolved, err := resolveLatestTag(ctx, opts)
		if err != nil {
			return UpgradeResult{}, fmt.Errorf("resolve latest release: %w", err)
		}
		target = resolved
	}
	if !validRefRe.MatchString(target) || strings.Contains(target, "..") {
		return UpgradeResult{}, errors.New("invalid target version")
	}

	writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": true, "status": "running", "target_version": target})

	assetName := fmt.Sprintf("ownlined-linux-%s", opts.Arch)
	sumsURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/SHA256SUMS.txt", opts.Repository, target)
	assetURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", opts.Repository, target, assetName)
	if opts.BaseDownloadURL != "" {
		base := strings.TrimRight(opts.BaseDownloadURL, "/")
		sumsURL = fmt.Sprintf("%s/%s/SHA256SUMS.txt", base, target)
		assetURL = fmt.Sprintf("%s/%s/%s", base, target, assetName)
	}

	sumsText, err := fetchOfficialText(ctx, sumsURL, 262144, opts.HTTPClient, opts.AllowCustomHost)
	if err != nil {
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
		return UpgradeResult{}, fmt.Errorf("fetch SHA256SUMS.txt: %w", err)
	}
	sums := ParseSHA256Sums(sumsText)
	expectedSHA := sums[assetName]
	if expectedSHA == "" {
		err = fmt.Errorf("SHA256SUMS.txt missing asset %s", assetName)
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
		return UpgradeResult{}, err
	}

	binBytes, err := sshkit.OfficialDownload(ctx, assetURL, expectedSHA, "sha256", sshkit.DownloadOptions{
		Client:          opts.HTTPClient,
		AllowCustomHost: opts.AllowCustomHost,
		MaxAttempts:     3,
		BaseBackoff:     200 * time.Millisecond,
	})
	if err != nil {
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
		return UpgradeResult{}, fmt.Errorf("download %s: %w", assetName, err)
	}

	if err := os.MkdirAll(opts.WebDir, 0o755); err != nil {
		return UpgradeResult{}, err
	}
	liveBin := filepath.Join(opts.WebDir, "ownlined")
	nextBin := filepath.Join(opts.WebDir, ".ownlined.next")
	prevBin := filepath.Join(opts.WebDir, ".ownlined.prev")

	if err := store.AtomicWriteFile(nextBin, binBytes, 0o755); err != nil {
		return UpgradeResult{}, err
	}
	defer os.Remove(nextBin)

	// Mandatory --self-check BEFORE touching live binary.
	out, err := opts.Runner(ctx, nextBin, "--self-check")
	if err != nil {
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": "self-check failed"})
		return UpgradeResult{}, fmt.Errorf("ownlined --self-check failed: %s", strings.TrimSpace(string(out)))
	}
	var checkInfo struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &checkInfo); err != nil || !checkInfo.OK || checkInfo.Version != target {
		err = fmt.Errorf("ownlined --self-check mismatch: ok=%v version=%q expected=%q", checkInfo.OK, checkInfo.Version, target)
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
		return UpgradeResult{}, err
	}

	// Verify provenance ownership before restarting services.
	if opts.Authorize != nil {
		if err := opts.Authorize(ctx); err != nil {
			writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
			return UpgradeResult{}, err
		}
	} else {
		if _, err := provenance.LoadMasterSecret(opts.DataDir, false); err != nil {
			return UpgradeResult{}, fmt.Errorf("provenance authorization failed: %w", err)
		}
	}

	hadPrev := false
	if existing, err := os.ReadFile(liveBin); err == nil && len(existing) > 0 {
		if err := store.AtomicWriteFile(prevBin, existing, 0o755); err != nil {
			return UpgradeResult{}, err
		}
		hadPrev = true
	}

	releaseID := hex.EncodeToString(sha256.New().Sum(binBytes)[:32])
	h := sha256.Sum256(binBytes)
	releaseID = hex.EncodeToString(h[:])
	stampPath := filepath.Join(opts.WebDir, ".release.json")
	oldStamp, _ := os.ReadFile(stampPath)

	_ = store.DumpJSON(opts.JournalPath, map[string]any{
		"target_version": target,
		"release_id":     releaseID,
		"web_dir":        opts.WebDir,
		"had_prev":       hadPrev,
		"ts":             time.Now().UTC().Format(time.RFC3339),
	})

	if !opts.SkipRecoveryArm {
		armRecoveryTimer(ctx, opts.Runner, liveBin)
	}

	if err := os.Rename(nextBin, liveBin); err != nil {
		return UpgradeResult{}, err
	}
	_ = store.DumpJSON(stampPath, map[string]any{
		"version":    target,
		"release_id": releaseID,
		"asset":      assetName,
		"sha256":     expectedSHA,
	})

	_, restartErr := opts.Runner(ctx, "systemctl", "restart", "admin.service")
	probeFn := opts.ProbeFn
	if probeFn == nil {
		probeFn = defaultProbeRuntime
	}
	if restartErr != nil || !probeFn(ctx, target, releaseID) {
		if hadPrev {
			_ = os.Rename(prevBin, liveBin)
			if len(oldStamp) > 0 {
				_ = store.AtomicWriteFile(stampPath, oldStamp, 0o644)
			}
			_, _ = opts.Runner(ctx, "systemctl", "restart", "admin.service")
		}
		if !opts.SkipRecoveryArm {
			disarmRecoveryTimer(ctx, opts.Runner)
		}
		_ = os.Remove(opts.JournalPath)
		res := UpgradeResult{OK: false, Status: "rolled_back", Version: target, ReleaseID: releaseID, Recovered: hadPrev, Asset: assetName}
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "rolled_back", "recovered": hadPrev, "target_version": target})
		return res, errors.New("runtime probe failed after upgrade; rolled back to previous binary")
	}

	if !opts.SkipRecoveryArm {
		disarmRecoveryTimer(ctx, opts.Runner)
	}
	_ = os.Remove(opts.JournalPath)
	res := UpgradeResult{OK: true, Status: "succeeded", Version: target, ReleaseID: releaseID, Recovered: false, Asset: assetName}
	writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": true, "status": "succeeded", "recovered": false, "version": target, "release_id": releaseID})
	return res, nil
}

// RecoverRelease rolls back to .ownlined.prev if an upgrade journal exists and runtime probe fails.
func RecoverRelease(ctx context.Context, opts UpgradeOptions) (UpgradeResult, error) {
	opts.defaults()
	journal, err := store.LoadJSON(opts.JournalPath, map[string]any{})
	if err != nil || len(journal) == 0 {
		return UpgradeResult{OK: true, Status: "no_journal"}, nil
	}
	target, _ := journal["target_version"].(string)
	releaseID, _ := journal["release_id"].(string)
	probeFn := opts.ProbeFn
	if probeFn == nil {
		probeFn = defaultProbeRuntime
	}
	if probeFn(ctx, target, releaseID) {
		_ = os.Remove(opts.JournalPath)
		return UpgradeResult{OK: true, Status: "healthy", Version: target, ReleaseID: releaseID}, nil
	}
	liveBin := filepath.Join(opts.WebDir, "ownlined")
	prevBin := filepath.Join(opts.WebDir, ".ownlined.prev")
	if _, err := os.Stat(prevBin); err != nil {
		return UpgradeResult{OK: false, Status: "missing_backup"}, err
	}
	if err := os.Rename(prevBin, liveBin); err != nil {
		return UpgradeResult{OK: false, Status: "rollback_failed"}, err
	}
	_, _ = opts.Runner(ctx, "systemctl", "restart", "admin.service")
	_ = os.Remove(opts.JournalPath)
	return UpgradeResult{OK: true, Status: "recovered", Version: target, ReleaseID: releaseID, Recovered: true}, nil
}
