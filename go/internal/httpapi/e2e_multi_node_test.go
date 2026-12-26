package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/scheduler"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

type e2eSampler struct {
	mu       sync.Mutex
	bootID   string
	uptime   int64
	counters map[string]core.NetCounter
}

func (s *e2eSampler) Sample() (string, int64, map[string]core.NetCounter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make(map[string]core.NetCounter, len(s.counters))
	for k, v := range s.counters {
		cp[k] = v
	}
	return s.bootID, s.uptime, cp
}

type e2eService struct {
	mu     sync.Mutex
	active bool
	paused bool
	reason string
}

func (s *e2eService) IsActive(context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *e2eService) IsPaused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

func (s *e2eService) SetPaused(_ context.Context, paused bool, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = paused
	s.active = !paused
	s.reason = reason
	return nil
}

func (s *e2eService) ConfigSHA256() string { return "e2e-sha256" }

// TestE2ECrossComponentMultiNodeBillingAndDualBreaker exercises the real full
// offline chain together with zero mocked HTTP handlers:
//   Scheduler (local NIC) + nodeagent.Agent (real HTTP heartbeat) ->
//   httpapi.Server (/join/agent/heartbeat, /api/billing/*, /api/bootstrap, /s/<token>) ->
//   prepaid trip + relay cascade + Subscription-Userinfo + topup recovery + offline local guard.
func TestE2ECrossComponentMultiNodeBillingAndDualBreaker(t *testing.T) {
	dir := t.TempDir()
	const (
		masterHost = "203.0.113.10"
		jpHost     = "198.51.100.22"
		relayHost  = "198.51.100.33"
		subToken   = "0123456789abcdef0123456789abcdef"
	)

	srv := httpapi.NewServer(dir)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	if _, err := core.NewSettingsStore(dir).SetDomain("panel.example.invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := core.NewSettingsStore(dir).SetSubToken(subToken); err != nil {
		t.Fatal(err)
	}
	if err := core.NewNodeManager(dir).AddBatch([]core.Node{
		{
			Name: "us-master", Host: masterHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "jp-prepaid", Host: jpHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "cn-relay", Host: relayHost, Port: 8443, Role: "relay", Type: "vless",
			UUID: "33333333-3333-4333-8333-333333333333", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "55667788", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			Landing: &core.LandingTarget{
				Name: "jp-prepaid", Host: jpHost, Port: 443,
				UUID: "22222222-2222-4222-8222-222222222222", PBK: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
				SID: "11223344", SNI: "www.apple.com",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Also seed official Tencent cloud usage on master (no billing.json rule on master) to prove
	// mixed-cluster cloud_api package coexistence!
	now := time.Now().UTC()
	if err := store.DumpJSON(filepath.Join(dir, "usage.json"), map[string]any{
		"_ts": now.Format(time.RFC3339),
		masterHost: map[string]any{
			"_ts":   now.Format(time.RFC3339),
			"used":  120.0,
			"total": 1000.0,
		},
	}); err != nil {
		t.Fatal(err)
	}

	jpToken, err := core.NewAgentTokenStore(dir).Issue(jpHost, now)
	if err != nil {
		t.Fatal(err)
	}

	postJSON := func(path string, payload map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST %s error: %v", path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %s status %d: %+v", path, resp.StatusCode, out)
		}
		return out
	}

	// Configure JP node as prepaid ($2.00 balance, 1 GB free, $0.10/GB, stop at $1.00 => 11 GiB max).
	postJSON("/api/billing/rule", map[string]any{
		"host": jpHost,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"cycle":             map[string]any{"mode": "monthly", "reset_day": 1, "timezone": "UTC"},
			"balance_anchor":    map[string]any{"amount": 2.0},
			"free_tier_gb":      1.0,
			"unit_price_per_gb": 0.10,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	})

	// Real Scheduler sampling master local NIC.
	var localSample scheduler.LocalNicSample
	sched := scheduler.New(scheduler.Options{
		DataDir:           dir,
		QuotaSentinelPath: filepath.Join(dir, "quota-paused"),
		DisableInitialRun: true,
		LocalNicSamplerFn: func() scheduler.LocalNicSample { return localSample },
	})
	localSample = scheduler.LocalNicSample{
		Counters: map[string]core.NetCounter{"eth0": {RxBytes: 10 * uint64(core.BytesPerGiB), TxBytes: 20 * uint64(core.BytesPerGiB)}},
		BootID:   "m-boot-1", UptimeSec: 100, SingBoxActive: true, Now: now,
	}
	sched.RunLocalTelemetryOnce(context.Background())
	localSample = scheduler.LocalNicSample{
		Counters: map[string]core.NetCounter{"eth0": {RxBytes: 12 * uint64(core.BytesPerGiB), TxBytes: 25 * uint64(core.BytesPerGiB)}},
		BootID:   "m-boot-1", UptimeSec: 160, SingBoxActive: true, Now: now.Add(time.Minute),
	}
	sched.RunLocalTelemetryOnce(context.Background())

	// Real nodeagent.Agent talking over HTTP to ts.URL/join/agent/heartbeat.
	jpSampler := &e2eSampler{
		bootID:   "jp-boot-1",
		uptime:   300,
		counters: map[string]core.NetCounter{"eth0": {RxBytes: 1000, TxBytes: 1000}},
	}
	jpSvc := &e2eService{active: true}
	jpAgent := &nodeagent.Agent{
		Config: nodeagent.Config{
			MasterURL:            ts.URL,
			Host:                 jpHost,
			AgentToken:           jpToken,
			StatePath:            filepath.Join(t.TempDir(), "jp-agent-state.json"),
			HeartbeatIntervalSec: 60,
		},
		Version:    "v1.4.0-dev",
		Sampler:    jpSampler,
		Service:    jpSvc,
		HTTPClient: ts.Client(),
	}

	// Tick 1: baseline (0 delta), receives allowance = 11 GiB.
	r1 := jpAgent.TickOnce(context.Background())
	if !r1.OK || r1.DesiredService != nodeagent.ServiceStateRunning || jpSvc.IsPaused() {
		t.Fatalf("tick 1 unexpected: %+v paused=%v", r1, jpSvc.IsPaused())
	}

	// Tick 2: JP transfers +5 GiB TX => $0.40 cost, $1.60 left, still healthy.
	jpSampler.mu.Lock()
	jpSampler.counters["eth0"] = core.NetCounter{RxBytes: 1000 + uint64(2*core.BytesPerGiB), TxBytes: 1000 + uint64(5*core.BytesPerGiB)}
	jpSampler.mu.Unlock()
	r2 := jpAgent.TickOnce(context.Background())
	if !r2.OK || jpSvc.IsPaused() {
		t.Fatalf("tick 2 unexpected: %+v paused=%v", r2, jpSvc.IsPaused())
	}

	// Check /api/bootstrap: master retains 120/1000 GB cloud_api package; JP shows 5 GiB prepaid & online.
	respBoot, err := ts.Client().Get(ts.URL + "/api/bootstrap")
	if err != nil || respBoot.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/bootstrap failed: err=%v status=%v", err, respBoot)
	}
	var boot map[string]any
	_ = json.NewDecoder(respBoot.Body).Decode(&boot)
	_ = respBoot.Body.Close()
	billObj := boot["billing"].(map[string]any)
	hostsObj := billObj["hosts"].(map[string]any)
	masterEntry := hostsObj[masterHost].(map[string]any)
	masterStatus := masterEntry["status"].(map[string]any)
	if masterEntry["data_source"] != "cloud_api" || masterStatus["limit_gb"] != 1000.0 || masterStatus["billed_gb"] != 120.0 {
		t.Fatalf("mixed cluster must preserve master cloud_api 120/1000 GB package, got %+v", masterEntry)
	}

	// Check /s/<subToken>: includes all 3 nodes and emits Subscription-Userinfo with combined capacity.
	fetchSub := func() (string, string) {
		t.Helper()
		resp, err := ts.Client().Get(ts.URL + "/s/" + subToken + "/v2ray")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /s failed: err=%v resp=%v", err, resp)
		}
		defer resp.Body.Close()
		ui := resp.Header.Get("Subscription-Userinfo")
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(buf.String()))
		if err != nil {
			t.Fatalf("base64 decode failed: %v", err)
		}
		return string(dec), ui
	}
	subHealthy, userInfo := fetchSub()
	if !strings.Contains(subHealthy, jpHost) || !strings.Contains(subHealthy, relayHost) || !strings.Contains(subHealthy, masterHost) {
		t.Fatalf("healthy subscription missing nodes:\n%s", subHealthy)
	}
	if !strings.Contains(userInfo, "total=") {
		t.Fatalf("expected non-empty Subscription-Userinfo header, got %q", userInfo)
	}

	// Tick 3: JP transfers +7 GiB TX (total 12 GiB > 11 GiB limit) => agent pauses sing-box AND sub excludes JP + dependent relay!
	jpSampler.mu.Lock()
	jpSampler.counters["eth0"] = core.NetCounter{RxBytes: 1000 + uint64(3*core.BytesPerGiB), TxBytes: 1000 + uint64(12*core.BytesPerGiB)}
	jpSampler.mu.Unlock()
	r3 := jpAgent.TickOnce(context.Background())
	if !r3.OK || r3.DesiredService != nodeagent.ServiceStatePaused || !jpSvc.IsPaused() {
		t.Fatalf("tick 3 expected pause: %+v paused=%v", r3, jpSvc.IsPaused())
	}
	subTripped, _ := fetchSub()
	if strings.Contains(subTripped, jpHost) || strings.Contains(subTripped, relayHost) || !strings.Contains(subTripped, masterHost) {
		t.Fatalf("tripped JP exit must exclude both JP and dependent relay while keeping master:\n%s", subTripped)
	}

	// Simulate periodic health probe recording JP-Exit port failure while sing-box is paused.
	if err := store.DumpJSON(filepath.Join(dir, "status.json"), map[string]any{
		"_ts":     now.Format(time.RFC3339),
		"JP-Exit": map[string]any{"ok": false, "reason": "port"},
	}); err != nil {
		t.Fatal(err)
	}

	// Topup +$1.00 on JP -> balance becomes $1.90 (allowance = 9 GiB) -> stale port failure clears & sub immediately recovers, Tick 4 resumes sing-box!
	postJSON("/api/billing/topup", map[string]any{"host": jpHost, "amount": 1.0, "note": "e2e recharge"})
	subRecovered, _ := fetchSub()
	if !strings.Contains(subRecovered, jpHost) || !strings.Contains(subRecovered, relayHost) {
		t.Fatalf("topup recovery must clear stale probe failure and re-include JP and relay:\n%s", subRecovered)
	}
	r4 := jpAgent.TickOnce(context.Background())
	if !r4.OK || r4.DesiredService != nodeagent.ServiceStateRunning || jpSvc.IsPaused() {
		t.Fatalf("tick 4 expected service resume: %+v paused=%v", r4, jpSvc.IsPaused())
	}

	// Master goes offline (ts.Close()) and JP consumes +10 GiB TX (> 9 GiB offline allowance) -> offline local guard MUST trip!
	ts.Close()
	jpSampler.mu.Lock()
	jpSampler.counters["eth0"] = core.NetCounter{RxBytes: 1000 + uint64(4*core.BytesPerGiB), TxBytes: 1000 + uint64(22*core.BytesPerGiB)}
	jpSampler.mu.Unlock()
	r5 := jpAgent.TickOnce(context.Background())
	if r5.OK || !r5.OfflineGuardTrip || !jpSvc.IsPaused() {
		t.Fatalf("offline partition overage must trip local guard: %+v paused=%v", r5, jpSvc.IsPaused())
	}
}
