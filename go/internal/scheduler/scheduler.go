package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/providers"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// LocalNicSample holds one bidirectional local NIC snapshot used by the
// scheduler's telemetry loop (injectable via Options.LocalNicSamplerFn in tests).
type LocalNicSample struct {
	Counters      map[string]core.NetCounter
	BootID        string
	UptimeSec     int64
	SingBoxActive bool
	Now           time.Time
}

// Options configures intervals and optional test hooks for the background control-plane tasks
// replacing legacy systemd timers (probe, local-telemetry, usage-refresh, ipcheck, backup-remote).
type Options struct {
	DataDir           string
	ProbeEvery        time.Duration
	LocalTrafficEvery time.Duration
	UsageEvery        time.Duration
	IPCheckEvery      time.Duration
	BackupEvery       time.Duration
	QuotaSentinelPath string
	IPCheckEndpoint   string // defaults to "http://ip-api.com/json/%s?fields=status,country,city,as,org,hosting,proxy,mobile"
	HTTPClient        *http.Client
	TencentEndpoint   string // optional override for offline httptest
	DisableInitialRun bool   // skip startup warm refresh (used by fast soak tests)
	ControlServiceFn  func(ctx context.Context, action string) error
	LocalNicSamplerFn func() LocalNicSample
}

type Scheduler struct {
	opts       Options
	nodes      *core.NodeManager
	settings   *core.SettingsStore
	billing    *core.BillingStore
	telemetry  *core.TelemetryStore
	wg         sync.WaitGroup
	usageMu    sync.Mutex
	localNicMu sync.Mutex
}

func New(opts Options) *Scheduler {
	if opts.ProbeEvery <= 0 {
		opts.ProbeEvery = 2 * time.Minute
	}
	if opts.LocalTrafficEvery <= 0 {
		opts.LocalTrafficEvery = 60 * time.Second
	}
	if opts.UsageEvery <= 0 {
		opts.UsageEvery = 10 * time.Minute
	}
	if opts.IPCheckEvery <= 0 {
		opts.IPCheckEvery = 6 * time.Hour
	}
	if opts.BackupEvery <= 0 {
		opts.BackupEvery = 24 * time.Hour
	}
	if opts.QuotaSentinelPath == "" {
		opts.QuotaSentinelPath = guard.QuotaPausedPath
	}
	if opts.IPCheckEndpoint == "" {
		opts.IPCheckEndpoint = "http://ip-api.com/json/%s?fields=status,country,city,as,org,hosting,proxy,mobile"
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 8 * time.Second}
	}
	return &Scheduler{
		opts:      opts,
		nodes:     core.NewNodeManager(opts.DataDir),
		settings:  core.NewSettingsStore(opts.DataDir),
		billing:   core.NewBillingStore(opts.DataDir),
		telemetry: core.NewTelemetryStore(opts.DataDir),
	}
}

func (s *Scheduler) Start(ctx context.Context) {
	if !s.opts.DisableInitialRun {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				func() {
					defer func() { _ = recover() }()
					s.RunProbeOnce(ctx)
					s.RunUsageRefreshOnce(ctx)
				}()
			}
		}()
	}
	s.startLoop(ctx, s.opts.ProbeEvery, s.RunProbeOnce)
	s.startLoop(ctx, s.opts.LocalTrafficEvery, s.RunLocalTelemetryOnce)
	s.startLoop(ctx, s.opts.UsageEvery, s.RunUsageRefreshOnce)
	s.startLoop(ctx, s.opts.IPCheckEvery, s.RunIPCheckOnce)
	s.startLoop(ctx, s.opts.BackupEvery, s.RunBackupOnce)
}

func (s *Scheduler) Wait() {
	s.wg.Wait()
}

func (s *Scheduler) startLoop(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				func() {
					defer func() { _ = recover() }()
					fn(ctx)
				}()
			}
		}
	}()
}

