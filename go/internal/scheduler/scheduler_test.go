package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

	sched := New(Options{
		DataDir:           dir,
		ProbeEvery:        20 * time.Millisecond,
		UsageEvery:        20 * time.Millisecond,
		IPCheckEvery:      20 * time.Millisecond,
		BackupEvery:       20 * time.Millisecond,
		DisableInitialRun: true,
	})
	ctx, cancel := context.WithCancel(context.Background())
	sched.Start(ctx)
	time.Sleep(80 * time.Millisecond)
	cancel()
	sched.Wait()

	for _, name := range []string{"status.json", "alert_state.json"} {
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

func TestUsageRefreshRealTencentAndQuotaBreakerAndNoFakeTSOnError(t *testing.T) {
	failMode := false
	usedBytes := int64(180 * 1073741824) // 180 / 512 GB = 35.1%
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		action := r.Header.Get("X-TC-Action")
		switch action {
		case "DescribeRegions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"RegionSet": []map[string]any{{"Region": "na-siliconvalley", "RegionState": "AVAILABLE"}},
				},
			})
		case "DescribeInstances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"TotalCount": 1,
					"InstanceSet": []map[string]any{{
						"InstanceId":       "lhins-test1",
						"InstanceName":     "sv-box",
						"InstanceState":    "RUNNING",
						"PublicAddresses":  []string{"198.51.100.10"},
					}},
				},
			})
		case "DescribeInstancesTrafficPackages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"InstanceTrafficPackageSet": []map[string]any{{
						"InstanceId": "lhins-test1",
						"TrafficPackageSet": []map[string]any{{
							"TrafficUsed":         usedBytes,
							"TrafficPackageTotal": int64(512 * 1073741824),
							"TrafficOverflow":     int64(0),
							"StartTime":           "2026-11-23T00:00:00Z",
							"EndTime":             "2026-12-23T00:00:00Z",
						}},
					}},
				},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	sentinel := filepath.Join(dir, "quota-paused")
	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{Name: "sv", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless", Local: true, Enabled: true, QuotaControlManaged: true})
	_ = store.DumpJSON(filepath.Join(dir, "tc.json"), map[string]any{"secret_id": "AKIDTEST", "secret_key": "SECRETKEYTEST"})
	_ = store.DumpJSON(filepath.Join(dir, "quota_settings.json"), map[string]any{"threshold": 90})

	var actions []string
	sched := New(Options{
		DataDir:           dir,
		QuotaSentinelPath: sentinel,
		TencentEndpoint:   srv.URL,
		HTTPClient:        srv.Client(),
		ControlServiceFn: func(_ context.Context, action string) error {
			actions = append(actions, action)
			return nil
		},
	})

	// 1. Healthy cloud refresh -> writes real usage.json + servers.json + traffic_stats.json
	sched.RunUsageRefreshOnce(context.Background())
	u, err := store.LoadJSON(filepath.Join(dir, "usage.json"), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if u["_ts"] == nil {
		t.Fatalf("expected _ts in usage.json, got %+v", u)
	}
	entry, ok := u["198.51.100.10"].(map[string]any)
	if !ok || entry["used"] != 180.0 || entry["total"] != 512.0 {
		t.Fatalf("unexpected usage entry: %+v", u)
	}
	ts, _ := store.LoadJSON(filepath.Join(dir, "traffic_stats.json"), map[string]any{})
	if ts["ok"] != true || ts["breaker_threshold_pct"] != 90.0 {
		t.Fatalf("unexpected traffic_stats.json schema: %+v", ts)
	}

	// 2. Cloud API failure -> must NOT fabricate a newer _ts!
	oldTS := u["_ts"].(string)
	failMode = true
	time.Sleep(1100 * time.Millisecond)
	sched.RunUsageRefreshOnce(context.Background())
	uAfterFail, _ := store.LoadJSON(filepath.Join(dir, "usage.json"), map[string]any{})
	if uAfterFail["_ts"] != oldTS {
		t.Fatalf("usage.json _ts must not be faked on cloud API failure: old=%s new=%v", oldTS, uAfterFail["_ts"])
	}

	// 3. Trip quota breaker (480 / 512 GB = 93.75% >= 90%) -> creates sentinel & stops sing-box
	failMode = false
	usedBytes = int64(480 * 1073741824)
	sched.RunUsageRefreshOnce(context.Background())
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("expected quota sentinel created when tripped: %v", err)
	}
	if len(actions) != 1 || actions[0] != "stop" {
		t.Fatalf("expected stop action on quota trip, got %v", actions)
	}
}

