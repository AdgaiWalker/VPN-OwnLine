package nodeagent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// Sampler abstracts host NIC counter and boot/uptime collection for deterministic testing.
type Sampler interface {
	Sample() (bootID string, uptimeSec int64, counters map[string]core.NetCounter)
}

type LinuxSampler struct{}

func (LinuxSampler) Sample() (string, int64, map[string]core.NetCounter) {
	return core.ReadBootID(), core.ReadUptimeSeconds(), core.ReadInterfaceCounters()
}

// ServiceController abstracts managed sing-box lifecycle and sentinel management.
// It NEVER touches SSH or host firewall services.
type ServiceController interface {
	IsActive(ctx context.Context) bool
	IsPaused() bool
	SetPaused(ctx context.Context, paused bool, reason string) error
	ConfigSHA256() string
}

type SystemdController struct {
	SentinelPath   string
	ProvenancePath string
	ConfigPath     string
}

func (c SystemdController) verifyManagedManifest() error {
	raw, err := os.ReadFile(c.ProvenancePath)
	if err != nil {
		return fmt.Errorf("missing node provenance manifest: %w", err)
	}
	var m provenance.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("invalid node provenance manifest: %w", err)
	}
	if m.System != provenance.SystemIdentifier || strings.TrimSpace(m.Signature) == "" {
		return errors.New("unmanaged sing-box provenance manifest")
	}
	return nil
}

func (c SystemdController) IsActive(ctx context.Context) bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(cctx, "systemctl", "is-active", "--quiet", "sing-box").Run() == nil
}

func (c SystemdController) IsPaused() bool {
	return guard.IsQuotaPaused(c.SentinelPath)
}

func (c SystemdController) SetPaused(ctx context.Context, paused bool, reason string) error {
	if err := c.verifyManagedManifest(); err != nil {
		return err
	}
	if paused {
		payload := time.Now().UTC().Format(time.RFC3339) + " " + strings.TrimSpace(reason) + "\n"
		if err := store.AtomicWriteFile(c.SentinelPath, []byte(payload), 0o644); err != nil {
			return err
		}
		if _, err := exec.LookPath("systemctl"); err != nil {
			return nil
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(cctx, "systemctl", "stop", "sing-box").CombinedOutput()
		if err != nil {
			return fmt.Errorf("systemctl stop sing-box failed: %s", strings.TrimSpace(string(out)))
		}
		return nil
	}
	prevSentinel, prevErr := os.ReadFile(c.SentinelPath)
	hadPrevSentinel := prevErr == nil
	if err := os.Remove(c.SentinelPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", "start", "sing-box").CombinedOutput()
	if err != nil {
		startErr := fmt.Errorf("systemctl start sing-box failed: %s", strings.TrimSpace(string(out)))
		if hadPrevSentinel {
			if rerr := store.AtomicWriteFile(c.SentinelPath, prevSentinel, 0o644); rerr != nil {
				return errors.Join(startErr, fmt.Errorf("restore quota sentinel failed: %w", rerr))
			}
		}
		return startErr
	}
	return nil
}

func (c SystemdController) ConfigSHA256() string {
	raw, err := os.ReadFile(c.ConfigPath)
	if err != nil {
		return ""
	}
	return provenance.ComputeConfigSHA256(raw)
}

// NewHTTPClient builds an HTTPS client using system roots or an explicit pinned CA cert PEM.
func NewHTTPClient(caCertPEM string, timeout time.Duration) (*http.Client, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if strings.TrimSpace(caCertPEM) != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(caCertPEM)) {
			return nil, errors.New("invalid master_ca_cert_pem")
		}
		tlsCfg.RootCAs = pool
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: tlsCfg,
		},
	}, nil
}

// Agent runs the lightweight pull/heartbeat loop on a remote OwnLine node.
type Agent struct {
	Config            Config
	Version           string
	Sampler           Sampler
	Service           ServiceController
	Applier           ConfigApplier
	Updater           SelfUpdater
	DisableConfigPull bool
	DisableSelfUpdate bool
	HTTPClient        *http.Client
	Now               func() time.Time
}

