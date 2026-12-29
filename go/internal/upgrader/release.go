package upgrader

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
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
	validRefRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)
	shaLineRe      = regexp.MustCompile(`^\s*([0-9a-fA-F]{64})\s+\*?(\S+)\s*$`)
	htmlAssetRefRe = regexp.MustCompile(`(?:href|src)=["'](/assets/[^"']+\.(?:js|css))["']`)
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

func buildRecoveryUnitText(recoveryBin, webDir, dataDir string) (svc, tmr string) {
	svc = fmt.Sprintf(
		"[Unit]\nDescription=OwnLine Upgrade Recovery\n[Service]\nType=oneshot\nExecStart=%s upgrade --recover --web-dir %s --data-dir %s\n",
		recoveryBin, webDir, dataDir,
	)
	tmr = "[Unit]\nDescription=OwnLine 60s Upgrade Recovery Timer\n[Timer]\nOnActiveSec=60s\nAccuracySec=1s\nUnit=ownline-upgrade-recovery.service\n"
	return svc, tmr
}

func armRecoveryTimer(ctx context.Context, runner CommandRunner, recoveryBin, webDir, dataDir string) {
	svc, tmr := buildRecoveryUnitText(recoveryBin, webDir, dataDir)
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
	_, _ = runner(ctx, "systemctl", "reset-failed", "ownline-upgrade-recovery.timer", "ownline-upgrade-recovery.service")
}

var allowedStaticWebFiles = map[string]string{
	"web/index.html":           "index.html",
	"web/change-password.html": "change-password.html",
	"web/backup-crypto.js":     "backup-crypto.js",
	"web/icon.png":             "icon.png",
	"deploy/upgrade.sh":        "deploy/upgrade.sh",
}

