package upgrader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

var managedUnits = []string{
	"ownline-upgrade-recovery.timer",
	"ownline-upgrade-recovery.service",
	"probe.timer",
	"usage-refresh.timer",
	"ipcheck.timer",
	"backup-remote.timer",
	"admin.service",
	"probe.service",
	"usage-refresh.service",
	"ipcheck.service",
	"backup-remote.service",
	"sing-box.service",
	"caddy.service",
}

// UninstallOptions configures provenance-verified safe uninstallation.
type UninstallOptions struct {
	Root   string
	Purge  bool
	DryRun bool
	Runner CommandRunner
}

// UninstallResult summarizes verified uninstall results.
type UninstallResult struct {
	OK       bool     `json:"ok"`
	DryRun   bool     `json:"dry_run,omitempty"`
	Purged   bool     `json:"purged,omitempty"`
	Services []string `json:"services"`
}

func findLocalIdentity(nodesPath string) (string, error) {
	raw, err := os.ReadFile(nodesPath)
	if err != nil {
		return "", err
	}
	var nodes []core.Node
	if err := json.Unmarshal(raw, &nodes); err != nil {
		return "", err
	}
	ids := map[string]struct{}{}
	var picked string
	for _, n := range nodes {
		if !n.Local {
			continue
		}
		if strings.EqualFold(n.Source, "external") {
			return "", errors.New("external node cannot be uninstalled")
		}
		id := strings.TrimSpace(n.ProvenanceID)
		if id == "" {
			id = strings.TrimRight(strings.ToLower(strings.TrimSpace(n.Host)), ".")
		}
		if id == "" {
			return "", errors.New("local node identity is empty")
		}
		ids[id] = struct{}{}
		picked = id
	}
	if len(ids) != 1 {
		return "", errors.New("local target identity is ambiguous")
	}
	return picked, nil
}

// Uninstall stops and removes only a provenance-verified OwnLine installation.
func Uninstall(ctx context.Context, opts UninstallOptions) (UninstallResult, error) {
	root := opts.Root
	if root == "" {
		root = "/"
	}
	runner := opts.Runner
	if runner == nil {
		runner = defaultRunner
	}

	dataDir := filepath.Join(root, "opt", "web-data")
	nodeID, err := findLocalIdentity(filepath.Join(dataDir, "nodes.json"))
	if err != nil {
		return UninstallResult{}, fmt.Errorf("ownership verification failed: %w", err)
	}
	secret, err := provenance.LoadMasterSecret(dataDir, false)
	if err != nil {
		return UninstallResult{}, fmt.Errorf("ownership verification failed: %w", err)
	}
	cfgPath := filepath.Join(root, "opt", "sing-box", "config.json")
	provPath := filepath.Join(root, "etc", "sing-box", ".evergreen-provenance.json")
	snap, err := provenance.VerifyTargetPOSIX(nodeID, secret, cfgPath, provPath, func(cmd string) (string, int, error) {
		out, rerr := runner(ctx, "bash", "-c", cmd)
		if rerr != nil {
			return string(out), 1, rerr
		}
		return string(out), 0, nil
	})
	if err != nil {
		return UninstallResult{}, fmt.Errorf("local service provenance is not verified: %w", err)
	}

	unitDir := filepath.Join(root, "etc", "systemd", "system")
	var foundUnits []string
	var unitPaths []string
	hasCore := map[string]bool{}
	for _, name := range managedUnits {
		p := filepath.Join(unitDir, name)
		st, serr := os.Lstat(p)
		if serr != nil {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return UninstallResult{}, fmt.Errorf("systemd unit %s is not a regular file", name)
		}
		foundUnits = append(foundUnits, name)
		unitPaths = append(unitPaths, p)
		hasCore[name] = true
	}
	if !hasCore["sing-box.service"] || !hasCore["admin.service"] || !hasCore["caddy.service"] {
		return UninstallResult{}, errors.New("required local service unit is missing")
	}

	if opts.DryRun {
		return UninstallResult{OK: true, DryRun: true, Services: foundUnits}, nil
	}

	var lines []string
	for _, u := range foundUnits {
		q := sshkit.ShellQuote(u)
		lines = append(lines,
			fmt.Sprintf("systemctl stop %s", q),
			fmt.Sprintf("systemctl disable %s || true", q),
		)
	}
	for _, p := range unitPaths {
		lines = append(lines, fmt.Sprintf("rm -f %s", sshkit.ShellQuote(p)))
	}
	lines = append(lines, "systemctl daemon-reload")
	if opts.Purge {
		for _, rel := range []string{"opt/web", "opt/web-data", "opt/sing-box", "opt/ownline-upgrade"} {
			lines = append(lines, fmt.Sprintf("rm -rf -- %s", sshkit.ShellQuote(filepath.Join(root, rel))))
		}
		for _, rel := range []string{"etc/caddy/Caddyfile", "etc/sing-box/.evergreen-provenance.json", "opt/.web-upgrade-journal.json"} {
			lines = append(lines, fmt.Sprintf("rm -f -- %s", sshkit.ShellQuote(filepath.Join(root, rel))))
		}
	}

	script := provenance.GuardedScript(false, snap, strings.Join(lines, "\n")+"\n", 15)
	if root != "/" {
		script = strings.ReplaceAll(script, "/run/ownline-service.lock", filepath.Join(root, "run", "ownline-service.lock"))
	}
	if out, rerr := runner(ctx, "bash", "-c", script); rerr != nil {
		return UninstallResult{}, fmt.Errorf("uninstall failed: %s", strings.TrimSpace(string(out)))
	}
	return UninstallResult{OK: true, Purged: opts.Purge, Services: foundUnits}, nil
}
