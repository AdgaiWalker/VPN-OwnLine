package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ops"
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

var (
	errRemoteRolledBack       = errors.New("remote apply rolled back cleanly")
	errStateReconcileRequired = errors.New("state reconcile required")
)

type remoteSSHCred struct {
	Target    sshkit.Target
	Creds     sshkit.Credentials
	expiresAt time.Time
}

type remoteApplyRecord struct {
	AppliedAt             string `json:"applied_at,omitempty"`
	ConfigSHA256          string `json:"config_sha256,omitempty"`
	EgressIP              string `json:"egress_ip,omitempty"`
	EgressVerified        bool   `json:"egress_verified"`
	PendingApply          bool   `json:"pending_apply,omitempty"`
	PendingReason         string `json:"pending_reason,omitempty"`
	DesiredMode           string `json:"desired_mode,omitempty"`
	AppliedMode           string `json:"applied_mode,omitempty"`
	Revision              int64  `json:"revision,omitempty"`
	DesiredTemplateSHA256 string `json:"desired_template_sha256,omitempty"`
	DesiredConfigSHA256   string `json:"desired_config_sha256,omitempty"`
	PreserveRealityKey    bool   `json:"preserve_reality_key,omitempty"`
	AppliedTemplateSHA256 string `json:"applied_template_sha256,omitempty"`
	LastApplyStatus       string `json:"last_apply_status,omitempty"`
	LastApplyError        string `json:"last_apply_error,omitempty"`
	LastFailedSHA         string `json:"last_failed_sha,omitempty"`
	LastFailedRevision    int64  `json:"last_failed_revision,omitempty"`
	LastTelemetrySeq      uint64 `json:"last_telemetry_seq,omitempty"`
}

// remoteEgressCheck describes the outcome of verifying a freshly applied remote config.
// Status is one of "verified", "inconclusive", or "mismatch".
type remoteEgressCheck struct {
	Status     string
	ObservedIP string
	Detail     string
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

func (s *Server) loadRemoteApplyState() (map[string]remoteApplyRecord, error) {
	path := s.remoteApplyStatePath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]remoteApplyRecord{}, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]remoteApplyRecord{}, nil
	}
	var state map[string]remoteApplyRecord
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("corrupt remote_apply_state.json: %w", err)
	}
	if state == nil {
		state = map[string]remoteApplyRecord{}
	}
	return state, nil
}

func (s *Server) recordRemoteApply(host, sha, observedIP string, verified bool, mode string) error {
	_, err := store.UpdateJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{}, func(cur map[string]remoteApplyRecord) (map[string]remoteApplyRecord, error) {
		if cur == nil {
			cur = map[string]remoteApplyRecord{}
		}
		prev := cur[remoteHostKey(host)]
		cur[remoteHostKey(host)] = remoteApplyRecord{
			AppliedAt:        time.Now().UTC().Format(time.RFC3339),
			ConfigSHA256:     sha,
			EgressIP:         observedIP,
			EgressVerified:   verified,
			PendingApply:     false,
			PendingReason:    "",
			DesiredMode:      mode,
			AppliedMode:      mode,
			Revision:         prev.Revision,
			LastTelemetrySeq: prev.LastTelemetrySeq,
		}
		return cur, nil
	})
	return err
}