func TestIPCheckRealLookupAndNoFakeTSOnError(t *testing.T) {
	failMode := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "success",
			"country": "United States",
			"city":    "Mesa",
			"as":      "AS20012 Interworks",
			"org":     "Interworks",
			"hosting": false,
			"proxy":   false,
			"mobile":  false,
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{Name: "sv", Host: "198.51.100.10", ExitIP: "168.158.185.30", Port: 443, Role: "exit", Type: "vless", Enabled: true})

	sched := New(Options{
		DataDir:         dir,
		IPCheckEndpoint: srv.URL + "/json/%s",
		HTTPClient:      srv.Client(),
	})

	// Failure first -> must NOT create fake iphealth.json
	failMode = true
	sched.RunIPCheckOnce(context.Background())
	if _, err := os.Stat(filepath.Join(dir, "iphealth.json")); err == nil {
		t.Fatalf("iphealth.json must not be created when lookup fails")
	}

	// Success -> writes real lookup + _ts
	failMode = false
	sched.RunIPCheckOnce(context.Background())
	ih, err := store.LoadJSON(filepath.Join(dir, "iphealth.json"), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	row, ok := ih["168.158.185.30"].(map[string]any)
	if !ok || row["asn"] != "AS20012" || ih["_ts"] == nil {
		t.Fatalf("unexpected iphealth.json: %+v", ih)
	}
}

func TestBackupWritesRealFileAndRotates(t *testing.T) {
	dir := t.TempDir()
	bdir := filepath.Join(dir, ".backups")
	_ = os.MkdirAll(bdir, 0o700)
	for i := 1; i <= 9; i++ {
		_ = os.WriteFile(filepath.Join(bdir, "backup-2026010"+string(rune('0'+i))+".json"), []byte("{}"), 0o600)
	}
	nm := core.NewNodeManager(dir)
	_ = nm.Add(core.Node{Name: "sv", Host: "198.51.100.10", Port: 443, Role: "exit", Type: "vless", Enabled: true})

	sched := New(Options{DataDir: dir})
	sched.RunBackupOnce(context.Background())

	entries, err := os.ReadDir(bdir)
	if err != nil {
		t.Fatal(err)
	}
	jsonCount := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			jsonCount++
		}
	}
	if jsonCount != 7 {
		t.Fatalf("expected backup rotation to keep 7 .json files, got %d", jsonCount)
	}
	alertState, _ := store.LoadJSON(filepath.Join(dir, "alert_state.json"), map[string]any{})
	if f, _ := alertState["last_backup_file"].(string); !strings.HasPrefix(f, "backup-") {
		t.Fatalf("expected last_backup_file in alert_state.json, got %+v", alertState)
	}
}

func TestProbeNodeHandlesUDPForHysteria2(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	port := pc.LocalAddr().(*net.UDPAddr).Port

	ok, _, reason := ProbeNode(context.Background(), core.Node{
		Name: "hy2-udp",
		Host: "127.0.0.1",
		Port: port,
		Type: "hysteria2",
	})
	if !ok {
		t.Fatalf("expected UDP HY2 listener to probe ok, got reason=%q", reason)
	}
}

