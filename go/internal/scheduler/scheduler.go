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
	opts             Options
	nodes            *core.NodeManager
	settings         *core.SettingsStore
	fleetState       *core.FleetStateStore
	billing          *core.BillingStore
	telemetry        *core.TelemetryStore
	agentTokens      *core.AgentTokenStore
	events           *core.EventLogger
	wg               sync.WaitGroup
	usageMu          sync.Mutex
	localNicMu       sync.Mutex
	stateMu          sync.Mutex
	agentOnlineState map[string]bool
	cloudUsageFailed bool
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
		opts:             opts,
		nodes:            core.NewNodeManager(opts.DataDir),
		settings:         core.NewSettingsStore(opts.DataDir),
		fleetState:       core.NewFleetStateStore(opts.DataDir),
		billing:          core.NewBillingStore(opts.DataDir),
		telemetry:        core.NewTelemetryStore(opts.DataDir),
		agentTokens:      core.NewAgentTokenStore(opts.DataDir),
		events:           core.NewEventLogger(opts.DataDir),
		agentOnlineState: make(map[string]bool),
	}
}

func (s *Scheduler) Start(ctx context.Context) {
	if !s.opts.DisableInitialRun {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			func() {
				defer func() { _ = recover() }()
				s.RunLocalTelemetryOnce(ctx)
			}()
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
	probeStartedAt := time.Now().UTC()
	status := map[string]any{
		"_ts": probeStartedAt.Format(time.RFC3339),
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
	statusPath := filepath.Join(s.opts.DataDir, "status.json")
	var prevStatus map[string]any
	cutoff := time.Now().UTC().Add(-10 * time.Minute)
	_ = store.WithFileLock(statusPath, func(abs string) error {
		cur, _, rerr := store.ReadJSONExistingLocked(abs, map[string]any{})
		if rerr != nil {
			prevStatus = map[string]any{}
		} else {
			prevStatus = cur
		}
		if cleared, ok := prevStatus["_cleared"].(map[string]any); ok && len(cleared) > 0 {
			kept := make(map[string]any, len(cleared))
			for name, rawTS := range cleared {
				tsStr, _ := rawTS.(string)
				t, perr := time.Parse(time.RFC3339Nano, tsStr)
				if perr != nil || t.Before(cutoff) {
					continue
				}
				if entry, exists := status[name].(map[string]any); exists {
					if okVal, known := entry["ok"].(bool); known {
						if okVal {
							// Probe observed healthy node; recovery marker is satisfied.
							continue
						}
						if !t.Before(probeStartedAt) {
							// Node recovered while this probe was in flight; drop stale failure.
							delete(status, name)
						}
					}
				}
				kept[name] = tsStr
			}
			if len(kept) > 0 {
				status["_cleared"] = kept
			}
		}
		return store.WriteJSONLocked(abs, status)
	})
	for _, n := range eligible {
		curEntry, ok := status[n.Name].(map[string]any)
		if !ok {
			continue
		}
		curOK, _ := curEntry["ok"].(bool)
		prevEntry, hadPrev := prevStatus[n.Name].(map[string]any)
		var prevOK bool
		if hadPrev {
			prevOK, _ = prevEntry["ok"].(bool)
		}
		if !curOK && (!hadPrev || prevOK) {
			reason, _ := curEntry["reason"].(string)
			s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "probe_failed", n.Host,
				fmt.Sprintf("node=%s type=%s reason=%s", n.Name, n.Type, reason))
		} else if curOK && hadPrev && !prevOK {
			ms, _ := curEntry["ms"].(int64)
			s.events.Log(core.EventLevelInfo, core.EventSrcGuard, "probe_recovered", n.Host,
				fmt.Sprintf("node=%s type=%s latency=%dms", n.Name, n.Type, ms))
		}
	}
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
	usage, err := s.fleetState.GetUsage()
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
	st, err := s.fleetState.GetQuotaState()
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
	s.checkRemoteAgentLiveness(time.Now().UTC())
}

func (s *Scheduler) checkRemoteAgentLiveness(now time.Time) {
	if s.events == nil || s.fleetState == nil {
		return
	}
	doc, err := s.fleetState.LoadAll()
	if err != nil {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	type offlineTransition struct {
		host     string
		lastSeen string
	}
	var wentOffline []offlineTransition
	seen := make(map[string]bool)

	s.stateMu.Lock()
	if s.agentOnlineState == nil {
		s.agentOnlineState = make(map[string]bool)
	}
	for key, entry := range doc.Hosts {
		if entry.Telemetry == nil || entry.Telemetry.Source != "agent" {
			continue
		}
		tel := entry.Telemetry
		seen[key] = true
		online := tel.Online(now, core.DefaultAgentOfflineTTL)
		prev, known := s.agentOnlineState[key]
		s.agentOnlineState[key] = online
		if known && prev && !online {
			wentOffline = append(wentOffline, offlineTransition{
				host:     tel.Host,
				lastSeen: tel.LastSeenAt,
			})
		}
	}
	for k := range s.agentOnlineState {
		if !seen[k] {
			delete(s.agentOnlineState, k)
		}
	}
	s.stateMu.Unlock()

	for _, tr := range wentOffline {
		s.events.Log(core.EventLevelWarn, core.EventSrcAgent, "agent_offline", tr.host,
			fmt.Sprintf("agent heartbeat timed out (last_seen=%s ttl=%s)", tr.lastSeen, core.DefaultAgentOfflineTTL))
	}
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

	hasFreshCloud := freshCloudThisRun || (hasTC && s.hasFreshLocalCloudUsage(host, now))
	enforce := hasRule && !strings.EqualFold(localNode.OS, "windows") &&
		(!hasTC || rule.Mode == core.BillingModePrepaid || (rule.Mode == core.BillingModePackage && !hasFreshCloud))
	// Avoid mixing uncalibrated NIC deltas into a pure Tencent Cloud day when tc.json is active and fresh.
	recordDaily := !hasTC || prepaidOverride || !hasFreshCloud

	txRes, err := s.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
		Host:          host,
		Source:        "local_nic",
		Seq:           next.Seq,
		RxDeltaBytes:  rxDelta,
		TxDeltaBytes:  txDelta,
		BootID:        sample.BootID,
		UptimeSec:     sample.UptimeSec,
		SingBoxActive: sample.SingBoxActive,
		QuotaPaused:   guard.IsQuotaPaused(s.opts.QuotaSentinelPath),
	}, core.HeartbeatTransactionOptions{
		Now:            now,
		EvalBreaker:    enforce,
		SyncQuotaState: false,
		RecordDaily:    recordDaily,
	})
	if err != nil {
		log.Print("local telemetry write failed")
		return prepaidOverride
	}
	if err := store.DumpJSON(statePath, next); err != nil {
		log.Print("local nic state write failed")
	}
	if txRes.RebootDetected || confirmedReboot {
		s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "local_reboot_detected", host,
			fmt.Sprintf("uptime_sec=%d seq=%d", sample.UptimeSec, txRes.Telemetry.LastSeq))
	}
	if txRes.ClosedCycle != nil {
		cc := txRes.ClosedCycle
		s.events.Log(core.EventLevelInfo, core.EventSrcMeter, "cycle_rolled_over", host,
			fmt.Sprintf("start=%s end=%s rx=%.2fGB tx=%.2fGB billed=%.2fGB cost=%.4f",
				cc.CycleStartAt.UTC().Format("2006-01-02"), cc.CycleEndAt.UTC().Format("2006-01-02"),
				float64(cc.EffectiveRx)/float64(core.BytesPerGiB), float64(cc.EffectiveTx)/float64(core.BytesPerGiB),
				float64(cc.BilledBytes)/float64(core.BytesPerGiB), cc.CycleCost))
	}
	if !txRes.Deduped && s.events.ShouldEmitMeterRollup("local_nic:"+strings.ToLower(host), txRes.Telemetry.CycleRxBytes, txRes.Telemetry.CycleTxBytes, txRes.Eval.BilledBytes, now) {
		gib := float64(core.BytesPerGiB)
		s.events.Log(core.EventLevelInfo, core.EventSrcMeter, "meter_rollup", host,
			fmt.Sprintf("source=local_nic rx=%.2fGB tx=%.2fGB billed=%.2fGB seq=%d",
				float64(txRes.Telemetry.CycleRxBytes)/gib, float64(txRes.Telemetry.CycleTxBytes)/gib,
				float64(txRes.Eval.BilledBytes)/gib, txRes.Telemetry.LastSeq))
	}

	if enforce {
		if err := s.enforceLocalBillingBreaker(ctx, host, txRes.Eval); err != nil {
			log.Print("local billing breaker transition failed, will retry")
		}
	}

	if !hasTC || (enforce && rule.Mode == core.BillingModePrepaid) {
		usage, _ := s.fleetState.GetUsage()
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
			now := time.Now().UTC()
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
		s.stateMu.Lock()
		s.cloudUsageFailed = true
		s.stateMu.Unlock()
		s.events.LogDedup(core.DefaultEventDedupWindow, core.EventLevelWarn, core.EventSrcMeter, "cloud_usage_failed", "",
			fmt.Sprintf("tencent client init failed: %s", cerr.Error()))
		s.sampleLocalTelemetry(ctx, nodes, true, false)
		return
	}
	defer cli.Close()

	usageEntries, servers, qerr := cli.DescribeTrafficAndServers(ctx)
	if qerr != nil || len(usageEntries) == 0 {
		// Do NOT touch usage.json _ts on failure so quota_guard honestly reports stale.
		s.stateMu.Lock()
		s.cloudUsageFailed = true
		s.stateMu.Unlock()
		detail := "tencent lighthouse usage returned empty result"
		if qerr != nil {
			detail = fmt.Sprintf("tencent lighthouse usage query failed: %s", qerr.Error())
		}
		s.events.LogDedup(core.DefaultEventDedupWindow, core.EventLevelWarn, core.EventSrcMeter, "cloud_usage_failed", "", detail)
		s.sampleLocalTelemetry(ctx, nodes, true, false)
		return
	}

	now := time.Now().UTC()
	s.stateMu.Lock()
	wasFailed := s.cloudUsageFailed
	s.cloudUsageFailed = false
	s.stateMu.Unlock()
	if wasFailed {
		s.events.ResetDedup(core.EventSrcMeter, "cloud_usage_failed", "")
		s.events.Log(core.EventLevelInfo, core.EventSrcMeter, "cloud_usage_recovered", "",
			fmt.Sprintf("tencent lighthouse usage refreshed (%d hosts)", len(usageEntries)))
	}
	for ip, entry := range usageEntries {
		used, _ := entry["used"].(float64)
		total, _ := entry["total"].(float64)
		if used > 0 && s.events.ShouldEmitMeterRollup("tencent:"+strings.ToLower(ip), 0, 0, int64(used*float64(core.BytesPerGiB)), now) {
			s.events.Log(core.EventLevelInfo, core.EventSrcMeter, "meter_rollup", ip,
				fmt.Sprintf("source=tencent used=%.2fGB total=%.2fGB", used, total))
		}
	}
	nowTS := now.Format(time.RFC3339)
	updatedDoc, err := s.fleetState.Update(func(doc *core.FleetStateDoc) error {
		cur := doc.CloudUsage
		if cur == nil {
			cur = map[string]any{}
		}
		next := make(map[string]any, len(cur)+len(usageEntries)+1)
		// Preserve the original observation time when another region succeeds.
		for k, v := range cur {
			if row, ok := v.(map[string]any); ok {
				rowCp := make(map[string]any, len(row)+1)
				for rk, rv := range row {
					rowCp[rk] = rv
				}
				if rowCp["_ts"] == nil {
					rowCp["_ts"] = cur["_ts"]
				}
				next[k] = rowCp
			} else {
				next[k] = v
			}
		}
		for ip, entry := range usageEntries {
			if prev, ok := next[ip].(map[string]any); ok {
				if exp, _ := prev["expire"].(string); exp != "" && entry["expire"] == nil {
					entry["expire"] = exp
				}
			}
			entry["_ts"] = nowTS
			next[ip] = entry
		}
		next["_ts"] = nowTS
		doc.CloudUsage = next
		core.ApplyHostTrafficToDoc(&doc.TrafficHistory, nodes, usageEntries, now)
		return nil
	})
	if err != nil {
		log.Print("cloud usage write failed")
		return
	}
	existing := updatedDoc.CloudUsage
	// Mirror live cloud usage to usage.json (0600) only when tc.json succeeds.
	if err := store.DumpJSON(filepath.Join(s.opts.DataDir, "usage.json"), existing); err != nil {
		log.Print("cloud usage mirror write failed")
	}

	if len(servers) > 0 {
		_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "servers.json"), map[string]any{
			"servers": servers,
			"_ts":     nowTS,
		})
	}

	localPrepaidManaged := s.sampleLocalTelemetry(ctx, nodes, true, true)
	threshold := s.quotaThreshold()
	if latestDoc, lerr := s.fleetState.LoadAll(); lerr == nil {
		updatedDoc = latestDoc
	}
	billingDoc := core.BillingDoc{Version: 1, Hosts: make(map[string]core.HostBillingRule, len(updatedDoc.Hosts))}
	telDoc := core.TelemetryDoc{Version: 1, Hosts: make(map[string]core.HostTelemetry, len(updatedDoc.Hosts))}
	for k, entry := range updatedDoc.Hosts {
		if entry.Billing != nil {
			billingDoc.Hosts[k] = *entry.Billing
		}
		if entry.Telemetry != nil {
			telDoc.Hosts[k] = *entry.Telemetry
		}
	}
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	fleet := core.BuildFleetMeterSnapshot(core.FleetMeterInput{
		Now:            now,
		Nodes:          nodes,
		BillingDoc:     billingDoc,
		TelDoc:         telDoc,
		Usage:          existing,
		AgentTokensDoc: agentTokensDoc,
		Threshold:      threshold,
	})
	stats := core.TrafficStatsWithHistory(s.opts.DataDir, fleet, existing, updatedDoc.TrafficHistory, threshold, now)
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

