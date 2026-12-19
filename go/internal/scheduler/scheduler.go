package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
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

// Options configures intervals and optional test hooks for the 4 built-in control-plane background tasks
// replacing legacy systemd timers (probe, usage-refresh, ipcheck, backup-remote).
type Options struct {
	DataDir           string
	ProbeEvery        time.Duration
	UsageEvery        time.Duration
	IPCheckEvery      time.Duration
	BackupEvery       time.Duration
	QuotaSentinelPath string
	IPCheckEndpoint   string // defaults to "http://ip-api.com/json/%s?fields=status,country,city,as,org,hosting,proxy,mobile"
	HTTPClient        *http.Client
	TencentEndpoint   string // optional override for offline httptest
	DisableInitialRun bool   // skip startup warm refresh (used by fast soak tests)
	ControlServiceFn  func(ctx context.Context, action string) error
}

type Scheduler struct {
	opts     Options
	nodes    *core.NodeManager
	settings *core.SettingsStore
	wg       sync.WaitGroup
}

func New(opts Options) *Scheduler {
	if opts.ProbeEvery <= 0 {
		opts.ProbeEvery = 2 * time.Minute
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
		opts:     opts,
		nodes:    core.NewNodeManager(opts.DataDir),
		settings: core.NewSettingsStore(opts.DataDir),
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

// RunProbeOnce probes all enabled nodes (TCP for VLESS, UDP/service for Hysteria2) and updates status.json (0600).
func (s *Scheduler) RunProbeOnce(ctx context.Context) {
	nodes, err := s.nodes.List()
	if err != nil {
		return
	}
	status := map[string]any{
		"_ts": time.Now().UTC().Format(time.RFC3339),
	}
	for _, n := range nodes {
		if ctx.Err() != nil {
			return
		}
		if !n.Enabled || n.Name == "" || n.Host == "" || n.Port <= 0 {
			continue
		}
		ok, ms, reason := ProbeNode(ctx, n)
		if ctx.Err() != nil {
			return
		}
		if !ok {
			status[n.Name] = map[string]any{"ok": false, "reason": reason}
		} else {
			status[n.Name] = map[string]any{"ok": true, "ms": ms}
		}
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

// RunUsageRefreshOnce queries Tencent Cloud Lighthouse traffic packages (when tc.json is configured),
// refreshes usage.json + servers.json + traffic_stats.json honestly, and enforces the quota circuit breaker.
// It NEVER fabricates a fresh _ts when cloud queries fail.
func (s *Scheduler) RunUsageRefreshOnce(ctx context.Context) {
	tc, err := store.LoadJSON(filepath.Join(s.opts.DataDir, "tc.json"), map[string]any{})
	sid, _ := tc["secret_id"].(string)
	skey, _ := tc["secret_key"].(string)
	if err != nil || strings.TrimSpace(sid) == "" || strings.TrimSpace(skey) == "" {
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
		return
	}
	defer cli.Close()

	usageEntries, servers, qerr := cli.DescribeTrafficAndServers(ctx)
	if qerr != nil || len(usageEntries) == 0 {
		// Do NOT touch usage.json _ts on failure so quota_guard honestly reports stale.
		return
	}

	nowTS := time.Now().UTC().Format(time.RFC3339)
	existing, _ := store.LoadJSON(filepath.Join(s.opts.DataDir, "usage.json"), map[string]any{})
	if existing == nil {
		existing = map[string]any{}
	}
	for ip, entry := range usageEntries {
		if prev, ok := existing[ip].(map[string]any); ok {
			if exp, ok2 := prev["expire"].(string); ok2 && exp != "" && entry["expire"] == nil {
				entry["expire"] = exp
			}
		}
		existing[ip] = entry
	}
	existing["_ts"] = nowTS
	_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "usage.json"), existing)

	var monthUsedForHistory float64
	for k, v := range existing {
		if k == "_ts" {
			continue
		}
		if m, ok := v.(map[string]any); ok {
			if u, ok2 := m["used"].(float64); ok2 && u >= 0 && !math.IsNaN(u) && !math.IsInf(u, 0) {
				monthUsedForHistory += u
			}
		}
	}
	_ = core.RecordTrafficSnapshot(s.opts.DataDir, monthUsedForHistory, time.Now())

	if len(servers) > 0 {
		_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "servers.json"), map[string]any{
			"servers": servers,
			"_ts":     nowTS,
		})
	}

	// Write accurate structured traffic_stats.json matching /api/traffic/stats schema.
	nodes, _ := s.nodes.List()
	threshold := s.quotaThreshold()
	byNode := map[string]any{}
	var totalMonth float64
	seen := map[string]bool{}
	for _, n := range nodes {
		if n.Host == "" || seen[n.Host] {
			continue
		}
		seen[n.Host] = true
		var usedGB, totalGB float64
		var pct any
		if rawU, ok := existing[n.Host].(map[string]any); ok {
			if u, ok := rawU["used"].(float64); ok && u >= 0 {
				usedGB = math.Round(u*100) / 100
				totalMonth += usedGB
			}
			if tot, ok := rawU["total"].(float64); ok && tot > 0 {
				totalGB = math.Round(tot*100) / 100
				pct = math.Round((usedGB/totalGB)*1000) / 10
			}
		}
		byNode[n.Host] = map[string]any{
			"name":     n.Name,
			"host":     n.Host,
			"used_gb":  usedGB,
			"total_gb": totalGB,
			"percent":  pct,
		}
	}
	_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "traffic_stats.json"), map[string]any{
		"ok":                    true,
		"_ts":                   nowTS,
		"breaker_threshold_pct": threshold,
		"nodes":                 byNode,
		"total": map[string]any{
			"this_month_gb": math.Round(totalMonth*100) / 100,
			"today_gb":      0.0,
		},
	})

	// Enforce local quota circuit breaker if local managed node exceeds threshold.
	s.enforceLocalQuotaBreaker(ctx, nodes, existing, threshold)
}

