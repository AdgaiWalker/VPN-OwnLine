package dataplane

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// SharedServiceLockPath is the host-wide flock path serialized across OwnLine
// control-plane writers (sing-box, Caddy, repair, and nodeagent).
const SharedServiceLockPath = "/run/ownline-service.lock"

// ResolveServiceLockPath returns SharedServiceLockPath when writable, else a
// deterministic fallback under dir (or os.TempDir() if dir is empty).
func ResolveServiceLockPath(dir string) string {
	if f, err := os.OpenFile(SharedServiceLockPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Close()
		return SharedServiceLockPath
	}
	if d := strings.TrimSpace(dir); d != "" {
		return filepath.Join(d, ".ownline-service.lock")
	}
	return filepath.Join(os.TempDir(), "ownline-service.lock")
}

// ResolveServiceLockPathExplicit returns explicit when non-empty, otherwise
// delegates to ResolveServiceLockPath(dir).
func ResolveServiceLockPathExplicit(explicit, dir string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return p
	}
	return ResolveServiceLockPath(dir)
}

// WithLockPathCtx executes fn while holding an exclusive flock at lockPath.
func WithLockPathCtx(ctx context.Context, lockPath string, fn func() error) error {
	// store.WithFileLockCtx appends ".lock", so trim it to lock the exact path.
	return store.WithFileLockCtx(ctx, strings.TrimSuffix(lockPath, ".lock"), func(string) error {
		return fn()
	})
}

// WithServiceLockCtx executes fn while holding the shared service flock
// resolved against dir.
func WithServiceLockCtx(ctx context.Context, dir string, fn func() error) error {
	return WithLockPathCtx(ctx, ResolveServiceLockPath(dir), fn)
}

// ChownRootGroup sets path ownership to root:<groupName>. It is a no-op when
// the current process is not running as root.
func ChownRootGroup(path, groupName string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	grp, err := user.LookupGroup(groupName)
	if err != nil {
		return fmt.Errorf("lookup group %s: %w", groupName, err)
	}
	gid, err := strconv.Atoi(grp.Gid)
	if err != nil {
		return fmt.Errorf("parse gid for group %s: %w", groupName, err)
	}
	if err := os.Chown(path, 0, gid); err != nil {
		return fmt.Errorf("chown %s to root:%s: %w", path, groupName, err)
	}
	return nil
}

// ChownRoot sets path ownership to root:root. It is a no-op when the current
// process is not running as root.
func ChownRoot(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Chown(path, 0, 0)
}

// DefaultSingBoxCheck validates cfgPath using `<singBoxDir>/sing-box check -c`
// (falling back to /opt/sing-box/sing-box or PATH).
func DefaultSingBoxCheck(ctx context.Context, singBoxDir, cfgPath string) error {
	dir := strings.TrimSpace(singBoxDir)
	if dir == "" {
		dir = "/opt/sing-box"
	}
	bin := filepath.Join(dir, "sing-box")
	if _, err := os.Stat(bin); err != nil {
		if p, lerr := exec.LookPath("sing-box"); lerr == nil {
			bin = p
		} else {
			return errors.New("sing-box binary unavailable")
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "check", "-c", cfgPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("sing-box check failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
