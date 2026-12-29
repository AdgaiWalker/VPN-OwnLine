package httpapi

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"golang.org/x/crypto/bcrypt"
)

var (
	validUsernameRe      = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	validDomainRe        = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
	caddyManagedMarkerRe = regexp.MustCompile(`(?m)^# ownline-managed-password-v1\r?$`)
	caddyBasicAuthRe     = regexp.MustCompile(`(?s)(basic_auth\s*\{[^}]*?)([A-Za-z0-9_.-]{1,64})\s+(\$2[aby]\$\d+\$[./A-Za-z0-9]{53})`)
	caddySiteRe          = regexp.MustCompile(`(?m)^https://(\[[^\]]+\]|[^\s:{]+)(:\d+)?\s*\{`)
	caddyTLSIntRe        = regexp.MustCompile(`(?m)^[ \t]*tls\s+internal[ \t]*\r?\n`)

	bcryptCost       = 14
	reloadCaddyFn    = defaultReloadCaddy
	chownCaddyFileFn = func(path string) error {
		chownRootGroup(path, "caddy")
		return nil
	}
	bcryptGenerateFn = func(pw []byte, cost int) ([]byte, error) {
		return bcrypt.GenerateFromPassword(pw, cost)
	}
)

func defaultReloadCaddy(ctx context.Context, dataDir string) error {
	if os.Getenv("LADDER_SKIP_SYSTEMCTL") == "1" {
		return nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	if _, err := os.Stat("/etc/systemd/system/caddy.service"); err != nil {
		if _, err2 := os.Stat("/lib/systemd/system/caddy.service"); err2 != nil {
			return nil
		}
	}
	return provenance.VerifyLocalAndRunSystemctl(ctx, dataDir, "reload", "caddy")
}

func chownRootGroup(path, groupName string) {
	if os.Geteuid() != 0 {
		return
	}
	grp, err := user.LookupGroup(groupName)
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(grp.Gid)
	if err != nil {
		return
	}
	_ = os.Chown(path, 0, gid)
}

func inspectCaddyCredentials(cfg string) (domain, user, hash string, ok bool) {
	if sm := caddySiteRe.FindStringSubmatch(cfg); len(sm) >= 2 {
		domain = sm[1]
	}
	if m := caddyBasicAuthRe.FindStringSubmatch(cfg); len(m) == 4 {
		return domain, m[2], m[3], true
	}
	return domain, "", "", false
}

func validateAndReloadCaddy(ctx context.Context, dataDir, caddyPath string, desired []byte) error {
	dir := filepath.Dir(caddyPath)
	prevBytes, hadPrevErr := os.ReadFile(caddyPath)
	hadPrev := hadPrevErr == nil

	tmp, err := os.CreateTemp(dir, ".ownline-caddy-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(desired); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Sync()
	_ = tmp.Close()
	if caddyBin, err := exec.LookPath("caddy"); err == nil && caddyBin != "" {
		vctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, verr := exec.CommandContext(vctx, caddyBin, "validate", "--config", tmpPath, "--adapter", "caddyfile").CombinedOutput()
		cancel()
		if verr != nil {
			return fmt.Errorf("caddy validate failed: %s", strings.TrimSpace(string(out)))
		}
	}
	if err := store.AtomicWriteFileWithPrepare(caddyPath, desired, 0o640, chownCaddyFileFn); err != nil {
		return err
	}

	if err := reloadCaddyFn(ctx, dataDir); err != nil {
		if hadPrev {
			_ = store.AtomicWriteFileWithPrepare(caddyPath, prevBytes, 0o640, chownCaddyFileFn)
			_ = reloadCaddyFn(ctx, dataDir)
		}
		return fmt.Errorf("caddy reload failed (rolled back): %w", err)
	}
	return nil
}

func updateCaddyCredentials(ctx context.Context, dataDir, caddyPath, currentPass, newPass, newUser string) (string, error) {
	var curHash string
	if err := store.WithFileLock(caddyPath, func(lockedPath string) error {
		raw, err := os.ReadFile(lockedPath)
		if err != nil {
			return err
		}
		cfg := string(raw)
		if !caddyManagedMarkerRe.MatchString(cfg) {
			return fmt.Errorf("unmanaged caddyfile")
		}
		var ok bool
		_, _, curHash, ok = inspectCaddyCredentials(cfg)
		if !ok {
			return fmt.Errorf("missing basic_auth block")
		}
		return nil
	}); err != nil {
		return "", err
	}

	// Perform slow bcrypt verification and hashing outside the Caddyfile lock so
	// concurrent domain/certificate operations are never blocked.
	if err := bcrypt.CompareHashAndPassword([]byte(curHash), []byte(currentPass)); err != nil {
		return "", fmt.Errorf("invalid current password")
	}
	pwToHash := currentPass
	if newPass != "" {
		pwToHash = newPass
	}
	hashed, err := bcryptGenerateFn([]byte(pwToHash), bcryptCost)
	if err != nil {
		return "", err
	}
	hashLiteral := string(hashed)

	var targetUser string
	err = store.WithFileLock(caddyPath, func(lockedPath string) error {
		raw, err := os.ReadFile(lockedPath)
		if err != nil {
			return err
		}
		cfg := string(raw)
		if !caddyManagedMarkerRe.MatchString(cfg) {
			return fmt.Errorf("unmanaged caddyfile")
		}
		_, latestUser, latestHash, ok := inspectCaddyCredentials(cfg)
		if !ok {
			return fmt.Errorf("missing basic_auth block")
		}
		if latestHash != curHash {
			if err := bcrypt.CompareHashAndPassword([]byte(latestHash), []byte(currentPass)); err != nil {
				return fmt.Errorf("invalid current password")
			}
		}
		targetUser = latestUser
		if strings.TrimSpace(newUser) != "" {
			targetUser = strings.TrimSpace(newUser)
		}
		// Use ReplaceAllStringFunc so '$' characters in the bcrypt hash are NEVER expanded as regex group refs.
		updated := caddyBasicAuthRe.ReplaceAllStringFunc(cfg, func(match string) string {
			sub := caddyBasicAuthRe.FindStringSubmatch(match)
			if len(sub) != 4 {
				return match
			}
			return sub[1] + targetUser + " " + hashLiteral
		})
		return validateAndReloadCaddy(ctx, dataDir, lockedPath, []byte(updated))
	})
	if err != nil {
		return "", err
	}
	return targetUser, nil
}

func parseDomainOrIP(raw string) (host string, isIP bool, ok bool) {
	dom := strings.TrimSpace(raw)
	low := strings.ToLower(dom)
	if strings.HasPrefix(low, "https://") {
		dom = dom[len("https://"):]
	} else if strings.HasPrefix(low, "http://") {
		dom = dom[len("http://"):]
	}
	if idx := strings.IndexAny(dom, "/?#"); idx >= 0 {
		dom = dom[:idx]
	}
	dom = strings.TrimSpace(dom)
	if dom == "" {
		return "", false, false
	}
	if strings.HasPrefix(dom, "[") {
		if h, _, err := net.SplitHostPort(dom); err == nil {
			dom = h
		} else if strings.HasSuffix(dom, "]") {
			dom = dom[1 : len(dom)-1]
		} else {
			return "", false, false
		}
		if ip := net.ParseIP(dom); ip != nil {
			return ip.String(), true, true
		}
		return "", false, false
	}
	if ip := net.ParseIP(dom); ip != nil {
		return ip.String(), true, true
	}
	if h, _, err := net.SplitHostPort(dom); err == nil {
		dom = h
	}
	dom = strings.ToLower(strings.TrimRight(strings.TrimSpace(dom), "."))
	if ip := net.ParseIP(dom); ip != nil {
		return ip.String(), true, true
	}
	if validDomainRe.MatchString(dom) {
		return dom, false, true
	}
	return "", false, false
}

func formatCaddySiteHost(domain string) string {
	d := strings.TrimSpace(domain)
	if strings.HasPrefix(d, "[") && strings.HasSuffix(d, "]") {
		return d
	}
	if ip := net.ParseIP(d); ip != nil && ip.To4() == nil {
		return "[" + ip.String() + "]"
	}
	return d
}

func rewriteCaddyDomain(raw, domain string, forceTLSInternal bool) string {
	siteHost := formatCaddySiteHost(domain)
	eol := "\n"
	if strings.Contains(raw, "\r\n") {
		eol = "\r\n"
	}
	updated := caddySiteRe.ReplaceAllStringFunc(raw, func(match string) string {
		sub := caddySiteRe.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		return "https://" + siteHost + sub[2] + " {"
	})
	if forceTLSInternal {
		if !caddyTLSIntRe.MatchString(updated) {
			updated = caddySiteRe.ReplaceAllStringFunc(updated, func(match string) string {
				return match + eol + "\ttls internal"
			})
		}
	} else {
		updated = caddyTLSIntRe.ReplaceAllString(updated, "")
	}
	return updated
}

// RenderCanonicalCaddyfile renders the hardened OwnLine Caddyfile for IP or custom-domain deployments.
func RenderCanonicalCaddyfile(domain, passHash, setupJob string, tlsInternal bool) string {
	tlsLine := ""
	if tlsInternal {
		tlsLine = "\ttls internal\n"
	}
	siteHost := formatCaddySiteHost(domain)
	return fmt.Sprintf(`# ownline-setup-job:%s
# ownline-managed-password-v1
{
	auto_https disable_redirects
	servers {
		protocols h1 h2
	}
}

(app) {
	encode zstd gzip
	header -Server
	header X-Content-Type-Options "nosniff"
	header X-Frame-Options "DENY"
	header Referrer-Policy "no-referrer"
	handle_errors {
		header -Server
	}

	redir /p / 308
	redir /p/* / 308

	handle /s/* {
		reverse_proxy 127.0.0.1:8099
	}

	handle /join/* {
		reverse_proxy 127.0.0.1:8099
	}

	@blocked path /sub*
	handle @blocked {
		respond 404
	}

	handle /change-password {
		basic_auth {
			admin %s
		}
		root * /opt/web
		header Cache-Control "no-cache, private"
		rewrite * /change-password.html
		file_server
	}

	handle /api/password/* {
		basic_auth {
			admin %s
		}
		reverse_proxy 127.0.0.1:8099
	}

	handle_path /api/* {
		basic_auth {
			admin %s
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		reverse_proxy 127.0.0.1:8099
	}

	@sensitive path /tc.json /nodes.json /fleet_state.json /retired-nodes-*.json
	handle @sensitive {
		respond 404
	}

	@pubjson path /status.json /servers.json /usage.json /quota.json /traffic_stats.json
	handle @pubjson {
		basic_auth {
			admin %s
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		header Cache-Control "no-store"
		reverse_proxy 127.0.0.1:8099
	}

	@immutableAssets path /assets/*.js /assets/*.css
	handle @immutableAssets {
		basic_auth {
			admin %s
		}
		header Cache-Control "public, max-age=31536000, immutable"
		root * /opt/web
		file_server
	}

	handle {
		basic_auth {
			admin %s
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		header Cache-Control "no-cache, private"
		root * /opt/web
		file_server
	}
}

https://%s:8443 {
%s	import app
}
`, setupJob, passHash, passHash, passHash, passHash, passHash, passHash, siteHost, tlsLine)
}