// ProbeNode checks reachability for either VLESS (TCP) or Hysteria2 (UDP/QUIC).
func ProbeNode(ctx context.Context, n core.Node) (bool, int64, string) {
	addr := net.JoinHostPort(n.Host, fmt.Sprintf("%d", n.Port))
	start := time.Now()
	if strings.EqualFold(n.Type, "hysteria2") {
		if n.Local {
			if _, err := exec.LookPath("systemctl"); err == nil {
				if err := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "sing-box").Run(); err == nil {
					return true, time.Since(start).Milliseconds(), ""
				}
			}
		}
		d := net.Dialer{Timeout: 2 * time.Second}
		conn, err := d.DialContext(ctx, "udp", addr)
		if err != nil {
			return false, 0, "port"
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(400 * time.Millisecond))
		// Send a minimal QUIC-like probe byte; an immediate ICMP port-unreachable surfaces as ECONNREFUSED on Read.
		_, werr := conn.Write([]byte{0xc0, 0x00, 0x00, 0x00, 0x01})
		if werr != nil {
			return false, 0, "port"
		}
		buf := make([]byte, 64)
		_, rerr := conn.Read(buf)
		ms := time.Since(start).Milliseconds()
		if rerr != nil {
			if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
				// UDP silent drop / no ICMP unreachable means port is not actively refusing packets.
				return true, ms, ""
			}
			if strings.Contains(strings.ToLower(rerr.Error()), "refused") {
				return false, 0, "port"
			}
		}
		return true, ms, ""
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, derr := dialer.DialContext(ctx, "tcp", addr)
	ms := time.Since(start).Milliseconds()
	if derr != nil {
		return false, 0, "port"
	}
	_ = conn.Close()
	return true, ms, ""
}

// RunProbeOnce probes all enabled nodes concurrently (bounded to 8 workers) and updates status.json (0600).
func (s *Scheduler) RunProbeOnce(ctx context.Context) {
	nodes, err := s.nodes.List()
	if err != nil {
		return
	}
	eligible := make([]core.Node, 0, len(nodes))
	for _, n := range nodes {
		if n.Enabled && n.Name != "" && n.Host != "" && n.Port > 0 {
			eligible = append(eligible, n)
		}
	}
	status := map[string]any{
		"_ts": time.Now().UTC().Format(time.RFC3339),
	}
	if len(eligible) > 0 {
		const maxWorkers = 8
		sem := make(chan struct{}, maxWorkers)
		var mu sync.Mutex
		var wg sync.WaitGroup
	probeLoop:
		for _, node := range eligible {
			if ctx.Err() != nil {
				break probeLoop
			}
			select {
			case <-ctx.Done():
				break probeLoop
			case sem <- struct{}{}:
			}
			if ctx.Err() != nil {
				<-sem
				break probeLoop
			}
			wg.Add(1)
			go func(n core.Node) {
				defer wg.Done()
				defer func() { <-sem }()
				ok, ms, reason := ProbeNode(ctx, n)
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				if !ok {
					status[n.Name] = map[string]any{"ok": false, "reason": reason}
				} else {
					status[n.Name] = map[string]any{"ok": true, "ms": ms}
				}
				mu.Unlock()
			}(node)
		}
		wg.Wait()
	}
	if ctx.Err() != nil {
		return
	}
	_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "status.json"), status)
}

func (s *Scheduler) quotaThreshold() int {
	qs, err := store.LoadJSON(filepath.Join(s.opts.DataDir, "quota_settings.json"), map[string]any{})
	if err == nil {
		if v, ok := qs["threshold"].(float64); ok && v >= 1 && v <= 100 {
			return int(v)
		}
	}
	return 85
}

func (s *Scheduler) controlSingBox(ctx context.Context, action string) error {
	if s.opts.ControlServiceFn != nil {
		return s.opts.ControlServiceFn(ctx, action)
	}
	return provenance.VerifyLocalAndRunSystemctl(ctx, s.opts.DataDir, action, "sing-box")
}

type localNicState struct {
	BootID    string                            `json:"boot_id,omitempty"`
	UptimeSec int64                             `json:"uptime_sec,omitempty"`
	Rx        map[string]core.CounterTrackState `json:"rx,omitempty"`
	Tx        map[string]core.CounterTrackState `json:"tx,omitempty"`
	Seq       uint64                            `json:"seq,omitempty"`
}