func extractStaticWebBundle(archive []byte, stageDir string) (int, error) {
	if err := os.RemoveAll(stageDir); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return 0, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return 0, fmt.Errorf("open web bundle gzip: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	count := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return count, fmt.Errorf("read web bundle tar: %w", err)
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || clean == "." {
			return count, fmt.Errorf("unsafe web bundle path: %s", hdr.Name)
		}
		var relDst string
		if mapped, ok := allowedStaticWebFiles[clean]; ok {
			relDst = mapped
		} else if strings.HasPrefix(clean, "web/assets/") && !strings.HasSuffix(clean, "/preview.html") {
			relDst = strings.TrimPrefix(clean, "web/")
		} else {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(tr, 20*1024*1024))
		if err != nil {
			return count, err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(relDst, ".sh") {
			mode = 0o755
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(relDst))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return count, err
		}
		if err := store.AtomicWriteFile(dst, raw, mode); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func copyDirTree(srcDir, dstDir string) error {
	return filepath.Walk(srcDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil || rel == "." {
			return err
		}
		dst := filepath.Join(dstDir, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return store.AtomicWriteFile(dst, raw, info.Mode().Perm())
	})
}

func backupStaticWebFiles(webDir, backupDir string) error {
	_ = os.RemoveAll(backupDir)
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return err
	}
	for _, rel := range []string{"index.html", "change-password.html", "backup-crypto.js", "icon.png", "deploy/upgrade.sh"} {
		src := filepath.Join(webDir, filepath.FromSlash(rel))
		if raw, err := os.ReadFile(src); err == nil {
			dst := filepath.Join(backupDir, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(dst), 0o755)
			mode := os.FileMode(0o644)
			if strings.HasSuffix(rel, ".sh") {
				mode = 0o755
			}
			_ = store.AtomicWriteFile(dst, raw, mode)
		}
	}
	assetsSrc := filepath.Join(webDir, "assets")
	if st, err := os.Stat(assetsSrc); err == nil && st.IsDir() {
		_ = copyDirTree(assetsSrc, filepath.Join(backupDir, "assets"))
	}
	return nil
}

func validateStagedWebAssets(stageDir string) error {
	for _, htmlName := range []string{"index.html", "change-password.html"} {
		raw, err := os.ReadFile(filepath.Join(stageDir, htmlName))
		if err != nil {
			continue
		}
		for _, m := range htmlAssetRefRe.FindAllStringSubmatch(string(raw), -1) {
			rel := strings.TrimPrefix(m[1], "/")
			clean := path.Clean(rel)
			if strings.HasPrefix(clean, "..") || !strings.HasPrefix(clean, "assets/") {
				return fmt.Errorf("%s references unsafe asset path: %s", htmlName, m[1])
			}
			target := filepath.Join(stageDir, filepath.FromSlash(clean))
			st, statErr := os.Stat(target)
			if statErr != nil || st.IsDir() || st.Size() == 0 {
				return fmt.Errorf("%s references missing asset %s", htmlName, m[1])
			}
		}
	}
	return nil
}

func pruneStaleHashedAssets(refDir, webDir string) {
	webAssets := filepath.Join(webDir, "assets")
	entries, err := os.ReadDir(webAssets)
	if err != nil {
		return
	}
	keep := make(map[string]bool)
	if refEntries, err := os.ReadDir(filepath.Join(refDir, "assets")); err == nil {
		for _, e := range refEntries {
			if !e.IsDir() {
				keep[e.Name()] = true
			}
		}
	}
	for _, e := range entries {
		if e.IsDir() {
			continue // preserve subdirectories such as assets/icons/
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".js") && !strings.HasSuffix(name, ".css") {
			continue
		}
		if !keep[name] {
			_ = os.Remove(filepath.Join(webAssets, name))
		}
	}
}

func restoreStaticWebFiles(backupDir, webDir string) {
	if st, err := os.Stat(backupDir); err != nil || !st.IsDir() {
		return
	}
	_ = copyDirTree(backupDir, webDir)
	pruneStaleHashedAssets(backupDir, webDir)
	_ = os.RemoveAll(backupDir)
}

// UpgradeRelease performs a verified, transactional ownlined upgrade with self-check and automatic rollback.
func UpgradeRelease(ctx context.Context, opts UpgradeOptions) (UpgradeResult, error) {
	opts.defaults()
	ev := core.NewEventLogger(opts.DataDir)
	target := strings.TrimSpace(opts.TargetVersion)
	if target == "" || target == "latest" {
		resolved, err := resolveLatestTag(ctx, opts)
		if err != nil {
			ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("stage=resolve_latest err=%s", err.Error()))
			return UpgradeResult{}, fmt.Errorf("resolve latest release: %w", err)
		}
		target = resolved
	}
	if !validRefRe.MatchString(target) || strings.Contains(target, "..") {
		ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", "stage=validate_target err=invalid target version")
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
		ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("target=%s stage=fetch_sums err=%s", target, err.Error()))
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
		return UpgradeResult{}, fmt.Errorf("fetch SHA256SUMS.txt: %w", err)
	}
	sums := ParseSHA256Sums(sumsText)
	expectedSHA := sums[assetName]
	if expectedSHA == "" {
		err = fmt.Errorf("SHA256SUMS.txt missing asset %s", assetName)
		ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("target=%s stage=missing_asset err=%s", target, err.Error()))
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
		ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("target=%s stage=download err=%s", target, err.Error()))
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
		ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("target=%s stage=self_check err=failed", target))
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": "self-check failed"})
		return UpgradeResult{}, fmt.Errorf("ownlined --self-check failed: %s", strings.TrimSpace(string(out)))
	}
	var checkInfo struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &checkInfo); err != nil || !checkInfo.OK || checkInfo.Version != target {
		err = fmt.Errorf("ownlined --self-check mismatch: ok=%v version=%q expected=%q", checkInfo.OK, checkInfo.Version, target)
		ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("target=%s stage=self_check_mismatch err=%s", target, err.Error()))
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
		return UpgradeResult{}, err
	}

	// Verify provenance ownership before restarting services.
	if opts.Authorize != nil {
		if err := opts.Authorize(ctx); err != nil {
			ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("target=%s stage=authorize err=%s", target, err.Error()))
			writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": err.Error()})
			return UpgradeResult{}, err
		}
	} else {
		if _, err := provenance.LoadMasterSecret(opts.DataDir, false); err != nil {
			ev.Log(core.EventLevelError, core.EventSrcControl, "upgrade_failed", "", fmt.Sprintf("target=%s stage=authorize err=%s", target, err.Error()))
			return UpgradeResult{}, fmt.Errorf("provenance authorization failed: %w", err)
		}
	}

	// Optional but standard on GitHub Releases: download and verify static web bundle vpn-ownline-<target>.tar.gz.
	bundleName := fmt.Sprintf("vpn-ownline-%s.tar.gz", target)
	webStageDir := filepath.Join(opts.WebDir, ".web-next")
	webBackupDir := filepath.Join(opts.WebDir, ".web-prev")
	hasWebStage := false
	defer os.RemoveAll(webStageDir)
	if bundleSHA := sums[bundleName]; bundleSHA != "" {
		bundleURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", opts.Repository, target, bundleName)
		if opts.BaseDownloadURL != "" {
			bundleURL = fmt.Sprintf("%s/%s/%s", strings.TrimRight(opts.BaseDownloadURL, "/"), target, bundleName)
		}
		bundleBytes, berr := sshkit.OfficialDownload(ctx, bundleURL, bundleSHA, "sha256", sshkit.DownloadOptions{
			Client:          opts.HTTPClient,
			AllowCustomHost: opts.AllowCustomHost,
			MaxAttempts:     3,
			BaseBackoff:     200 * time.Millisecond,
		})
		if berr != nil {
			writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": berr.Error()})
			return UpgradeResult{}, fmt.Errorf("download %s: %w", bundleName, berr)
		}
		if n, xerr := extractStaticWebBundle(bundleBytes, webStageDir); xerr != nil {
			writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": xerr.Error()})
			return UpgradeResult{}, fmt.Errorf("extract %s: %w", bundleName, xerr)
		} else if n > 0 {
			if verr := validateStagedWebAssets(webStageDir); verr != nil {
				writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "failed", "error": verr.Error()})
				return UpgradeResult{}, fmt.Errorf("validate %s assets: %w", bundleName, verr)
			}
			hasWebStage = true
		}
	}

	var res UpgradeResult
	var swapErr error
	lockErr := store.WithFileLock(opts.JournalPath, func(absJournal string) error {
		hadPrev := false
		if existing, err := os.ReadFile(liveBin); err == nil && len(existing) > 0 {
			if err := store.AtomicWriteFile(prevBin, existing, 0o755); err != nil {
				return err
			}
			hadPrev = true
		}
		if hasWebStage {
			_ = backupStaticWebFiles(opts.WebDir, webBackupDir)
		}

		h := sha256.Sum256(binBytes)
		releaseID := hex.EncodeToString(h[:])
		stampPath := filepath.Join(opts.WebDir, ".release.json")
		oldStamp, _ := os.ReadFile(stampPath)

		journalDoc := map[string]any{
			"target_version": target,
			"release_id":     releaseID,
			"web_dir":        opts.WebDir,
			"had_prev":       hadPrev,
			"has_web_prev":   hasWebStage,
			"old_stamp":      string(oldStamp),
			"ts":             time.Now().UTC().Format(time.RFC3339),
		}
		if err := store.WriteJSONLocked(absJournal, journalDoc); err != nil {
			return err
		}

		if !opts.SkipRecoveryArm {
			// Point recovery timer at the known-good previous binary (.ownlined.prev) whenever available.
			recoveryBin := liveBin
			if hadPrev {
				recoveryBin = prevBin
			}
			armRecoveryTimer(ctx, opts.Runner, recoveryBin, opts.WebDir, opts.DataDir)
		}

		if err := os.Rename(nextBin, liveBin); err != nil {
			if !opts.SkipRecoveryArm {
				disarmRecoveryTimer(ctx, opts.Runner)
			}
			_ = store.RemoveFileLocked(absJournal)
			if hasWebStage {
				_ = os.RemoveAll(webBackupDir)
			}
			return err
		}
		if hasWebStage {
			_ = copyDirTree(webStageDir, opts.WebDir)
			pruneStaleHashedAssets(webStageDir, opts.WebDir)
		}
		_ = store.DumpJSON(stampPath, map[string]any{
			"version":    target,
			"release_id": releaseID,
			"asset":      assetName,
			"sha256":     expectedSHA,
		})

		restartCtx, cancelRestart := context.WithTimeout(ctx, 25*time.Second)
		_, restartErr := opts.Runner(restartCtx, "systemctl", "restart", "admin.service")
		cancelRestart()
		probeFn := opts.ProbeFn
		if probeFn == nil {
			probeFn = defaultProbeRuntime
		}
		if restartErr != nil || !probeFn(ctx, target, releaseID) {
			if hadPrev {
				_ = os.Rename(prevBin, liveBin)
				if len(oldStamp) > 0 {
					_ = store.AtomicWriteFile(stampPath, oldStamp, 0o644)
				} else {
					_ = os.Remove(stampPath)
				}
			}
			if hasWebStage {
				restoreStaticWebFiles(webBackupDir, opts.WebDir)
			}
			if hadPrev || hasWebStage {
				_, _ = opts.Runner(ctx, "systemctl", "restart", "admin.service")
			}
			if !opts.SkipRecoveryArm {
				disarmRecoveryTimer(ctx, opts.Runner)
			}
			_ = store.RemoveFileLocked(absJournal)
			res = UpgradeResult{OK: false, Status: "rolled_back", Version: target, ReleaseID: releaseID, Recovered: hadPrev, Asset: assetName}
			ev.Log(core.EventLevelWarn, core.EventSrcControl, "upgrade_rolled_back", "", fmt.Sprintf("target=%s recovered=%t", target, hadPrev))
			writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": false, "status": "rolled_back", "recovered": hadPrev, "target_version": target})
			swapErr = errors.New("runtime probe failed after upgrade; rolled back to previous binary")
			return nil
		}

		if !opts.SkipRecoveryArm {
			disarmRecoveryTimer(ctx, opts.Runner)
		}
		_ = os.RemoveAll(webBackupDir)
		_ = store.RemoveFileLocked(absJournal)
		res = UpgradeResult{OK: true, Status: "succeeded", Version: target, ReleaseID: releaseID, Recovered: false, Asset: assetName}
		ev.Log(core.EventLevelInfo, core.EventSrcControl, "upgrade_succeeded", "", fmt.Sprintf("version=%s asset=%s", target, assetName))
		writeUpgradeStatus(opts.StatusFile, map[string]any{"ok": true, "status": "succeeded", "recovered": false, "version": target, "release_id": releaseID})
		return nil
	})
	if lockErr != nil {
		return UpgradeResult{}, lockErr
	}
	if swapErr != nil {
		return res, swapErr
	}
	return res, nil
}