func New(cfg Config, version string) (*Agent, error) {
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cli, err := NewHTTPClient(cfg.MasterCACertPEM, 15*time.Second)
	if err != nil {
		return nil, err
	}
	return &Agent{
		Config:  cfg,
		Version: version,
		Sampler: LinuxSampler{},
		Service: SystemdController{
			SentinelPath:   cfg.QuotaSentinelPath,
			ProvenancePath: cfg.ProvenancePath,
			ConfigPath:     cfg.SingBoxConfigPath,
		},
		Applier:    NewSystemdConfigApplier(cfg),
		Updater:    NewSystemdSelfUpdater(cfg, cli),
		HTTPClient: cli,
		Now:        time.Now,
	}, nil
}

// TickResult reports the outcome of one heartbeat cycle (useful for CLI --once and tests).
type TickResult struct {
	OK               bool              `json:"ok"`
	AckedSeq         uint64            `json:"acked_seq,omitempty"`
	Deduped          bool              `json:"deduped,omitempty"`
	DesiredService   string            `json:"desired_service,omitempty"`
	OfflineGuardTrip bool              `json:"offline_guard_trip,omitempty"`
	PendingRxBytes   int64             `json:"pending_rx_bytes"`
	PendingTxBytes   int64             `json:"pending_tx_bytes"`
	LocalGuard       *LocalGuardPolicy `json:"local_guard,omitempty"`
	ApplyReport      *ApplyReport      `json:"apply_report,omitempty"`
	UpgradeReport    *UpgradeReport    `json:"upgrade_report,omitempty"`
	RestartRequired  bool              `json:"restart_required,omitempty"`
	Error            string            `json:"error,omitempty"`
}

func (a *Agent) sampleIntoState(st *PersistedState) (rxDelta, txDelta int64, bootID string, uptimeSec int64) {
	bootID, uptimeSec, counters := a.Sampler.Sample()
	rebooted := st.BootID != "" && bootID != "" && st.BootID != bootID
	if bootID != "" {
		st.BootID = bootID
	}
	if st.Interfaces == nil {
		st.Interfaces = map[string]*NICTrackState{}
	}
	var sumRx, sumTx uint64
	for name, cur := range counters {
		if cur.RxMissing || cur.TxMissing {
			continue
		}
		trk := st.Interfaces[name]
		if trk == nil {
			trk = &NICTrackState{}
			st.Interfaces[name] = trk
		}
		if rebooted {
			sumRx += trk.Rx.ResetForReboot(cur.RxBytes)
			sumTx += trk.Tx.ResetForReboot(cur.TxBytes)
		} else {
			sumRx += trk.Rx.Advance(cur.RxBytes)
			sumTx += trk.Tx.Advance(cur.TxBytes)
		}
	}
	rxDelta = int64(min(sumRx, uint64(1<<62)))
	txDelta = int64(min(sumTx, uint64(1<<62)))
	st.PendingRxBytes = core.SaturatingAdd(st.PendingRxBytes, rxDelta)
	st.PendingTxBytes = core.SaturatingAdd(st.PendingTxBytes, txDelta)
	return rxDelta, txDelta, bootID, uptimeSec
}