func addUint64ToInt64Sat(base int64, delta uint64) int64 {
	if delta >= uint64(math.MaxInt64) {
		return math.MaxInt64
	}
	return core.SaturatingAdd(base, int64(delta))
}

func (s *Scheduler) hasTencentConfig() bool {
	tc, err := store.LoadJSON(filepath.Join(s.opts.DataDir, "tc.json"), map[string]any{})
	if err != nil {
		return false
	}
	sid, _ := tc["secret_id"].(string)
	skey, _ := tc["secret_key"].(string)
	return strings.TrimSpace(sid) != "" && strings.TrimSpace(skey) != ""
}

func (s *Scheduler) hasFreshLocalCloudUsage(host string, now time.Time) bool {
	usage, err := store.LoadJSON(filepath.Join(s.opts.DataDir, "usage.json"), map[string]any{})
	if err != nil {
		return false
	}
	return core.UsageFresh(usage, host, now)
}

func (s *Scheduler) readLocalNicSample(ctx context.Context) LocalNicSample {
	if s.opts.LocalNicSamplerFn != nil {
		sample := s.opts.LocalNicSamplerFn()
		if sample.Now.IsZero() {
			sample.Now = time.Now().UTC()
		}
		return sample
	}
	active := false
	if _, err := exec.LookPath("systemctl"); err == nil {
		if err := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "sing-box").Run(); err == nil {
			active = true
		}
	}
	return LocalNicSample{
		Counters:      core.ReadInterfaceCounters(),
		BootID:        core.ReadBootID(),
		UptimeSec:     core.ReadUptimeSeconds(),
		SingBoxActive: active,
		Now:           time.Now().UTC(),
	}
}

func (s *Scheduler) hostInQuotaState(host string) bool {
	st, err := store.LoadJSON(filepath.Join(s.opts.DataDir, "quota_state.json"), quotaState{})
	if err != nil {
		return false
	}
	if st.Pending == "stop" {
		return true
	}
	for _, ip := range st.Stopped {
		if strings.EqualFold(strings.TrimSpace(ip), strings.TrimSpace(host)) {
			return true
		}
	}
	return false
}

// RunLocalTelemetryOnce samples the master's local bidirectional NIC counters,
// updates telemetry.json + traffic_history.json, and enforces the local billing
// circuit breaker when tc.json is absent or overridden by billing.json.
func (s *Scheduler) RunLocalTelemetryOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	nodes, err := s.nodes.List()
	if err != nil {
		return
	}
	s.sampleLocalTelemetry(ctx, nodes, s.hasTencentConfig(), false)
}

