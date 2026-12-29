package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/scheduler"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestPBT_P16_StatusProbeVsClearRace(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	sched := scheduler.New(scheduler.Options{DataDir: dir, DisableInitialRun: true})

	host := "127.0.0.1"
	nodeName := "closed-port-race"
	if err := srv.nodes.SaveAll([]core.Node{{
		Name:    nodeName,
		Host:    host,
		Port:    1, // connection refused -> probe returns ok=false
		Role:    "exit",
		Type:    "vless",
		Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}

	statusPath := filepath.Join(dir, "status.json")
	if err := store.DumpJSON(statusPath, map[string]any{
		"_ts":    time.Now().UTC().Format(time.RFC3339),
		nodeName: map[string]any{"ok": false, "reason": "port"},
	}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 12; i++ {
			sched.RunProbeOnce(context.Background())
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			srv.clearHostStaleProbeFailure(host, true)
		}
	}()
	wg.Wait()

	// Double-.lock file must NEVER exist.
	if _, err := os.Stat(statusPath + ".lock.lock"); !os.IsNotExist(err) {
		t.Fatalf("stray double-lock file created: %s.lock.lock", statusPath)
	}

	// Clearing after all probes finish must immediately remove stale failure.
	srv.clearHostStaleProbeFailure(host, true)
	st, err := store.LoadJSON(statusPath, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := st[nodeName]; exists {
		t.Fatalf("expected stale failure removed after clear, got %+v", st[nodeName])
	}

	// Internal _cleared metadata must never leak through /api/status.json or /api/bootstrap.
	rec := doJSONReq(t, srv, http.MethodGet, "/api/status.json", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/status.json failed: %d", rec.Code)
	}
	var pubStatus map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &pubStatus); err != nil {
		t.Fatal(err)
	}
	if _, leaked := pubStatus["_cleared"]; leaked {
		t.Fatalf("_cleared leaked in /api/status.json: %+v", pubStatus)
	}
	bootRec := doJSONReq(t, srv, http.MethodGet, "/api/bootstrap", nil, nil)
	if bootRec.Code == http.StatusOK {
		var boot struct {
			Status map[string]any `json:"status"`
		}
		if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err == nil {
			if _, leaked := boot.Status["_cleared"]; leaked {
				t.Fatalf("_cleared leaked in /api/bootstrap: %+v", boot.Status)
			}
		}
	}

	// Steady-state healthy heartbeat (markRecovery=false) on an ok:true node must NOT
	// rewrite status.json, bump statusEpoch, or mask a real subsequent probe failure.
	if err := store.DumpJSON(statusPath, map[string]any{
		"_ts":    time.Now().UTC().Format(time.RFC3339),
		nodeName: map[string]any{"ok": true, "ms": 12},
	}); err != nil {
		t.Fatal(err)
	}
	epochBefore := store.PathEpoch(statusPath)
	srv.clearHostStaleProbeFailure(host, false)
	if store.PathEpoch(statusPath) != epochBefore {
		t.Fatalf("steady-state healthy heartbeat unnecessarily rewrote status.json")
	}
	// Real probe failure must now be recorded (not masked by a fake _cleared marker).
	sched.RunProbeOnce(context.Background())
	afterProbe, err := store.LoadJSON(statusPath, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := afterProbe[nodeName].(map[string]any)
	if !ok {
		t.Fatalf("real probe failure was masked/dropped: %+v", afterProbe)
	}
	if okVal, _ := entry["ok"].(bool); okVal {
		t.Fatalf("expected ok=false for closed port, got %+v", entry)
	}
}