func (s *Server) recordRemotePending(host, desiredMode, reason string) error {
	_, err := store.UpdateJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{}, func(cur map[string]remoteApplyRecord) (map[string]remoteApplyRecord, error) {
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
	return err
}

func (s *Server) hostSupportsConfigPull(host string) bool {
	key := remoteHostKey(host)
	if key == "" || s.fleetState == nil {
		return false
	}
	doc, err := s.fleetState.LoadAll()
	if err != nil {
		return false
	}
	entry, ok := doc.Hosts[key]
	if !ok || entry.Telemetry == nil {
		return false
	}
	return entry.Telemetry.Source == "agent" && nodeagent.HasCapability(entry.Telemetry.Capabilities, nodeagent.CapabilityConfigPullV1)
}

func (s *Server) buildDesiredRemoteBundle(tx *core.NodeManager, host string, revision int64) (nodeagent.DesiredConfigBundle, string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nodeagent.DesiredConfigBundle{}, "", errors.New("missing remote host")
	}
	all, err := tx.List()
	if err != nil {
		return nodeagent.DesiredConfigBundle{}, "", err
	}
	var hostNodes []core.Node
	for _, n := range all {
		if !n.Local && n.Enabled && n.Source != "external" && strings.EqualFold(strings.TrimSpace(n.Host), host) {
			hostNodes = append(hostNodes, n)
		}
	}
	if len(hostNodes) == 0 {
		return nodeagent.DesiredConfigBundle{}, "", fmt.Errorf("no enabled managed nodes on host %s", host)
	}
	preserveKey := false
	expectedPubKeys := map[int]string{}
	var opts render.SingBoxOptions
	for i := range hostNodes {
		if strings.EqualFold(hostNodes[i].Type, "hysteria2") {
			if hostNodes[i].CertPath == "" {
				hostNodes[i].CertPath = "/opt/sing-box/hy2.crt"
			}
			if hostNodes[i].KeyPath == "" {
				hostNodes[i].KeyPath = "/opt/sing-box/hy2.key"
			}
		} else if !strings.EqualFold(strings.TrimSpace(hostNodes[i].Type), "hysteria2") {
			// Never transmit REALITY private keys over heartbeat JSON (including omitted Type,
			// which render.RenderSingBoxConfig treats as VLESS); always hydrate on edge.
			hostNodes[i].PrivateKey = nodeagent.RealityPrivateKeyPlaceholder
			preserveKey = true
			if hostNodes[i].Port > 0 && strings.TrimSpace(hostNodes[i].PublicKey) != "" {
				expectedPubKeys[hostNodes[i].Port] = strings.TrimSpace(hostNodes[i].PublicKey)
			}
		}
		if hostNodes[i].ISP != nil && opts.ISP == nil {
			opts.ISP = hostNodes[i].ISP
		}
	}
	rendered, err := render.RenderSingBoxConfig(hostNodes, opts)
	if err != nil {
		return nodeagent.DesiredConfigBundle{}, "", fmt.Errorf("render remote pull config: %w", err)
	}
	tmplSHA := provenance.ComputeConfigSHA256(rendered)
	secret, err := provenance.LoadMasterSecret(s.dataDir, true)
	if err != nil {
		return nodeagent.DesiredConfigBundle{}, "", fmt.Errorf("load provenance secret: %w", err)
	}
	manifest := provenance.SignProvenance(host, tmplSHA, secret, time.Now().Unix(), "ownlined")
	mb, err := json.Marshal(manifest)
	if err != nil {
		return nodeagent.DesiredConfigBundle{}, "", err
	}
	bundle := nodeagent.DesiredConfigBundle{
		Revision:           revision,
		TemplateSHA256:     tmplSHA,
		PreserveRealityKey: preserveKey,
		ConfigJSON:         rendered,
		ManifestJSON:       mb,
	}
	if len(expectedPubKeys) > 0 {
		bundle.ExpectedRealityPublicKeys = expectedPubKeys
	}
	if !preserveKey {
		bundle.ConfigSHA256 = tmplSHA
	}
	if err := bundle.ValidateSize(); err != nil {
		if s.events != nil {
			s.events.Log(core.EventLevelWarn, core.EventSrcControl, "config_pull_bundle_too_large", host, err.Error())
		}
		return nodeagent.DesiredConfigBundle{}, "", err
	}
	return bundle, remoteApplyModeForISP(opts.ISP), nil
}

func (s *Server) queueRemoteConfigPull(tx *core.NodeManager, host, desiredMode string) (remoteApplyRecord, error) {
	key := remoteHostKey(host)
	var saved remoteApplyRecord
	var buildErr error
	_, err := store.UpdateJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{}, func(cur map[string]remoteApplyRecord) (map[string]remoteApplyRecord, error) {
		if cur == nil {
			cur = map[string]remoteApplyRecord{}
		}
		rec := cur[key]
		nextRev := max(rec.Revision, int64(0)) + 1
		bundle, renderedMode, berr := s.buildDesiredRemoteBundle(tx, host, nextRev)
		if berr != nil {
			buildErr = berr
			return cur, store.ErrNoChange
		}
		mode := desiredMode
		if mode == "" {
			mode = renderedMode
		}
		rec.PendingApply = true
		rec.PendingReason = "等待节点自动拉取生效（通常 <= 15s）"
		rec.DesiredMode = mode
		rec.Revision = nextRev
		rec.DesiredTemplateSHA256 = bundle.TemplateSHA256
		rec.DesiredConfigSHA256 = bundle.ConfigSHA256
		rec.PreserveRealityKey = bundle.PreserveRealityKey
		rec.LastFailedSHA = ""
		rec.LastFailedRevision = 0
		cur[key] = rec
		saved = rec
		return cur, nil
	})
	if buildErr != nil {
		return remoteApplyRecord{}, buildErr
	}
	if err != nil {
		return remoteApplyRecord{}, err
	}
	return saved, nil
}

