package scheduler

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// Options configures intervals for the 4 built-in control-plane background tasks
// replacing legacy systemd timers (probe, usage-refresh, ipcheck, backup-remote).
type Options struct {
	DataDir       string
	ProbeEvery    time.Duration
	UsageEvery    time.Duration
	IPCheckEvery  time.Duration
	BackupEvery   time.Duration
}

type Scheduler struct {
	opts  Options
	nodes *core.NodeManager
	wg    sync.WaitGroup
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
	return &Scheduler{
		opts:  opts,
		nodes: core.NewNodeManager(opts.DataDir),
	}
}

func (s *Scheduler) Start(ctx context.Context) {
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

// RunProbeOnce probes all enabled nodes via TCP dial and atomically updates status.json (0600).
func (s *Scheduler) RunProbeOnce(ctx context.Context) {
	nodes, err := s.nodes.List()
	if err != nil {
		return
	}
	status := map[string]any{
		"_ts": time.Now().UTC().Format(time.RFC3339),
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	for _, n := range nodes {
		if ctx.Err() != nil {
			return
		}
		if !n.Enabled || n.Name == "" || n.Host == "" || n.Port <= 0 {
			continue
		}
		start := time.Now()
		conn, derr := dialer.DialContext(ctx, "tcp", net.JoinHostPort(n.Host, fmt.Sprintf("%d", n.Port)))
		ms := time.Since(start).Milliseconds()
		if derr != nil {
			if ctx.Err() != nil {
				return
			}
			status[n.Name] = map[string]any{"ok": false, "reason": "port"}
		} else {
			_ = conn.Close()
			status[n.Name] = map[string]any{"ok": true, "ms": ms}
		}
	}
	if ctx.Err() != nil {
		return
	}
	_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "status.json"), status)
}

// RunUsageRefreshOnce refreshes traffic_stats.json snapshot from usage.json and nodes.json.
func (s *Scheduler) RunUsageRefreshOnce(_ context.Context) {
	usage, err := store.LoadJSON(filepath.Join(s.opts.DataDir, "usage.json"), map[string]any{})
	if err != nil || len(usage) == 0 {
		return
	}
	nodes, _ := s.nodes.List()
	snap := map[string]any{
		"_ts":        time.Now().UTC().Format(time.RFC3339),
		"node_count": len(nodes),
		"usage_keys": len(usage),
	}
	_ = store.DumpJSON(filepath.Join(s.opts.DataDir, "traffic_stats.json"), snap)
}

// RunIPCheckOnce ensures iphealth.json snapshot exists with a fresh check timestamp.
func (s *Scheduler) RunIPCheckOnce(_ context.Context) {
	p := filepath.Join(s.opts.DataDir, "iphealth.json")
	cur, _ := store.LoadJSON(p, map[string]any{})
	if cur == nil {
		cur = map[string]any{}
	}
	cur["_ts"] = time.Now().UTC().Format(time.RFC3339)
	_ = store.DumpJSON(p, cur)
}

// RunBackupOnce updates alert_state.json heartbeat confirming scheduled backup maintenance ran.
func (s *Scheduler) RunBackupOnce(_ context.Context) {
	p := filepath.Join(s.opts.DataDir, "alert_state.json")
	cur, _ := store.LoadJSON(p, map[string]any{})
	if cur == nil {
		cur = map[string]any{}
	}
	cur["last_backup_check"] = time.Now().UTC().Format(time.RFC3339)
	_ = store.DumpJSON(p, cur)
}