// sampleLocalTelemetry returns true when the local host is explicitly governed
// by a prepaid rule in billing.json (so enforceLocalQuotaBreaker skips it).
func (s *Scheduler) sampleLocalTelemetry(ctx context.Context, nodes []core.Node, hasTC, freshCloudThisRun bool) bool {
	var localNode *core.Node
	for i := range nodes {
		if nodes[i].Local && strings.TrimSpace(nodes[i].Host) != "" {
			cp := nodes[i]
			localNode = &cp
			break
		}
	}
	if localNode == nil || ctx.Err() != nil {
		return false
	}

	s.localNicMu.Lock()
	defer s.localNicMu.Unlock()

	host := strings.TrimSpace(localNode.Host)
	rule, hasRule, err := s.billing.GetHost(host)
	if err != nil {
		log.Print("local billing rule load failed")
		return false
	}
	prepaidOverride := hasRule && rule.Mode == core.BillingModePrepaid

	sample := s.readLocalNicSample(ctx)
	if len(sample.Counters) == 0 {
		return prepaidOverride
	}
	now := sample.Now.UTC()

	statePath := filepath.Join(s.opts.DataDir, "local_nic_state.json")
	st, err := store.LoadJSON(statePath, localNicState{})
	if err != nil {
		log.Print("local nic state load failed")
		return prepaidOverride
	}
	next := localNicState{
		BootID:    st.BootID,
		UptimeSec: st.UptimeSec,
		Rx:        make(map[string]core.CounterTrackState, len(st.Rx)+len(sample.Counters)),
		Tx:        make(map[string]core.CounterTrackState, len(st.Tx)+len(sample.Counters)),
		Seq:       st.Seq + 1,
	}
	for k, v := range st.Rx {
		next.Rx[k] = v
	}
	for k, v := range st.Tx {
		next.Tx[k] = v
	}

	bootChanged := st.BootID != "" && sample.BootID != "" && sample.BootID != st.BootID
	sameBoot := st.BootID != "" && sample.BootID != "" && sample.BootID == st.BootID
	uptimeDropped := !sameBoot && st.UptimeSec > 5 && sample.UptimeSec > 0 && sample.UptimeSec < st.UptimeSec-5
	confirmedReboot := bootChanged || uptimeDropped

	var rxDelta, txDelta int64
	for iface, c := range sample.Counters {
		rxTrack := next.Rx[iface]
		txTrack := next.Tx[iface]
		if confirmedReboot {
			rxDelta = addUint64ToInt64Sat(rxDelta, rxTrack.ResetForReboot(c.RxBytes))
			txDelta = addUint64ToInt64Sat(txDelta, txTrack.ResetForReboot(c.TxBytes))
		} else {
			rxDelta = addUint64ToInt64Sat(rxDelta, rxTrack.Advance(c.RxBytes))
			txDelta = addUint64ToInt64Sat(txDelta, txTrack.Advance(c.TxBytes))
		}
		next.Rx[iface] = rxTrack
		next.Tx[iface] = txTrack
	}
	if sample.BootID != "" {
		next.BootID = sample.BootID
	}
	if sample.UptimeSec > 0 {
		next.UptimeSec = sample.UptimeSec
	}

	prevTel, _, _ := s.telemetry.GetHost(host)
	hostInQuota := s.hostInQuotaState(host)
	hasFreshCloud := freshCloudThisRun || (hasTC && s.hasFreshLocalCloudUsage(host, now))
	enforce := hasRule && !strings.EqualFold(localNode.OS, "windows") &&
		(!hasTC || rule.Mode == core.BillingModePrepaid || (rule.Mode == core.BillingModePackage && !hasFreshCloud))

	var (
		eval         guard.BillingStatus
		evalCaptured bool
		evalBreaker  func(prevTripped bool, h core.HostTelemetry, closed *core.ClosedCycleSnapshot) (string, string, bool)
	)
	if enforce {
		evalBreaker = func(prevTripped bool, h core.HostTelemetry, closed *core.ClosedCycleSnapshot) (string, string, bool) {
			if closed != nil || h.PendingSettlement != nil {
				return "", "", false
			}
			eval = guard.EvaluateBilling(rule, h.CycleRxBytes, h.CycleTxBytes, prevTripped || hostInQuota, h.ManualPaused)
			evalCaptured = true
			return eval.State, eval.Reason, true
		}
	}

	applyRes, err := s.telemetry.ApplyHeartbeatWithBreaker(core.HeartbeatApplyInput{
		Host:          host,
		Source:        "local_nic",
		Seq:           next.Seq,
		RxDeltaBytes:  rxDelta,
		TxDeltaBytes:  txDelta,
		BootID:        sample.BootID,
		UptimeSec:     sample.UptimeSec,
		SingBoxActive: sample.SingBoxActive,
		QuotaPaused:   guard.IsQuotaPaused(s.opts.QuotaSentinelPath),
	}, rule, now, evalBreaker)
	if err != nil {
		log.Print("local telemetry write failed")
		return prepaidOverride
	}
	if err := store.DumpJSON(statePath, next); err != nil {
		log.Print("local nic state write failed")
	}

	tel := applyRes.Telemetry
	ps := tel.PendingSettlement
	if ps == nil && applyRes.ClosedCycle != nil {
		ps = &core.PendingCycleSettlement{
			CycleID:         applyRes.ClosedCycle.CycleStartAt.UTC().Format(time.RFC3339),
			ClosedCycleCost: applyRes.ClosedCycle.CycleCost,
		}
	}
	if ps != nil {
		if serr := s.billing.SettleClosedCycleIdempotent(host, ps.CycleID, ps.ClosedCycleCost, now); serr != nil {
			log.Printf("local billing settlement deferred for host %s cycle %s: %v", host, ps.CycleID, serr)
		} else if refreshed, _, rerr := s.billing.GetHost(host); rerr != nil {
			log.Printf("local billing rule reload deferred after settlement for host %s: %v", host, rerr)
		} else {
			rule = refreshed
			commitState, commitReason := "", ""
			if enforce {
				eval = guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, false, tel.ManualPaused)
				evalCaptured = true
				commitState, commitReason = eval.State, eval.Reason
			}
			if cerr := s.telemetry.CommitBreakerAndSettlement(host, commitState, commitReason, nil, ps.CycleID); cerr != nil {
				log.Printf("local telemetry settlement commit deferred for host %s cycle %s: %v", host, ps.CycleID, cerr)
			} else {
				if enforce {
					tel.BreakerState = eval.State
					tel.BreakerReason = eval.Reason
				}
				tel.PendingSettlement = nil
			}
		}
	}
	if !evalCaptured {
		prevTripped := prevTel.BreakerState == "tripped" || hostInQuota
		eval = guard.EvaluateBilling(rule, tel.CycleRxBytes, tel.CycleTxBytes, prevTripped, tel.ManualPaused)
	}

	// Avoid mixing uncalibrated NIC deltas into a pure Tencent Cloud day when tc.json is active and fresh.
	recordDaily := !hasTC || prepaidOverride || !hasFreshCloud
	if recordDaily && !applyRes.Deduped && (rxDelta > 0 || txDelta > 0) {
		rebaselined := applyRes.ClosedCycle != nil && tel.CycleRxBytes == 0 && tel.CycleTxBytes == 0
		if !rebaselined {
			var billedDelta int64
			var costDelta float64
			if applyRes.ClosedCycle != nil {
				billedDelta = core.ComputeDirectionalBytes(eval.Direction, tel.CycleRxBytes, tel.CycleTxBytes)
				costDelta = eval.CycleCost
			} else {
				prevEval := guard.EvaluateBilling(rule, prevTel.CycleRxBytes, prevTel.CycleTxBytes, false, false)
				billedDelta = max(0, eval.BilledBytes-prevEval.BilledBytes)
				costDelta = max(0, eval.CycleCost-prevEval.CycleCost)
			}
			if err := core.RecordTelemetryDaily(s.opts.DataDir, host, rxDelta, txDelta, billedDelta, costDelta, eval.Currency, "local_nic", now); err != nil {
				log.Print("local telemetry daily write failed")
			}
		}
	}

	if enforce {
		if err := s.enforceLocalBillingBreaker(ctx, host, eval); err != nil {
			log.Print("local billing breaker transition failed, will retry")
		}
	}

	if !hasTC || (enforce && rule.Mode == core.BillingModePrepaid) {
		usage, _ := store.LoadJSON(filepath.Join(s.opts.DataDir, "usage.json"), map[string]any{})
		stats := core.TrafficStats(s.opts.DataDir, nodes, usage, s.quotaThreshold(), now)
		if err := store.DumpJSON(filepath.Join(s.opts.DataDir, "traffic_stats.json"), stats); err != nil {
			log.Print("traffic summary write failed")
		}
	}
	return prepaidOverride
}

