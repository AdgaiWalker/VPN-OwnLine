package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// remoteSSHCred is an in-memory credential for a managed remote node. The key
// is deliberately never serialized: nodes.json already strips SSH secrets.
// Keeping it only for the lifetime of the process lets an edit made in the
// same session be applied automatically, while a process restart degrades to
// the explicit remote_manual_required response.
const (
	remoteSSHCredTTL  = 15 * time.Minute
	maxRemoteSSHCreds = 32
)

type remoteSSHCred struct {
	Target    sshkit.Target
	Creds     sshkit.Credentials
	expiresAt time.Time
}

type remoteApplyRecord struct {
	AppliedAt      string `json:"applied_at,omitempty"`
	ConfigSHA256   string `json:"config_sha256,omitempty"`
	EgressIP       string `json:"egress_ip,omitempty"`
	EgressVerified bool   `json:"egress_verified"`
	PendingApply   bool   `json:"pending_apply,omitempty"`
	PendingReason  string `json:"pending_reason,omitempty"`
	DesiredMode    string `json:"desired_mode,omitempty"`
	AppliedMode    string `json:"applied_mode,omitempty"`
}

func remoteApplyModeForISP(isp *core.ISPConfig) string {
	if isp == nil || strings.TrimSpace(isp.Server) == "" {
		return "direct"
	}
	if isp.AIOnly {
		return "ai_only"
	}
	return "global"
}

func (s *Server) remoteApplyStatePath() string {
	return filepath.Join(s.dataDir, "remote_apply_state.json")
}

func (s *Server) loadRemoteApplyState() map[string]remoteApplyRecord {
	state, _ := store.LoadJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{})
	if state == nil {
		state = map[string]remoteApplyRecord{}
	}
	return state
}

func (s *Server) recordRemoteApply(host, sha, egressIP, mode string) {
	_, _ = store.UpdateJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{}, func(cur map[string]remoteApplyRecord) (map[string]remoteApplyRecord, error) {
		if cur == nil {
			cur = map[string]remoteApplyRecord{}
		}
		cur[remoteHostKey(host)] = remoteApplyRecord{
			AppliedAt:      time.Now().UTC().Format(time.RFC3339),
			ConfigSHA256:   sha,
			EgressIP:       egressIP,
			EgressVerified: egressIP != "",
			PendingApply:   false,
			PendingReason:  "",
			DesiredMode:    mode,
			AppliedMode:    mode,
		}
		return cur, nil
	})
}

func (s *Server) recordRemotePending(host, desiredMode, reason string) {
	_, _ = store.UpdateJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{}, func(cur map[string]remoteApplyRecord) (map[string]remoteApplyRecord, error) {
		if cur == nil {
			cur = map[string]remoteApplyRecord{}
		}
		key := remoteHostKey(host)
		rec := cur[key]
		rec.PendingApply = true
		rec.PendingReason = reason
		rec.DesiredMode = desiredMode
		cur[key] = rec
		return cur, nil
	})
}

// Tests replace these to avoid opening a real SSH connection.
var (
	remoteReadSingBoxConfigFn  = readRemoteSingBoxConfig
	remoteWriteSingBoxConfigFn = writeRemoteSingBoxConfig
	remoteVerifyEgressFn       = verifyRemoteEgress
)

func remoteHostKey(host string) string {
	return strings.ToLower(strings.TrimSpace(host))
}

func (s *Server) purgeExpiredRemoteSSHCredsLocked(now time.Time) {
	for k, v := range s.remoteSSH {
		if !v.expiresAt.IsZero() && !now.Before(v.expiresAt) {
			v.Creds = sshkit.Credentials{}
			delete(s.remoteSSH, k)
		}
	}
}

func (s *Server) rememberRemoteSSHCred(host string, target sshkit.Target, creds sshkit.Credentials) {
	if strings.TrimSpace(host) == "" || (creds.Password == "" && strings.TrimSpace(creds.PrivateKey) == "") {
		return
	}
	now := time.Now()
	s.remoteSSHMu.Lock()
	defer s.remoteSSHMu.Unlock()
	if s.remoteSSH == nil {
		s.remoteSSH = make(map[string]remoteSSHCred)
	}
	s.purgeExpiredRemoteSSHCredsLocked(now)
	if len(s.remoteSSH) >= maxRemoteSSHCreds {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range s.remoteSSH {
			if oldestKey == "" || v.expiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.expiresAt
			}
		}
		if oldestKey != "" {
			delete(s.remoteSSH, oldestKey)
		}
	}
	s.remoteSSH[remoteHostKey(host)] = remoteSSHCred{
		Target:    target,
		Creds:     creds,
		expiresAt: now.Add(remoteSSHCredTTL),
	}
}

