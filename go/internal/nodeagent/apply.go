package nodeagent

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const sharedServiceLockPath = "/run/ownline-service.lock"

// ApplyOptions controls runtime flags when applying a DesiredConfigBundle.
type ApplyOptions struct {
	QuotaPaused    bool
	CurrentDiskSHA string
}

// ConfigApplier applies a desired sing-box configuration bundle on the edge node.
type ConfigApplier interface {
	Apply(ctx context.Context, bundle DesiredConfigBundle, opts ApplyOptions) ApplyReport
}

// SystemdConfigApplier validates, hydrates, atomically swaps, and rolls back
// managed sing-box configs using core.Txn and the shared service flock.
type SystemdConfigApplier struct {
	Host           string
	ConfigPath     string
	ProvenancePath string
	LockPath       string

	CheckFn       func(ctx context.Context, cfgPath string) error
	RestartFn     func(ctx context.Context) error
	IsActiveFn    func(ctx context.Context) bool
	ChownConfigFn func(path string) error
	ChownRootFn   func(path string) error
	NowFn         func() time.Time
}

func NewSystemdConfigApplier(cfg Config) *SystemdConfigApplier {
	cfg.ApplyDefaults()
	return &SystemdConfigApplier{
		Host:           cfg.Host,
		ConfigPath:     cfg.SingBoxConfigPath,
		ProvenancePath: cfg.ProvenancePath,
		LockPath:       cfg.LockPath,
	}
}

func resolveAgentServiceLockPath(explicit, configPath string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return p
	}
	if f, err := os.OpenFile(sharedServiceLockPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Close()
		return sharedServiceLockPath
	}
	if dir := filepath.Dir(strings.TrimSpace(configPath)); dir != "" && dir != "." {
		return filepath.Join(dir, ".ownline-service.lock")
	}
	return filepath.Join(os.TempDir(), "ownline-service.lock")
}

func defaultAgentChownRootGroup(path, groupName string) error {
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

func defaultAgentChownRoot(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Chown(path, 0, 0)
}

func defaultAgentSingBoxCheck(ctx context.Context, cfgPath string) error {
	bin := "/opt/sing-box/sing-box"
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

func defaultAgentRestartSingBox(ctx context.Context) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl unavailable")
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", "restart", "sing-box").CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl restart sing-box failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func defaultAgentIsActive(ctx context.Context) bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(cctx, "systemctl", "is-active", "--quiet", "sing-box").Run() == nil
}

func extractLiveRealityPrivateKey(cfgBytes []byte) string {
	var doc map[string]any
	if err := json.Unmarshal(cfgBytes, &doc); err != nil {
		return ""
	}
	ibs, _ := doc["inbounds"].([]any)
	for _, item := range ibs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tlsMap, _ := m["tls"].(map[string]any)
		rl, _ := tlsMap["reality"].(map[string]any)
		if pk, ok := rl["private_key"].(string); ok && strings.TrimSpace(pk) != "" {
			return strings.TrimSpace(pk)
		}
	}
	return ""
}

func hydrateRealityPrivateKey(templateCfg, liveCfg []byte) ([]byte, error) {
	if !bytes.Contains(templateCfg, []byte(RealityPrivateKeyPlaceholder)) {
		return nil, errors.New("template missing reality private key placeholder")
	}
	livePriv := extractLiveRealityPrivateKey(liveCfg)
	if livePriv == "" {
		return nil, errors.New("missing local reality private key for edge hydration")
	}
	quotedKey, err := json.Marshal(livePriv)
	if err != nil || len(quotedKey) < 2 {
		return nil, errors.New("failed encoding local reality private key")
	}
	// quotedKey[1:len(quotedKey)-1] safely JSON-escapes the key for in-place replacement.
	escaped := quotedKey[1 : len(quotedKey)-1]
	return bytes.ReplaceAll(templateCfg, []byte(RealityPrivateKeyPlaceholder), escaped), nil
}

func (a *SystemdConfigApplier) now() time.Time {
	if a.NowFn != nil {
		return a.NowFn().UTC()
	}
	return time.Now().UTC()
}