// RunUsageRefreshOnce queries Tencent Cloud Lighthouse traffic packages (when tc.json is configured),
// samples local bidirectional NIC telemetry, refreshes usage.json + servers.json + traffic_stats.json honestly,
// and enforces the quota circuit breaker. It NEVER fabricates a fresh _ts when cloud queries fail.
func (s *Scheduler) RunUsageRefreshOnce(ctx context.Context) {
	s.usageMu.Lock()
	defer s.usageMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	nodes, err := s.nodes.List()
	if err != nil {
		return
	}
	for _, n := range nodes {
		if n.Local {
			counters := core.ReadInterfaceTxCounters()
			now := time.Now()
			if err := core.BackfillSysstat(ctx, s.opts.DataDir, now, counters); err != nil {
				log.Print("historical interface samples unavailable")
			}
			if err := core.RecordLocalTrafficSample(s.opts.DataDir, counters, now); err != nil {
				log.Print("local traffic sample write failed")
			}
			break
		}
	}
	tc, err := store.LoadJSON(filepath.Join(s.opts.DataDir, "tc.json"), map[string]any{})
	sid, _ := tc["secret_id"].(string)
	skey, _ := tc["secret_key"].(string)
	if err != nil || strings.TrimSpace(sid) == "" || strings.TrimSpace(skey) == "" {
		s.sampleLocalTelemetry(ctx, nodes, false, false)
		return
	}
	opts := providers.TencentOptions{
		Product:    "lighthouse",
		HTTPClient: s.opts.HTTPClient,
	}
	if s.opts.TencentEndpoint != "" {
		opts.Endpoints = map[string]string{
			"lighthouse": s.opts.TencentEndpoint,
			"region":     s.opts.TencentEndpoint,
		}
	}
	cli, cerr := providers.NewTencentClient(sid, skey, opts)
	if cerr != nil {
		s.sampleLocalTelemetry(ctx, nodes, true, false)
		return
	}
	defer cli.Close()

	usageEntries, servers, qerr := cli.DescribeTrafficAndServers(ctx)
	if qerr != nil || len(usageEntries) == 0 {
		// Do NOT touch usage.json _ts on failure so quota_guard honestly reports stale.
		s.sampleLocalTelemetry(ctx, nodes, true, false)
		return
	}

	now := time.Now()
	nowTS := now.UTC().Format(time.RFC3339)
	existing, err := store.UpdateJSON(filepath.Join(s.opts.DataDir, "usage.json"), map[string]any{}, func(cur map[string]any) (map[string]any, error) {
		// Preserve the original observation time when another region succeeds.
		for _, v := range cur {
			if row, ok := v.(map[string]any); ok && row["_ts"] == nil {
				row["_ts"] = cur["_ts"]
			}
		}
		for ip, entry := range usageEntries {
			if prev, ok := cur[ip].(map[string]any); ok {
				if exp, _ := prev["expire"].(string); exp != "" && entry["expire"] == nil {
					entry["expire"] = exp
				}
			}
			entry["_ts"] = nowTS
			cur[ip] = entry
		}
		cur["_ts"] = nowTS
		return cur, nil
	})
	if err != nil {
		log.Print("cloud usage write failed")
		return
	}

	if len(servers) > 0 {
		_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "servers.json"), map[string]any{
			"servers": servers,
			"_ts":     nowTS,
		})
	}

	localPrepaidManaged := s.sampleLocalTelemetry(ctx, nodes, true, true)
	threshold := s.quotaThreshold()
	if err := core.RecordHostTraffic(s.opts.DataDir, nodes, usageEntries, now); err != nil {
		log.Print("traffic history write failed")
	}
	stats := core.TrafficStats(s.opts.DataDir, nodes, existing, threshold, now)
	if err := store.DumpJSON(filepath.Join(s.opts.DataDir, "traffic_stats.json"), stats); err != nil {
		log.Print("traffic summary write failed")
	}
	if !localPrepaidManaged {
		fresh := map[string]any{}
		for host, row := range usageEntries {
			fresh[host] = row
		}
		if err := s.enforceLocalQuotaBreaker(ctx, nodes, fresh, threshold); err != nil {
			log.Print("quota transition failed, will retry on fresh usage")
		}
	}
}

