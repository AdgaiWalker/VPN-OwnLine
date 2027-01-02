package provenance

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
)

const (
	SystemIdentifier             = "Evergreen-OwnLine"
	ProvenancePathLinux          = "/etc/sing-box/.evergreen-provenance.json"
	ProvenancePathWin            = `C:\ProgramData\sing-box\.evergreen-provenance.json`
	RealityPrivateKeyPlaceholder = "__OWNLINE_PRESERVE_REALITY_PRIVATE_KEY__"
)

var realityPrivKeyJSONRe = regexp.MustCompile(`("private_key"\s*:\s*)"(?:[^"\\]|\\.)+"`)

// NormalizeConfigForTemplateHash replaces REALITY private_key values with
// RealityPrivateKeyPlaceholder without altering JSON formatting so a
// template-signed manifest verifies cleanly against an edge-hydrated config.json.
func NormalizeConfigForTemplateHash(cfgBytes []byte) ([]byte, bool) {
	var doc map[string]any
	if err := json.Unmarshal(cfgBytes, &doc); err != nil {
		return nil, false
	}
	ibs, _ := doc["inbounds"].([]any)
	targetKeys := map[string]bool{}
	for _, item := range ibs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tlsMap, _ := m["tls"].(map[string]any)
		rl, _ := tlsMap["reality"].(map[string]any)
		if pk, ok := rl["private_key"].(string); ok && strings.TrimSpace(pk) != "" && pk != RealityPrivateKeyPlaceholder {
			quoted, err := json.Marshal(pk)
			if err == nil && len(quoted) >= 2 {
				targetKeys[string(quoted[1:len(quoted)-1])] = true
			}
		}
	}
	if len(targetKeys) == 0 {
		return nil, false
	}
	out := realityPrivKeyJSONRe.ReplaceAllFunc(cfgBytes, func(match []byte) []byte {
		sub := realityPrivKeyJSONRe.FindSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		valStart := len(sub[1])
		// match[valStart:] is `"..."`.
		if len(match) >= valStart+2 {
			inner := string(match[valStart+1 : len(match)-1])
			if targetKeys[inner] {
				res := make([]byte, 0, len(sub[1])+len(RealityPrivateKeyPlaceholder)+2)
				res = append(res, sub[1]...)
				res = append(res, '"')
				res = append(res, RealityPrivateKeyPlaceholder...)
				res = append(res, '"')
				return res
			}
		}
		return match
	})
	if bytes.Equal(out, cfgBytes) {
		return nil, false
	}
	return out, true
}

type Manifest struct {
	System           string `json:"system"`
	MasterID         string `json:"master_id"`
	NodeID           string `json:"node_id"`
	InstalledAt      int64  `json:"installed_at"`
	ConfigSHA256     string `json:"config_sha256"`
	Signature        string `json:"signature"`
	PrevConfigSHA256 string `json:"prev_config_sha256,omitempty"`
	PrevSignature    string `json:"prev_signature,omitempty"`
}

type TargetSnapshot struct {
	Manifest       Manifest
	ConfigSHA256   string
	ManifestSHA256 string
	ConfigPath     string
	ProvenancePath string
}

func ComputeConfigSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ComputeSignature(nodeID string, installedAt int64, configSHA256 string, masterSecret []byte) string {
	mac := hmac.New(sha256.New, masterSecret)
	msg := SystemIdentifier + ":" + nodeID + ":" + strconv.FormatInt(installedAt, 10) + ":" + configSHA256
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func SignProvenance(nodeID, configSHA256 string, masterSecret []byte, installedAt int64, masterID string) Manifest {
	if installedAt == 0 {
		installedAt = time.Now().Unix()
	}
	if masterID == "" {
		masterID = "walker-master-01"
	}
	return Manifest{
		System:       SystemIdentifier,
		MasterID:     masterID,
		NodeID:       nodeID,
		InstalledAt:  installedAt,
		ConfigSHA256: configSHA256,
		Signature:    ComputeSignature(nodeID, installedAt, configSHA256, masterSecret),
	}
}

func VerifyProvenance(m Manifest, masterSecret []byte) (bool, string) {
	if len(masterSecret) == 0 {
		return false, "missing master secret"
	}
	if m.System != SystemIdentifier {
		return false, fmt.Sprintf("system identifier mismatch: %s", m.System)
	}
	if m.NodeID == "" || m.InstalledAt == 0 || m.ConfigSHA256 == "" || m.Signature == "" {
		return false, "missing required provenance fields"
	}
	expected := ComputeSignature(m.NodeID, m.InstalledAt, m.ConfigSHA256, masterSecret)
	if !hmac.Equal([]byte(expected), []byte(m.Signature)) {
		return false, "HMAC-SHA256 provenance signature mismatch"
	}
	return true, "ok"
}

var masterSecretMu sync.Mutex

func LoadMasterSecret(dataDir string, create bool) ([]byte, error) {
	if dataDir == "" {
		dataDir = "/opt/web-data"
	}
	path := filepath.Join(dataDir, "master_secret")
	if create {
		masterSecretMu.Lock()
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			masterSecretMu.Unlock()
			return nil, err
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			buf := make([]byte, 32)
			if _, err := rand.Read(buf); err != nil {
				masterSecretMu.Unlock()
				return nil, err
			}
			tmp, err := os.CreateTemp(dataDir, ".master_secret.*")
			if err != nil {
				masterSecretMu.Unlock()
				return nil, err
			}
			tmpPath := tmp.Name()
			if runtime.GOOS != "windows" {
				_ = tmp.Chmod(0o600)
			}
			_, werr := tmp.WriteString(hex.EncodeToString(buf) + "\n")
			serr := tmp.Sync()
			cerr := tmp.Close()
			if werr != nil || serr != nil || cerr != nil {
				_ = os.Remove(tmpPath)
				masterSecretMu.Unlock()
				if werr != nil {
					return nil, werr
				}
				if serr != nil {
					return nil, serr
				}
				return nil, cerr
			}
			if lerr := os.Link(tmpPath, path); lerr != nil && !os.IsExist(lerr) {
				if _, stErr := os.Stat(path); os.IsNotExist(stErr) {
					if rerr := os.Rename(tmpPath, path); rerr != nil {
						_ = os.Remove(tmpPath)
						masterSecretMu.Unlock()
						return nil, rerr
					}
				} else {
					_ = os.Remove(tmpPath)
				}
			} else {
				_ = os.Remove(tmpPath)
			}
		}
		masterSecretMu.Unlock()
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("master_secret must be a regular file")
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("master_secret permissions must be 0600")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	val := strings.TrimSpace(string(raw))
	if len(val) != 64 {
		return nil, errors.New("invalid master_secret hex length")
	}
	return hex.DecodeString(val)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// POSIXReadTargetCommand returns a zero-Python POSIX sh command that base64-encodes
// config.json and .evergreen-provenance.json for VerifyTargetPOSIX.
func POSIXReadTargetCommand(cfgPath, provPath string) string {
	if cfgPath == "" {
		cfgPath = "/opt/sing-box/config.json"
	}
	if provPath == "" {
		provPath = ProvenancePathLinux
	}
	return fmt.Sprintf(
		"set -eu; CFG=$(base64 < %s | tr -d '\\n'); PROV=$(base64 < %s | tr -d '\\n'); printf '%%s\\n%%s\\n' \"$CFG\" \"$PROV\"",
		shellQuote(cfgPath),
		shellQuote(provPath),
	)
}

// VerifyTargetPOSIX verifies a remote Linux target's HMAC provenance without requiring Python on the target.
func VerifyTargetPOSIX(expectedNodeID string, masterSecret []byte, cfgPath, provPath string, execFn func(cmd string) (stdout string, exitCode int, err error)) (*TargetSnapshot, error) {
	if len(masterSecret) == 0 || strings.TrimSpace(expectedNodeID) == "" {
		return nil, errors.New("missing master secret or node identity")
	}
	if cfgPath == "" {
		cfgPath = "/opt/sing-box/config.json"
	}
	if provPath == "" {
		provPath = ProvenancePathLinux
	}
	out, rc, err := execFn(POSIXReadTargetCommand(cfgPath, provPath))
	if err != nil || rc != 0 {
		return nil, errors.New("failed to read remote provenance and config")
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return nil, errors.New("malformed remote provenance payload")
	}
	rcfg, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[0]))
	if err != nil || len(rcfg) > 2_000_000 {
		return nil, errors.New("invalid remote config payload")
	}
	rprov, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(rprov) > 16384 {
		return nil, errors.New("invalid remote provenance payload")
	}
	var m Manifest
	if err := json.Unmarshal(rprov, &m); err != nil {
		return nil, errors.New("invalid remote provenance JSON")
	}
	if ok, reason := VerifyProvenance(m, masterSecret); !ok {
		return nil, errors.New(reason)
	}
	if m.NodeID != expectedNodeID {
		return nil, errors.New("provenance node_id mismatch")
	}
	digest := ComputeConfigSHA256(rcfg)
	if !hmac.Equal([]byte(m.ConfigSHA256), []byte(digest)) {
		norm, ok := NormalizeConfigForTemplateHash(rcfg)
		if !ok || !hmac.Equal([]byte(m.ConfigSHA256), []byte(ComputeConfigSHA256(norm))) {
			return nil, errors.New("provenance config_sha256 mismatch")
		}
	}
	return &TargetSnapshot{
		Manifest:       m,
		ConfigSHA256:   digest,
		ManifestSHA256: ComputeConfigSHA256(rprov),
		ConfigPath:     cfgPath,
		ProvenancePath: provPath,
	}, nil
}

