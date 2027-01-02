package nodeagent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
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
	"golang.org/x/crypto/curve25519"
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
	VerifyReadyFn func(ctx context.Context, cfgJSON []byte) error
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

func extractInboundPort(m map[string]any) int {
	switch v := m["listen_port"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return 0
	}
}

func extractInboundUUID(m map[string]any) string {
	users, _ := m["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := um["uuid"].(string); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

func deriveRealityPublicKey(privB64 string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(privB64))
	if err != nil {
		return "", err
	}
	if len(raw) != curve25519.ScalarSize {
		return "", errors.New("invalid reality private key length")
	}
	pub, err := curve25519.X25519(raw, curve25519.Basepoint)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(pub), nil
}

func extractTCPListenPorts(cfgBytes []byte) []int {
	var doc map[string]any
	if err := json.Unmarshal(cfgBytes, &doc); err != nil {
		return nil
	}
	seen := map[int]bool{}
	var ports []int
	ibs, _ := doc["inbounds"].([]any)
	for _, item := range ibs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := m["type"].(string)
		switch strings.ToLower(strings.TrimSpace(typ)) {
		case "vless", "vmess", "trojan", "mixed", "socks", "http":
			if p := extractInboundPort(m); p > 0 && p <= 65535 && !seen[p] {
				seen[p] = true
				ports = append(ports, p)
			}
		}
	}
	return ports
}