func (a *Agent) checkOfflineGuard(ctx context.Context, st *PersistedState, rxDelta, txDelta int64) (bool, error) {
	if st.LocalGuard == nil || !st.LocalGuard.Enabled || st.LocalGuard.RemainingAllowanceBytes < 0 {
		return false, nil
	}
	st.OfflineRxBytes = core.SaturatingAdd(st.OfflineRxBytes, rxDelta)
	st.OfflineTxBytes = core.SaturatingAdd(st.OfflineTxBytes, txDelta)
	used := core.ComputeDirectionalBytes(st.LocalGuard.Direction, st.OfflineRxBytes, st.OfflineTxBytes)
	if used >= st.LocalGuard.RemainingAllowanceBytes {
		if !a.Service.IsPaused() {
			if err := a.Service.SetPaused(ctx, true, "offline_local_guard"); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	return false, nil
}

func sanitizeAgentError(err error) string {
	if err == nil {
		return ""
	}
	msg := core.RedactText(err.Error())
	msg = strings.ReplaceAll(msg, "\r", " ")
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.TrimSpace(msg)
	if utf8.RuneCountInString(msg) > 240 {
		runes := []rune(msg)
		return string(runes[:237]) + "..."
	}
	return msg
}

// TickOnce samples NIC counters, posts the spooled delta to master, applies any
// pause/resume directive, or evaluates the offline local guard if master is unreachable.
func (a *Agent) TickOnce(ctx context.Context) TickResult {
	st, err := LoadState(a.Config.StatePath)
	if err != nil {
		return TickResult{OK: false, Error: "load agent state: " + err.Error()}
	}
	rxDelta, txDelta, bootID, uptimeSec := a.sampleIntoState(&st)

	diskSHA := a.Service.ConfigSHA256()
	if diskSHA == "" || (st.AppliedConfigSHA256 != "" && st.AppliedConfigSHA256 != diskSHA) {
		st.AppliedTemplateSHA256 = ""
		st.AppliedConfigSHA256 = ""
	}
	var caps []string
	if !a.DisableConfigPull {
		caps = append(caps, CapabilityConfigPullV1)
	}
	if !a.DisableSelfUpdate {
		caps = append(caps, CapabilityAgentSelfUpdateV1)
	}
	sentReport := st.PendingApplyReport
	sentUpgradeReport := st.PendingUpgradeReport

	reqBody := HeartbeatRequest{
		Host:                  a.Config.Host,
		Seq:                   st.NextSeq,
		RxDeltaBytes:          st.PendingRxBytes,
		TxDeltaBytes:          st.PendingTxBytes,
		SampleWindowSec:       a.Config.HeartbeatIntervalSec,
		BootID:                bootID,
		UptimeSec:             uptimeSec,
		SingBoxActive:         a.Service.IsActive(ctx),
		QuotaPaused:           a.Service.IsPaused(),
		ConfigSHA256:          diskSHA,
		AgentVersion:          a.Version,
		Arch:                  runtime.GOARCH,
		LastError:             st.LastError,
		OfflineGuardTripped:   st.OfflineGuardTripped,
		Capabilities:          caps,
		AppliedTemplateSHA256: st.AppliedTemplateSHA256,
		LastApply:             sentReport,
		LastUpgrade:           sentUpgradeReport,
	}

	resp, herr := a.postHeartbeat(ctx, reqBody)
	if herr != nil {
		tripped, guardErr := a.checkOfflineGuard(ctx, &st, rxDelta, txDelta)
		combinedErr := herr
		if guardErr != nil {
			combinedErr = errors.Join(herr, fmt.Errorf("offline guard pause failed: %w", guardErr))
		}
		st.LastError = sanitizeAgentError(combinedErr)
		if tripped {
			st.OfflineGuardTripped = true
		}
		_ = SaveState(a.Config.StatePath, st)
		return TickResult{
			OK:               false,
			OfflineGuardTrip: tripped,
			PendingRxBytes:   st.PendingRxBytes,
			PendingTxBytes:   st.PendingTxBytes,
			LocalGuard:       st.LocalGuard,
			Error:            combinedErr.Error(),
		}
	}

	// Master acknowledged current seq: clear pending spool and refresh local guard.
	// If local state was lost and reset behind master's LastSeq (Deduped && AckedSeq > NextSeq),
	// advance NextSeq to catch up while preserving newly sampled PendingRx/Tx bytes for the next tick.
	if resp.AckedSeq >= st.NextSeq {
		if !(resp.Deduped && resp.AckedSeq > st.NextSeq) {
			st.PendingRxBytes = 0
			st.PendingTxBytes = 0
		}
		if sentReport != nil {
			st.PendingApplyReport = nil
		}
		if sentUpgradeReport != nil {
			st.PendingUpgradeReport = nil
		}
		st.OfflineRxBytes = 0
		st.OfflineTxBytes = 0
		st.LastError = ""
		st.OfflineGuardTripped = false
		st.NextSeq = resp.AckedSeq + 1
	}
	if resp.LocalGuard != nil {
		cp := *resp.LocalGuard
		st.LocalGuard = &cp
	}
	if resp.HeartbeatSec >= MinHeartbeatIntervalSec && resp.HeartbeatSec <= MaxHeartbeatIntervalSec {
		a.Config.HeartbeatIntervalSec = resp.HeartbeatSec
	}

	var svcErr error
	// Pause BEFORE applying DesiredConfig so QuotaPaused prevents restarting sing-box.
	if resp.DesiredService == ServiceStatePaused {
		if !a.Service.IsPaused() || a.Service.IsActive(ctx) {
			svcErr = a.Service.SetPaused(ctx, true, resp.PauseReason)
		}
	}

	var applyRep *ApplyReport
	if resp.DesiredConfig != nil && !a.DisableConfigPull && a.Applier != nil {
		bundle := *resp.DesiredConfig
		bundleKey := strings.TrimSpace(bundle.TemplateSHA256)
		switch {
		case bundle.Revision < st.LastAppliedRevision:
			rep := ApplyReport{
				ConfigSHA256: diskSHA,
				Revision:     bundle.Revision,
				Status:       ApplyStatusFailed,
				Error:        "stale revision rejected",
				AppliedAt:    a.Now().UTC().Format(time.RFC3339),
			}
			st.PendingApplyReport = &rep
			applyRep = &rep
		case bundle.Revision == st.LastAppliedRevision && bundleKey != "" && st.LastAppliedTemplateSHA != "" && bundleKey != st.LastAppliedTemplateSHA:
			rep := ApplyReport{
				ConfigSHA256: diskSHA,
				Revision:     bundle.Revision,
				Status:       ApplyStatusFailed,
				Error:        "conflicting revision sha rejected",
				AppliedAt:    a.Now().UTC().Format(time.RFC3339),
			}
			st.PendingApplyReport = &rep
			applyRep = &rep
		case st.LastFailedSHA != "" && st.LastFailedSHA == bundleKey && bundle.Revision <= st.LastFailedRevision:
			// Circuit-breaker: wait for master to advance Revision before retrying this bad SHA.
		case bundle.Revision == st.LastAppliedRevision && bundleKey != "" && bundleKey == st.LastAppliedTemplateSHA && (st.AppliedConfigSHA256 == "" || st.AppliedConfigSHA256 == diskSHA):
			// Already applied or staged.
		default:
			quotaPaused := a.Service.IsPaused() || resp.DesiredService == ServiceStatePaused
			rep := a.Applier.Apply(ctx, bundle, ApplyOptions{
				QuotaPaused:    quotaPaused,
				CurrentDiskSHA: diskSHA,
			})
			cp := rep
			st.PendingApplyReport = &cp
			applyRep = &cp
			switch rep.Status {
			case ApplyStatusApplied:
				st.LastAppliedRevision = rep.Revision
				st.LastAppliedTemplateSHA = rep.AppliedTemplateSHA256
				st.AppliedTemplateSHA256 = rep.AppliedTemplateSHA256
				st.AppliedConfigSHA256 = rep.ConfigSHA256
				st.StagedConfig = false
				st.LastFailedSHA = ""
				st.LastFailedRevision = 0
			case ApplyStatusStaged:
				st.LastAppliedRevision = rep.Revision
				st.LastAppliedTemplateSHA = rep.AppliedTemplateSHA256
				st.AppliedTemplateSHA256 = ""
				st.AppliedConfigSHA256 = rep.ConfigSHA256
				st.StagedConfig = true
				st.LastFailedSHA = ""
				st.LastFailedRevision = 0
			default:
				st.LastFailedSHA = bundleKey
				st.LastFailedRevision = rep.Revision
			}
		}
	}

	// Resume AFTER DesiredConfig apply so sing-box starts once with the latest config.
	// Also retry when sentinel was already cleared on a prior failed start attempt.
	if svcErr == nil && resp.DesiredService == ServiceStateRunning && (a.Service.IsPaused() || !a.Service.IsActive(ctx)) {
		svcErr = a.Service.SetPaused(ctx, false, "")
	}
	if svcErr == nil && resp.DesiredService == ServiceStateRunning && st.StagedConfig && a.Service.IsActive(ctx) {
		st.StagedConfig = false
		st.AppliedTemplateSHA256 = st.LastAppliedTemplateSHA
		rep := ApplyReport{
			ConfigSHA256:          st.AppliedConfigSHA256,
			AppliedTemplateSHA256: st.LastAppliedTemplateSHA,
			Revision:              st.LastAppliedRevision,
			Status:                ApplyStatusApplied,
			AppliedAt:             a.Now().UTC().Format(time.RFC3339),
		}
		st.PendingApplyReport = &rep
		applyRep = &rep
	}
	if svcErr != nil {
		st.LastError = sanitizeAgentError(svcErr)
		_ = SaveState(a.Config.StatePath, st)
		return TickResult{
			OK:             false,
			AckedSeq:       resp.AckedSeq,
			Deduped:        resp.Deduped,
			DesiredService: resp.DesiredService,
			PendingRxBytes: st.PendingRxBytes,
			PendingTxBytes: st.PendingTxBytes,
			LocalGuard:     st.LocalGuard,
			ApplyReport:    applyRep,
			Error:          svcErr.Error(),
		}
	}

	var upgradeRep *UpgradeReport
	restartRequired := false
	if resp.DesiredUpgrade != nil && resp.DesiredConfig == nil && !a.DisableSelfUpdate && a.Updater != nil {
		du := *resp.DesiredUpgrade
		targetVer := strings.TrimSpace(du.Version)
		if IsUpgradeNeeded(a.Version, targetVer) {
			now := a.Now().UTC()
			if st.LastFailedUpgradeVersion != targetVer {
				st.LastFailedUpgradeVersion = ""
				st.LastFailedUpgradeAt = ""
				st.LastFailedUpgradeCount = 0
			}
			skip := false
			if st.LastFailedUpgradeVersion == targetVer {
				if st.LastFailedUpgradeCount >= 3 {
					skip = true
				} else if ts, perr := time.Parse(time.RFC3339, st.LastFailedUpgradeAt); perr == nil && now.Sub(ts) < 5*time.Minute {
					skip = true
				}
			}
			if !skip {
				rep, restart := a.Updater.Update(ctx, du)
				cp := rep
				st.PendingUpgradeReport = &cp
				upgradeRep = &cp
				if restart {
					st.LastFailedUpgradeVersion = ""
					st.LastFailedUpgradeAt = ""
					st.LastFailedUpgradeCount = 0
					restartRequired = true
				} else {
					st.LastFailedUpgradeVersion = targetVer
					st.LastFailedUpgradeAt = now.Format(time.RFC3339)
					st.LastFailedUpgradeCount++
				}
			}
		}
	}

	_ = SaveState(a.Config.StatePath, st)
	return TickResult{
		OK:              true,
		AckedSeq:        resp.AckedSeq,
		Deduped:         resp.Deduped,
		DesiredService:  resp.DesiredService,
		PendingRxBytes:  st.PendingRxBytes,
		PendingTxBytes:  st.PendingTxBytes,
		LocalGuard:      st.LocalGuard,
		ApplyReport:     applyRep,
		UpgradeReport:   upgradeRep,
		RestartRequired: restartRequired,
	}
}

func (a *Agent) postHeartbeat(ctx context.Context, reqBody HeartbeatRequest) (HeartbeatResponse, error) {
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return HeartbeatResponse{}, err
	}
	url := a.Config.MasterURL + "/join/agent/heartbeat"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return HeartbeatResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.Config.AgentToken)
	req.Header.Set("X-OwnLine-Host", a.Config.Host)

	res, err := a.HTTPClient.Do(req)
	if err != nil {
		return HeartbeatResponse{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 256*1024))
	if err != nil {
		return HeartbeatResponse{}, err
	}
	if res.StatusCode != http.StatusOK {
		return HeartbeatResponse{}, fmt.Errorf("heartbeat rejected (http %d)", res.StatusCode)
	}
	var out HeartbeatResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return HeartbeatResponse{}, fmt.Errorf("invalid heartbeat response: %w", err)
	}
	if !out.OK {
		if out.Error != "" {
			return HeartbeatResponse{}, errors.New(out.Error)
		}
		return HeartbeatResponse{}, errors.New("heartbeat returned ok=false")
	}
	return out, nil
}

// Run loops TickOnce until ctx is cancelled or a verified self-upgrade requires restart.
func (a *Agent) Run(ctx context.Context) error {
	if res := a.TickOnce(ctx); res.RestartRequired {
		return nil
	}
	for {
		interval := time.Duration(a.Config.HeartbeatIntervalSec) * time.Second
		if interval < time.Duration(MinHeartbeatIntervalSec)*time.Second {
			interval = time.Duration(DefaultHeartbeatIntervalSec) * time.Second
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			if res := a.TickOnce(ctx); res.RestartRequired {
				return nil
			}
		}
	}
}