func (s *Server) remoteSSHCredFor(host string) (remoteSSHCred, bool) {
	now := time.Now()
	s.remoteSSHMu.Lock()
	defer s.remoteSSHMu.Unlock()
	s.purgeExpiredRemoteSSHCredsLocked(now)
	cred, ok := s.remoteSSH[remoteHostKey(host)]
	return cred, ok
}

func (s *Server) forgetRemoteSSHCred(host string) {
	s.remoteSSHMu.Lock()
	defer s.remoteSSHMu.Unlock()
	key := remoteHostKey(host)
	if v, ok := s.remoteSSH[key]; ok {
		v.Creds = sshkit.Credentials{}
		delete(s.remoteSSH, key)
	}
}

func remoteSudoPrefix(username string) string {
	if strings.TrimSpace(username) == "root" {
		return ""
	}
	return "sudo -n "
}

func readRemoteSingBoxConfig(ctx context.Context, target sshkit.Target, creds sshkit.Credentials) ([]byte, error) {
	cli, err := sshkit.DialSSH(ctx, target, creds)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	res, err := cli.Run(ctx, remoteSudoPrefix(target.Username)+"cat /opt/sing-box/config.json", nil, nil)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) == "" {
		return nil, fmt.Errorf("read remote sing-box config failed: exit=%d %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return []byte(res.Stdout), nil
}

func buildRemoteApplyScript(cfg, manifest []byte) string {
	cfgB64 := base64.StdEncoding.EncodeToString(cfg)
	manCmd := ""
	if len(manifest) > 0 {
		manB64 := base64.StdEncoding.EncodeToString(manifest)
		manCmd = fmt.Sprintf("if ! (printf '%%s' '%s' | base64 -d > \"$prov_tmp\" && chmod 600 \"$prov_tmp\" && mv -f \"$prov_tmp\" \"$prov\"); then\n  rollback_all\n  exit 1\nfi\n", manB64)
	}
	return fmt.Sprintf(`set -eu
exec 9>/run/ownline-service.lock 2>/dev/null || true
if command -v flock >/dev/null 2>&1; then flock -x -w 15 9 || true; fi
cfg=/opt/sing-box/config.json
prov=/etc/sing-box/.evergreen-provenance.json
tmp=$(mktemp /opt/sing-box/.config.apply.XXXXXX)
prov_tmp=$(mktemp /etc/sing-box/.prov.apply.XXXXXX 2>/dev/null || mktemp /tmp/ownline-prov.XXXXXX)
prev=$(mktemp /tmp/ownline-singbox-prev.XXXXXX)
prev_prov=$(mktemp /tmp/ownline-prov-prev.XXXXXX)
trap 'rm -f "$tmp" "$prov_tmp" "$prev" "$prev_prov"' EXIT
cp -p "$cfg" "$prev"
if [ -f "$prov" ]; then cp -p "$prov" "$prev_prov"; fi
rollback_all() {
  cp -p "$prev" "$cfg"
  if [ -s "$prev_prov" ]; then cp -p "$prev_prov" "$prov" && chmod 600 "$prov"; fi
  systemctl restart sing-box >/dev/null 2>&1 || true
}
printf '%%s' '%s' | base64 -d > "$tmp"
chown root:sing-box "$tmp"
chmod 0640 "$tmp"
/opt/sing-box/sing-box check -c "$tmp"
if ! install -o root -g sing-box -m 0640 "$tmp" "$cfg"; then
  rollback_all
  exit 1
fi
%sif ! systemctl restart sing-box; then
  rollback_all
  exit 1
fi
if ! systemctl is-active --quiet sing-box; then
  rollback_all
  exit 1
fi
echo OWNLINE_APPLY_OK
`, cfgB64, manCmd)
}

func writeRemoteSingBoxConfig(ctx context.Context, target sshkit.Target, creds sshkit.Credentials, cfg, manifest []byte) error {
	cli, err := sshkit.DialSSH(ctx, target, creds)
	if err != nil {
		return err
	}
	defer cli.Close()
	script := buildRemoteApplyScript(cfg, manifest)
	cmd := "sh -s"
	if p := strings.TrimSpace(remoteSudoPrefix(target.Username)); p != "" {
		cmd = p + "bash -c 'sh -s'"
	}
	res, err := cli.Run(ctx, cmd, []byte(script), nil)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "OWNLINE_APPLY_OK") {
		detail := strings.TrimSpace(res.Stderr)
		if len(detail) > 600 {
			detail = detail[:600]
		}
		return fmt.Errorf("remote apply failed: exit=%d %s", res.ExitCode, detail)
	}
	return nil
}

