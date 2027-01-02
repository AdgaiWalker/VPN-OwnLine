package nodeagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestPBTConfigPull(t *testing.T) {
	store.SetSkipFsyncForTest(true)
	t.Cleanup(func() { store.SetSkipFsyncForTest(false) })
	const seeds = 120
	const liveSecret = "PBT_LIVE_REALITY_KEY_SECRET_XYZ"

	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		workers = 2
	}
	if workers > 16 {
		workers = 16
	}
	seedCh := make(chan int64, seeds)
	for seed := int64(1); seed <= seeds; seed++ {
		seedCh <- seed
	}
	close(seedCh)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for seed := range seedCh {
				runPBTConfigPullSeed(t, seed, liveSecret)
			}
		}()
	}
	wg.Wait()
}

func runPBTConfigPullSeed(t *testing.T, seed int64, liveSecret string) {
	rng := rand.New(rand.NewSource(seed))
	dir, err := os.MkdirTemp("", "ownline-pbt-pull-*")
	if err != nil {
		t.Errorf("seed %d: mkdir temp: %v", seed, err)
		return
	}
	defer os.RemoveAll(dir)

	cfgPath := filepath.Join(dir, "config.json")
	provPath := filepath.Join(dir, ".evergreen-provenance.json")
	statePath := filepath.Join(dir, "agent-state.json")
	lockPath := filepath.Join(dir, ".ownline-service.lock")

	initCfg := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"` + liveSecret + `"}}}],"rev":0}`)
	if err := os.WriteFile(cfgPath, initCfg, 0o640); err != nil {
		t.Errorf("seed %d: write init config: %v", seed, err)
		return
	}

	var mu sync.Mutex
	var nextBundle *DesiredConfigBundle
	desiredService := ServiceStateRunning
	var failCheck bool
	var failFirstRestart bool
	var dropNext bool
	var restartCount int
	badAppliedSHAs := map[string]int64{}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req HeartbeatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Invariant: live REALITY key never crosses the wire.
		reqRaw, _ := json.Marshal(req)
		if strings.Contains(string(reqRaw), liveSecret) {
			t.Errorf("seed %d: REALITY key leaked in heartbeat request", seed)
		}

		mu.Lock()
		defer mu.Unlock()
		if dropNext {
			dropNext = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		resp := HeartbeatResponse{
			OK:             true,
			AckedSeq:       req.Seq,
			HeartbeatSec:   DefaultHeartbeatIntervalSec,
			DesiredService: desiredService,
			DesiredConfig:  nextBundle,
		}
		if nextBundle != nil {
			resp.HeartbeatSec = MinHeartbeatIntervalSec
		}
		respRaw, _ := json.Marshal(resp)
		if strings.Contains(string(respRaw), liveSecret) {
			t.Errorf("seed %d: REALITY key leaked in heartbeat response", seed)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(respRaw)
	})

	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec.Result(), nil
		}),
	}

	svc := &fakeService{active: true, paused: false}
	applier := &SystemdConfigApplier{
		Host:           "198.51.100.77",
		ConfigPath:     cfgPath,
		ProvenancePath: provPath,
		LockPath:       lockPath,
		CheckFn: func(context.Context, string) error {
			mu.Lock()
			defer mu.Unlock()
			if failCheck {
				return errors.New("pbt bad config")
			}
			return nil
		},
		RestartFn: func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			restartCount++
			if failFirstRestart {
				failFirstRestart = false
				return errors.New("pbt restart failed")
			}
			return nil
		},
		IsActiveFn: func(context.Context) bool { return true },
	}
	ag := &Agent{
		Config: Config{
			MasterURL:            "http://pbt.invalid",
			Host:                 "198.51.100.77",
			AgentToken:           strings.Repeat("a", 32),
			StatePath:            statePath,
			QuotaSentinelPath:    filepath.Join(dir, "quota.paused"),
			ProvenancePath:       provPath,
			SingBoxConfigPath:    cfgPath,
			LockPath:             lockPath,
			HeartbeatIntervalSec: 60,
		},
		Version:    "v1.5.11",
		Sampler:    &fakeSampler{bootID: "b1", uptime: 10, counters: map[string]core.NetCounter{"eth0": {RxBytes: 100, TxBytes: 200}}},
		Service:    svc,
		Applier:    applier,
		HTTPClient: client,
		Now:        time.Now,
	}

	var maxAppliedRev int64
	var prevBadKey string
	for step := 0; step < 12; step++ {
		mu.Lock()
		action := rng.Intn(6)
		switch action {
		case 0, 1: // new valid revision
			rev := maxAppliedRev + int64(rng.Intn(3)+1)
			cfg := []byte(fmt.Sprintf(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"%s"}}}],"rev":%d,"step":%d}`, RealityPrivateKeyPlaceholder, rev, step))
			b := makeTestBundle(t, "198.51.100.77", rev, cfg, true)
			nextBundle = &b
			failCheck = false
		case 2: // stale out-of-order revision
			if maxAppliedRev > 1 {
				rev := maxAppliedRev - 1
				cfg := []byte(fmt.Sprintf(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"%s"}}}],"stale":%d}`, RealityPrivateKeyPlaceholder, rev))
				b := makeTestBundle(t, "198.51.100.77", rev, cfg, true)
				nextBundle = &b
				failCheck = false
			}
		case 3: // bad config causing rollback + circuit breaker (alternate check vs restart failure)
			rev := maxAppliedRev + 1
			cfg := []byte(fmt.Sprintf(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"%s"}}}],"bad":%d}`, RealityPrivateKeyPlaceholder, rev))
			b := makeTestBundle(t, "198.51.100.77", rev, cfg, true)
			nextBundle = &b
			if step%2 == 0 {
				failCheck = true
				failFirstRestart = false
			} else {
				failCheck = false
				failFirstRestart = true
			}
			prevBadKey = b.TemplateSHA256
			badAppliedSHAs[prevBadKey] = rev
		case 4: // toggle quota pause
			if desiredService == ServiceStateRunning {
				desiredService = ServiceStatePaused
			} else {
				desiredService = ServiceStateRunning
			}
		case 5: // packet drop
			dropNext = true
		}
		wasPaused := desiredService == ServiceStatePaused
		preRestarts := restartCount
		preCfgBytes, _ := os.ReadFile(cfgPath)
		preProvBytes, _ := os.ReadFile(provPath)
		mu.Unlock()

		res := ag.TickOnce(context.Background())

		// Invariant: rolled-back applies must restore config.json and provenance byte-for-byte.
		if res.ApplyReport != nil && res.ApplyReport.Status == ApplyStatusRolledBack {
			afterCfg, _ := os.ReadFile(cfgPath)
			afterProv, _ := os.ReadFile(provPath)
			if !bytes.Equal(afterCfg, preCfgBytes) || !bytes.Equal(afterProv, preProvBytes) {
				t.Errorf("seed %d step %d: rollback did not restore config/manifest byte-for-byte", seed, step)
				return
			}
		}

		st, err := LoadState(statePath)
		if err != nil {
			t.Errorf("seed %d step %d: load state failed: %v", seed, step, err)
			return
		}
		// Invariant 1: persisted state never contains live REALITY secret.
		stRaw, _ := json.Marshal(st)
		if strings.Contains(string(stRaw), liveSecret) {
			t.Errorf("seed %d step %d: REALITY secret leaked in state", seed, step)
			return
		}
		// Invariant 2: applied revision is strictly monotonic non-decreasing.
		if st.LastAppliedRevision < maxAppliedRev {
			t.Errorf("seed %d step %d: revision regressed %d < %d", seed, step, st.LastAppliedRevision, maxAppliedRev)
			return
		}
		maxAppliedRev = st.LastAppliedRevision
		// Invariant 3: quota paused tick never restarts sing-box for config apply.
		mu.Lock()
		if res.OK && wasPaused && res.ApplyReport != nil && restartCount != preRestarts {
			mu.Unlock()
			t.Errorf("seed %d step %d: restarted sing-box while quota paused", seed, step)
			return
		}
		// Invariant 4: circuit-breaker stops repeated apply of same failing SHA at same revision.
		if res.OK && prevBadKey != "" && nextBundle != nil && nextBundle.TemplateSHA256 == prevBadKey && res.ApplyReport != nil && res.ApplyReport.Status == ApplyStatusRolledBack {
			mu.Unlock()
			res2 := ag.TickOnce(context.Background())
			if res2.ApplyReport != nil {
				t.Errorf("seed %d step %d: circuit breaker failed to suppress retry of bad SHA", seed, step)
				return
			}
			mu.Lock()
			prevBadKey = ""
		}
		mu.Unlock()
		_ = provenance.SystemIdentifier
	}
}
