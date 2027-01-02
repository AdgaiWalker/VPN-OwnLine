package dataplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// ErrStateReconcileRequired is returned when a live config swap fails and
// automatic rollback cannot restore a verified consistent state.
var ErrStateReconcileRequired = errors.New("state reconcile required")

// HY2TLSPair represents a Hysteria2 certificate and private key pair to be
// staged and committed transactionally alongside sing-box config.json.
type HY2TLSPair struct {
	CertPath string
	KeyPath  string
	CertPEM  []byte
	KeyPEM   []byte
}

// HY2TLSRef describes a Hysteria2 TLS material path referenced in config.json.
type HY2TLSRef struct {
	CertPath string
	KeyPath  string
	SNI      string
}

// ExtractAllHY2TLSPaths returns all unique Hysteria2 cert/key references from
// a sing-box configuration JSON document.
func ExtractAllHY2TLSPaths(cfgBytes []byte) []HY2TLSRef {
	var doc map[string]any
	if err := json.Unmarshal(cfgBytes, &doc); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []HY2TLSRef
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
		cp = strings.TrimSpace(cp)
		kp = strings.TrimSpace(kp)
		if cp == "" || kp == "" {
			continue
		}
		if strings.TrimSpace(sn) == "" {
			sn = "www.apple.com"
		}
		dedup := cp + "|" + kp
		if seen[dedup] {
			continue
		}
		seen[dedup] = true
		out = append(out, HY2TLSRef{CertPath: cp, KeyPath: kp, SNI: strings.TrimSpace(sn)})
	}
	return out
}

// StageMissingHY2Pairs generates self-signed cert/key PEM pairs for any
// Hysteria2 inbound whose certificate or key file is missing on disk.
func StageMissingHY2Pairs(cfgBytes []byte) ([]HY2TLSPair, error) {
	var pairs []HY2TLSPair
	for _, ref := range ExtractAllHY2TLSPaths(cfgBytes) {
		_, e1 := os.Stat(ref.CertPath)
		_, e2 := os.Stat(ref.KeyPath)
		if e1 == nil && e2 == nil {
			continue
		}
		certPEM, keyPEM, err := core.GenerateSelfSignedCertPEM(ref.SNI)
		if err != nil {
			return nil, fmt.Errorf("generate hy2 cert: %w", err)
		}
		pairs = append(pairs, HY2TLSPair{
			CertPath: ref.CertPath,
			KeyPath:  ref.KeyPath,
			CertPEM:  certPEM,
			KeyPEM:   keyPEM,
		})
	}
	return pairs, nil
}

// CheckSingBoxConfig stages cfgBytes (and any pending HY2 TLS pairs) into
// temporary files under stageDir and validates them via checkFn (or
// DefaultSingBoxCheck when nil) without modifying any live file.
func CheckSingBoxConfig(
	ctx context.Context,
	stageDir string,
	singBoxDir string,
	cfgBytes []byte,
	hy2Pairs []HY2TLSPair,
	checkFn func(ctx context.Context, cfgPath string) error,
) error {
	if checkFn == nil {
		checkFn = func(c context.Context, cfgPath string) error {
			return DefaultSingBoxCheck(c, singBoxDir, cfgPath)
		}
	}
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return err
	}
	checkBytes := cfgBytes
	for _, pair := range hy2Pairs {
		tmpCrt, err := os.CreateTemp(stageDir, ".hy2.crt.stage-*")
		if err != nil {
			return err
		}
		tmpCrtPath := tmpCrt.Name()
		_ = tmpCrt.Close()
		defer os.Remove(tmpCrtPath)
		if err := store.AtomicWriteFile(tmpCrtPath, pair.CertPEM, 0o644); err != nil {
			return err
		}

		tmpKey, err := os.CreateTemp(stageDir, ".hy2.key.stage-*")
		if err != nil {
			return err
		}
		tmpKeyPath := tmpKey.Name()
		_ = tmpKey.Close()
		defer os.Remove(tmpKeyPath)
		if err := store.AtomicWriteFile(tmpKeyPath, pair.KeyPEM, 0o600); err != nil {
			return err
		}

		oldCrtLit, _ := json.Marshal(pair.CertPath)
		newCrtLit, _ := json.Marshal(tmpCrtPath)
		oldKeyLit, _ := json.Marshal(pair.KeyPath)
		newKeyLit, _ := json.Marshal(tmpKeyPath)
		checkBytes = bytes.ReplaceAll(checkBytes, oldCrtLit, newCrtLit)
		checkBytes = bytes.ReplaceAll(checkBytes, oldKeyLit, newKeyLit)
	}

	stageFile, err := os.CreateTemp(stageDir, ".config.json.stage-*")
	if err != nil {
		return err
	}
	stagePath := stageFile.Name()
	_ = stageFile.Close()
	defer os.Remove(stagePath)
	if err := store.AtomicWriteFile(stagePath, checkBytes, 0o640); err != nil {
		return err
	}
	return checkFn(ctx, stagePath)
}