type quotaState struct {
	Stopped []string          `json:"stopped_ips"`
	Pending string            `json:"pending,omitempty"`
	Reasons map[string]string `json:"reasons,omitempty"`
}

func (s *Scheduler) applyLocalQuotaTransition(ctx context.Context, host string, shouldPause, keepPausedInWarn bool, reason string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil
	}
	flag := s.opts.QuotaSentinelPath
	statePath := filepath.Join(s.opts.DataDir, "quota_state.json")
	return store.WithFileLock(statePath+".transition", func(string) error {
		state, err := store.LoadJSON(statePath, quotaState{})
		if err != nil {
			return err
		}
		if state.Reasons == nil {
			state.Reasons = map[string]string{}
		}
		paused := guard.IsQuotaPaused(flag)
		idx := -1
		for i, ip := range state.Stopped {
			if strings.EqualFold(strings.TrimSpace(ip), host) {
				idx = i
				break
			}
		}
		stopped := idx >= 0
		setFlag := func() error {
			return store.AtomicWriteFile(flag, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
		}
		if shouldPause || (keepPausedInWarn && (paused || stopped || state.Pending == "stop")) {
			reasonMatched := reason == "" || state.Reasons[host] == reason
			if stopped && paused && state.Pending == "" && (keepPausedInWarn || reasonMatched) {
				return nil
			}
			state.Pending = "stop"
			if err := store.DumpJSON(statePath, state); err != nil {
				return err
			}
			if err := setFlag(); err != nil {
				return err
			}
			if err := s.controlSingBox(ctx, "stop"); err != nil {
				return err
			}
			if !stopped {
				state.Stopped = append(state.Stopped, host)
			}
			if reason != "" {
				state.Reasons[host] = reason
			}
			state.Pending = ""
			return store.DumpJSON(statePath, state)
		}
		if keepPausedInWarn || (!paused && !stopped && state.Pending == "") {
			return nil
		}
		state.Pending = "start"
		if err := store.DumpJSON(statePath, state); err != nil {
			return err
		}
		if err := os.Remove(flag); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := s.controlSingBox(ctx, "start"); err != nil {
			return errors.Join(err, setFlag())
		}
		if idx >= 0 {
			state.Stopped = append(state.Stopped[:idx], state.Stopped[idx+1:]...)
		}
		if state.Stopped == nil {
			state.Stopped = []string{}
		}
		delete(state.Reasons, host)
		state.Pending = ""
		return store.DumpJSON(statePath, state)
	})
}