func (s *Server) reconcileRemotePullOnHeartbeat(host string, req nodeagent.HeartbeatRequest) (int, *nodeagent.DesiredConfigBundle) {
	key := remoteHostKey(host)
	if key == "" {
		return nodeagent.DefaultHeartbeatIntervalSec, nil
	}
	// Steady-state fast path: zero disk writes when there is no pending apply and no ApplyReport.
	snap, lerr := s.loadRemoteApplyState()
	if lerr != nil {
		return nodeagent.DefaultHeartbeatIntervalSec, nil
	}
	snapRec, exists := snap[key]
	if !exists || (!snapRec.PendingApply && req.LastApply == nil) {
		return nodeagent.DefaultHeartbeatIntervalSec, nil
	}

	var rec remoteApplyRecord
	var convergedNow bool
	var staleSeq bool
	_, uerr := store.UpdateJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{}, func(cur map[string]remoteApplyRecord) (map[string]remoteApplyRecord, error) {
		if cur == nil {
			cur = map[string]remoteApplyRecord{}
		}
		r, ok := cur[key]
		if !ok {
			return cur, store.ErrNoChange
		}
		// Reject stale out-of-order heartbeats inside the lock so delayed packets
		// cannot clear PendingApply or overwrite state after a newer heartbeat landed.
		if req.Seq > 0 && req.Seq < r.LastTelemetrySeq {
			staleSeq = true
			rec = r
			return cur, store.ErrNoChange
		}
		changed := false
		if req.Seq > r.LastTelemetrySeq {
			r.LastTelemetrySeq = req.Seq
			changed = true
		}

		if rep := req.LastApply; rep != nil {
			switch rep.Status {
			case nodeagent.ApplyStatusApplied:
				if rep.Revision >= r.Revision {
					r.LastApplyStatus = rep.Status
					r.LastApplyError = ""
					if rep.ConfigSHA256 != "" {
						r.ConfigSHA256 = rep.ConfigSHA256
					}
					if rep.AppliedTemplateSHA256 != "" {
						r.AppliedTemplateSHA256 = rep.AppliedTemplateSHA256
					}
					if r.LastFailedRevision <= rep.Revision {
						r.LastFailedSHA = ""
						r.LastFailedRevision = 0
					}
					changed = true
				}
				if s.events != nil {
					s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "config_pull_applied", host,
						fmt.Sprintf("rev=%d template_sha=%s", rep.Revision, rep.AppliedTemplateSHA256))
				}
			case nodeagent.ApplyStatusStaged:
				if rep.Revision >= r.Revision {
					r.LastApplyStatus = nodeagent.ApplyStatusStaged
					r.LastApplyError = ""
					if r.PendingApply {
						r.PendingReason = "配额暂停中，配置已暂存落盘，恢复服务后自动校验生效"
					}
					changed = true
				}
				if s.events != nil {
					s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "config_pull_staged", host,
						fmt.Sprintf("rev=%d template_sha=%s", rep.Revision, rep.AppliedTemplateSHA256))
				}
			case nodeagent.ApplyStatusRolledBack, nodeagent.ApplyStatusFailed:
				// Only poison the circuit-breaker for the current active Revision.
				if rep.Revision == r.Revision {
					r.LastApplyStatus = rep.Status
					r.LastApplyError = strings.TrimSpace(rep.Error)
					r.LastFailedSHA = r.DesiredTemplateSHA256
					if rep.Revision > r.LastFailedRevision {
						r.LastFailedRevision = rep.Revision
					}
					if r.PendingApply && rep.Error != "" {
						r.PendingReason = fmt.Sprintf("远端拉取应用失败（%s）：%s", rep.Status, r.LastApplyError)
					}
					changed = true
				}
				if s.events != nil {
					s.events.Log(core.EventLevelWarn, core.EventSrcAgent, "config_pull_"+rep.Status, host,
						fmt.Sprintf("rev=%d err=%s", rep.Revision, strings.TrimSpace(rep.Error)))
				}
			}
		}

		if r.PendingApply {
			hasDiskSHA := strings.TrimSpace(req.ConfigSHA256) != ""
			tmplMatched := hasDiskSHA && r.DesiredTemplateSHA256 != "" && strings.EqualFold(strings.TrimSpace(req.AppliedTemplateSHA256), r.DesiredTemplateSHA256)
			diskMatched := hasDiskSHA && !r.PreserveRealityKey && r.DesiredConfigSHA256 != "" && strings.EqualFold(strings.TrimSpace(req.ConfigSHA256), r.DesiredConfigSHA256)
			ready := req.SingBoxActive && !req.QuotaPaused && (req.LastApply == nil || req.LastApply.Status != nodeagent.ApplyStatusStaged)
			if ready && (tmplMatched || diskMatched) {
				r.PendingApply = false
				r.PendingReason = ""
				r.AppliedMode = r.DesiredMode
				r.AppliedAt = time.Now().UTC().Format(time.RFC3339)
				r.ConfigSHA256 = strings.TrimSpace(req.ConfigSHA256)
				if req.AppliedTemplateSHA256 != "" {
					r.AppliedTemplateSHA256 = strings.TrimSpace(req.AppliedTemplateSHA256)
				}
				r.LastApplyStatus = nodeagent.ApplyStatusApplied
				r.LastApplyError = ""
				convergedNow = true
				changed = true
			}
		}

		rec = r
		if !changed {
			return cur, store.ErrNoChange
		}
		cur[key] = r
		return cur, nil
	})
	if uerr != nil || staleSeq {
		return nodeagent.DefaultHeartbeatIntervalSec, nil
	}
	if convergedNow {
		s.invalidateSubCache()
		return nodeagent.DefaultHeartbeatIntervalSec, nil
	}
	if !rec.PendingApply || !nodeagent.HasCapability(req.Capabilities, nodeagent.CapabilityConfigPullV1) {
		return nodeagent.DefaultHeartbeatIntervalSec, nil
	}
	if rec.LastFailedSHA != "" && rec.LastFailedSHA == rec.DesiredTemplateSHA256 && rec.Revision <= rec.LastFailedRevision {
		return nodeagent.DefaultHeartbeatIntervalSec, nil
	}
	bundle, _, err := s.buildDesiredRemoteBundle(s.nodes, host, max(rec.Revision, int64(1)))
	if err != nil {
		return nodeagent.MinHeartbeatIntervalSec, nil
	}
	// Enforce immutable Revision-to-SHA binding if nodes.json changed concurrently.
	if rec.DesiredTemplateSHA256 != "" && bundle.TemplateSHA256 != rec.DesiredTemplateSHA256 {
		var bumpedBundle nodeagent.DesiredConfigBundle
		var bumpErr error
		_, uerr2 := store.UpdateJSON(s.remoteApplyStatePath(), map[string]remoteApplyRecord{}, func(cur map[string]remoteApplyRecord) (map[string]remoteApplyRecord, error) {
			if cur == nil {
				cur = map[string]remoteApplyRecord{}
			}
			r := cur[key]
			nextRev := max(r.Revision, int64(0)) + 1
			b, mode, berr := s.buildDesiredRemoteBundle(s.nodes, host, nextRev)
			if berr != nil {
				bumpErr = berr
				return cur, store.ErrNoChange
			}
			r.PendingApply = true
			r.Revision = nextRev
			r.DesiredMode = mode
			r.DesiredTemplateSHA256 = b.TemplateSHA256
			r.DesiredConfigSHA256 = b.ConfigSHA256
			r.PreserveRealityKey = b.PreserveRealityKey
			r.LastFailedSHA = ""
			r.LastFailedRevision = 0
			cur[key] = r
			bumpedBundle = b
			return cur, nil
		})
		if uerr2 != nil || bumpErr != nil {
			return nodeagent.MinHeartbeatIntervalSec, nil
		}
		bundle = bumpedBundle
	}
	return nodeagent.MinHeartbeatIntervalSec, &bundle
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

