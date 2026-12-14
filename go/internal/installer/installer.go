package installer

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/upgrader"
	"golang.org/x/crypto/bcrypt"
)

const (
	defaultDataDir   = "/opt/web-data"
	defaultWebDir    = "/opt/web"
	defaultSingBox   = "/opt/sing-box"
	defaultCaddyfile = "/etc/caddy/Caddyfile"
	defaultProvPath  = "/etc/sing-box/.evergreen-provenance.json"
)

var (
	hex32Re      = regexp.MustCompile(`^[0-9a-f]{32}$`)
	hex64Re      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hexTokenRe   = regexp.MustCompile(`^[0-9a-fA-F]{8,64}$`)
	codenameRe   = regexp.MustCompile(`^[a-z0-9-]+$`)
	domainHostRe = regexp.MustCompile(`^[A-Za-z0-9]+([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]+([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	aptPackages  = []string{
		"curl", "openssl", "ca-certificates", "gnupg",
		"debian-keyring", "debian-archive-keyring",
		"apt-transport-https", "openssh-client",
	}
	mirrorPrefixes = []string{
		"https://ghproxy.net/",
		"https://ghfast.top/",
		"",
	}
)

// ExitError carries an exact process exit code expected by sshkit fallback relay (81/82/83/84).
type ExitError struct {
	Code int
	Msg  string
}

func (e *ExitError) Error() string {
	return e.Msg
}

// Config holds parsed CLI arguments and optional stdin setup payload for `ownlined install`.
type Config struct {
	Domain        string
	TLSInternal   bool
	DryRun        bool
	Uninstall     bool
	Purge         bool
	RepoDir       string
	SetupJob      string
	SetupToken    string
	SetupHash     string
	SetupPublicIP string
}

// ParseArgs parses install flags identically to the legacy deploy/install.sh interface.
func ParseArgs(args []string, stdin io.Reader) (Config, error) {
	var cfg Config
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--setup-stdin":
			if stdin == nil {
				return cfg, &ExitError{Code: 2, Msg: "invalid setup stdin"}
			}
			sc := bufio.NewScanner(stdin)
			lines := make([]string, 0, 5)
			for len(lines) < 5 && sc.Scan() {
				lines = append(lines, strings.TrimRight(sc.Text(), "\r"))
			}
			for len(lines) < 5 {
				lines = append(lines, "")
			}
			cfg.SetupJob = lines[0]
			cfg.SetupToken = lines[1]
			cfg.SetupHash = lines[2]
			cfg.Domain = lines[3]
			cfg.SetupPublicIP = lines[4]
			if !hex32Re.MatchString(cfg.SetupJob) || !hex64Re.MatchString(cfg.SetupToken) || !strings.HasPrefix(cfg.SetupHash, "$2") {
				return cfg, &ExitError{Code: 2, Msg: "invalid setup stdin"}
			}
		case "--domain", "-d":
			if i+1 >= len(args) {
				return cfg, &ExitError{Code: 1, Msg: "missing value for " + arg}
			}
			cfg.Domain = args[i+1]
			i++
		case "--repo":
			if i+1 >= len(args) {
				return cfg, &ExitError{Code: 1, Msg: "missing value for --repo"}
			}
			cfg.RepoDir = args[i+1]
			i++
		case "--tls-internal":
			cfg.TLSInternal = true
		case "--dry-run":
			cfg.DryRun = true
		case "--uninstall":
			cfg.Uninstall = true
		case "--purge":
			cfg.Purge = true
		default:
			if strings.HasPrefix(arg, "-") {
				return cfg, &ExitError{Code: 1, Msg: "unknown argument: " + arg}
			}
			if cfg.Domain == "" {
				cfg.Domain = arg
			} else {
				return cfg, &ExitError{Code: 1, Msg: "unexpected argument: " + arg}
			}
		}
	}
	return cfg, nil
}

// CheckInstallationConflict detects existing managed files or active services on standalone first install.
func CheckInstallationConflict(rootDir string, isActive func(string) bool) (string, bool) {
	if rootDir == "" {
		rootDir = "/"
	}
	dataDir := filepath.Join(rootDir, "opt", "web-data")
	nm := core.NewNodeManager(dataDir)
	ss := core.NewSettingsStore(dataDir)
	paths := []string{
		filepath.Join(rootDir, "etc", "caddy", "Caddyfile"),
		filepath.Join(rootDir, "opt", "sing-box", "config.json"),
		filepath.Join(rootDir, "opt", "web", "ownlined"),
		nm.NodesPath(),
		ss.SettingsPath(),
		filepath.Join(rootDir, "etc", "systemd", "system", "caddy.service"),
		filepath.Join(rootDir, "lib", "systemd", "system", "caddy.service"),
		filepath.Join(rootDir, "usr", "lib", "systemd", "system", "caddy.service"),
		filepath.Join(rootDir, "etc", "systemd", "system", "sing-box.service"),
		filepath.Join(rootDir, "lib", "systemd", "system", "sing-box.service"),
		filepath.Join(rootDir, "usr", "lib", "systemd", "system", "sing-box.service"),
		filepath.Join(rootDir, "etc", "systemd", "system", "admin.service"),
	}
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			disp := p
			if rootDir != "/" {
				if rel, rerr := filepath.Rel(rootDir, p); rerr == nil {
					disp = "/" + filepath.ToSlash(rel)
				}
			}
			return fmt.Sprintf("existing config or service file: %s", disp), true
		}
	}
	if isActive == nil {
		isActive = defaultServiceActive
	}
	for _, svc := range []string{"caddy", "sing-box", "admin"} {
		if isActive(svc) {
			return fmt.Sprintf("active service already running: %s", svc), true
		}
	}
	return "", false
}

func defaultServiceActive(svc string) bool {
	return exec.Command("systemctl", "is-active", "--quiet", svc).Run() == nil
}

// CheckDeliveryHTTPStatus performs a strict-TLS, no-proxy HTTP GET with optional host:port:ip pinning.
func CheckDeliveryHTTPStatus(ctx context.Context, rawURL, resolveAddr string) (int, error) {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	tr := &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
	}
	if strings.TrimSpace(resolveAddr) != "" {
		parts := strings.Split(strings.TrimSpace(resolveAddr), ":")
		if len(parts) >= 3 {
			pinHost := parts[0]
			pinPort := parts[1]
			pinIP := strings.Join(parts[2:], ":")
			target := net.JoinHostPort(pinIP, pinPort)
			tr.DialContext = func(dctx context.Context, network, addr string) (net.Conn, error) {
				if strings.EqualFold(addr, net.JoinHostPort(pinHost, pinPort)) {
					return dialer.DialContext(dctx, network, target)
				}
				return dialer.DialContext(dctx, network, addr)
			}
		}
	}
	defer tr.CloseIdleConnections()
	cli := &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// CheckDeliveryDNSMatches verifies that domain resolves to expectedIP via IPv4 lookup.
func CheckDeliveryDNSMatches(ctx context.Context, domain, expectedIP string, lookupFn func(context.Context, string) ([]net.IP, error)) bool {
	if lookupFn == nil {
		lookupFn = func(c context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(c, "ip4", host)
		}
	}
	ips, err := lookupFn(ctx, domain)
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if ip.String() == expectedIP {
			return true
		}
	}
	return false
}

// VerifyFileHash verifies a file's SHA-256 or SHA-512 hex digest.
func VerifyFileHash(path, alg, expected string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var h hash.Hash
	switch strings.ToLower(strings.TrimSpace(alg)) {
	case "sha512":
		h = sha512.New()
	default:
		h = sha256.New()
	}
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	return strings.EqualFold(actual, strings.TrimSpace(expected)), nil
}

// ExtractTarGzFile extracts a single named member (or first matching basename) from a .tar.gz archive.
func ExtractTarGzFile(archivePath, memberName, destPath string, mode os.FileMode) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		if clean == memberName || filepath.Base(clean) == memberName {
			if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
				return err
			}
			tmp := destPath + ".stage"
			out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				_ = os.Remove(tmp)
				return err
			}
			_ = out.Sync()
			if err := out.Close(); err != nil {
				_ = os.Remove(tmp)
				return err
			}
			if err := os.Chmod(tmp, mode); err != nil {
				_ = os.Remove(tmp)
				return err
			}
			return os.Rename(tmp, destPath)
		}
	}
	return fmt.Errorf("archive %s missing member %s", archivePath, memberName)
}

func extractTarGzStrip1(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		clean := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		parts := strings.SplitN(clean, "/", 2)
		if len(parts) < 2 || parts[1] == "" {
			continue
		}
		rel := filepath.Clean(parts[1])
		if strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			continue
		}
		target := filepath.Join(destDir, rel)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			tmp := target + ".stage"
			out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				_ = os.Remove(tmp)
				return err
			}
			_ = out.Sync()
			if err := out.Close(); err != nil {
				_ = os.Remove(tmp)
				return err
			}
			if err := os.Chmod(tmp, mode); err != nil {
				_ = os.Remove(tmp)
				return err
			}
			if err := os.Rename(tmp, target); err != nil {
				_ = os.Remove(tmp)
				return err
			}
		}
	}
	return nil
}

func fetchVerified(ctx context.Context, rawURL, alg, expected, dest string) error {
	dialer := &net.Dialer{Timeout: 6 * time.Second}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	}
	defer tr.CloseIdleConnections()
	cli := &http.Client{
		Transport: tr,
		Timeout:   180 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return errors.New("refusing non-https redirect")
			}
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	for _, pfx := range mirrorPrefixes {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, pfx+rawURL, nil)
		if err != nil {
			continue
		}
		resp, err := cli.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			continue
		}
		tmp := dest + ".dl"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = resp.Body.Close()
			continue
		}
		_, cerr := io.Copy(out, resp.Body)
		_ = resp.Body.Close()
		_ = out.Sync()
		_ = out.Close()
		if cerr != nil {
			_ = os.Remove(tmp)
			continue
		}
		ok, _ := VerifyFileHash(tmp, alg, expected)
		if ok {
			if err := os.Rename(tmp, dest); err == nil {
				return nil
			}
		}
		_ = os.Remove(tmp)
	}
	return fmt.Errorf("failed to fetch verified artifact %s", rawURL)
}

func validateDomainName(domain string) error {
	if len(domain) == 0 || len(domain) > 253 || !domainHostRe.MatchString(domain) {
		return errors.New("invalid panel domain: host name only")
	}
	for _, lbl := range strings.Split(domain, ".") {
		if len(lbl) == 0 || len(lbl) > 63 {
			return errors.New("invalid panel domain label")
		}
	}
	return nil
}

func parseVersionGTE(verStr string, minMajor, minMinor int) bool {
	verStr = strings.TrimPrefix(strings.TrimSpace(verStr), "v")
	fields := strings.Fields(verStr)
	if len(fields) == 0 {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(fields[0], "v"), ".")
	if len(parts) < 2 {
		return false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return maj > minMajor || (maj == minMajor && min >= minMinor)
}

func chownUserGroup(path, userName, groupName string) {
	if os.Geteuid() != 0 {
		return
	}
	uid := 0
	gid := 0
	if userName != "" && userName != "root" {
		if u, err := user.Lookup(userName); err == nil {
			if v, err := strconv.Atoi(u.Uid); err == nil {
				uid = v
			}
		}
	}
	if groupName != "" {
		if g, err := user.LookupGroup(groupName); err == nil {
			if v, err := strconv.Atoi(g.Gid); err == nil {
				gid = v
			}
		}
	}
	_ = os.Chown(path, uid, gid)
}

func chownRootGroup(path, groupName string) {
	chownUserGroup(path, "root", groupName)
}

func ensureSystemUser(name, homeDir string, noCreateHome bool) {
	if exec.Command("getent", "group", name).Run() != nil {
		_ = exec.Command("groupadd", "--system", name).Run()
	}
	if exec.Command("getent", "passwd", name).Run() != nil {
		args := []string{"--system", "--gid", name, "--home-dir", homeDir, "--shell", "/usr/sbin/nologin"}
		if noCreateHome {
			args = append(args, "--no-create-home")
		}
		args = append(args, name)
		_ = exec.Command("useradd", args...).Run()
	}
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return store.AtomicWriteFile(dst, raw, mode)
}

func copyDirRecursive(srcDir, dstDir string) error {
	return filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFileAtomic(path, target, 0o644)
	})
}

func randomHexStr(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomInitCode() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	s := base64.RawURLEncoding.EncodeToString(b)
	s = strings.NewReplacer("-", "", "_", "").Replace(s)
	if len(s) > 20 {
		return s[:20]
	}
	return s
}

func runCmd(ctx context.Context, dryRun bool, stdout io.Writer, name string, args ...string) error {
	if dryRun {
		fmt.Fprintf(stdout, "  [dry-run] %s %s\n", name, strings.Join(args, " "))
		return nil
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

func installSystemPackages(ctx context.Context, dryRun bool, sbArch string, stdout, stderr io.Writer) error {
	checkArgs := append([]string{"-s"}, aptPackages...)
	if exec.CommandContext(ctx, "dpkg", checkArgs...).Run() == nil {
		return nil
	}
	aptNet := []string{"-o", "Acquire::Retries=0", "-o", "Acquire::http::Timeout=10", "-o", "Acquire::https::Timeout=10"}
	upd := append(append([]string{}, aptNet...), "update", "-qq")
	inst := append(append(append([]string{}, aptNet...), "install", "-y", "-qq"), aptPackages...)
	if runCmd(ctx, dryRun, stdout, "apt-get", upd...) == nil && runCmd(ctx, dryRun, stdout, "apt-get", inst...) == nil {
		return nil
	}
	if dryRun {
		return &ExitError{Code: 1, Msg: "system package dependency check failed"}
	}
	osRel, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return &ExitError{Code: 81, Msg: "cannot read /etc/os-release"}
	}
	var osID, codename string
	for _, ln := range strings.Split(string(osRel), "\n") {
		if k, v, ok := strings.Cut(ln, "="); ok {
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			switch k {
			case "ID":
				osID = v
			case "VERSION_CODENAME":
				codename = v
			}
		}
	}
	if !codenameRe.MatchString(codename) {
		fmt.Fprintln(stderr, "  [warn] unrecognized OS codename")
		return &ExitError{Code: 81, Msg: "unrecognized OS codename"}
	}
	var keyring, repoName, comps, secSuffix string
	switch osID {
	case "debian":
		keyring = "/usr/share/keyrings/debian-archive-keyring.gpg"
		repoName = "debian"
		comps = "main contrib non-free"
		secSuffix = "-security"
	case "ubuntu":
		keyring = "/usr/share/keyrings/ubuntu-archive-keyring.gpg"
		if sbArch == "arm64" {
			repoName = "ubuntu-ports"
		} else {
			repoName = "ubuntu"
		}
		comps = "main restricted universe multiverse"
	default:
		return &ExitError{Code: 81, Msg: "unsupported OS for mirror fallback"}
	}
	if _, err := os.Stat(keyring); err != nil {
		return &ExitError{Code: 81, Msg: "missing official keyring: " + keyring}
	}
	mirrorDir := "/run/ownline-installer/apt"
	_ = os.MkdirAll(mirrorDir, 0o700)
	mirrorList := filepath.Join(mirrorDir, "sources.list")
	mirrorContent := fmt.Sprintf(
		"deb [signed-by=%s] https://mirrors.tuna.tsinghua.edu.cn/%s/ %s %s\n"+
			"deb [signed-by=%s] https://mirrors.tuna.tsinghua.edu.cn/%s/ %s-updates %s\n"+
			"deb [signed-by=%s] https://mirrors.tuna.tsinghua.edu.cn/%s%s/ %s-security %s\n",
		keyring, repoName, codename, comps,
		keyring, repoName, codename, comps,
		keyring, repoName, secSuffix, codename, comps,
	)
	if err := os.WriteFile(mirrorList, []byte(mirrorContent), 0o600); err != nil {
		return &ExitError{Code: 81, Msg: err.Error()}
	}
	aptMirror := append(append([]string{}, aptNet...), "-o", "Dir::Etc::sourcelist="+mirrorList, "-o", "Dir::Etc::sourceparts=-", "-o", "APT::Get::List-Cleanup=0")
	mUpd := append(append([]string{}, aptMirror...), "update", "-qq")
	mInst := append(append(append([]string{}, aptMirror...), "install", "-y", "-qq"), aptPackages...)
	if exec.CommandContext(ctx, "apt-get", mUpd...).Run() != nil || exec.CommandContext(ctx, "apt-get", mInst...).Run() != nil {
		return &ExitError{Code: 81, Msg: "system package mirror unavailable"}
	}
	return nil
}

func installCaddyIfMissing(ctx context.Context, repoDir, sbArch string, cd contracts.DependencyComponent, stdout io.Writer) error {
	if _, err := exec.LookPath("caddy"); err == nil {
		return nil
	}
	expected := cd.Checksums[sbArch]
	preStaged := filepath.Join(repoDir, "packages", fmt.Sprintf("caddy_%s_linux_%s.tar.gz", cd.Version, sbArch))
	caddyPkg := ""
	if ok, _ := VerifyFileHash(preStaged, "sha512", expected); ok {
		caddyPkg = preStaged
	}
	if caddyPkg == "" {
		// Try official Cloudsmith apt repository with short timeout.
		if tryInstallCaddyApt(ctx, cd.Version) {
			fmt.Fprintln(stdout, "  [ok] Caddy installed from official apt repo")
			return nil
		}
		_ = os.MkdirAll("/run/ownline-installer", 0o700)
		dlDest := fmt.Sprintf("/run/ownline-installer/caddy-%s.tar.gz", sbArch)
		url := fmt.Sprintf("https://github.com/caddyserver/caddy/releases/download/v%s/caddy_%s_linux_%s.tar.gz", cd.Version, cd.Version, sbArch)
		if err := fetchVerified(ctx, url, "sha512", expected, dlDest); err != nil {
			return &ExitError{Code: 82, Msg: "unable to fetch verified Caddy package"}
		}
		caddyPkg = dlDest
	}
	if _, err := os.Stat("/etc/systemd/system/caddy.service"); err == nil {
		return &ExitError{Code: 1, Msg: "existing caddy.service detected, refusing to overwrite"}
	}
	if _, err := os.Stat("/lib/systemd/system/caddy.service"); err == nil {
		return &ExitError{Code: 1, Msg: "existing caddy.service detected, refusing to overwrite"}
	}
	_ = os.MkdirAll("/usr/local/bin", 0o755)
	_ = os.MkdirAll("/etc/caddy", 0o755)
	_ = os.MkdirAll("/var/lib/caddy", 0o755)
	if err := ExtractTarGzFile(caddyPkg, "caddy", "/usr/local/bin/caddy", 0o755); err != nil {
		return &ExitError{Code: 82, Msg: err.Error()}
	}
	ensureSystemUser("caddy", "/var/lib/caddy", false)
	chownUserGroup("/var/lib/caddy", "caddy", "caddy")
	unitSrc := filepath.Join(repoDir, "deploy", "systemd", "caddy.service")
	if err := copyFileAtomic(unitSrc, "/etc/systemd/system/caddy.service", 0o644); err != nil {
		return &ExitError{Code: 1, Msg: "copy caddy.service failed: " + err.Error()}
	}
	fmt.Fprintln(stdout, "  [ok] Caddy release binary installed")
	return nil
}

func tryInstallCaddyApt(ctx context.Context, caddyVer string) bool {
	aptDir := "/run/ownline-installer/apt-caddy"
	_ = os.MkdirAll(aptDir, 0o700)
	keyAsc := filepath.Join(aptDir, "key.asc")
	keyGpg := filepath.Join(aptDir, "key.gpg")
	srcOrig := filepath.Join(aptDir, "source.original")
	srcList := filepath.Join(aptDir, "source.list")
	if exec.CommandContext(ctx, "curl", "-1sLf", "--connect-timeout", "6", "--max-time", "15", "https://dl.cloudsmith.io/public/caddy/stable/gpg.key", "-o", keyAsc).Run() != nil {
		return false
	}
	if exec.CommandContext(ctx, "gpg", "--batch", "--yes", "--dearmor", "-o", keyGpg, keyAsc).Run() != nil {
		return false
	}
	if exec.CommandContext(ctx, "curl", "-1sLf", "--connect-timeout", "6", "--max-time", "15", "https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt", "-o", srcOrig).Run() != nil {
		return false
	}
	raw, err := os.ReadFile(srcOrig)
	if err != nil {
		return false
	}
	patched := strings.ReplaceAll(string(raw), "/usr/share/keyrings/caddy-stable-archive-keyring.gpg", keyGpg)
	if err := os.WriteFile(srcList, []byte(patched), 0o600); err != nil {
		return false
	}
	aptArgs := []string{
		"-o", "Acquire::Retries=0", "-o", "Acquire::http::Timeout=10", "-o", "Acquire::https::Timeout=10",
		"-o", "Dir::Etc::sourcelist=" + srcList, "-o", "Dir::Etc::sourceparts=-", "-o", "APT::Get::List-Cleanup=0",
	}
	if exec.CommandContext(ctx, "apt-get", append(append([]string{}, aptArgs...), "update", "-qq")...).Run() != nil {
		return false
	}
	out, err := exec.CommandContext(ctx, "apt-cache", append(append([]string{}, aptArgs...), "madison", "caddy")...).Output()
	if err != nil {
		return false
	}
	var aptVer string
	for _, ln := range strings.Split(string(out), "\n") {
		cols := strings.Split(ln, "|")
		if len(cols) < 2 {
			continue
		}
		v := strings.TrimSpace(cols[1])
		if v == caddyVer || strings.HasPrefix(v, caddyVer+"-") {
			aptVer = v
			break
		}
	}
	if aptVer == "" {
		return false
	}
	return exec.CommandContext(ctx, "apt-get", append(append([]string{}, aptArgs...), "install", "-y", "-qq", "caddy="+aptVer)...).Run() == nil
}

func detectPublicIP(ctx context.Context) string {
	cli := &http.Client{Timeout: 4 * time.Second}
	for _, u := range []string{"https://api.ipify.org", "https://ifconfig.me"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		resp, err := cli.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			ip := strings.TrimSpace(string(body))
			if net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	out, err := exec.CommandContext(ctx, "hostname", "-I").Output()
	if err == nil {
		fields := strings.Fields(string(out))
		if len(fields) > 0 {
			return fields[0]
		}
	}
	return ""
}

func resolveRepoDir(explicit string) (string, error) {
	candidates := []string{}
	if strings.TrimSpace(explicit) != "" {
		candidates = append(candidates, strings.TrimSpace(explicit))
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, cwd)
	}
	candidates = append(candidates, defaultWebDir)
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "deploy", "systemd", "admin.service")); err == nil {
			return c, nil
		}
	}
	return "", &ExitError{Code: 1, Msg: "cannot locate deploy assets directory (pass --repo)"}
}

func configureSysctlAndFirewall(ctx context.Context, dryRun, tlsInternal bool, stdout io.Writer) {
	if !dryRun {
		_ = exec.CommandContext(ctx, "modprobe", "tcp_bbr").Run()
		if _, err := os.Stat("/etc/modules-load.d"); err == nil {
			_ = os.WriteFile("/etc/modules-load.d/bbr.conf", []byte("tcp_bbr\n"), 0o644)
		}
		if _, err := os.Stat("/etc/sysctl.d"); err == nil {
			const sysctlConf = "net.core.default_qdisc = fq\n" +
				"net.ipv4.tcp_congestion_control = bbr\n" +
				"net.core.rmem_max = 16777216\n" +
				"net.core.wmem_max = 16777216\n" +
				"net.core.rmem_default = 1048576\n" +
				"net.core.wmem_default = 1048576\n" +
				"net.ipv4.tcp_rmem = 4096 131072 16777216\n" +
				"net.ipv4.tcp_wmem = 4096 131072 16777216\n" +
				"net.ipv4.udp_rmem_min = 16384\n" +
				"net.ipv4.udp_wmem_min = 16384\n" +
				"net.ipv4.tcp_mtu_probing = 1\n" +
				"net.ipv4.tcp_fastopen = 3\n" +
				"net.ipv4.tcp_slow_start_after_idle = 0\n" +
				"net.ipv4.tcp_notsent_lowat = 16384\n" +
				"net.core.netdev_max_backlog = 16384\n" +
				"net.ipv4.tcp_max_syn_backlog = 8192\n"
			_ = os.WriteFile("/etc/sysctl.d/99-ownline-net.conf", []byte(sysctlConf), 0o644)
			_ = exec.CommandContext(ctx, "sysctl", "-p", "/etc/sysctl.d/99-ownline-net.conf").Run()
		}
	}
	if _, err := exec.LookPath("ufw"); err == nil {
		if out, err := exec.CommandContext(ctx, "ufw", "status").Output(); err == nil && strings.Contains(string(out), "Status: active") {
			if !tlsInternal {
				_ = runCmd(ctx, dryRun, stdout, "ufw", "allow", "80/tcp")
			}
			for _, p := range []string{"443/tcp", "443/udp", "8443/tcp"} {
				_ = runCmd(ctx, dryRun, stdout, "ufw", "allow", p)
			}
		}
	}
	if _, err := exec.LookPath("firewall-cmd"); err == nil && defaultServiceActive("firewalld") {
		if !tlsInternal {
			_ = runCmd(ctx, dryRun, stdout, "firewall-cmd", "--permanent", "--add-port=80/tcp")
		}
		_ = runCmd(ctx, dryRun, stdout, "firewall-cmd", "--permanent", "--add-port=443/tcp", "--add-port=443/udp", "--add-port=8443/tcp")
		_ = runCmd(ctx, dryRun, stdout, "firewall-cmd", "--reload")
	}
}

func publishCaddyfileAtomic(ctx context.Context, dataDir, caddyPath, domain, passHash, setupJob string, tlsInternal bool) error {
	// Persist initial password marker BEFORE publishing Caddyfile.
	markerPath := filepath.Join(dataDir, ".initial-password-required")
	if err := store.AtomicWriteFile(markerPath, []byte("1\n"), 0o600); err != nil {
		return err
	}
	rendered := httpapi.RenderCanonicalCaddyfile(domain, passHash, setupJob, tlsInternal)
	dir := filepath.Dir(caddyPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ownline-Caddyfile-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.WriteString(rendered); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, "caddy", "validate", "--config", tmpPath, "--adapter", "caddyfile").CombinedOutput(); err != nil {
		return fmt.Errorf("caddy validate failed: %s", strings.TrimSpace(string(out)))
	}
	if _, err := user.LookupGroup("caddy"); err == nil {
		chownRootGroup(tmpPath, "caddy")
		_ = os.Chmod(tmpPath, 0o640)
	} else {
		_ = os.Chmod(tmpPath, 0o644)
	}
	if err := os.Rename(tmpPath, caddyPath); err != nil {
		return err
	}
	cleanupTmp = false
	if df, err := os.Open(dir); err == nil {
		_ = df.Sync()
		_ = df.Close()
	}
	return nil
}

// Run executes the full 10-stage host installation (or safe uninstallation) in pure Go.
func Run(ctx context.Context, cfg Config, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	progress := func(stage string) {
		if cfg.SetupJob != "" {
			fmt.Fprintf(stdout, "\n__OWNLINE_STAGE_V1__:%s\n", stage)
		}
	}

	if cfg.Uninstall {
		fmt.Fprintln(stdout, "\n==> Uninstalling OwnLine services...")
		res, err := upgrader.Uninstall(ctx, upgrader.UninstallOptions{
			Root:   "/",
			Purge:  cfg.Purge,
			DryRun: cfg.DryRun,
		})
		if err != nil {
			return &ExitError{Code: 1, Msg: "uninstall safety check failed: " + err.Error()}
		}
		if res.DryRun {
			fmt.Fprintln(stdout, "  [ok] provenance dry-run verified")
		} else if res.Purged {
			fmt.Fprintln(stdout, "  [ok] services and data purged")
		} else {
			fmt.Fprintln(stdout, "  [ok] services removed; config and data preserved")
		}
		return nil
	}

	caddyPreexisting := false
	if _, err := os.Stat(defaultCaddyfile); err == nil {
		caddyPreexisting = true
	}

	progress("preflight")
	fmt.Fprintln(stdout, "\n==> 0/10 Preflight checks")
	if os.Geteuid() != 0 {
		return &ExitError{Code: 1, Msg: "root privileges required"}
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return &ExitError{Code: 1, Msg: "systemd is required"}
	}
	if _, err := exec.LookPath("apt-get"); err != nil {
		return &ExitError{Code: 1, Msg: "only Debian / Ubuntu (apt-get) is supported"}
	}
	if !cfg.DryRun && cfg.SetupJob == "" {
		if msg, conflict := CheckInstallationConflict("/", nil); conflict {
			return &ExitError{Code: 1, Msg: msg + "; aborting to protect existing services"}
		}
	}
	sbArch := runtime.GOARCH
	if sbArch != "amd64" && sbArch != "arm64" {
		return &ExitError{Code: 1, Msg: "unsupported architecture: " + sbArch}
	}
	deps, err := contracts.LoadDependencies()
	if err != nil {
		return &ExitError{Code: 1, Msg: "load embedded dependencies contract: " + err.Error()}
	}
	sbComp, okSB := deps.Components["sing-box"]
	cdComp, okCD := deps.Components["caddy"]
	if !okSB || !okCD {
		return &ExitError{Code: 1, Msg: "incomplete dependencies contract"}
	}
	if freeMB, err := diskFreeMB("/"); err == nil && freeMB < 500 {
		return &ExitError{Code: 1, Msg: fmt.Sprintf("insufficient disk space (%dMB < 500MB)", freeMB)}
	}
	if !cfg.DryRun {
		if _, err := CheckDeliveryHTTPStatus(ctx, "https://www.google.com/generate_204", ""); err != nil {
			if _, err2 := CheckDeliveryHTTPStatus(ctx, "https://cloudflare.com/cdn-cgi/trace", ""); err2 != nil {
				fmt.Fprintln(stdout, "  [warn] public connectivity probe failed; continuing")
			}
		}
	}
	repoDir, err := resolveRepoDir(cfg.RepoDir)
	if err != nil {
		return err
	}

	progress("dependencies")
	fmt.Fprintln(stdout, "\n==> 1/10 System dependencies & Caddy")
	if err := installSystemPackages(ctx, cfg.DryRun, sbArch, stdout, stderr); err != nil {
		return err
	}
	if !cfg.DryRun {
		if err := installCaddyIfMissing(ctx, repoDir, sbArch, cdComp, stdout); err != nil {
			return err
		}
		ensureSystemUser("caddy", "/var/lib/caddy", false)
		for _, d := range []string{
			"/var/lib/caddy", "/var/lib/caddy/.local", "/var/lib/caddy/.local/share",
			"/var/lib/caddy/.local/share/caddy", "/var/lib/caddy/.config", "/var/lib/caddy/.config/caddy",
		} {
			_ = os.MkdirAll(d, 0o700)
			chownUserGroup(d, "caddy", "caddy")
			_ = os.Chmod(d, 0o700)
		}
		out, err := exec.CommandContext(ctx, "caddy", "version").Output()
		if err != nil || !parseVersionGTE(string(out), 2, 8) {
			return &ExitError{Code: 1, Msg: "Caddy 2.8+ is required"}
		}
	}

	progress("core")
	fmt.Fprintf(stdout, "\n==> 2/10 Install & verify sing-box %s\n", sbComp.Version)
	if !cfg.DryRun {
		_ = os.MkdirAll(filepath.Join(defaultSingBox, "pkg"), 0o755)
		sumsContent := fmt.Sprintf("%s  sing-box-%s-linux-amd64.tar.gz\n%s  sing-box-%s-linux-arm64.tar.gz\n",
			sbComp.Checksums["amd64"], sbComp.Version, sbComp.Checksums["arm64"], sbComp.Version)
		_ = os.WriteFile(filepath.Join(defaultSingBox, "pkg", "SHA256SUMS"), []byte(sumsContent), 0o644)
		sbBin := filepath.Join(defaultSingBox, "sing-box")
		if st, err := os.Stat(sbBin); err != nil || st.Mode()&0o111 == 0 {
			expectedSHA := sbComp.Checksums[sbArch]
			cachedPkg := filepath.Join(defaultSingBox, "pkg", fmt.Sprintf("sing-box-%s-linux-%s.tar.gz", sbComp.Version, sbArch))
			preStaged := filepath.Join(repoDir, "packages", fmt.Sprintf("sing-box-%s-linux-%s.tar.gz", sbComp.Version, sbArch))
			if _, err := os.Stat(preStaged); err == nil {
				if err := copyFileAtomic(preStaged, cachedPkg, 0o644); err != nil {
					return &ExitError{Code: 83, Msg: err.Error()}
				}
			} else if ok, _ := VerifyFileHash(cachedPkg, "sha256", expectedSHA); !ok {
				url := fmt.Sprintf("https://github.com/SagerNet/sing-box/releases/download/v%s/sing-box-%s-linux-%s.tar.gz", sbComp.Version, sbComp.Version, sbArch)
				if err := fetchVerified(ctx, url, "sha256", expectedSHA, cachedPkg); err != nil {
					return &ExitError{Code: 83, Msg: "unable to fetch verified sing-box"}
				}
			}
			if ok, _ := VerifyFileHash(cachedPkg, "sha256", expectedSHA); !ok {
				_ = os.Remove(cachedPkg)
				return &ExitError{Code: 83, Msg: "sing-box sha256 mismatch"}
			}
			_ = os.Chmod(cachedPkg, 0o644)
			if err := extractTarGzStrip1(cachedPkg, defaultSingBox); err != nil {
				return &ExitError{Code: 83, Msg: "extract sing-box failed: " + err.Error()}
			}
			_ = os.Chmod(sbBin, 0o755)
		}
		_ = os.MkdirAll("/root/.ssh", 0o700)
		if _, err1 := os.Stat("/root/.ssh/node_ctl"); err1 != nil {
			_ = os.Remove("/root/.ssh/node_ctl")
			_ = os.Remove("/root/.ssh/node_ctl.pub")
			_ = exec.CommandContext(ctx, "ssh-keygen", "-t", "ed25519", "-N", "", "-C", "ownline-node-ctl", "-f", "/root/.ssh/node_ctl").Run()
		}
		_ = os.Chmod("/root/.ssh/node_ctl", 0o600)
		_ = os.Chmod("/root/.ssh/node_ctl.pub", 0o644)
	}

	progress("deploy")
	fmt.Fprintln(stdout, "\n==> 3/10 Deploy pure-Go control plane & web assets")
	if !cfg.DryRun {
		_ = os.MkdirAll(filepath.Join(defaultWebDir, "deploy", "systemd"), 0o755)
		_ = os.MkdirAll(defaultDataDir, 0o700)
		_ = os.Chmod(defaultDataDir, 0o700)
		if filepath.Clean(repoDir) != defaultWebDir {
			for _, wf := range []string{"index.html", "change-password.html", "backup-crypto.js", "icon.png", "qr-sub.png"} {
				src := filepath.Join(repoDir, "web", wf)
				if _, err := os.Stat(src); err == nil {
					_ = copyFileAtomic(src, filepath.Join(defaultWebDir, wf), 0o644)
				}
			}
			assetsSrc := filepath.Join(repoDir, "web", "assets")
			if st, err := os.Stat(assetsSrc); err == nil && st.IsDir() {
				_ = os.RemoveAll(filepath.Join(defaultWebDir, "assets"))
				_ = copyDirRecursive(assetsSrc, filepath.Join(defaultWebDir, "assets"))
			}
			for _, sh := range []string{"install.sh", "upgrade.sh"} {
				src := filepath.Join(repoDir, "deploy", sh)
				if _, err := os.Stat(src); err == nil {
					_ = copyFileAtomic(src, filepath.Join(defaultWebDir, "deploy", sh), 0o755)
				}
			}
			for _, u := range []string{"admin.service", "caddy.service", "sing-box.service"} {
				src := filepath.Join(repoDir, "deploy", "systemd", u)
				if _, err := os.Stat(src); err == nil {
					_ = copyFileAtomic(src, filepath.Join(defaultWebDir, "deploy", "systemd", u), 0o644)
				}
			}
		}
		ownlinedDst := filepath.Join(defaultWebDir, "ownlined")
		pkgBin := filepath.Join(repoDir, "packages", "ownlined-linux-"+sbArch)
		srcBin := pkgBin
		if _, err := os.Stat(srcBin); err != nil {
			if selfExe, eerr := os.Executable(); eerr == nil {
				srcBin = selfExe
			}
		}
		if srcBin != "" && filepath.Clean(srcBin) != ownlinedDst {
			if err := copyFileAtomic(srcBin, ownlinedDst, 0o755); err != nil {
				return &ExitError{Code: 84, Msg: "install ownlined binary failed: " + err.Error()}
			}
		}
		if exec.CommandContext(ctx, ownlinedDst, "--self-check").Run() != nil {
			return &ExitError{Code: 84, Msg: "ownlined self-check failed"}
		}
	}

	progress("address")
	fmt.Fprintln(stdout, "\n==> 4/10 Resolve public IP & panel domain")
	pubIP := "198.51.100.12"
	if !cfg.DryRun {
		pubIP = strings.TrimSpace(cfg.SetupPublicIP)
		if pubIP == "" {
			pubIP = detectPublicIP(ctx)
		}
		if pubIP == "" {
			return &ExitError{Code: 1, Msg: "unable to detect public IP"}
		}
	}
	domain := strings.TrimSpace(cfg.Domain)
	if domain == "" {
		domain = strings.ReplaceAll(pubIP, ".", "-") + ".sslip.io"
	}
	if err := validateDomainName(domain); err != nil {
		return &ExitError{Code: 1, Msg: err.Error()}
	}
	fmt.Fprintf(stdout, "  [ok] IP: %s | Domain: %s\n", pubIP, domain)

	progress("config")
	fmt.Fprintln(stdout, "\n==> 5/10 Seed local exit node config & HMAC provenance")
	if !cfg.DryRun {
		seedArgs := []string{
			"seed", "--full",
			"--pub-ip", pubIP,
			"--domain", domain,
			"--sub-token", cfg.SetupToken,
			"--data-dir", defaultDataDir,
			"--singbox-bin", filepath.Join(defaultSingBox, "sing-box"),
			"--singbox-dir", defaultSingBox,
			"--provenance-path", defaultProvPath,
		}
		if out, err := exec.CommandContext(ctx, filepath.Join(defaultWebDir, "ownlined"), seedArgs...).CombinedOutput(); err != nil {
			return &ExitError{Code: 1, Msg: "seed failed: " + strings.TrimSpace(string(out))}
		}
		ensureSystemUser("sing-box", "/nonexistent", true)
		if f, err := os.OpenFile("/var/log/sing-box.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640); err == nil {
			_ = f.Close()
		}
		chownUserGroup("/var/log/sing-box.log", "sing-box", "sing-box")
		_ = os.Chmod("/var/log/sing-box.log", 0o640)
		cfgPath := filepath.Join(defaultSingBox, "config.json")
		chownRootGroup(cfgPath, "sing-box")
		_ = os.Chmod(cfgPath, 0o640)
		hy2Key := filepath.Join(defaultSingBox, "hy2.key")
		if _, err := os.Stat(hy2Key); err == nil {
			chownRootGroup(hy2Key, "sing-box")
			_ = os.Chmod(hy2Key, 0o640)
		}
		hy2Crt := filepath.Join(defaultSingBox, "hy2.crt")
		if _, err := os.Stat(hy2Crt); err == nil {
			_ = os.Chmod(hy2Crt, 0o644)
		}
	}

	progress("tuning")
	fmt.Fprintln(stdout, "\n==> 6/10 BBR & 7/10 Firewall")
	progress("firewall")
	configureSysctlAndFirewall(ctx, cfg.DryRun, cfg.TLSInternal, stdout)

	progress("gateway")
	fmt.Fprintln(stdout, "\n==> 8/10 Render settings & Caddyfile")
	ss := core.NewSettingsStore(defaultDataDir)
	token := ""
	if cur, err := ss.LoadSettings(); err == nil {
		if t, ok := cur["sub_token"].(string); ok {
			token = strings.TrimSpace(t)
		}
	}
	if token == "" {
		token = strings.TrimSpace(cfg.SetupToken)
		if token == "" {
			token = randomHexStr(32)
		}
		if !cfg.DryRun {
			if _, err := ss.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
				cur["sub_token"] = token
				cur["domain"] = domain
				cur["sub_port"] = 8443
				return cur, nil
			}); err != nil {
				return &ExitError{Code: 1, Msg: "save settings failed: " + err.Error()}
			}
			_ = os.Chmod(ss.SettingsPath(), 0o600)
		}
	}

	panelCode := "(preserved)"
	preserveCaddy := false
	if existingRaw, err := os.ReadFile(defaultCaddyfile); err == nil {
		if (cfg.SetupJob == "" && caddyPreexisting) ||
			(cfg.SetupJob != "" && strings.Contains(string(existingRaw), "# ownline-setup-job:"+cfg.SetupJob)) {
			preserveCaddy = true
		}
	}
	if preserveCaddy {
		fmt.Fprintln(stdout, "  [warn] existing Caddyfile preserved")
	} else {
		if cfg.SetupJob == "" {
			panelCode = randomInitCode()
		}
		if !cfg.DryRun {
			passHash := cfg.SetupHash
			if cfg.SetupJob == "" {
				hashed, err := bcrypt.GenerateFromPassword([]byte(panelCode), bcrypt.DefaultCost)
				if err != nil {
					return &ExitError{Code: 1, Msg: "bcrypt hash failed: " + err.Error()}
				}
				passHash = string(hashed)
			}
			if err := publishCaddyfileAtomic(ctx, defaultDataDir, defaultCaddyfile, domain, passHash, cfg.SetupJob, cfg.TLSInternal); err != nil {
				return &ExitError{Code: 1, Msg: err.Error()}
			}
		}
	}

	progress("services")
	fmt.Fprintln(stdout, "\n==> 9/10 Start system services")
	systemdSrc := filepath.Join(repoDir, "deploy", "systemd")
	for _, u := range []string{"admin.service", "caddy.service", "sing-box.service"} {
		src := filepath.Join(systemdSrc, u)
		if _, err := os.Stat(src); err == nil {
			if cfg.DryRun {
				fmt.Fprintf(stdout, "  [dry-run] install %s -> /etc/systemd/system/%s\n", src, u)
			} else {
				_ = copyFileAtomic(src, filepath.Join("/etc/systemd/system", u), 0o644)
			}
		}
	}
	if !cfg.DryRun {
		if caddyBin, err := exec.LookPath("caddy"); err == nil && caddyBin != "" && caddyBin != "/usr/local/bin/caddy" {
			caddyUnit := "/etc/systemd/system/caddy.service"
			if raw, err := os.ReadFile(caddyUnit); err == nil {
				patched := strings.ReplaceAll(string(raw), "/usr/local/bin/caddy", caddyBin)
				_ = store.AtomicWriteFile(caddyUnit, []byte(patched), 0o644)
			}
		}
	}
	_ = runCmd(ctx, cfg.DryRun, stdout, "systemctl", "daemon-reload")
	_ = runCmd(ctx, cfg.DryRun, stdout, "systemctl", "enable", "sing-box")
	if !cfg.DryRun {
		if err := provenance.VerifyLocalAndRunSystemctl(ctx, defaultDataDir, "restart", "sing-box"); err != nil {
			return &ExitError{Code: 1, Msg: "sing-box provenance verification or start failed: " + err.Error()}
		}
	}
	_ = runCmd(ctx, cfg.DryRun, stdout, "systemctl", "enable", "--now", "admin")
	_ = runCmd(ctx, cfg.DryRun, stdout, "systemctl", "enable", "caddy")
	if !cfg.DryRun {
		if err := provenance.VerifyLocalAndRunSystemctl(ctx, defaultDataDir, "restart", "caddy"); err != nil {
			return &ExitError{Code: 1, Msg: "caddy provenance verification or start failed: " + err.Error()}
		}
	}
	fmt.Fprintln(stdout, "  [ok] all services started")

	progress("selfcheck")
	fmt.Fprintln(stdout, "\n==> 10/10 Delivery self-check")
	deliveryReady := false
	if !cfg.DryRun {
		time.Sleep(2 * time.Second)
		servicesOK := true
		for _, svc := range []string{"sing-box", "admin", "caddy"} {
			if defaultServiceActive(svc) {
				fmt.Fprintf(stdout, "  [ok] service %s active\n", svc)
			} else {
				servicesOK = false
				fmt.Fprintf(stdout, "  [warn] service %s inactive\n", svc)
			}
		}
		localOK := false
		if hexTokenRe.MatchString(token) {
			if code, err := CheckDeliveryHTTPStatus(ctx, "http://127.0.0.1:8099/s/"+token, ""); err == nil && code == 200 {
				localOK = true
				fmt.Fprintln(stdout, "  [ok] local subscription healthy (200)")
			} else {
				fmt.Fprintln(stdout, "  [warn] local subscription unverified")
			}
		}
		panelOK := false
		if CheckDeliveryDNSMatches(ctx, domain, pubIP, nil) {
			if code, err := CheckDeliveryHTTPStatus(ctx, fmt.Sprintf("https://%s:8443/", domain), fmt.Sprintf("%s:8443:%s", domain, pubIP)); err == nil && code == 401 {
				panelOK = true
				fmt.Fprintln(stdout, "  [ok] panel TLS/auth healthy (401)")
			} else {
				fmt.Fprintln(stdout, "  [warn] panel HTTPS probe unverified")
			}
		} else {
			fmt.Fprintln(stdout, "  [warn] panel DNS unverified")
		}
		deliveryReady = servicesOK && localOK && panelOK
	}

	if cfg.SetupJob == "" && cfg.DryRun {
		fmt.Fprintln(stdout, "  [warn] dry-run mode: no services modified")
	} else if cfg.SetupJob == "" {
		hdr := "Installation complete (verify panel access from another device)."
		lbl := "Candidate URL"
		if deliveryReady {
			lbl = "Panel URL"
		}
		fmt.Fprintf(stdout, "\n%s\n  %s: https://%s:8443/  |  Account: admin  |  Initial code: %s\n[Hint] Open ports: 80/tcp, 8443/tcp, 443/tcp, 443/udp\n", hdr, lbl, domain, panelCode)
	}
	return nil
}