func (s *Scheduler) enforceLocalBillingBreaker(ctx context.Context, host string, eval guard.BillingStatus) error {
	return s.applyLocalQuotaTransition(ctx, host, eval.ShouldPause, false, eval.Reason)
}

func (s *Scheduler) enforceLocalQuotaBreaker(ctx context.Context, nodes []core.Node, usage map[string]any, tripPct int) error {
	warnPct := max(1, tripPct-10)
	var host string
	for _, n := range nodes {
		if n.Local && n.QuotaManaged() && n.Host != "" {
			host = n.Host
			break
		}
	}
	row, ok := usage[host].(map[string]any)
	if host == "" || !ok {
		return nil
	}
	used, uok := row["used"].(float64)
	limit, lok := row["total"].(float64)
	if !uok || !lok || used < 0 || limit <= 0 {
		return nil
	}
	// The sentinel describes the last action, not the desired state.
	ev := guard.EvaluateQuota(int64(used*1073741824), int64(limit*1073741824), float64(warnPct), float64(tripPct))
	return s.applyLocalQuotaTransition(ctx, host, ev.ShouldPause, ev.Percent >= float64(warnPct), "package_limit")
}

// RunIPCheckOnce queries real IP health metadata concurrently (bounded to 4 workers)
// and updates iphealth.json ONLY when at least one real lookup succeeds.
func (s *Scheduler) RunIPCheckOnce(ctx context.Context) {
	nodes, err := s.nodes.List()
	if err != nil || len(nodes) == 0 {
		return
	}
	type ipJob struct {
		targetIP string
		vpsHost  string
	}
	seen := map[string]bool{}
	var jobs []ipJob
	for _, n := range nodes {
		if !n.Enabled {
			continue
		}
		targetIP := strings.TrimSpace(n.ExitIP)
		if targetIP == "" {
			targetIP = strings.TrimSpace(n.Host)
		}
		if targetIP == "" || seen[targetIP] {
			continue
		}
		ip := net.ParseIP(targetIP)
		if ip == nil || ip.IsLoopback() || ip.IsPrivate() {
			continue
		}
		seen[targetIP] = true
		jobs = append(jobs, ipJob{targetIP: targetIP, vpsHost: n.Host})
	}
	if len(jobs) == 0 || ctx.Err() != nil {
		return
	}
	p := filepath.Join(s.opts.DataDir, "iphealth.json")
	cur, _ := store.LoadJSON(p, map[string]any{})
	if cur == nil {
		cur = map[string]any{}
	}

	const maxWorkers = 4
	sem := make(chan struct{}, maxWorkers)
	var mu sync.Mutex
	var wg sync.WaitGroup
	updated := 0
ipLoop:
	for _, jb := range jobs {
		if ctx.Err() != nil {
			break ipLoop
		}
		select {
		case <-ctx.Done():
			break ipLoop
		case sem <- struct{}{}:
		}
		if ctx.Err() != nil {
			<-sem
			break ipLoop
		}
		wg.Add(1)
		go func(job ipJob) {
			defer wg.Done()
			defer func() { <-sem }()
			url := fmt.Sprintf(s.opts.IPCheckEndpoint, job.targetIP)
			req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if rerr != nil {
				return
			}
			resp, derr := s.opts.HTTPClient.Do(req)
			if derr != nil {
				return
			}
			var info struct {
				Status  string `json:"status"`
				Country string `json:"country"`
				City    string `json:"city"`
				AS      string `json:"as"`
				Org     string `json:"org"`
				Hosting bool   `json:"hosting"`
				Proxy   bool   `json:"proxy"`
				Mobile  bool   `json:"mobile"`
			}
			decErr := json.NewDecoder(resp.Body).Decode(&info)
			_ = resp.Body.Close()
			if decErr != nil || resp.StatusCode != http.StatusOK || info.Status != "success" {
				return
			}
			asn := info.AS
			if idx := strings.IndexByte(asn, ' '); idx > 0 {
				asn = asn[:idx]
			}
			mu.Lock()
			cur[job.targetIP] = map[string]any{
				"country":  info.Country,
				"city":     info.City,
				"asn":      asn,
				"org":      info.Org,
				"hosting":  info.Hosting,
				"proxy":    info.Proxy,
				"mobile":   info.Mobile,
				"status":   "success",
				"vps_host": job.vpsHost,
			}
			updated++
			mu.Unlock()
		}(jb)
	}
	wg.Wait()
	if updated == 0 || ctx.Err() != nil {
		// Never fabricate a fresh _ts if no real lookup succeeded or shutdown occurred.
		return
	}
	cur["_ts"] = time.Now().UTC().Format(time.RFC3339)
	_ = store.DumpJSON(p, cur)
}