func remoteWriteCommand(username string) string {
	if strings.TrimSpace(username) == "root" {
		return "sh -s"
	}
	return "sudo -n bash -c 'sh -s'"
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
if command -v flock >/dev/null 2>&1; then
  flock -x -w 15 9 || { echo "OWNLINE_LOCK_TIMEOUT" >&2; exit 12; }
fi
cfg=/opt/sing-box/config.json
prov=/etc/sing-box/.evergreen-provenance.json
tmp=$(mktemp /opt/sing-box/.config.apply.XXXXXX)
prov_tmp=$(mktemp /etc/sing-box/.prov.apply.XXXXXX 2>/dev/null || mktemp /tmp/ownline-prov.XXXXXX)
prev=$(mktemp /tmp/ownline-singbox-prev.XXXXXX)
prev_prov=$(mktemp /tmp/ownline-prov-prev.XXXXXX)
had_prev_prov=0
trap 'rm -f "$tmp" "$prov_tmp" "$prev" "$prev_prov"' EXIT
cp -p "$cfg" "$prev"
if [ -f "$prov" ]; then
  cp -p "$prov" "$prev_prov"
  had_prev_prov=1
fi
rollback_all() {
  rb_ok=1
  cp -p "$prev" "$cfg" || rb_ok=0
  if [ "$had_prev_prov" -eq 1 ]; then
    cp -p "$prev_prov" "$prov" && chmod 600 "$prov" || rb_ok=0
  else
    rm -f "$prov" || rb_ok=0
  fi
  if systemctl restart sing-box >/dev/null 2>&1 && systemctl is-active --quiet sing-box >/dev/null 2>&1; then
    :
  else
    rb_ok=0
  fi
  if [ "$rb_ok" -eq 1 ]; then
    echo "OWNLINE_ROLLBACK_OK" >&2
  else
    echo "OWNLINE_ROLLBACK_FAILED" >&2
  fi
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
	res, err := cli.Run(ctx, remoteWriteCommand(target.Username), []byte(script), nil)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "OWNLINE_APPLY_OK") {
		detail := strings.TrimSpace(res.Stderr)
		if len(detail) > 600 {
			detail = detail[:600]
		}
		if strings.Contains(res.Stderr, "OWNLINE_ROLLBACK_OK") || strings.Contains(res.Stderr, "OWNLINE_LOCK_TIMEOUT") {
			return fmt.Errorf("%w: exit=%d %s", errRemoteRolledBack, res.ExitCode, detail)
		}
		return fmt.Errorf("remote apply failed: exit=%d %s", res.ExitCode, detail)
	}
	return nil
}

