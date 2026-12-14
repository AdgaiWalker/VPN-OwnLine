package scheduler

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestSchedulerFourWorkersAndGracefulCancel(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	nm := core.NewNodeManager(dir)
	if err := nm.Add(core.Node{Name: "loopback-node", Host: "127.0.0.1", Port: port, Role: "exit", Type: "vless", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "usage.json"), map[string]any{"127.0.0.1": map[string]any{"used": 1.2, "total": 100.0}}); err != nil {
		t.Fatal(err)
	}

	sched := New(Options{
		DataDir:      dir,
		ProbeEvery:   20 * time.Millisecond,
		UsageEvery:   20 * time.Millisecond,
		IPCheckEvery: 20 * time.Millisecond,
		BackupEvery:  20 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	sched.Start(ctx)
	time.Sleep(80 * time.Millisecond)
	cancel()
	sched.Wait()

	for _, name := range []string{"status.json", "traffic_stats.json", "iphealth.json", "alert_state.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("expected scheduler to write %s: %v", name, err)
		}
	}
	st, err := store.LoadJSON(filepath.Join(dir, "status.json"), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	row, ok := st["loopback-node"].(map[string]any)
	if !ok || row["ok"] != true {
		t.Fatalf("expected loopback-node ok=true in status.json, got %+v", st)
	}
}