// GuardedScript wraps a mutation script with flock /run/ownline-service.lock (Linux)
// or Global\OwnLineServiceMutation (Windows) and re-checks config + provenance SHA256 under lock.
func GuardedScript(isWin bool, snap *TargetSnapshot, body string, waitSec int) string {
	if waitSec <= 0 {
		waitSec = 10
	}
	if isWin {
		cfg := strings.ReplaceAll(snap.ConfigPath, "'", "''")
		prov := strings.ReplaceAll(snap.ProvenancePath, "'", "''")
		return fmt.Sprintf(
			"$ErrorActionPreference='Stop'\n"+
				"$ownlineMutex = New-Object System.Threading.Mutex($false, 'Global\\OwnLineServiceMutation')\n"+
				"if (-not $ownlineMutex.WaitOne(%d)) { throw 'SERVICE_LOCK_BUSY' }\n"+
				"try {\n"+
				"  if ((Get-FileHash -Algorithm SHA256 -LiteralPath '%s').Hash.ToLowerInvariant() -ne '%s' -or\n"+
				"      (Get-FileHash -Algorithm SHA256 -LiteralPath '%s').Hash.ToLowerInvariant() -ne '%s') { throw 'OWNERSHIP_CHANGED' }\n"+
				"%s\n"+
				"} finally { $ownlineMutex.ReleaseMutex(); $ownlineMutex.Dispose() }\n",
			waitSec*1000, cfg, snap.ConfigSHA256, prov, snap.ManifestSHA256, body,
		)
	}
	inner := fmt.Sprintf(
		"set -euo pipefail\numask 077\ntest \"$(sha256sum %s | cut -d' ' -f1)\" = %s\ntest \"$(sha256sum %s | cut -d' ' -f1)\" = %s\n%s",
		shellQuote(snap.ConfigPath), shellQuote(snap.ConfigSHA256),
		shellQuote(snap.ProvenancePath), shellQuote(snap.ManifestSHA256),
		body,
	)
	return fmt.Sprintf("command -v flock >/dev/null 2>&1 || exit 76\nflock -x -w %d /run/ownline-service.lock bash -c %s", waitSec, shellQuote(inner))
}