type quotaState = core.FleetQuotaState

func quotaStateHasHost(st *core.FleetQuotaState, host string) (int, bool) {
	for i, ip := range st.Stopped {
		if strings.EqualFold(strings.TrimSpace(ip), host) {
			return i, true
		}
	}
	return -1, false
}

func (s *Scheduler) applyLocalQuotaTransition(ctx context.Context, host string, shouldPause, keepPausedInWarn bool, reason string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil
	}
	flag := s.opts.QuotaSentinelPath
	var (
		actionAttempted string
		actionDone      string
		actionErr       error
	)
	lockErr := store.WithFileLock(s.fleetState.TransitionLockPath(), func(string) error {
		paused := guard.IsQuotaPaused(flag)
		setFlag := func() error {
			return store.AtomicWriteFile(flag, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
		}

		// Narrow pre-systemctl UpdateQuotaState: inspect latest state and mark Pending.
		var action string
		_, err := s.fleetState.UpdateQuotaState(func(st *core.FleetQuotaState) error {
			if st.Reasons == nil {
				st.Reasons = map[string]string{}
			}
			_, stopped := quotaStateHasHost(st, host)
			if shouldPause || (keepPausedInWarn && (paused || stopped || st.Pending == "stop")) {
				reasonMatched := reason == "" || st.Reasons[host] == reason
				if stopped && paused && st.Pending == "" && (keepPausedInWarn || reasonMatched) {
					return nil
				}
				st.Pending = "stop"
				action = "stop"
				return nil
			}
			if keepPausedInWarn || (!paused && !stopped && st.Pending == "") {
				return nil
			}
			st.Pending = "start"
			action = "start"
			return nil
		})
		if err != nil || action == "" {
			return err
		}
		actionAttempted = action

		if action == "stop" {
			if err := setFlag(); err != nil {
				actionErr = err
				return err
			}
			if err := s.controlSingBox(ctx, "stop"); err != nil {
				actionErr = err
				return err
			}
			// Narrow post-systemctl UpdateQuotaState against latest FleetStateDoc.
			_, err = s.fleetState.UpdateQuotaState(func(st *core.FleetQuotaState) error {
				if st.Reasons == nil {
					st.Reasons = map[string]string{}
				}
				if _, stopped := quotaStateHasHost(st, host); !stopped {
					st.Stopped = append(st.Stopped, host)
				}
				if reason != "" {
					st.Reasons[host] = reason
				}
				st.Pending = ""
				return nil
			})
			if err == nil {
				actionDone = "stop"
			}
			return err
		}

		if err := os.Remove(flag); err != nil && !os.IsNotExist(err) {
			actionErr = err
			return err
		}
		if err := s.controlSingBox(ctx, "start"); err != nil {
			actionErr = err
			return errors.Join(err, setFlag())
		}
		_, err = s.fleetState.UpdateQuotaState(func(st *core.FleetQuotaState) error {
			filtered := make([]string, 0, len(st.Stopped))
			for _, ip := range st.Stopped {
				if strings.EqualFold(strings.TrimSpace(ip), host) {
					continue
				}
				filtered = append(filtered, ip)
			}
			st.Stopped = filtered
			for k := range st.Reasons {
				if strings.EqualFold(strings.TrimSpace(k), host) {
					delete(st.Reasons, k)
				}
			}
			st.Pending = ""
			return nil
		})
		if err == nil {
			actionDone = "start"
		}
		return err
	})
	if actionErr != nil {
		s.events.LogDedup(core.DefaultEventDedupWindow, core.EventLevelError, core.EventSrcGuard, "breaker_action_failed", host,
			fmt.Sprintf("action=%s err=%s", actionAttempted, actionErr.Error()))
	} else if actionDone == "stop" {
		s.events.ResetDedup(core.EventSrcGuard, "breaker_action_failed", host)
		s.events.Log(core.EventLevelWarn, core.EventSrcGuard, "breaker_tripped", host,
			fmt.Sprintf("local sing-box stopped (reason=%s)", reason))
	} else if actionDone == "start" {
		s.events.ResetDedup(core.EventSrcGuard, "breaker_action_failed", host)
		s.events.Log(core.EventLevelInfo, core.EventSrcGuard, "breaker_recovered", host, "local sing-box resumed")
	}
	return lockErr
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