// resolveRemoteCred resolves a request-private one-time SSH credential (without mutating
// s.remoteSSH) or falls back to the in-memory cached credential for host. When a one-time
// credential omits Fingerprint, it only reuses a cached fingerprint if host, port, and
// username all match.
func (s *Server) loadRemoteApplyStateIgnoreErr() map[string]remoteApplyRecord {
	st, err := s.loadRemoteApplyState()
	if err != nil {
		return map[string]remoteApplyRecord{}
	}
	return st
}

// applyPendingRemoteModeForSub clones ISP configs for remote nodes whose desired
// mode has not yet been confirmed on the server so Clash subscriptions do not
// prematurely advertise udp: true while the remote host still runs global mode.
func applyPendingRemoteModeForSub(nodes []core.Node, state map[string]remoteApplyRecord) []core.Node {
	if len(state) == 0 {
		return nodes
	}
	out := make([]core.Node, len(nodes))
	copy(out, nodes)
	for i := range out {
		n := &out[i]
		if n.Local || n.Source == "external" {
			continue
		}
		rec, ok := state[remoteHostKey(n.Host)]
		if !ok || !rec.PendingApply {
			continue
		}
		if n.ISP == nil {
			// Fail safe to udp: false while pending convergence even if AppliedMode
			// still reads "direct", because the edge may have applied global before reporting.
			n.ISP = &core.ISPConfig{AIOnly: false, UDP: false}
			continue
		}
		if rec.AppliedMode == "ai_only" || rec.AppliedMode == "global" {
			ispCopy := *n.ISP
			ispCopy.AIOnly = rec.AppliedMode == "ai_only"
			n.ISP = &ispCopy
		} else {
			// Unknown applied state on a pending node: fail safe to global (no premature UDP unlock).
			ispCopy := *n.ISP
			ispCopy.AIOnly = false
			n.ISP = &ispCopy
		}
	}
	return out
}