// RemoteKernelUpgradeScript builds a guarded POSIX script to safely upgrade sing-box on a managed Linux node
// with hash verification, offline check -c, .prev backup, atomic mv, and automatic rollback on failure.
func RemoteKernelUpgradeScript(snap *TargetSnapshot, dryRun bool) (string, error) {
	deps, err := contracts.LoadDependencies()
	if err != nil {
		return "", err
	}
	sb, ok := deps.Components["sing-box"]
	if !ok {
		return "", errors.New("missing sing-box dependency contract")
	}
	dryFlag := "0"
	if dryRun {
		dryFlag = "1"
	}
	body := fmt.Sprintf(`ARCH=$(uname -m)
case "$ARCH" in x86_64) GOARCH=amd64; SHA=%s ;; aarch64|arm64) GOARCH=arm64; SHA=%s ;; *) echo "unsupported arch: $ARCH" >&2; exit 2 ;; esac
VER=%s
BIN=/opt/sing-box/sing-box
[ -x "$BIN" ] || BIN=/usr/local/bin/sing-box
TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT
URL="https://github.com/SagerNet/sing-box/releases/download/v${VER}/sing-box-${VER}-linux-${GOARCH}.tar.gz"
curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 180 -o "$TMP/sb.tar.gz" "$URL"
ACTUAL=$(sha256sum "$TMP/sb.tar.gz" | awk '{print $1}')
[ "$ACTUAL" = "$SHA" ] || { echo "sha256 mismatch" >&2; exit 3; }
tar -xOf "$TMP/sb.tar.gz" "sing-box-${VER}-linux-${GOARCH}/sing-box" > "$BIN.next"
chown root:sing-box "$BIN.next" 2>/dev/null || true
chmod 0755 "$BIN.next"
"$BIN.next" check -c %s
if [ "%s" = "1" ]; then rm -f "$BIN.next"; echo "DRY_RUN_OK $VER"; exit 0; fi
cp -p "$BIN" "$BIN.prev"
mv -f "$BIN.next" "$BIN"
if ! (systemctl restart sing-box && sleep 1 && systemctl is-active --quiet sing-box); then
  mv -f "$BIN.prev" "$BIN"
  systemctl restart sing-box || true
  echo "ROLLBACK_TRIGGERED" >&2
  exit 4
fi
rm -f "$BIN.prev"
echo "UPGRADED_OK $VER"
`, shellQuote(sb.Checksums["amd64"]), shellQuote(sb.Checksums["arm64"]), shellQuote(sb.Version), shellQuote(snap.ConfigPath), dryFlag)
	return GuardedScript(false, snap, body, 30), nil
}

// VerifyLocalAndRunSystemctl verifies local HMAC provenance before restarting or reloading sing-box/caddy.
func VerifyLocalAndRunSystemctl(ctx context.Context, dataDir, action, service string) error {
	if action != "start" && action != "restart" && action != "reload" && action != "stop" {
		return errors.New("unsupported systemctl action")
	}
	if service != "sing-box" && service != "caddy" {
		return errors.New("unsupported service")
	}
	configPath := ""
	if service == "sing-box" {
		configPath = "/opt/sing-box/config.json"
	}
	if err := VerifyLocal(dataDir, ProvenancePathLinux, configPath); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", action, service).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s %s failed: %s", action, service, strings.TrimSpace(string(out)))
	}
	return nil
}

// VerifyLocal checks the signed ownership record and, for sing-box, the live configuration.
// During a two-phase config transition, a dual-signed manifest may also carry PrevConfigSHA256
// and PrevSignature so a crash between manifest write and config rename never bricks VerifyLocal.
func VerifyLocal(dataDir, manifestPath, configPath string) error {
	secret, err := LoadMasterSecret(dataDir, false)
	if err != nil {
		return fmt.Errorf("provenance master secret unavailable: %w", err)
	}
	rawProv, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("provenance manifest missing: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(rawProv, &m); err != nil {
		return fmt.Errorf("provenance manifest invalid: %w", err)
	}
	if ok, reason := VerifyProvenance(m, secret); !ok {
		return errors.New(reason)
	}
	if configPath != "" {
		cfgBytes, err := os.ReadFile(configPath)
		if err != nil {
			return fmt.Errorf("cannot verify sing-box config: %w", err)
		}
		liveSHA := ComputeConfigSHA256(cfgBytes)
		if hmac.Equal([]byte(m.ConfigSHA256), []byte(liveSHA)) {
			return nil
		}
		if norm, ok := NormalizeConfigForTemplateHash(cfgBytes); ok {
			if hmac.Equal([]byte(m.ConfigSHA256), []byte(ComputeConfigSHA256(norm))) {
				return nil
			}
		}
		if m.PrevConfigSHA256 != "" && m.PrevSignature != "" {
			prevExpected := ComputeSignature(m.NodeID, m.InstalledAt, m.PrevConfigSHA256, secret)
			if hmac.Equal([]byte(prevExpected), []byte(m.PrevSignature)) && hmac.Equal([]byte(m.PrevConfigSHA256), []byte(liveSHA)) {
				return nil
			}
		}
		return errors.New("sing-box config sha256 mismatch with provenance")
	}
	return nil
}