func TestSchedulerInitialRunRecordsLocalTelemetryImmediately(t *testing.T) {
	dir := t.TempDir()
	nm := core.NewNodeManager(dir)
	if err := nm.Add(core.Node{
		Name: "local-master", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless", Local: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	sched := New(Options{
		DataDir:           dir,
		ProbeEvery:        time.Hour,
		LocalTrafficEvery: time.Hour,
		UsageEvery:        time.Hour,
		IPCheckEvery:      time.Hour,
		BackupEvery:       time.Hour,
		DisableInitialRun: false,
		LocalNicSamplerFn: func() LocalNicSample {
			return LocalNicSample{
				Counters: map[string]core.NetCounter{
					"eth0": {RxBytes: 1024, TxBytes: 2048},
				},
				BootID:        "boot-initial-1",
				UptimeSec:     120,
				SingBoxActive: true,
				Now:           time.Now().UTC(),
			}
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	sched.Start(ctx)
	defer func() {
		cancel()
		sched.Wait()
	}()

	fs := core.NewFleetStateStore(dir)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		doc, err := fs.LoadAll()
		if err == nil {
			if entry, ok := doc.Hosts["203.0.113.10"]; ok && entry.Telemetry != nil && entry.Telemetry.Source == "local_nic" {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("expected fleet_state.json to record source=local_nic within 500ms on Scheduler.Start")
}

func readSchedEvents(t *testing.T, dir string) []core.EventRecord {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "events.log"))
	if err != nil {
		t.Fatalf("read events.log failed: %v", err)
	}
	var out []core.EventRecord
	for _, ln := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		var ev core.EventRecord
		if err := json.Unmarshal([]byte(ln), &ev); err != nil {
			t.Fatalf("invalid jsonl %q: %v", ln, err)
		}
		out = append(out, ev)
	}
	return out
}

func TestSchedulerProbeEdgeTransitionsAndAgentOfflineEvent(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	nm := core.NewNodeManager(dir)
	if err := nm.Add(core.Node{
		Name: "probe-node", Host: "127.0.0.1", Port: port, Role: "exit", Type: "vless", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.DumpJSON(filepath.Join(dir, "status.json"), map[string]any{
		"probe-node": map[string]any{"ok": true, "ms": 5},
	})

	sched := New(Options{DataDir: dir})
	// Fail twice -> only 1 probe_failed event.
	sched.RunProbeOnce(context.Background())
	sched.RunProbeOnce(context.Background())

	// Bring listener back -> 1 probe_recovered event.
	ln2, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	sched.RunProbeOnce(context.Background())
	sched.RunProbeOnce(context.Background())

	// Remote agent online -> offline transition emits agent_offline once.
	t0 := time.Now().UTC()
	if _, err := sched.fleetState.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
		Host:          "198.51.100.88",
		Source:        "agent",
		Seq:           1,
		SingBoxActive: true,
	}, core.HeartbeatTransactionOptions{Now: t0}); err != nil {
		t.Fatal(err)
	}
	sched.checkRemoteAgentLiveness(t0.Add(time.Minute))
	sched.checkRemoteAgentLiveness(t0.Add(core.DefaultAgentOfflineTTL + time.Minute))
	sched.checkRemoteAgentLiveness(t0.Add(core.DefaultAgentOfflineTTL + 2*time.Minute))

	evs := readSchedEvents(t, dir)
	counts := map[string]int{}
	for _, ev := range evs {
		counts[ev.Event]++
	}
	if counts["probe_failed"] != 1 || counts["probe_recovered"] != 1 || counts["agent_offline"] != 1 {
		t.Fatalf("expected 1 probe_failed, 1 probe_recovered, 1 agent_offline, got %+v", counts)
	}
}

func TestSchedulerCloudUsageFailureDedupAndRecoveryEvent(t *testing.T) {
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InternalError","Message":"boom"}}}`))
			return
		}
		action := r.Header.Get("X-TC-Action")
		switch action {
		case "DescribeRegions":
			_, _ = w.Write([]byte(`{"Response":{"RegionSet":[{"Region":"ap-guangzhou","RegionState":"AVAILABLE"}]}}`))
		case "DescribeInstancesTrafficPackages":
			_, _ = w.Write([]byte(`{"Response":{"InstanceTrafficPackageSet":[{"InstanceId":"lhins-1","TrafficPackageSet":[{"TrafficUsed":2147483648,"TrafficPackageTotal":549755813888}]}]}}`))
		case "DescribeInstances":
			_, _ = w.Write([]byte(`{"Response":{"InstanceSet":[{"InstanceId":"lhins-1","PublicAddresses":["198.51.100.55"],"InstanceState":"RUNNING"}]}}`))
		default:
			_, _ = w.Write([]byte(`{"Response":{}}`))
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	_ = store.DumpJSON(filepath.Join(dir, "tc.json"), map[string]any{
		"secret_id":  "AKIDTESTSECRETID1234",
		"secret_key": "TESTSECRETKEY123456",
	})
	sched := New(Options{
		DataDir:         dir,
		TencentEndpoint: srv.URL,
		HTTPClient:      srv.Client(),
	})

	sched.RunUsageRefreshOnce(context.Background())
	sched.RunUsageRefreshOnce(context.Background())
	fail = false
	sched.RunUsageRefreshOnce(context.Background())

	evs := readSchedEvents(t, dir)
	counts := map[string]int{}
	for _, ev := range evs {
		counts[ev.Event]++
	}
	if counts["cloud_usage_failed"] != 1 || counts["cloud_usage_recovered"] != 1 {
		t.Fatalf("expected 1 cloud_usage_failed and 1 cloud_usage_recovered, got %+v", counts)
	}
}