func (s *Scheduler) enforceLocalQuotaBreaker(ctx context.Context, nodes []core.Node, usage map[string]any, tripPct int) {
	warnPct := tripPct - 10
	if warnPct < 1 {
		warnPct = 1
	}
	var localNode *core.Node
	for i := range nodes {
		if nodes[i].Local && nodes[i].QuotaControlManaged && nodes[i].Source != "external" && nodes[i].Source != "reverse_join" {
			localNode = &nodes[i]
			break
		}
	}
	if localNode == nil || localNode.Host == "" {
		return
	}
	rawU, ok := usage[localNode.Host].(map[string]any)
	if !ok {
		return
	}
	uVal, uOK := rawU["used"].(float64)
	tVal, tOK := rawU["total"].(float64)
	if !uOK || !tOK || tVal <= 0 || uVal < 0 {
		return
	}
	ev := guard.EvaluateQuotaWithSentinel(int64(uVal*1073741824), int64(tVal*1073741824), float64(warnPct), float64(tripPct), s.opts.QuotaSentinelPath)
	qsPath := filepath.Join(s.opts.DataDir, "quota_state.json")
	if ev.ShouldPause && !guard.IsQuotaPaused(s.opts.QuotaSentinelPath) {
		_ = os.MkdirAll(filepath.Dir(s.opts.QuotaSentinelPath), 0o755)
		_ = store.AtomicWriteFile(s.opts.QuotaSentinelPath, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
		_ = s.controlSingBox(ctx, "stop")
		_ = store.DumpJSON(qsPath, map[string]any{"stopped_ips": []string{localNode.Host}})
	} else if !ev.ShouldPause && ev.Percent < float64(warnPct) && guard.IsQuotaPaused(s.opts.QuotaSentinelPath) {
		_ = os.Remove(s.opts.QuotaSentinelPath)
		_ = s.controlSingBox(ctx, "start")
		_ = store.DumpJSON(qsPath, map[string]any{"stopped_ips": []string{}})
	}
}

// RunIPCheckOnce queries real IP health metadata for enabled nodes and updates iphealth.json ONLY when a real lookup succeeds.
func (s *Scheduler) RunIPCheckOnce(ctx context.Context) {
	nodes, err := s.nodes.List()
	if err != nil || len(nodes) == 0 {
		return
	}
	p := filepath.Join(s.opts.DataDir, "iphealth.json")
	cur, _ := store.LoadJSON(p, map[string]any{})
	if cur == nil {
		cur = map[string]any{}
	}
	seen := map[string]bool{}
	updated := 0
	for _, n := range nodes {
		if ctx.Err() != nil {
			return
		}
		if !n.Enabled {
			continue
		}
		targetIP := strings.TrimSpace(n.ExitIP)
		if targetIP == "" {
			targetIP = strings.TrimSpace(n.Host)
		}
		if targetIP == "" || seen[targetIP] || net.ParseIP(targetIP) == nil {
			continue
		}
		if ip := net.ParseIP(targetIP); ip.IsLoopback() || ip.IsPrivate() {
			continue
		}
		seen[targetIP] = true

		url := fmt.Sprintf(s.opts.IPCheckEndpoint, targetIP)
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if rerr != nil {
			continue
		}
		resp, derr := s.opts.HTTPClient.Do(req)
		if derr != nil {
			continue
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
			continue
		}
		asn := info.AS
		if idx := strings.IndexByte(asn, ' '); idx > 0 {
			asn = asn[:idx]
		}
		cur[targetIP] = map[string]any{
			"country":  info.Country,
			"city":     info.City,
			"asn":      asn,
			"org":      info.Org,
			"hosting":  info.Hosting,
			"proxy":    info.Proxy,
			"mobile":   info.Mobile,
			"status":   "success",
			"vps_host": n.Host,
		}
		updated++
	}
	if updated == 0 {
		// Never fabricate a fresh _ts if no real lookup succeeded.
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
	if err := store.DumpJSON(dst, snap); err != nil {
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
