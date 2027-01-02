package nodeagent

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
)

var (
	hex64Re        = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	releaseRepoRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	shaSumsLineRe  = regexp.MustCompile(`^\s*([0-9a-fA-F]{64})\s+\*?(\S+)\s*$`)
	officialGHHost = map[string]bool{
		"github.com":                           true,
		"objects.githubusercontent.com":        true,
		"release-assets.githubusercontent.com": true,
		"codeload.github.com":                  true,
	}
)

// SelfUpdater atomically updates the remote node's ownlined binary without touching sing-box.
type SelfUpdater interface {
	Update(ctx context.Context, desired DesiredAgentUpgrade) (UpgradeReport, bool)
}

type SystemdSelfUpdater struct {
	Config         Config
	HTTPClient     *http.Client
	BinaryPath     string
	Arch           string
	ReleaseBaseURL string // optional override for local unit tests only
	VerifyBinaryFn func(ctx context.Context, path, expectedVersion string) error
	Now            func() time.Time
}

func NewSystemdSelfUpdater(cfg Config, cli *http.Client) *SystemdSelfUpdater {
	return &SystemdSelfUpdater{
		Config:     cfg,
		HTTPClient: cli,
		Arch:       runtime.GOARCH,
		Now:        time.Now,
	}
}

func (u *SystemdSelfUpdater) now() time.Time {
	if u.Now != nil {
		return u.Now().UTC()
	}
	return time.Now().UTC()
}

func (u *SystemdSelfUpdater) targetArch() string {
	a := strings.ToLower(strings.TrimSpace(u.Arch))
	if a == "" {
		return runtime.GOARCH
	}
	return a
}

func (u *SystemdSelfUpdater) resolveBinaryPath() (string, error) {
	if p := strings.TrimSpace(u.BinaryPath); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		return resolved, nil
	}
	return exe, nil
}

func isOfficialReleaseURL(raw string, allowCustom bool) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil {
		return false
	}
	if allowCustom {
		return parsed.Scheme == "http" || parsed.Scheme == "https"
	}
	if parsed.Scheme != "https" {
		return false
	}
	if parsed.Port() != "" && parsed.Port() != "443" {
		return false
	}
	return officialGHHost[strings.ToLower(parsed.Hostname())]
}

func parseSHA256SumsText(text string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		m := shaSumsLineRe.FindStringSubmatch(line)
		if len(m) == 3 {
			name := strings.TrimPrefix(m[2], "./")
			out[name] = strings.ToLower(m[1])
		}
	}
	return out
}

func defaultVerifyAgentBinary(ctx context.Context, path, expectedVersion string) error {
	vctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vctx, path, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("candidate --version failed: %w", err)
	}
	var ver struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &ver); err != nil {
		return fmt.Errorf("candidate --version invalid json: %w", err)
	}
	if strings.TrimSpace(ver.Version) != strings.TrimSpace(expectedVersion) {
		return fmt.Errorf("candidate version mismatch: got %q want %q", ver.Version, expectedVersion)
	}
	sctx, scancel := context.WithTimeout(ctx, 15*time.Second)
	defer scancel()
	if _, err := exec.CommandContext(sctx, path, "--self-check").CombinedOutput(); err != nil {
		return fmt.Errorf("candidate --self-check failed: %w", err)
	}
	return nil
}

func (u *SystemdSelfUpdater) fetchFromMaster(ctx context.Context, desired DesiredAgentUpgrade) ([]byte, string, error) {
	if !strings.HasPrefix(desired.DownloadPath, "/join/agent/binary") {
		return nil, "", errors.New("invalid master download_path")
	}
	expectedSHA := strings.ToLower(strings.TrimSpace(desired.SHA256))
	if !hex64Re.MatchString(expectedSHA) {
		return nil, "", errors.New("missing or invalid expected sha256")
	}
	cli := u.HTTPClient
	if cli == nil {
		var err error
		cli, err = NewHTTPClient(u.Config.MasterCACertPEM, 60*time.Second)
		if err != nil {
			return nil, "", err
		}
	}
	c := *cli
	if c.Timeout < 60*time.Second {
		c.Timeout = 60 * time.Second
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return errors.New("unexpected redirect from master binary endpoint")
	}
	reqURL := strings.TrimRight(u.Config.MasterURL, "/") + desired.DownloadPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+u.Config.AgentToken)
	req.Header.Set("X-OwnLine-Host", u.Config.Host)

	resp, err := c.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("master binary download failed (http %d)", resp.StatusCode)
	}
	if hdrVer := strings.TrimSpace(resp.Header.Get("X-OwnLine-Version")); hdrVer != "" && hdrVer != strings.TrimSpace(desired.Version) {
		return nil, "", fmt.Errorf("master binary version header mismatch: got %q want %q", hdrVer, desired.Version)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxAgentBinaryBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", errors.New("downloaded master binary is empty")
	}
	if len(data) > MaxAgentBinaryBytes {
		return nil, "", errors.New("downloaded master binary exceeds size limit")
	}
	return data, expectedSHA, nil
}