// RecoverRelease rolls back to .ownlined.prev (and .web-prev if present) if an upgrade journal exists and runtime probe fails.
func RecoverRelease(ctx context.Context, opts UpgradeOptions) (UpgradeResult, error) {
	opts.defaults()
	ev := core.NewEventLogger(opts.DataDir)
	var res UpgradeResult
	var recErr error
	lockErr := store.WithFileLock(opts.JournalPath, func(absJournal string) error {
		journal, exists, err := store.ReadJSONExistingLocked(absJournal, map[string]any{})
		if err != nil || !exists || len(journal) == 0 {
			res = UpgradeResult{OK: true, Status: "no_journal"}
			return nil
		}
		target, _ := journal["target_version"].(string)
		releaseID, _ := journal["release_id"].(string)
		probeFn := opts.ProbeFn
		if probeFn == nil {
			probeFn = defaultProbeRuntime
		}
		if probeFn(ctx, target, releaseID) {
			_ = os.RemoveAll(filepath.Join(opts.WebDir, ".web-prev"))
			_ = store.RemoveFileLocked(absJournal)
			res = UpgradeResult{OK: true, Status: "healthy", Version: target, ReleaseID: releaseID}
			return nil
		}
		liveBin := filepath.Join(opts.WebDir, "ownlined")
		prevBin := filepath.Join(opts.WebDir, ".ownlined.prev")
		if _, err := os.Stat(prevBin); err != nil {
			res = UpgradeResult{OK: false, Status: "missing_backup"}
			recErr = err
			return nil
		}
		if err := os.Rename(prevBin, liveBin); err != nil {
			res = UpgradeResult{OK: false, Status: "rollback_failed"}
			recErr = err
			return nil
		}
		stampPath := filepath.Join(opts.WebDir, ".release.json")
		if oldStamp, ok := journal["old_stamp"].(string); ok {
			if oldStamp != "" {
				_ = store.AtomicWriteFile(stampPath, []byte(oldStamp), 0o644)
			} else {
				_ = os.Remove(stampPath)
			}
		}
		restoreStaticWebFiles(filepath.Join(opts.WebDir, ".web-prev"), opts.WebDir)
		_, _ = opts.Runner(ctx, "systemctl", "restart", "admin.service")
		_ = store.RemoveFileLocked(absJournal)
		ev.Log(core.EventLevelWarn, core.EventSrcControl, "upgrade_recovered", "", fmt.Sprintf("target=%s rolled_back_to_prev=true", target))
		res = UpgradeResult{OK: true, Status: "recovered", Version: target, ReleaseID: releaseID, Recovered: true}
		return nil
	})
	if lockErr != nil {
		return UpgradeResult{OK: false, Status: "lock_failed"}, lockErr
	}
	return res, recErr
}