func verifySingBoxListenersReady(ctx context.Context, cfgJSON []byte, isActiveFn func(context.Context) bool) error {
	ports := extractTCPListenPorts(cfgJSON)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if !isActiveFn(ctx) {
			return errors.New("sing-box not active during readiness check")
		}
		allReady := true
		var lastErr error
		for _, p := range ports {
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", p), 200*time.Millisecond)
			if err != nil {
				allReady = false
				lastErr = fmt.Errorf("listener 127.0.0.1:%d not ready: %w", p, err)
				break
			}
			_ = conn.Close()
		}
		if allReady {
			if !isActiveFn(ctx) {
				return errors.New("sing-box exited after listener probe")
			}
			return nil
		}
		if time.Now().After(deadline) {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func hydrateRealityPrivateKey(templateCfg, liveCfg []byte, expectedPubKeys map[int]string) ([]byte, error) {
	placeholderCount := bytes.Count(templateCfg, []byte(RealityPrivateKeyPlaceholder))
	if placeholderCount == 0 {
		return nil, errors.New("template missing reality private key placeholder")
	}
	var liveDoc map[string]any
	if err := json.Unmarshal(liveCfg, &liveDoc); err != nil {
		return nil, errors.New("invalid local sing-box config json for hydration")
	}
	byUUID := map[string]string{}
	byPort := map[int]string{}
	byTag := map[string]string{}
	tagUUID := map[string]string{}
	byPub := map[string]string{}
	var allKeys []string
	liveIBs, _ := liveDoc["inbounds"].([]any)
	for _, item := range liveIBs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tlsMap, _ := m["tls"].(map[string]any)
		rl, _ := tlsMap["reality"].(map[string]any)
		pk, _ := rl["private_key"].(string)
		pk = strings.TrimSpace(pk)
		if pk == "" {
			continue
		}
		allKeys = append(allKeys, pk)
		if uid := extractInboundUUID(m); uid != "" {
			byUUID[uid] = pk
			if tag, ok := m["tag"].(string); ok && strings.TrimSpace(tag) != "" {
				tagUUID[strings.TrimSpace(tag)] = uid
			}
		}
		if p := extractInboundPort(m); p > 0 {
			byPort[p] = pk
		}
		if tag, ok := m["tag"].(string); ok && strings.TrimSpace(tag) != "" {
			byTag[strings.TrimSpace(tag)] = pk
		}
		if pub, err := deriveRealityPublicKey(pk); err == nil && pub != "" {
			byPub[pub] = pk
		}
	}
	if len(allKeys) == 0 {
		return nil, errors.New("missing local reality private key for edge hydration")
	}

	var tmplDoc map[string]any
	if err := json.Unmarshal(templateCfg, &tmplDoc); err != nil {
		return nil, errors.New("invalid template config json")
	}
	type placeholderRef struct {
		uuid string
		port int
		tag  string
	}
	var refs []placeholderRef
	tmplIBs, _ := tmplDoc["inbounds"].([]any)
	for _, item := range tmplIBs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tlsMap, _ := m["tls"].(map[string]any)
		rl, _ := tlsMap["reality"].(map[string]any)
		if pk, ok := rl["private_key"].(string); ok && pk == RealityPrivateKeyPlaceholder {
			tag, _ := m["tag"].(string)
			refs = append(refs, placeholderRef{
				uuid: extractInboundUUID(m),
				port: extractInboundPort(m),
				tag:  strings.TrimSpace(tag),
			})
		}
	}
	if len(refs) != placeholderCount {
		return nil, errors.New("placeholder count mismatch with vless reality inbounds")
	}

	resolved := make([][]byte, len(refs))
	for i, ref := range refs {
		var key string
		expectedPub := strings.TrimSpace(expectedPubKeys[ref.port])
		// Match by expected X25519 public key first, then stable UUID, then port.
		// Never steal another inbound's key via positional tag when multiple inbounds exist.
		if expectedPub != "" {
			key = byPub[expectedPub]
		}
		if key == "" && ref.uuid != "" {
			key = byUUID[ref.uuid]
		}
		if key == "" && ref.port > 0 {
			key = byPort[ref.port]
		}
		if key == "" && ref.tag != "" && ref.uuid != "" && tagUUID[ref.tag] == ref.uuid {
			key = byTag[ref.tag]
		}
		if key == "" && expectedPub == "" && len(refs) == 1 && len(allKeys) == 1 {
			key = allKeys[0]
		}
		if key == "" {
			return nil, fmt.Errorf("missing local reality private key for inbound port=%d tag=%s", ref.port, ref.tag)
		}
		if expectedPub != "" {
			gotPub, err := deriveRealityPublicKey(key)
			if err != nil || gotPub != expectedPub {
				return nil, fmt.Errorf("reality public key mismatch for inbound port=%d tag=%s", ref.port, ref.tag)
			}
		}
		quotedKey, err := json.Marshal(key)
		if err != nil || len(quotedKey) < 2 {
			return nil, errors.New("failed encoding local reality private key")
		}
		resolved[i] = quotedKey[1 : len(quotedKey)-1]
	}

	// Replace placeholders sequentially so each inbound receives its own key
	// while preserving exact JSON formatting and whitespace.
	needle := []byte(RealityPrivateKeyPlaceholder)
	var out bytes.Buffer
	out.Grow(len(templateCfg) + len(refs)*64)
	rest := templateCfg
	for _, esc := range resolved {
		idx := bytes.Index(rest, needle)
		if idx < 0 {
			return nil, errors.New("template placeholder replacement mismatch")
		}
		out.Write(rest[:idx])
		out.Write(esc)
		rest = rest[idx+len(needle):]
	}
	out.Write(rest)
	return out.Bytes(), nil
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

type hy2TLSRef struct {
	crtPath string
	keyPath string
	sni     string
}

func extractAllHY2TLSPaths(cfgBytes []byte) []hy2TLSRef {
	var doc map[string]any
	if err := json.Unmarshal(cfgBytes, &doc); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []hy2TLSRef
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
		out = append(out, hy2TLSRef{crtPath: cp, keyPath: kp, sni: strings.TrimSpace(sn)})
	}
	return out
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
			hydrated, herr := hydrateRealityPrivateKey(bundle.ConfigJSON, prevCfg, bundle.ExpectedRealityPublicKeys)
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

		// Stage HY2 self-signed cert/key pairs when missing on disk so first-time
		// HY2 enable (including multi-HY2 hosts) passes sing-box check atomically.
		type stagedHY2Pair struct {
			crtPath    string
			keyPath    string
			certPEM    []byte
			keyPEM     []byte
			hadPrevCrt bool
			hadPrevKey bool
			prevCrt    []byte
			prevKey    []byte
		}
		var hy2Pairs []stagedHY2Pair
		checkCfg := finalCfg
		for _, ref := range extractAllHY2TLSPaths(finalCfg) {
			_, e1 := os.Stat(ref.crtPath)
			_, e2 := os.Stat(ref.keyPath)
			if e1 != nil || e2 != nil {
				certPEM, keyPEM, cerr := core.GenerateSelfSignedCertPEM(ref.sni)
				if cerr != nil {
					report = a.failReport(bundle.Revision, diskSHA, ApplyStatusFailed, fmt.Errorf("generate hy2 cert: %w", cerr))
					return nil
				}
				p := stagedHY2Pair{
					crtPath: ref.crtPath,
					keyPath: ref.keyPath,
					certPEM: certPEM,
					keyPEM:  keyPEM,
				}
				if b, rerr := os.ReadFile(p.crtPath); rerr == nil {
					p.hadPrevCrt = true
					p.prevCrt = b
				}
				if b, rerr := os.ReadFile(p.keyPath); rerr == nil {
					p.hadPrevKey = true
					p.prevKey = b
				}
				hy2Pairs = append(hy2Pairs, p)
			}
		}

		cfgDir := filepath.Dir(a.ConfigPath)
		if mkErr := os.MkdirAll(cfgDir, 0o755); mkErr != nil {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, mkErr)
			return nil
		}
		for _, pair := range hy2Pairs {
			tmpCrt, cerr := os.CreateTemp(cfgDir, ".hy2.crt.stage-*")
			if cerr != nil {
				report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, cerr)
				return nil
			}
			tmpCrtPath := tmpCrt.Name()
			_ = tmpCrt.Close()
			defer os.Remove(tmpCrtPath)
			if werr := store.AtomicWriteFile(tmpCrtPath, pair.certPEM, 0o644); werr != nil {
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
			if werr := store.AtomicWriteFile(tmpKeyPath, pair.keyPEM, 0o600); werr != nil {
				report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, werr)
				return nil
			}
			oldCrtLit, _ := json.Marshal(pair.crtPath)
			newCrtLit, _ := json.Marshal(tmpCrtPath)
			oldKeyLit, _ := json.Marshal(pair.keyPath)
			newKeyLit, _ := json.Marshal(tmpKeyPath)
			checkCfg = bytes.ReplaceAll(checkCfg, oldCrtLit, newCrtLit)
			checkCfg = bytes.ReplaceAll(checkCfg, oldKeyLit, newKeyLit)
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

		for idx, pair := range hy2Pairs {
			p := pair
			if err == nil {
				err = tx.Do(ctx, fmt.Sprintf("write_hy2_crt_%d", idx), func(context.Context) error {
					return store.AtomicWriteFileWithPrepare(p.crtPath, p.certPEM, 0o644, chownCfgFn)
				}, func(context.Context) error {
					return restoreFile(p.crtPath, p.prevCrt, p.hadPrevCrt, 0o644, chownCfgFn)
				})
			}
			if err == nil {
				err = tx.Do(ctx, fmt.Sprintf("write_hy2_key_%d", idx), func(context.Context) error {
					return store.AtomicWriteFileWithPrepare(p.keyPath, p.keyPEM, 0o640, chownCfgFn)
				}, func(context.Context) error {
					return restoreFile(p.keyPath, p.prevKey, p.hadPrevKey, 0o640, chownCfgFn)
				})
			}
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
				if a.VerifyReadyFn != nil {
					return a.VerifyReadyFn(c, finalCfg)
				}
				if a.RestartFn == nil {
					return verifySingBoxListenersReady(c, finalCfg, isActiveFn)
				}
				if !isActiveFn(c) {
					return errors.New("sing-box exited during readiness check")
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
		status := ApplyStatusApplied
		if opts.QuotaPaused {
			status = ApplyStatusStaged
		}
		report = ApplyReport{
			ConfigSHA256:          finalCfgSHA,
			AppliedTemplateSHA256: tmplSHA,
			Revision:              bundle.Revision,
			Status:                status,
			AppliedAt:             a.now().Format(time.RFC3339),
		}
		return nil
	})
	if lockErr != nil {
		return a.failReport(bundle.Revision, opts.CurrentDiskSHA, ApplyStatusRolledBack, fmt.Errorf("service lock failed: %w", lockErr))
	}
	return report
}
