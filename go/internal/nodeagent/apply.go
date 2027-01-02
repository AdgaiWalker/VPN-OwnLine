package nodeagent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/dataplane"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"golang.org/x/crypto/curve25519"
)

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
// managed sing-box configs using dataplane.ApplySingBoxConfig and the shared service flock.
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

	lockPath := dataplane.ResolveServiceLockPathExplicit(a.LockPath, filepath.Dir(strings.TrimSpace(a.ConfigPath)))
	var report ApplyReport
	lockErr := dataplane.WithLockPathCtx(ctx, lockPath, func() error {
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
			checkFn = func(c context.Context, cfgPath string) error {
				return dataplane.DefaultSingBoxCheck(c, "", cfgPath)
			}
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
			chownCfgFn = func(p string) error { return dataplane.ChownRootGroup(p, "sing-box") }
		}
		chownRootFn := a.ChownRootFn
		if chownRootFn == nil {
			chownRootFn = dataplane.ChownRoot
		}

		hy2Pairs, herr := dataplane.StageMissingHY2Pairs(finalCfg)
		if herr != nil {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusFailed, herr)
			return nil
		}

		var verifyReadyFn func(context.Context, []byte) error
		switch {
		case a.VerifyReadyFn != nil:
			verifyReadyFn = func(c context.Context, cfgJSON []byte) error {
				if !isActiveFn(c) {
					return errors.New("sing-box not active after restart")
				}
				return a.VerifyReadyFn(c, cfgJSON)
			}
		case a.RestartFn == nil:
			verifyReadyFn = func(c context.Context, cfgJSON []byte) error {
				if a.IsActiveFn != nil && !a.IsActiveFn(c) {
					return errors.New("sing-box not active after restart")
				}
				return dataplane.DefaultVerifySingBoxActive(c, "/proc", cfgJSON, opts.QuotaPaused)
			}
		default:
			verifyReadyFn = func(c context.Context, _ []byte) error {
				if !isActiveFn(c) {
					return errors.New("sing-box not active after restart")
				}
				return nil
			}
		}

		err := dataplane.ApplySingBoxConfig(ctx, dataplane.SingBoxApplySpec{
			ConfigPath:      a.ConfigPath,
			ProvenancePath:  a.ProvenancePath,
			PrevConfig:      prevCfg,
			HadPrevConfig:   hadPrevCfg,
			PrevManifest:    prevManifest,
			HadPrevManifest: hadPrevManifest,
			DesiredConfig:   finalCfg,
			FinalManifest:   bundle.ManifestJSON,
			HY2Pairs:        hy2Pairs,
			SkipRestart:     opts.QuotaPaused,
			QuotaPaused:     opts.QuotaPaused,
			RollbackTimeout: 30 * time.Second,
			CheckFn:         checkFn,
			RestartFn:       restartFn,
			VerifyReadyFn:   verifyReadyFn,
			ChownConfigFn:   chownCfgFn,
			ChownCertFn:     chownCfgFn,
			ChownRootFn:     chownRootFn,
		})
		if err != nil {
			report = a.failReport(bundle.Revision, diskSHA, ApplyStatusRolledBack, err)
			return nil
		}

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