// SingBoxApplySpec describes a transactional sing-box configuration swap.
// Callers are expected to hold the shared service lock.
type SingBoxApplySpec struct {
	ConfigPath      string
	ProvenancePath  string
	SingBoxDir      string
	PrevConfig      []byte
	HadPrevConfig   bool
	PrevManifest    []byte
	HadPrevManifest bool
	DesiredConfig   []byte
	DualManifest    []byte // Optional: written before config.json swap and narrowed after restart.
	FinalManifest   []byte // Optional: final single-hash manifest (0600 root:root).
	HY2Pairs        []HY2TLSPair

	SkipCheck       bool
	SkipRestart     bool
	QuotaPaused     bool
	RollbackTimeout time.Duration

	CheckFn       func(ctx context.Context, cfgPath string) error
	RestartFn     func(ctx context.Context) error
	VerifyReadyFn func(ctx context.Context, cfgBytes []byte) error
	ChownConfigFn func(path string) error // Applied to config.json and HY2 key files (default root:sing-box).
	ChownCertFn   func(path string) error // Optional: applied to HY2 cert files when non-nil.
	ChownRootFn   func(path string) error // Applied to provenance manifest (default root:root).
}

func restoreFile(path string, prev []byte, had bool, mode os.FileMode, prepare func(string) error) error {
	if had {
		if prepare != nil {
			return store.AtomicWriteFileWithPrepare(path, prev, mode, prepare)
		}
		return store.AtomicWriteFile(path, prev, mode)
	}
	if remErr := os.Remove(path); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
		return remErr
	}
	return nil
}

func writeFile(path string, data []byte, mode os.FileMode, prepare func(string) error) error {
	if prepare != nil {
		return store.AtomicWriteFileWithPrepare(path, data, mode, prepare)
	}
	return store.AtomicWriteFile(path, data, mode)
}