// RunBackupOnce writes a real local 0600 backup snapshot of nodes and settings and rotates to the latest 7 files.
func (s *Scheduler) RunBackupOnce(_ context.Context) {
	nodes, err := s.nodes.List()
	if err != nil {
		return
	}
	settings, _ := s.settings.LoadSettings()
	backupDir := filepath.Join(s.opts.DataDir, ".backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return
	}
	now := time.Now().UTC()
	fname := fmt.Sprintf("backup-%s.json", now.Format("20060102"))
	dst := filepath.Join(backupDir, fname)
	snap := map[string]any{
		"exported_at": now.Format(time.RFC3339),
		"node_count":  len(nodes),
		"nodes":       nodes,
		"settings":    settings,
	}
	rawSnap, merr := json.MarshalIndent(snap, "", " ")
	if merr != nil {
		return
	}
	if err := store.AtomicWriteFile(dst, append(rawSnap, '\n'), 0o600); err != nil {
		return
	}
	// Rotate: keep only the newest 7 daily snapshots.
	entries, err := os.ReadDir(backupDir)
	if err == nil {
		var files []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), "backup-") && strings.HasSuffix(e.Name(), ".json") {
				files = append(files, e.Name())
			}
		}
		sort.Strings(files)
		for len(files) > 7 {
			_ = os.Remove(filepath.Join(backupDir, files[0]))
			files = files[1:]
		}
	}

	p := filepath.Join(s.opts.DataDir, "alert_state.json")
	cur, _ := store.LoadJSON(p, map[string]any{})
	if cur == nil {
		cur = map[string]any{}
	}
	cur["last_backup_check"] = now.Format(time.RFC3339)
	cur["last_backup_file"] = fname
	_ = store.DumpJSON(p, cur)
}