// applyRemoteHostConfig renders the desired config for all enabled managed
// nodes on one remote host and pushes it over SSH. It returns false without
// an error when no in-memory SSH credential is available, which is the
// deliberate manual fallback.
func (s *Server) applyRemoteHostConfig(ctx context.Context, tx *core.NodeManager, updated core.Node) (bool, error) {
	if updated.Local || updated.Source == "external" {
		return false, nil
	}
	host := strings.TrimSpace(updated.Host)
	if host == "" {
		return false, nil
	}
	cred, ok := s.remoteSSHCredFor(host)
	if !ok {
		return false, nil
	}
	applyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 120*time.Second)
	defer cancel()
	ctx = applyCtx

	all, err := tx.List()
	if err != nil {
		return true, err
	}
	var hostNodes []core.Node
	for _, n := range all {
		if !n.Local && n.Enabled && n.Source != "external" && strings.EqualFold(strings.TrimSpace(n.Host), host) {
			hostNodes = append(hostNodes, n)
		}
	}
	if len(hostNodes) == 0 {
		return true, fmt.Errorf("no enabled managed nodes on host %s", host)
	}

	live, err := remoteReadSingBoxConfigFn(ctx, cred.Target, cred.Creds)
	if err != nil {
		return true, fmt.Errorf("read remote config: %w", err)
	}
	livePriv := extractLiveRealityPrivateKey(live)
	var opts render.SingBoxOptions
	for i := range hostNodes {
		if strings.EqualFold(hostNodes[i].Type, "hysteria2") {
			if hostNodes[i].CertPath == "" {
				hostNodes[i].CertPath = "/opt/sing-box/hy2.crt"
			}
			if hostNodes[i].KeyPath == "" {
				hostNodes[i].KeyPath = "/opt/sing-box/hy2.key"
			}
		} else if hostNodes[i].PrivateKey == "" && livePriv != "" {
			hostNodes[i].PrivateKey = livePriv
		}
		if hostNodes[i].ISP != nil && opts.ISP == nil {
			opts.ISP = hostNodes[i].ISP
		}
	}
	rendered, err := render.RenderSingBoxConfig(hostNodes, opts)
	if err != nil {
		return true, fmt.Errorf("render remote config: %w", err)
	}
	secret, err := provenance.LoadMasterSecret(s.dataDir, false)
	if err != nil {
		return true, fmt.Errorf("load provenance secret: %w", err)
	}
	manifest := provenance.SignProvenance(host, provenance.ComputeConfigSHA256(rendered), secret, time.Now().Unix(), "ownlined")
	mb, err := json.Marshal(manifest)
	if err != nil {
		return true, err
	}
	if err := remoteWriteSingBoxConfigFn(ctx, cred.Target, cred.Creds, rendered, mb); err != nil {
		return true, fmt.Errorf("remote sing-box apply: %w", err)
	}
	var probeNode *core.Node
	for i := range hostNodes {
		if hostNodes[i].Enabled && strings.EqualFold(hostNodes[i].Type, "vless") {
			probeNode = &hostNodes[i]
			break
		}
	}
	expectedIP := strings.TrimSpace(updated.ExitIP)
	if expectedIP == "" && probeNode != nil && probeNode.ISP != nil {
		expectedIP = strings.TrimSpace(probeNode.ISP.Server)
	}
	if probeNode != nil && expectedIP != "" {
		if vErr := remoteVerifyEgressFn(ctx, cred.Target, cred.Creds, *probeNode, expectedIP); vErr != nil {
			prevManifest := provenance.SignProvenance(host, provenance.ComputeConfigSHA256(live), secret, time.Now().Unix(), "ownlined")
			prevMB, _ := json.Marshal(prevManifest)
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			rollbackErr := remoteWriteSingBoxConfigFn(rbCtx, cred.Target, cred.Creds, live, prevMB)
			rbCancel()
			if rollbackErr != nil {
				return true, fmt.Errorf("egress verification failed: %v; rollback also failed: %v", vErr, rollbackErr)
			}
			return true, fmt.Errorf("egress verification failed (rolled back): %w", vErr)
		}
	}
	s.recordRemoteApply(host, provenance.ComputeConfigSHA256(rendered), expectedIP, remoteApplyModeForISP(updated.ISP))
	return true, nil
}