func (a *SystemdConfigApplier) failReport(rev int64, diskSHA, status string, err error) ApplyReport {
	return ApplyReport{
		ConfigSHA256: diskSHA,
		Revision:     rev,
		Status:       status,
		Error:        sanitizeAgentError(err),
		AppliedAt:    a.now().Format(time.RFC3339),
	}
}

func extractHY2TLSPaths(cfgBytes []byte) (crtPath, keyPath, sni string, ok bool) {
	var doc map[string]any
	if err := json.Unmarshal(cfgBytes, &doc); err != nil {
		return "", "", "", false
	}
	ibs, _ := doc["inbounds"].([]any)
	for _, item := range ibs {
		m, isMap := item.(map[string]any)
		if !isMap {
			continue
		}
		typ, _ := m["type"].(string)
		if !strings.EqualFold(strings.TrimSpace(typ), "hysteria2") {
			continue
		}
		tlsMap, _ := m["tls"].(map[string]any)
		cp, _ := tlsMap["certificate_path"].(string)
		kp, _ := tlsMap["key_path"].(string)
		sn, _ := tlsMap["server_name"].(string)
		if strings.TrimSpace(cp) != "" && strings.TrimSpace(kp) != "" {
			if strings.TrimSpace(sn) == "" {
				sn = "www.apple.com"
			}
			return strings.TrimSpace(cp), strings.TrimSpace(kp), strings.TrimSpace(sn), true
		}
	}
	return "", "", "", false
}