func (u *SystemdSelfUpdater) fetchOfficialBytes(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	allowCustom := strings.TrimSpace(u.ReleaseBaseURL) != ""
	if !isOfficialReleaseURL(rawURL, allowCustom) {
		return nil, errors.New("release URL outside official HTTPS hosts")
	}
	c := http.Client{Timeout: 60 * time.Second}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if !isOfficialReleaseURL(req.URL.String(), allowCustom) {
			return errors.New("redirect outside official HTTPS hosts")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "OwnLine-Agent-Updater")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if !isOfficialReleaseURL(resp.Request.URL.String(), allowCustom) {
		return nil, errors.New("final release URL outside official HTTPS hosts")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release download failed (http %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("release download exceeds size limit")
	}
	return data, nil
}

func (u *SystemdSelfUpdater) fetchFromRelease(ctx context.Context, desired DesiredAgentUpgrade) ([]byte, string, error) {
	repo := strings.TrimSpace(desired.ReleaseRepo)
	if repo == "" {
		repo = DefaultReleaseRepository
	}
	if !releaseRepoRe.MatchString(repo) {
		return nil, "", errors.New("invalid release_repo")
	}
	ver := strings.TrimSpace(desired.Version)
	assetName := "ownlined-linux-" + desired.Arch
	base := fmt.Sprintf("https://github.com/%s/releases/download/%s", repo, ver)
	if custom := strings.TrimRight(strings.TrimSpace(u.ReleaseBaseURL), "/"); custom != "" {
		base = fmt.Sprintf("%s/%s", custom, ver)
	}
	sumsBytes, err := u.fetchOfficialBytes(ctx, base+"/SHA256SUMS.txt", 256*1024)
	if err != nil {
		return nil, "", fmt.Errorf("fetch SHA256SUMS.txt: %w", err)
	}
	sums := parseSHA256SumsText(string(sumsBytes))
	expectedSHA := sums[assetName]
	if !hex64Re.MatchString(expectedSHA) {
		return nil, "", fmt.Errorf("SHA256SUMS.txt missing asset %s", assetName)
	}
	binBytes, err := u.fetchOfficialBytes(ctx, base+"/"+assetName, MaxAgentBinaryBytes)
	if err != nil {
		return nil, "", fmt.Errorf("fetch %s: %w", assetName, err)
	}
	if len(binBytes) == 0 {
		return nil, "", fmt.Errorf("downloaded %s is empty", assetName)
	}
	return binBytes, strings.ToLower(expectedSHA), nil
}

func syncDirBestEffort(dir string) {
	if df, err := os.Open(dir); err == nil {
		_ = df.Sync()
		_ = df.Close()
	}
}

func writeFileFsync(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func copyFileAtomicBestEffort(src, dst string, mode os.FileMode) {
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}
	tmp := dst + ".tmp"
	if err := writeFileFsync(tmp, data, mode); err != nil {
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
	}
}

func (u *SystemdSelfUpdater) Update(ctx context.Context, desired DesiredAgentUpgrade) (UpgradeReport, bool) {
	nowStr := u.now().Format(time.RFC3339)
	targetVer := strings.TrimSpace(desired.Version)
	fail := func(err error) (UpgradeReport, bool) {
		return UpgradeReport{
			TargetVersion: targetVer,
			Status:        UpgradeStatusFailed,
			Error:         sanitizeAgentError(err),
			AttemptedAt:   nowStr,
		}, false
	}

	if _, _, _, ok := parseStrictSemver(targetVer); !ok {
		return fail(fmt.Errorf("invalid target version %q", targetVer))
	}
	arch := strings.ToLower(strings.TrimSpace(desired.Arch))
	if arch != "amd64" && arch != "arm64" {
		return fail(fmt.Errorf("unsupported target arch %q", arch))
	}
	if arch != u.targetArch() {
		return fail(fmt.Errorf("arch mismatch: got %q local %q", arch, u.targetArch()))
	}
	desired.Arch = arch

	binPath, err := u.resolveBinaryPath()
	if err != nil {
		return fail(fmt.Errorf("resolve executable path: %w", err))
	}

	var data []byte
	var expectedSHA string
	if strings.TrimSpace(desired.DownloadPath) != "" {
		data, expectedSHA, err = u.fetchFromMaster(ctx, desired)
	} else {
		data, expectedSHA, err = u.fetchFromRelease(ctx, desired)
	}
	if err != nil {
		return fail(err)
	}

	sum := sha256.Sum256(data)
	actualSHA := hex.EncodeToString(sum[:])
	if actualSHA != expectedSHA {
		return fail(fmt.Errorf("binary sha256 mismatch: got %s want %s", actualSHA, expectedSHA))
	}

	parent := filepath.Dir(binPath)
	newPath := binPath + ".new"
	defer func() { _ = os.Remove(newPath) }()
	if err := writeFileFsync(newPath, data, 0o755); err != nil {
		return fail(fmt.Errorf("stage candidate binary: %w", err))
	}
	syncDirBestEffort(parent)

	verify := u.VerifyBinaryFn
	if verify == nil {
		verify = defaultVerifyAgentBinary
	}
	if err := verify(ctx, newPath, targetVer); err != nil {
		return fail(err)
	}

	copyFileAtomicBestEffort(binPath, binPath+".bak", 0o755)
	if err := os.Rename(newPath, binPath); err != nil {
		return fail(fmt.Errorf("atomic swap binary: %w", err))
	}
	syncDirBestEffort(parent)

	return UpgradeReport{
		TargetVersion: targetVer,
		BinarySHA256:  actualSHA,
		Status:        UpgradeStatusApplied,
		AttemptedAt:   nowStr,
	}, true
}