// verifyRemoteEgress starts a short-lived local sing-box client on the node
// using its freshly-applied VLESS inbound, sends probe requests through the
// actual proxy path, and asserts behavior matches the configured ISP mode:
//   - global residential mode: api.ipify.org must exit via expectedIP;
//   - ai_only split mode: api.ipify.org must return a valid direct IP (not
//     expectedIP when the node host is a distinct IP), and an AI domain must
//     yield an HTTP response (100..499) through isp-out.
func verifyRemoteEgress(ctx context.Context, target sshkit.Target, creds sshkit.Credentials, n core.Node, expectedIP string) error {
	if strings.TrimSpace(n.UUID) == "" || strings.TrimSpace(n.PublicKey) == "" || n.Port <= 0 {
		return fmt.Errorf("node has no usable VLESS parameters for egress probe")
	}
	listenPort := 20000 + int(time.Now().UnixNano()%20000)
	probe := map[string]any{
		"log": map[string]any{"level": "error"},
		"inbounds": []any{map[string]any{
			"type": "socks", "tag": "probe-in", "listen": "127.0.0.1", "listen_port": listenPort,
		}},
		"outbounds": []any{map[string]any{
			"type": "vless", "tag": "probe-out", "server": "127.0.0.1", "server_port": n.Port,
			"uuid": n.UUID, "flow": "xtls-rprx-vision",
			"tls": map[string]any{
				"enabled": true, "server_name": n.SNI,
				"utls":    map[string]any{"enabled": true, "fingerprint": "chrome"},
				"reality": map[string]any{"enabled": true, "public_key": n.PublicKey, "short_id": n.ShortID},
			},
		}},
		"route": map[string]any{"final": "probe-out", "rules": []any{map[string]any{"action": "sniff"}}},
	}
	probeJSON, err := json.Marshal(probe)
	if err != nil {
		return err
	}
	probeB64 := base64.StdEncoding.EncodeToString(probeJSON)
	aiOnly := n.ISP != nil && n.ISP.AIOnly
	checkTail := fmt.Sprintf(`    echo "$got"
    exit 0`)
	if aiOnly {
		checkTail = fmt.Sprintf(`    ai_code=$(curl -sS --max-time 8 -o /dev/null -w '%%{http_code}' --socks5-hostname 127.0.0.1:%d https://api.openai.com 2>/dev/null || echo "000")
    echo "direct=$got ai_code=$ai_code"
    exit 0`, listenPort)
	}
	script := fmt.Sprintf(`set -eu
cfg=$(mktemp /tmp/ownline-egress.XXXXXX.json)
log=/tmp/ownline-egress.$$.log
printf '%%s' '%s' | base64 -d > "$cfg"
/opt/sing-box/sing-box check -c "$cfg" >/dev/null
/opt/sing-box/sing-box run -c "$cfg" >"$log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; rm -f "$cfg" "$log"' EXIT
i=0
while [ "$i" -lt 25 ]; do
  if got=$(curl -fsS --max-time 8 --socks5-hostname 127.0.0.1:%d https://api.ipify.org 2>/dev/null); then
%s
  fi
  kill -0 "$pid" 2>/dev/null || { cat "$log" >&2; exit 1; }
  i=$((i+1))
  sleep 0.4
done
cat "$log" >&2
exit 1
`, probeB64, listenPort, checkTail)
	cli, err := sshkit.DialSSH(ctx, target, creds)
	if err != nil {
		return err
	}
	defer cli.Close()
	res, err := cli.Run(ctx, "sh -s", []byte(script), nil)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return fmt.Errorf("egress probe failed: exit=%d %s", res.ExitCode, detail)
	}
	out := strings.TrimSpace(res.Stdout)
	if aiOnly {
		var directIP string
		aiCode := 0
		for _, tok := range strings.Fields(out) {
			if strings.HasPrefix(tok, "direct=") {
				directIP = strings.TrimPrefix(tok, "direct=")
			} else if strings.HasPrefix(tok, "ai_code=") {
				_, _ = fmt.Sscanf(strings.TrimPrefix(tok, "ai_code="), "%d", &aiCode)
			}
		}
		if net.ParseIP(directIP) == nil {
			return fmt.Errorf("ai_only direct egress probe returned invalid IP %q", directIP)
		}
		exp := strings.TrimSpace(expectedIP)
		hostIP := net.ParseIP(strings.TrimSpace(n.Host))
		if exp != "" && hostIP != nil && hostIP.String() != exp && directIP == exp {
			return fmt.Errorf("ai_only direct path still exited via residential IP %q", directIP)
		}
		if aiCode < 100 || aiCode >= 500 {
			return fmt.Errorf("ai_only ISP probe failed: ai_code=%d", aiCode)
		}
		return nil
	}
	if out != strings.TrimSpace(expectedIP) {
		return fmt.Errorf("egress IP mismatch: got %q want %q", out, expectedIP)
	}
	return nil
}