func parseOneTimeSSHCred(body map[string]any, n core.Node) *remoteSSHCred {
	pass, _ := body["ssh_password"].(string)
	privKey, _ := body["ssh_private_key"].(string)
	if pass == "" && strings.TrimSpace(privKey) == "" {
		return nil
	}
	passphrase, _ := body["ssh_passphrase"].(string)
	sshUser := stringField(body, "ssh_user")
	if sshUser == "" {
		sshUser = n.SSHUser
	}
	if sshUser == "" {
		sshUser = "root"
	}
	sshPort, ok := intFromAny(body["ssh_port"], n.SSHPort)
	if !ok || sshPort < 1 || sshPort > 65535 {
		sshPort = 22
	}
	return &remoteSSHCred{
		Target: sshkit.Target{
			Host:        n.Host,
			Address:     n.Host,
			Port:        sshPort,
			Username:    sshUser,
			Fingerprint: stringField(body, "ssh_fingerprint"),
		},
		Creds: sshkit.Credentials{
			Password:   pass,
			PrivateKey: privKey,
			Passphrase: passphrase,
		},
	}
}

func (s *Server) resolveRemoteCred(host string, oneTime *remoteSSHCred) (remoteSSHCred, bool) {
	if oneTime != nil && (oneTime.Creds.Password != "" || strings.TrimSpace(oneTime.Creds.PrivateKey) != "") {
		resolved := *oneTime
		if strings.TrimSpace(resolved.Target.Fingerprint) == "" {
			if cached, ok := s.remoteSSHCredFor(host); ok &&
				strings.TrimSpace(cached.Target.Fingerprint) != "" &&
				cached.Target.Port == resolved.Target.Port &&
				strings.TrimSpace(cached.Target.Username) == strings.TrimSpace(resolved.Target.Username) {
				resolved.Target.Fingerprint = cached.Target.Fingerprint
			}
		}
		return resolved, true
	}
	return s.remoteSSHCredFor(host)
}

func (s *Server) renderRemoteHostConfig(tx *core.NodeManager, host string, live []byte) ([]byte, []core.Node, error) {
	all, err := tx.List()
	if err != nil {
		return nil, nil, err
	}
	var hostNodes []core.Node
	for _, n := range all {
		if !n.Local && n.Enabled && n.Source != "external" && strings.EqualFold(strings.TrimSpace(n.Host), host) {
			hostNodes = append(hostNodes, n)
		}
	}
	if len(hostNodes) == 0 {
		return nil, nil, fmt.Errorf("no enabled managed nodes on host %s", host)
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
		return nil, nil, fmt.Errorf("render remote config: %w", err)
	}
	return rendered, hostNodes, nil
}