// ApplySingBoxConfig validates, stages HY2 TLS material, swaps config.json and
// provenance manifests via core.Txn, optionally restarts and verifies readiness,
// and unwinds in strict LIFO order on any error. If restoring config.json fails,
// matching manifest and HY2 TLS material are preserved and
// ErrStateReconcileRequired is returned.
func ApplySingBoxConfig(ctx context.Context, spec SingBoxApplySpec) error {
	stageDir := filepath.Dir(spec.ConfigPath)
	if !spec.SkipCheck {
		if err := CheckSingBoxConfig(ctx, stageDir, spec.SingBoxDir, spec.DesiredConfig, spec.HY2Pairs, spec.CheckFn); err != nil {
			return err
		}
	}

	chownCfg := spec.ChownConfigFn
	if chownCfg == nil {
		chownCfg = func(p string) error { return ChownRootGroup(p, "sing-box") }
	}
	chownRoot := spec.ChownRootFn
	if chownRoot == nil {
		chownRoot = ChownRoot
	}
	rbTimeout := spec.RollbackTimeout
	if rbTimeout <= 0 {
		rbTimeout = 20 * time.Second
	}
	verifyReady := spec.VerifyReadyFn
	if verifyReady == nil {
		verifyReady = func(c context.Context, cfg []byte) error {
			return DefaultVerifySingBoxActive(c, "/proc", cfg, spec.QuotaPaused)
		}
	}

	var tx core.Txn
	defer func() {
		rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), rbTimeout)
		defer rbCancel()
		_ = tx.Rollback(rbCtx)
	}()

	var (
		restartAttempted bool
		configRestoreErr error
		rollbackErr      error
	)

	// Step 0: register restart undo first so LIFO unwind restores live config,
	// manifest, and HY2 TLS material before restarting sing-box on prevConfig.
	if err := tx.Do(ctx, "arm_restart_rollback", nil, func(rbCtx context.Context) error {
		if !restartAttempted || configRestoreErr != nil || spec.SkipRestart || !spec.HadPrevConfig {
			return nil
		}
		if spec.RestartFn == nil {
			return nil
		}
		undoCtx, cancel := context.WithTimeout(context.WithoutCancel(rbCtx), rbTimeout)
		defer cancel()
		if err := spec.RestartFn(undoCtx); err != nil {
			rollbackErr = errors.Join(rollbackErr, err)
			return err
		}
		if err := verifyReady(undoCtx, spec.PrevConfig); err != nil {
			rollbackErr = errors.Join(rollbackErr, err)
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	// Step 0.5: publish HY2 cert/key pairs inside the same transaction so LIFO
	// unwind only removes/reverts TLS material when live config was restored.
	for idx, pair := range spec.HY2Pairs {
		p := pair
		prevCrt, prevCrtErr := os.ReadFile(p.CertPath)
		if prevCrtErr != nil && !errors.Is(prevCrtErr, os.ErrNotExist) {
			return prevCrtErr
		}
		hadPrevCrt := prevCrtErr == nil
		prevKey, prevKeyErr := os.ReadFile(p.KeyPath)
		if prevKeyErr != nil && !errors.Is(prevKeyErr, os.ErrNotExist) {
			return prevKeyErr
		}
		hadPrevKey := prevKeyErr == nil

		crtStep := "write_hy2_crt"
		keyStep := "write_hy2_key"
		if len(spec.HY2Pairs) > 1 {
			crtStep = fmt.Sprintf("write_hy2_crt_%d", idx)
			keyStep = fmt.Sprintf("write_hy2_key_%d", idx)
		}

		if err := tx.Do(ctx, crtStep, func(context.Context) error {
			return writeFile(p.CertPath, p.CertPEM, 0o644, spec.ChownCertFn)
		}, func(context.Context) error {
			// Keep newly installed cert if config restore failed so the
			// unrecovered config on disk keeps matching TLS material.
			if configRestoreErr != nil {
				return nil
			}
			if rerr := restoreFile(p.CertPath, prevCrt, hadPrevCrt, 0o644, spec.ChownCertFn); rerr != nil {
				rollbackErr = errors.Join(rollbackErr, rerr)
				return rerr
			}
			return nil
		}); err != nil {
			if configRestoreErr != nil || rollbackErr != nil {
				return errors.Join(ErrStateReconcileRequired, err, rollbackErr)
			}
			return err
		}

		if err := tx.Do(ctx, keyStep, func(context.Context) error {
			return writeFile(p.KeyPath, p.KeyPEM, 0o640, chownCfg)
		}, func(context.Context) error {
			if configRestoreErr != nil {
				return nil
			}
			if rerr := restoreFile(p.KeyPath, prevKey, hadPrevKey, 0o640, chownCfg); rerr != nil {
				rollbackErr = errors.Join(rollbackErr, rerr)
				return rerr
			}
			return nil
		}); err != nil {
			if configRestoreErr != nil || rollbackErr != nil {
				return errors.Join(ErrStateReconcileRequired, err, rollbackErr)
			}
			return err
		}
	}

	undoManifest := func(context.Context) error {
		// If restoring live config failed, keep the newly written manifest intact
		// so provenance verification still matches the unrecovered config on disk.
		if configRestoreErr != nil {
			return nil
		}
		if rerr := restoreFile(spec.ProvenancePath, spec.PrevManifest, spec.HadPrevManifest, 0o600, chownRoot); rerr != nil {
			rollbackErr = errors.Join(rollbackErr, rerr)
			return rerr
		}
		return nil
	}

	// Step 1: write pre-swap manifest before config.json so LIFO unwind runs
	// write_config's undo first (setting configRestoreErr before undoManifest).
	// When DualManifest is provided it covers both old and new hashes until
	// Step 4 narrows it; otherwise write FinalManifest directly so a crash or
	// unrecovered config restore keeps matching provenance on disk.
	if strings.TrimSpace(spec.ProvenancePath) != "" {
		if len(spec.DualManifest) > 0 {
			if err := tx.Do(ctx, "write_dual_manifest", func(context.Context) error {
				return writeFile(spec.ProvenancePath, spec.DualManifest, 0o600, chownRoot)
			}, undoManifest); err != nil {
				if configRestoreErr != nil || rollbackErr != nil {
					return errors.Join(ErrStateReconcileRequired, fmt.Errorf("write_dual_manifest failed and recovery failed: %w", err), rollbackErr)
				}
				return err
			}
		} else if len(spec.FinalManifest) > 0 {
			if err := tx.Do(ctx, "write_manifest", func(context.Context) error {
				return writeFile(spec.ProvenancePath, spec.FinalManifest, 0o600, chownRoot)
			}, undoManifest); err != nil {
				if configRestoreErr != nil || rollbackErr != nil {
					return errors.Join(ErrStateReconcileRequired, fmt.Errorf("write_manifest failed and recovery failed: %w", err), rollbackErr)
				}
				return err
			}
		}
	}

	// Step 2: atomically swap live config.json (0640 root:sing-box).
	if err := tx.Do(ctx, "write_config", func(context.Context) error {
		return writeFile(spec.ConfigPath, spec.DesiredConfig, 0o640, chownCfg)
	}, func(context.Context) error {
		if rerr := restoreFile(spec.ConfigPath, spec.PrevConfig, spec.HadPrevConfig, 0o640, chownCfg); rerr != nil {
			configRestoreErr = rerr
			rollbackErr = errors.Join(rollbackErr, rerr)
			return rerr
		}
		return nil
	}); err != nil {
		if configRestoreErr != nil || rollbackErr != nil {
			return errors.Join(ErrStateReconcileRequired, fmt.Errorf("write_config failed and recovery failed: %w", err), rollbackErr)
		}
		return err
	}

	// Step 3: restart sing-box and verify readiness unless restart is skipped
	// (for example during quota pause).
	if !spec.SkipRestart && spec.RestartFn != nil {
		if err := tx.Do(ctx, "restart_singbox", func(c context.Context) error {
			restartAttempted = true
			if err := spec.RestartFn(c); err != nil {
				return err
			}
			return verifyReady(c, spec.DesiredConfig)
		}, nil); err != nil {
			if configRestoreErr != nil || rollbackErr != nil {
				return errors.Join(ErrStateReconcileRequired, fmt.Errorf("sing-box restart failed and recovery failed: %w", err), rollbackErr)
			}
			return fmt.Errorf("sing-box restart failed (rolled back): %w", err)
		}
	}

	// Step 4: narrow the dual-signed manifest to the clean single-hash manifest
	// (0600 root:root) now that restart and readiness succeeded.
	if len(spec.DualManifest) > 0 && len(spec.FinalManifest) > 0 && strings.TrimSpace(spec.ProvenancePath) != "" {
		if err := tx.Do(ctx, "commit_manifest", func(context.Context) error {
			return writeFile(spec.ProvenancePath, spec.FinalManifest, 0o600, chownRoot)
		}, nil); err != nil {
			if configRestoreErr != nil || rollbackErr != nil {
				return errors.Join(ErrStateReconcileRequired, fmt.Errorf("manifest commit failed and recovery failed: %w", err), rollbackErr)
			}
			return fmt.Errorf("manifest commit failed (rolled back): %w", err)
		}
	}

	tx.Commit()
	return nil
}