// SyncEmbeddedWeb atomically synchronizes embedded static web/ assets from payloadTarGz into webDir
// without ever touching the ownlined binary itself. Returns (true, nil) when files were updated.
func SyncEmbeddedWeb(webDir string, payloadTarGz []byte) (bool, error) {
	if strings.TrimSpace(webDir) == "" || len(payloadTarGz) == 0 {
		return false, nil
	}
	info, err := os.Stat(webDir)
	if err != nil || !info.IsDir() {
		return false, nil
	}
	sum := sha256.Sum256(payloadTarGz)
	wantHex := hex.EncodeToString(sum[:])
	markerPath := filepath.Join(webDir, ".web-sync.sha256")
	if cur, err := os.ReadFile(markerPath); err == nil && strings.TrimSpace(string(cur)) == wantHex {
		if _, idxErr := os.Stat(filepath.Join(webDir, "index.html")); idxErr == nil {
			return false, nil
		}
	}
	stageDir := filepath.Join(webDir, ".web-sync-next")
	_ = os.RemoveAll(stageDir)
	defer os.RemoveAll(stageDir)

	n, err := extractStaticWebBundle(payloadTarGz, stageDir)
	if err != nil {
		return false, fmt.Errorf("extract embedded web: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	if err := validateStagedWebAssets(stageDir); err != nil {
		return false, fmt.Errorf("validate embedded web: %w", err)
	}
	if err := copyDirTree(stageDir, webDir); err != nil {
		return false, fmt.Errorf("sync embedded web: %w", err)
	}
	pruneStaleHashedAssets(stageDir, webDir)
	_ = store.AtomicWriteFile(markerPath, []byte(wantHex+"\n"), 0o644)
	return true, nil
}
