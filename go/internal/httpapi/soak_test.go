package httpapi

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/scheduler"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestOwnlinedAcceleratedSoak(t *testing.T) {
	t.Parallel()
	durSec := 3
	if raw := os.Getenv("OWNLINE_SOAK_SECONDS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			durSec = parsed
		}
	}
	duration := time.Duration(durSec) * time.Second

	// Start two loopback TCP listeners so scheduler.RunProbeOnce dials real ports and records RTT.
	ln1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen node1: %v", err)
	}
	defer ln1.Close()
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen node2: %v", err)
	}
	defer ln2.Close()

	acceptLoop := func(ln net.Listener) {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}
	go acceptLoop(ln1)
	go acceptLoop(ln2)

	port1 := ln1.Addr().(*net.TCPAddr).Port
	port2 := ln2.Addr().(*net.TCPAddr).Port

	dataDir := t.TempDir()
	const subToken = "soaktesttoken0123456789abcdef0123456789abcdef0123456789abcdef0123"
	if err := store.DumpJSON(filepath.Join(dataDir, "settings.json"), map[string]any{
		"sub_token": subToken,
		"domain":    "soak.example.test",
		"sub_port":  8443,
	}); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}
	nodes := []core.Node{
		{
			Name:      "sv-vless",
			Type:      "vless",
			Role:      "exit",
			Host:      "127.0.0.1",
			Port:      port1,
			UUID:      "11111111-1111-4111-8111-111111111111",
			PublicKey: "cHVibGljLWtleS1mb3Itc29hay10ZXN0LTEyMzQ1Njc",
			ShortID:   "abcd1234",
			SNI:       "www.apple.com",
			Enabled:   true,
			Health:    "ok",
		},
		{
			Name:         "sv-hy2",
			Type:         "hysteria2",
			Role:         "exit",
			Host:         "127.0.0.1",
			Port:         port2,
			Password:     "hy2-soak-pass",
			ObfsPassword: "hy2-soak-obfs",
			SNI:          "www.apple.com",
			Enabled:      true,
			Health:       "ok",
		},
	}
	if err := store.DumpJSON(filepath.Join(dataDir, "nodes.json"), nodes); err != nil {
		t.Fatalf("seed nodes.json: %v", err)
	}
	if err := store.DumpJSON(filepath.Join(dataDir, "status.json"), map[string]any{}); err != nil {
		t.Fatalf("seed status.json: %v", err)
	}

	srv := NewServer(dataDir)
	// Lift public subscription rate limit for high-concurrency stress testing of the server itself.
	srv.publicRL = newRateLimiter(1_000_000, time.Minute)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	schedCtx, schedCancel := context.WithCancel(context.Background())
	sched := scheduler.New(scheduler.Options{
		DataDir:           dataDir,
		ProbeEvery:        50 * time.Millisecond,
		UsageEvery:        150 * time.Millisecond,
		IPCheckEvery:      200 * time.Millisecond,
		BackupEvery:       250 * time.Millisecond,
		DisableInitialRun: true,
	})
	sched.Start(schedCtx)

	// Warm up before taking baseline heap and goroutine snapshots.
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 64,
			IdleConnTimeout:     5 * time.Second,
		},
	}
	defer client.CloseIdleConnections()

	endpoints := []string{
		"/ping",
		"/s/" + subToken,
		"/s/" + subToken + "/clash",
		"/s/" + subToken + "/shadowrocket",
		"/api/nodes",
		"/api/system/version",
		"/api/qr",
		"/status.json",
	}
	for _, ep := range endpoints {
		resp, err := client.Get(ts.URL + ep)
		if err != nil {
			t.Fatalf("warmup %s: %v", ep, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
			t.Fatalf("warmup %s unexpected status %d", ep, resp.StatusCode)
		}
	}

	runtime.GC()
	runtime.GC()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	goroutinesBefore := runtime.NumGoroutine()

	const workers = 16
	var totalReqs atomic.Int64
	var errCount atomic.Int64
	deadline := time.Now().Add(duration)
	start := time.Now()

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			i := id
			for time.Now().Before(deadline) {
				ep := endpoints[i%len(endpoints)]
				i++
				resp, err := client.Get(ts.URL + ep)
				if err != nil {
					errCount.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
					errCount.Add(1)
					continue
				}
				totalReqs.Add(1)
			}
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start)

	// Shut down scheduler and idle HTTP connections cleanly, then check for leaks.
	schedCancel()
	sched.Wait()
	client.CloseIdleConnections()
	ts.CloseClientConnections()
	time.Sleep(100 * time.Millisecond)
	runtime.GC()
	runtime.GC()
	time.Sleep(50 * time.Millisecond)

	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	goroutinesAfter := runtime.NumGoroutine()

	reqs := totalReqs.Load()
	errs := errCount.Load()
	rps := float64(reqs) / elapsed.Seconds()
	gDelta := goroutinesAfter - goroutinesBefore
	var heapDeltaKB int64
	if memAfter.HeapAlloc >= memBefore.HeapAlloc {
		heapDeltaKB = int64((memAfter.HeapAlloc - memBefore.HeapAlloc) / 1024)
	} else {
		heapDeltaKB = -int64((memBefore.HeapAlloc - memAfter.HeapAlloc) / 1024)
	}

	t.Logf("SOAK_SUMMARY duration=%s requests=%d rps=%.1f errors=%d goroutine_before=%d goroutine_after=%d goroutine_delta=%d heap_delta_kb=%d",
		elapsed.Round(time.Millisecond), reqs, rps, errs, goroutinesBefore, goroutinesAfter, gDelta, heapDeltaKB)

	if errs != 0 {
		t.Fatalf("expected 0 HTTP errors during soak, got %d", errs)
	}
	if reqs <= 500 {
		t.Fatalf("expected > 500 requests during soak, got %d", reqs)
	}
	if gDelta > 6 {
		t.Fatalf("goroutine leak detected: before=%d after=%d delta=%d (> 6)", goroutinesBefore, goroutinesAfter, gDelta)
	}
	if heapDeltaKB > 16*1024 {
		t.Fatalf("heap leak detected: heap_delta_kb=%d (> 16384 KB)", heapDeltaKB)
	}
}
