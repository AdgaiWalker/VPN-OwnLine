package scheduler

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// Property F1 (36d5aaa7): a cancelled RunProbeOnce must NEVER overwrite an existing status.json.
func TestPBT_F1_CancelledProbeNeverCorruptsStatus(t *testing.T) {
	dir := t.TempDir()
	nm := core.NewNodeManager(dir)
	if err := nm.AddBatch([]core.Node{
		{Name: "n1", Host: "198.51.100.1", Port: 443, Role: "exit", Type: "vless", Enabled: true},
		{Name: "n2", Host: "198.51.100.2", Port: 443, Role: "exit", Type: "hysteria2", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	sentinel := map[string]any{
		"_ts": "2026-01-01T00:00:00Z",
		"n1":  map[string]any{"ok": true, "ms": float64(12)},
	}
	statusPath := filepath.Join(dir, "status.json")
	if err := store.DumpJSON(statusPath, sentinel); err != nil {
		t.Fatal(err)
	}

	sched := New(Options{DataDir: dir, DisableInitialRun: true})
	for i := 0; i < 50; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		sched.RunProbeOnce(ctx)
		got, err := store.LoadJSON(statusPath, map[string]any{})
		if err != nil {
			t.Fatalf("iter %d: failed reading status.json: %v", i, err)
		}
		if got["_ts"] != sentinel["_ts"] {
			t.Fatalf("iter %d: cancelled RunProbeOnce overwrote status.json: got _ts=%v want %v", i, got["_ts"], sentinel["_ts"])
		}
	}
}
