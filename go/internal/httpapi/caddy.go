package httpapi

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"golang.org/x/crypto/bcrypt"
)

var (
	validUsernameRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	validDomainRe    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
	caddyBasicAuthRe = regexp.MustCompile(`(?s)(basic_auth\s*\{[^}]*?)([A-Za-z0-9_.-]{1,64})\s+(\$2[aby]\$\d+\$[./A-Za-z0-9]{53})`)
	caddySiteRe      = regexp.MustCompile(`(?m)^https://([^\s:{]+)(:\d+)?\s*\{`)
)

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
	if err := store.AtomicWriteFile(caddyPath, desired, 0o640); err != nil {
		return err
	}
	_ = provenance.VerifyLocalAndRunSystemctl(ctx, dataDir, "reload", "caddy")
	return nil
}

func updateCaddyCredentials(ctx context.Context, dataDir, caddyPath, currentPass, newPass, newUser string) (string, error) {
	raw, err := os.ReadFile(caddyPath)
	if err != nil {
		return "", err
	}
	cfg := string(raw)
	if !strings.Contains(cfg, "# ownline-managed-password-v1\n") {
		return "", fmt.Errorf("unmanaged caddyfile")
	}
	_, curUser, curHash, ok := inspectCaddyCredentials(cfg)
	if !ok {
		return "", fmt.Errorf("missing basic_auth block")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(curHash), []byte(currentPass)); err != nil {
		return "", fmt.Errorf("invalid current password")
	}
	targetUser := curUser
	if strings.TrimSpace(newUser) != "" {
		targetUser = strings.TrimSpace(newUser)
	}
	pwToHash := currentPass
	if newPass != "" {
		pwToHash = newPass
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(pwToHash), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	updated := caddyBasicAuthRe.ReplaceAllString(cfg, "${1}"+targetUser+" "+string(hashed))
	if err := validateAndReloadCaddy(ctx, dataDir, caddyPath, []byte(updated)); err != nil {
		return "", err
	}
	return targetUser, nil
}