// applyRemoteHostConfig renders the desired config for all enabled managed
// nodes on one remote host and pushes it over SSH. It returns false without
// an error when no credential is available, which is the deliberate manual fallback.
func (s *Server) applyRemoteHostConfig(ctx context.Context, tx *core.NodeManager, updated core.Node, oneTimeCred *remoteSSHCred) (bool, error) {
	if updated.Local || updated.Source == "external" {
		return false, nil
	}
	host := strings.TrimSpace(updated.Host)
	if host == "" {
		return false, nil
	}
	cred, ok := s.resolveRemoteCred(host, oneTimeCred)
	if !ok {
		return false, nil
	}
	applyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 120*time.Second)
	defer cancel()
	ctx = applyCtx

	live, err := remoteReadSingBoxConfigFn(ctx, cred.Target, cred.Creds)
	if err != nil {
		return true, fmt.Errorf("read remote config: %w", err)
	}
	prevSHA := provenance.ComputeConfigSHA256(live)

	rendered, hostNodes, err := s.renderRemoteHostConfig(tx, host, live)
	if err != nil {
		return true, err
	}
	secret, err := provenance.LoadMasterSecret(s.dataDir, false)
	if err != nil {
		return true, fmt.Errorf("load provenance secret: %w", err)
	}
	renderedSHA := provenance.ComputeConfigSHA256(rendered)
	manifest := provenance.SignProvenance(host, renderedSHA, secret, time.Now().Unix(), "ownlined")
	mb, err := json.Marshal(manifest)
	if err != nil {
		return true, err
	}
	if err := remoteWriteSingBoxConfigFn(ctx, cred.Target, cred.Creds, rendered, mb); err != nil {
		if errors.Is(err, errRemoteRolledBack) {
			return true, fmt.Errorf("remote sing-box apply: %w", err)
		}
		// Ambiguous outcome (e.g., SSH dropped after swap): verify remote SHA before claiming rollback.
		chkCtx, chkCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		after, rerr := remoteReadSingBoxConfigFn(chkCtx, cred.Target, cred.Creds)
		chkCancel()
		if rerr == nil && provenance.ComputeConfigSHA256(after) == prevSHA {
			return true, fmt.Errorf("remote sing-box apply failed (verified remote unchanged): %w", err)
		}
		_ = s.recordRemotePending(host, remoteApplyModeForISP(updated.ISP), "远端应用结果不确定，请核对或重试协调配置。")
		return true, fmt.Errorf("%w: remote apply ambiguous (%v)", errStateReconcileRequired, err)
	}
	var probeNode *core.Node
	for i := range hostNodes {
		if hostNodes[i].Enabled && strings.EqualFold(hostNodes[i].Type, "vless") {
			probeNode = &hostNodes[i]
			break
		}
	}
	expectedIP := strings.TrimSpace(updated.ExitIP)
	// Never treat ISP proxy ingress address as a verified residential exit IP.
	if expectedIP != "" && probeNode != nil && probeNode.ISP != nil && expectedIP == strings.TrimSpace(probeNode.ISP.Server) && net.ParseIP(expectedIP) == nil {
		expectedIP = ""
	}
	observedIP := ""
	egressVerified := false
	if probeNode != nil && probeNode.ISP != nil && strings.TrimSpace(probeNode.ISP.Server) != "" {
		check, vErr := remoteVerifyEgressFn(ctx, cred.Target, cred.Creds, *probeNode, expectedIP)
		if vErr != nil || check.Status == "mismatch" {
			detail := check.Detail
			if vErr != nil {
				detail = vErr.Error()
			}
			prevManifest := provenance.SignProvenance(host, prevSHA, secret, time.Now().Unix(), "ownlined")
			prevMB, _ := json.Marshal(prevManifest)
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			rollbackErr := remoteWriteSingBoxConfigFn(rbCtx, cred.Target, cred.Creds, live, prevMB)
			rbCancel()
			if rollbackErr != nil {
				_ = s.recordRemotePending(host, remoteApplyModeForISP(updated.ISP), "出口验证失败且远端回滚失败，请人工核对。")
				return true, fmt.Errorf("%w: egress verification failed (%s); rollback also failed (%v)", errStateReconcileRequired, detail, rollbackErr)
			}
			return true, fmt.Errorf("egress verification failed (rolled back): %s", detail)
		}
		if check.Status == "verified" && net.ParseIP(strings.TrimSpace(check.ObservedIP)) != nil {
			observedIP = strings.TrimSpace(check.ObservedIP)
			egressVerified = true
		}
	}
	if err := s.recordRemoteApply(host, renderedSHA, observedIP, egressVerified, remoteApplyModeForISP(updated.ISP)); err != nil {
		return true, fmt.Errorf("%w: remote config applied but persisting remote_apply_state failed: %v", errStateReconcileRequired, err)
	}
	return true, nil
}