func (a *SystemdConfigApplier) Apply(ctx context.Context, bundle DesiredConfigBundle, opts ApplyOptions) ApplyReport {
	if bundle.Revision <= 0 {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("invalid bundle revision"))
	}
	if len(bundle.ConfigJSON) == 0 || len(bundle.ManifestJSON) == 0 {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("missing bundle config or manifest"))
	}
	if err := bundle.ValidateSize(); err != nil {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, err)
	}

	tmplSHA := provenance.ComputeConfigSHA256(bundle.ConfigJSON)
	if tmplSHA != strings.TrimSpace(bundle.TemplateSHA256) {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("template sha256 mismatch"))
	}

	var manifest provenance.Manifest
	if err := json.Unmarshal(bundle.ManifestJSON, &manifest); err != nil {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("invalid provenance manifest json"))
	}
	if manifest.System != provenance.SystemIdentifier {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("provenance system identifier mismatch"))
	}
	if !strings.EqualFold(strings.TrimSpace(manifest.NodeID), strings.TrimSpace(a.Host)) {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("provenance node_id mismatch"))
	}
	if manifest.InstalledAt <= 0 {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("provenance installed_at missing"))
	}
	sig := strings.TrimSpace(manifest.Signature)
	if len(sig) != 64 {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("provenance signature invalid length"))
	}
	if _, err := hex.DecodeString(sig); err != nil {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("provenance signature invalid hex"))
	}

	if !bundle.PreserveRealityKey {
		if strings.TrimSpace(bundle.ConfigSHA256) == "" || bundle.ConfigSHA256 != tmplSHA {
			return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("config sha256 mismatch"))
		}
		if manifest.ConfigSHA256 != bundle.ConfigSHA256 {
			return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("manifest config_sha256 mismatch"))
		}
	} else {
		if manifest.ConfigSHA256 != tmplSHA {
			return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, errors.New("manifest template config_sha256 mismatch"))
		}
	}

	lockPath := resolveAgentServiceLockPath(a.LockPath, a.ConfigPath)
	var report ApplyReport
	lockErr := store.WithFileLockCtx(ctx, strings.TrimSuffix(lockPath, ".lock"), func(string) error {
		prevCfg, cfgErr := os.ReadFile(a.ConfigPath)
		hadPrevCfg := cfgErr == nil
		if cfgErr != nil && !os.IsNotExist(cfgErr) {
			report = a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusFailed, cfgErr)
			return nil
		}
		diskSHA := opts.CurrentDiskSHA
		if hadPrevCfg {
			diskSHA = provenance.ComputeConfigSHA256(prevCfg)
		}

		finalCfg := bundle.ConfigJSON
		if bundle.PreserveRealityKey {
			hydrated, herr := hydrateRealityPrivateKey(bundle.ConfigJSON, prevCfg)
			if herr != nil {
				report = a.failReport(bundle.Revision, diskSHA, ApplyStatusFailed, herr)
				return nil
			}
			finalCfg = hydrated
		}
		finalCfgSHA := provenance.ComputeConfigSHA256(finalCfg)

		prevManifest, manErr := os.ReadFile(a.ProvenancePath)
		hadPrevManifest := manErr == nil
		if manErr != nil && !os.IsNotExist(manErr) {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusFailed, manErr)
			return nil
		}

		checkFn := a.CheckFn
		if checkFn == nil {
			checkFn = defaultAgentSingBoxCheck
		}
		restartFn := a.RestartFn
		if restartFn == nil {
			restartFn = defaultAgentRestartSingBox
		}
		isActiveFn := a.IsActiveFn
		if isActiveFn == nil {
			isActiveFn = defaultAgentIsActive
		}
		chownCfgFn := a.ChownConfigFn
		if chownCfgFn == nil {
			chownCfgFn = func(p string) error { return defaultAgentChownRootGroup(p, "sing-box") }
		}
		chownRootFn := a.ChownRootFn
		if chownRootFn == nil {
			chownRootFn = defaultAgentChownRoot
		}

		// Stage HY2 self-signed cert/key pair when missing on disk so first-time
		// HY2 enable on a VLESS-only remote node passes sing-box check atomically.
		var hy2CrtPath, hy2KeyPath string
		var hy2CertPEM, hy2KeyPEM []byte
		var hadPrevCrt, hadPrevKey bool
		var prevCrt, prevKey []byte
		checkCfg := finalCfg
		if crtPath, keyPath, sni, hasHY2 := extractHY2TLSPaths(finalCfg); hasHY2 {
			_, e1 := os.Stat(crtPath)
			_, e2 := os.Stat(keyPath)
			if e1 != nil || e2 != nil {
				certPEM, keyPEM, cerr := core.GenerateSelfSignedCertPEM(sni)
				if cerr != nil {
					report = a.failReport(bundle.Revision, diskSHA, ApplyStatusFailed, fmt.Errorf("generate hy2 cert: %w", cerr))
					return nil
				}
				hy2CrtPath = crtPath
				hy2KeyPath = keyPath
				hy2CertPEM = certPEM
				hy2KeyPEM = keyPEM
				if b, rerr := os.ReadFile(hy2CrtPath); rerr == nil {
					hadPrevCrt = true
					prevCrt = b
				}
				if b, rerr := os.ReadFile(hy2KeyPath); rerr == nil {
					hadPrevKey = true
					prevKey = b
				}
			}
		}

		cfgDir := filepath.Dir(a.ConfigPath)
		if mkErr := os.MkdirAll(cfgDir, 0o755); mkErr != nil {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, mkErr)
			return nil
		}
		if len(hy2CertPEM) > 0 {
			tmpCrt, cerr := os.CreateTemp(cfgDir, ".hy2.crt.stage-*")
			if cerr != nil {
				report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, cerr)
				return nil
			}
			tmpCrtPath := tmpCrt.Name()
			_ = tmpCrt.Close()
			defer os.Remove(tmpCrtPath)
			if werr := store.AtomicWriteFile(tmpCrtPath, hy2CertPEM, 0o644); werr != nil {
				report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, werr)
				return nil
			}
			tmpKey, kerr := os.CreateTemp(cfgDir, ".hy2.key.stage-*")
			if kerr != nil {
				report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, kerr)
				return nil
			}
			tmpKeyPath := tmpKey.Name()
			_ = tmpKey.Close()
			defer os.Remove(tmpKeyPath)
			if werr := store.AtomicWriteFile(tmpKeyPath, hy2KeyPEM, 0o600); werr != nil {
				report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, werr)
				return nil
			}
			checkCfg = bytes.ReplaceAll(checkCfg, []byte(hy2CrtPath), []byte(tmpCrtPath))
			checkCfg = bytes.ReplaceAll(checkCfg, []byte(hy2KeyPath), []byte(tmpKeyPath))
		}

		// Pre-disk sing-box check: failures never touch live files or restart sing-box.
		tmp, terr := os.CreateTemp(cfgDir, ".config.pull.*.json")
		if terr != nil {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, terr)
			return nil
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		if _, werr := tmp.Write(checkCfg); werr != nil {
			_ = tmp.Close()
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, werr)
			return nil
		}
		if cerr := tmp.Chmod(0o640); cerr != nil {
			_ = tmp.Close()
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, cerr)
			return nil
		}
		if cerr := tmp.Close(); cerr != nil {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, cerr)
			return nil
		}
		if cerr := checkFn(ctx, tmpPath); cerr != nil {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, cerr)
			return nil
		}

		var tx core.Txn
		defer func() {
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer rbCancel()
			_ = tx.Rollback(rbCtx)
		}()

		var restartAttempted bool
		// Step 0: arm restart rollback FIRST so LIFO unwind restores manifest,
		// config.json, and HY2 TLS material BEFORE restarting sing-box on prevCfg.
		err := tx.Do(ctx, "arm_restart_rollback", nil, func(rbCtx context.Context) error {
			if !restartAttempted {
				return nil
			}
			if rerr := restartFn(rbCtx); rerr != nil {
				return rerr
			}
			if !isActiveFn(rbCtx) {
				return errors.New("sing-box not active after rollback restart")
			}
			return nil
		})

		restoreFile := func(path string, prev []byte, had bool, mode os.FileMode, prep func(string) error) error {
			if had {
				return store.AtomicWriteFileWithPrepare(path, prev, mode, prep)
			}
			if rerr := os.Remove(path); rerr != nil && !os.IsNotExist(rerr) {
				return rerr
			}
			return nil
		}

		if err == nil && len(hy2CertPEM) > 0 {
			err = tx.Do(ctx, "write_hy2_crt", func(context.Context) error {
				return store.AtomicWriteFileWithPrepare(hy2CrtPath, hy2CertPEM, 0o644, chownCfgFn)
			}, func(context.Context) error {
				return restoreFile(hy2CrtPath, prevCrt, hadPrevCrt, 0o644, chownCfgFn)
			})
		}

		if err == nil && len(hy2KeyPEM) > 0 {
			err = tx.Do(ctx, "write_hy2_key", func(context.Context) error {
				return store.AtomicWriteFileWithPrepare(hy2KeyPath, hy2KeyPEM, 0o640, chownCfgFn)
			}, func(context.Context) error {
				return restoreFile(hy2KeyPath, prevKey, hadPrevKey, 0o640, chownCfgFn)
			})
		}

		if err == nil {
			err = tx.Do(ctx, "write_config", func(context.Context) error {
				return store.AtomicWriteFileWithPrepare(a.ConfigPath, finalCfg, 0o640, chownCfgFn)
			}, func(context.Context) error {
				return restoreFile(a.ConfigPath, prevCfg, hadPrevCfg, 0o640, chownCfgFn)
			})
		}

		if err == nil {
			err = tx.Do(ctx, "write_manifest", func(context.Context) error {
				return store.AtomicWriteFileWithPrepare(a.ProvenancePath, bundle.ManifestJSON, 0o600, chownRootFn)
			}, func(context.Context) error {
				return restoreFile(a.ProvenancePath, prevManifest, hadPrevManifest, 0o600, chownRootFn)
			})
		}

		if err == nil && !opts.QuotaPaused {
			err = tx.Do(ctx, "restart_and_verify", func(c context.Context) error {
				restartAttempted = true
				if rerr := restartFn(c); rerr != nil {
					return rerr
				}
				if !isActiveFn(c) {
					return errors.New("sing-box not active after restart")
				}
				return nil
			}, nil)
		}

		if err != nil {
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			rbErr := tx.Rollback(rbCtx)
			rbCancel()
			if rbErr != nil {
				err = errors.Join(err, fmt.Errorf("rollback error: %w", rbErr))
			}
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, err)
			return nil
		}

		tx.Commit()
		report = ApplyReport{
			ConfigSHA256:          finalCfgSHA,
			AppliedTemplateSHA256: tmplSHA,
			Revision:              bundle.Revision,
			Status:                ApplyStatusApplied,
			AppliedAt:             a.now().Format(time.RFC3339),
		}
		return nil
	})
	if lockErr != nil {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusRolledBack, fmt.Errorf("service lock failed: %w", lockErr))
	}
	return report
}
