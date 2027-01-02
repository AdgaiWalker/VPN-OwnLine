package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func pickFreeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func writeSeedJSON(t *testing.T, path string, val any) {
	t.Helper()
	raw, err := json.MarshalIndent(val, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func doRealHTTPJSON(t *testing.T, client *http.Client, method, url string, headers map[string]string, body any) (int, map[string]any, string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	return resp.StatusCode, parsed, string(raw)
}

func findHostEntry(t *testing.T, billing map[string]any, host string) map[string]any {
	t.Helper()
	hosts, ok := billing["hosts"].(map[string]any)
	if !ok {
		t.Fatalf("missing billing.hosts: %+v", billing)
	}
	entry, ok := hosts[host].(map[string]any)
	if !ok {
		t.Fatalf("missing billing.hosts[%s]: %+v", host, hosts)
	}
	return entry
}

func TestRealBinaryLegacyMigrationAttachHeartbeatAndExport(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real compiled binary E2E test in short mode")
	}
	binDir := t.TempDir()
	binName := "ownlined"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(binDir, binName)
	if prebuiltDir := strings.TrimSpace(os.Getenv("OWNLINE_TEST_BIN_DIR")); prebuiltDir != "" {
		cand := filepath.Join(prebuiltDir, binName)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			binPath = cand
		}
	}
	if binPath == filepath.Join(binDir, binName) {
		buildCmd := exec.Command("go", "build", "-mod=vendor", "-o", binPath, ".")
		if out, err := buildCmd.CombinedOutput(); err != nil {
			t.Fatalf("go build ownlined failed: %v\n%s", err, string(out))
		}
	}

	dataDir := t.TempDir()
	webDir := t.TempDir()
	nowTS := time.Now().UTC().Format(time.RFC3339)

	// Seed a realistic legacy v1.4.2 cluster: Silicon Valley (cloud API + local NIC) + Oregon (unmetered legacy node).
	const (
		svHost     = "43.153.56.137"
		oregonHost = "136.67.3.190"
		subToken   = "e2erealtesttoken01234567"
	)
	writeSeedJSON(t, filepath.Join(dataDir, "nodes.json"), []map[string]any{
		{
			"name": "sv-exit", "host": svHost, "port": 443, "role": "exit", "type": "vless",
			"local": true, "enabled": true,
			"uuid": "11111111-1111-4111-8111-111111111111", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
			"sid": "a1b2c3d4", "sni": "www.apple.com",
		},
		{
			"name": "oregon-exit", "host": oregonHost, "port": 443, "role": "exit", "type": "vless",
			"local": false, "enabled": true,
			"uuid": "22222222-2222-4222-8222-222222222222", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
			"sid": "11223344", "sni": "www.apple.com",
		},
	})
	writeSeedJSON(t, filepath.Join(dataDir, "settings.json"), map[string]any{
		"sub_token": subToken,
		"domain":    "127.0.0.1",
	})
	writeSeedJSON(t, filepath.Join(dataDir, "usage.json"), map[string]any{
		svHost: map[string]any{"used": 3.3, "total": 512.0, "_ts": nowTS},
		"_ts":  nowTS,
	})
	const threeHundredMiB = int64(300 * 1024 * 1024)
	writeSeedJSON(t, filepath.Join(dataDir, "telemetry.json"), map[string]any{
		"version": 1,
		"hosts": map[string]any{
			svHost: map[string]any{
				"host":           svHost,
				"source":         "local_nic",
				"seq":            1,
				"cycle_rx_bytes": threeHundredMiB,
				"cycle_tx_bytes": threeHundredMiB,
				"last_seen_at":   nowTS,
				"singbox_active": true,
			},
		},
	})
	writeSeedJSON(t, filepath.Join(dataDir, "status.json"), map[string]any{
		"sv-exit":     map[string]any{"ok": true, "ms": 12},
		"oregon-exit": map[string]any{"ok": true, "ms": 48},
		"_ts":         nowTS,
	})

	port := pickFreeLoopbackPort(t)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	cmd := exec.Command(binPath, "--listen", fmt.Sprintf("127.0.0.1:%d", port), "--data-dir", dataDir, "--web-dir", webDir, "--no-scheduler")
	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ownlined failed: %v", err)
	}
	stopped := false
	stopProc := func() {
		if stopped {
			return
		}
		stopped = true
		if runtime.GOOS == "windows" {
			_ = cmd.Process.Kill()
		} else {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	t.Cleanup(stopProc)

	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/ping")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("ownlined did not become ready on %s; logs:\n%s", baseURL, logs.String())
	}

	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil {
		t.Fatalf("expected embedded web/index.html synced into %s: %v", webDir, err)
	}

	// Verify initial migrated state across all 5 endpoints.
	code, boot, rawBoot := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/api/bootstrap", nil, nil)
	if code != http.StatusOK || boot["ok"] != true {
		t.Fatalf("GET /api/bootstrap failed: %d %s", code, rawBoot)
	}
	code, billing, rawBilling := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/api/billing", nil, nil)
	if code != http.StatusOK || billing["ok"] != true {
		t.Fatalf("GET /api/billing failed: %d %s", code, rawBilling)
	}
	code, guardResp, rawGuard := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/api/quota/guard", nil, nil)
	if code != http.StatusOK || guardResp["ok"] != true {
		t.Fatalf("GET /api/quota/guard failed: %d %s", code, rawGuard)
	}
	code, traffic, rawTraffic := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/api/traffic/stats", nil, nil)
	if code != http.StatusOK || traffic["ok"] != true {
		t.Fatalf("GET /api/traffic/stats failed: %d %s", code, rawTraffic)
	}
	wantUTCDate := time.Now().UTC().Format("2006-01-02")
	if traffic["as_of"] != wantUTCDate {
		t.Fatalf("expected traffic.as_of=%s, got %v", wantUTCDate, traffic["as_of"])
	}

	fleetPath := filepath.Join(dataDir, "fleet_state.json")
	fi, err := os.Stat(fleetPath)
	if err != nil {
		t.Fatalf("expected auto-migrated fleet_state.json: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected fleet_state.json mode 0600, got %o", fi.Mode().Perm())
	}

	svEntry := findHostEntry(t, billing, svHost)
	if svEntry["meter_kind"] != "provider_meter" {
		t.Fatalf("expected sv-exit provider_meter, got %+v", svEntry)
	}
	svStatus, _ := svEntry["status"].(map[string]any)
	if svStatus["billed_gb"] != 3.3 || svStatus["has_directional"] != false {
		t.Fatalf("unexpected sv-exit status: %+v", svStatus)
	}
	orEntry := findHostEntry(t, billing, oregonHost)
	if orEntry["meter_kind"] != "unmetered" || orEntry["can_attach_agent"] != true {
		t.Fatalf("expected oregon-exit unmetered + can_attach_agent=true, got %+v", orEntry)
	}
	ft, _ := billing["fleet_total"].(map[string]any)
	if ft["metered_hosts"] != float64(1) || ft["unmetered_hosts"] != float64(1) || ft["proxy_online_hosts"] != float64(2) {
		t.Fatalf("unexpected initial fleet_total: %+v", ft)
	}

	subCode, _, subRaw := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/s/"+subToken+"/clash", nil, nil)
	if subCode != http.StatusOK || !strings.Contains(subRaw, svHost) || !strings.Contains(subRaw, oregonHost) {
		t.Fatalf("unexpected subscription output: code=%d len=%d", subCode, len(subRaw))
	}

	// Attach agent token for Oregon and send a real heartbeat (2 GiB RX + 3 GiB TX = 5 GiB billed).
	attachCode, attachResp, attachRaw := doRealHTTPJSON(
		t,
		client,
		http.MethodPost,
		baseURL+"/api/node/attach-agent",
		map[string]string{"Origin": baseURL},
		map[string]any{"name": "oregon-exit", "issue_token": true},
	)
	if attachCode != http.StatusOK || attachResp["ok"] != true {
		t.Fatalf("POST /api/node/attach-agent failed: %d %s", attachCode, attachRaw)
	}
	agentToken, _ := attachResp["agent_token"].(string)
	if strings.TrimSpace(agentToken) == "" {
		t.Fatalf("missing agent_token in attach response: %s", attachRaw)
	}

	hbCode, hbResp, hbRaw := doRealHTTPJSON(
		t,
		client,
		http.MethodPost,
		baseURL+"/join/agent/heartbeat",
		map[string]string{
			"Authorization":  "Bearer " + agentToken,
			"X-OwnLine-Host": oregonHost,
		},
		map[string]any{
			"host":           oregonHost,
			"seq":            1,
			"rx_delta_bytes": int64(2 * 1024 * 1024 * 1024),
			"tx_delta_bytes": int64(3 * 1024 * 1024 * 1024),
			"singbox_active": true,
			"agent_version":  Version,
		},
	)
	if hbCode != http.StatusOK || hbResp["ok"] != true || hbResp["acked_seq"] != float64(1) {
		t.Fatalf("POST /join/agent/heartbeat failed: %d %s", hbCode, hbRaw)
	}

	// Verify all 4 endpoints reflect the newly attached Oregon agent (default tx_only -> 3.3 + 3.0 = 6.3 GB).
	for _, ep := range []string{"/api/bootstrap", "/api/billing", "/api/quota/guard", "/api/traffic/stats"} {
		c, resp, raw := doRealHTTPJSON(t, client, http.MethodGet, baseURL+ep, nil, nil)
		if c != http.StatusOK || resp["ok"] != true {
			t.Fatalf("post-heartbeat GET %s failed: %d %s", ep, c, raw)
		}
		if ep == "/api/billing" {
			orAfter := findHostEntry(t, resp, oregonHost)
			if orAfter["meter_kind"] != "nic_meter" || orAfter["agent_online"] != true {
				t.Fatalf("expected oregon nic_meter + agent_online=true, got %+v", orAfter)
			}
			ftAfter, _ := resp["fleet_total"].(map[string]any)
			if ftAfter["metered_hosts"] != float64(2) ||
				ftAfter["unmetered_hosts"] != float64(0) ||
				ftAfter["this_cycle_billed_gb"] != 6.3 ||
				ftAfter["directional_partial"] != true ||
				ftAfter["directional_rx_gb"] != 2.0 ||
				ftAfter["directional_tx_gb"] != 3.0 {
				t.Fatalf("unexpected post-heartbeat fleet_total: %+v", ftAfter)
			}
		}
	}

	subCode2, _, subRaw2 := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/s/"+subToken+"/clash", nil, nil)
	if subCode2 != http.StatusOK || !strings.Contains(subRaw2, svHost) || !strings.Contains(subRaw2, oregonHost) {
		t.Fatalf("post-heartbeat subscription missing nodes: code=%d", subCode2)
	}

	// Verify real structured event chain via GET /api/logs and secret-free events.log on disk.
	logCode, logResp, logRaw := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/api/logs?limit=50", nil, nil)
	if logCode != http.StatusOK || logResp["ok"] != true {
		t.Fatalf("GET /api/logs failed: %d %s", logCode, logRaw)
	}
	rawLogs, _ := logResp["logs"].([]any)
	seenEvents := map[string]bool{}
	for _, item := range rawLogs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if ev, ok := m["event"].(string); ok {
			seenEvents[ev] = true
		}
	}
	for _, wantEv := range []string{"agent_attach_issued", "agent_online", "meter_rollup"} {
		if !seenEvents[wantEv] {
			t.Fatalf("expected event %q in real-binary /api/logs, got %+v", wantEv, logRaw)
		}
	}
	meterCode, meterResp, meterRaw := doRealHTTPJSON(t, client, http.MethodGet, baseURL+"/api/logs?src=METER", nil, nil)
	if meterCode != http.StatusOK || meterResp["ok"] != true {
		t.Fatalf("GET /api/logs?src=METER failed: %d %s", meterCode, meterRaw)
	}
	meterLogs, _ := meterResp["logs"].([]any)
	if len(meterLogs) == 0 {
		t.Fatalf("expected at least 1 METER log entry, got %s", meterRaw)
	}
	rawEventsFile, err := os.ReadFile(filepath.Join(dataDir, "events.log"))
	if err != nil {
		t.Fatalf("expected events.log on disk: %v", err)
	}
	if strings.Contains(string(rawEventsFile), agentToken) || strings.Contains(string(rawEventsFile), subToken) {
		t.Fatalf("secret token leaked into real-binary events.log")
	}

	// Stop daemon cleanly and test export-legacy rollback subcommand.
	stopProc()
	expCmd := exec.Command(binPath, "export-legacy", "--data-dir", dataDir, "--keep-fleet-state")
	if out, err := expCmd.CombinedOutput(); err != nil {
		t.Fatalf("export-legacy failed: %v\n%s", err, string(out))
	}
	for _, fn := range []string{"billing.json", "telemetry.json", "usage.json", "quota_state.json", "traffic_history.json"} {
		raw, err := os.ReadFile(filepath.Join(dataDir, fn))
		if err != nil {
			t.Fatalf("expected exported legacy file %s: %v", fn, err)
		}
		if !json.Valid(raw) {
			t.Fatalf("exported legacy file %s is invalid JSON", fn)
		}
	}
}