func parseCloudflareTraceIP(raw string) string {
	ip, _ := ops.ParseCloudflareTrace(raw)
	if net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

func evaluateRemoteEgressOutput(aiOnly bool, expectedIP, out string) remoteEgressCheck {
	var directBase, viaNormal, viaAI, aiState string
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "direct_base":
			directBase = strings.TrimSpace(v)
		case "via_normal":
			viaNormal = strings.TrimSpace(v)
		case "via_ai":
			viaAI = strings.TrimSpace(v)
		case "ai_state":
			aiState = strings.TrimSpace(v)
		}
	}
	if !aiOnly {
		if net.ParseIP(viaNormal) == nil {
			return remoteEgressCheck{Status: "mismatch", Detail: fmt.Sprintf("global egress probe returned invalid IP %q", viaNormal)}
		}
		if exp := strings.TrimSpace(expectedIP); exp != "" && viaNormal != exp {
			return remoteEgressCheck{Status: "mismatch", Detail: fmt.Sprintf("egress IP mismatch: got %q want %q", viaNormal, exp)}
		}
		if net.ParseIP(directBase) != nil && viaNormal == directBase {
			return remoteEgressCheck{Status: "mismatch", Detail: fmt.Sprintf("global egress exited via direct VPS IP %q", viaNormal)}
		}
		return remoteEgressCheck{Status: "verified", ObservedIP: viaNormal}
	}

	if net.ParseIP(viaNormal) == nil {
		return remoteEgressCheck{Status: "mismatch", Detail: fmt.Sprintf("ai_only direct probe returned invalid IP %q", viaNormal)}
	}
	if net.ParseIP(directBase) != nil && viaNormal != directBase {
		return remoteEgressCheck{Status: "mismatch", Detail: fmt.Sprintf("ai_only non-AI traffic did not exit direct (got %q, direct_base %q)", viaNormal, directBase)}
	}
	if net.ParseIP(viaAI) != nil {
		if net.ParseIP(directBase) != nil && viaAI == directBase {
			return remoteEgressCheck{Status: "mismatch", Detail: fmt.Sprintf("ai_only AI traffic exited via direct VPS IP %q", viaAI)}
		}
		if exp := strings.TrimSpace(expectedIP); exp != "" && viaAI != exp {
			return remoteEgressCheck{Status: "mismatch", Detail: fmt.Sprintf("ai_only AI egress mismatch: got %q want %q", viaAI, exp)}
		}
		return remoteEgressCheck{Status: "verified", ObservedIP: viaAI}
	}
	if aiState == "proxy_error" {
		return remoteEgressCheck{Status: "mismatch", Detail: "ai_only AI probe failed through ISP outbound"}
	}
	return remoteEgressCheck{Status: "inconclusive", Detail: "ai_only direct route verified; AI trace endpoints returned inconclusive response"}
}

// verifyRemoteEgress starts a short-lived local sing-box client on the node
// using its freshly-applied VLESS inbound and compares probe results against
// the VPS direct baseline.
func verifyRemoteEgress(ctx context.Context, target sshkit.Target, creds sshkit.Credentials, n core.Node, expectedIP string) (remoteEgressCheck, error) {
	if strings.TrimSpace(n.UUID) == "" || strings.TrimSpace(n.PublicKey) == "" || n.Port <= 0 {
		return remoteEgressCheck{}, fmt.Errorf("node has no usable VLESS parameters for egress probe")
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
		return remoteEgressCheck{}, err
	}
	probeB64 := base64.StdEncoding.EncodeToString(probeJSON)
	aiOnly := n.ISP != nil && n.ISP.AIOnly
	checkTail := `    echo "direct_base=$direct_base"
    echo "via_normal=$got"
    exit 0`
	if aiOnly {
		checkTail = fmt.Sprintf(`    via_ai=""
    ai_state="inconclusive"
    for url in https://chatgpt.com/cdn-cgi/trace https://claude.ai/cdn-cgi/trace https://api.openai.com/cdn-cgi/trace; do
      body=$(curl -sS --max-time 8 -w '\n__CODE__=%%{http_code}' --socks5-hostname 127.0.0.1:%d "$url" 2>/dev/null) || { ai_state="proxy_error"; continue; }
      code=$(printf '%%s\n' "$body" | sed -n 's/^__CODE__=//p' | tail -n1)
      ip=$(printf '%%s\n' "$body" | sed -n 's/^ip=//p' | head -n1 | tr -d '[:space:]')
      if [ "$code" = "200" ] && [ -n "$ip" ]; then
        via_ai="$ip"
        ai_state="ok"
        break
      fi
      case "$code" in
        5*) ai_state="inconclusive" ;;
        000|"") ai_state="proxy_error" ;;
        *) ai_state="inconclusive" ;;
      esac
    done
    echo "direct_base=$direct_base"
    echo "via_normal=$got"
    echo "via_ai=$via_ai"
    echo "ai_state=$ai_state"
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
direct_base=$(curl -fsS --max-time 8 https://api.ipify.org 2>/dev/null | tr -d '[:space:]' || true)
i=0
while [ "$i" -lt 25 ]; do
  if got=$(curl -fsS --max-time 8 --socks5-hostname 127.0.0.1:%d https://api.ipify.org 2>/dev/null | tr -d '[:space:]'); then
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
		return remoteEgressCheck{}, err
	}
	defer cli.Close()
	res, err := cli.Run(ctx, "sh -s", []byte(script), nil)
	if err != nil {
		return remoteEgressCheck{}, err
	}
	if res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return remoteEgressCheck{}, fmt.Errorf("egress probe failed: exit=%d %s", res.ExitCode, detail)
	}
	return evaluateRemoteEgressOutput(aiOnly, expectedIP, res.Stdout), nil
}
