package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestFleetStateHTTPAutoMigrationAndPermissions(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	today := now.Format(time.DateOnly)

	const (
		hostA = "198.51.100.10"
		hostB = "198.51.100.20"
		tok   = "0123456789abcdef0123456789abcdef"
	)

	if err := core.NewNodeManager(dir).AddBatch([]core.Node{
		{
			Name: "node-a", Host: hostA, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "node-b", Host: hostB, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := core.NewSettingsStore(dir).SetSubToken(tok); err != nil {
		t.Fatal(err)
	}

	// Seed all 5 legacy state files before creating NewServer (no fleet_state.json yet).
	if err := store.DumpJSON(filepath.Join(dir, "billing.json"), core.BillingDoc{
		Version: 1,
		Hosts: map[string]core.HostBillingRule{
			hostA: {
				Mode:           core.BillingModePrepaid,
				Direction:      core.DirectionTxOnly,
				Currency:       "USD",
				Cycle:          core.CycleConfig{Mode: core.CycleModeMonthly, ResetDay: 1, Timezone: "UTC"},
				BalanceAnchor:  core.BalanceAnchor{Amount: 15.0},
				UnitPricePerGB: 0.25,
				MinBalanceStop: 1.0,
				AutoPause:      true,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "telemetry.json"), core.TelemetryDoc{
		Version: 1,
		Hosts: map[string]core.HostTelemetry{
			hostA: {
				Host:         hostA,
				Source:       "local_nic",
				LastSeenAt:   ts,
				LastSeq:      7,
				CycleTxBytes: 4 * core.BytesPerGiB,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "quota_state.json"), core.FleetQuotaState{
		Stopped: []string{hostB},
		Reasons: map[string]string{hostB: "package_limit"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "usage.json"), map[string]any{
		"_ts": ts,
		hostB: map[string]any{"used": 90.0, "total": 100.0, "source": "tencent_api", "_ts": ts},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(filepath.Join(dir, "traffic_history.json"), core.TrafficHistoryDoc{
		Hosts: map[string]map[string]core.BillingSample{
			today: {
				hostA: {BilledBytes: 4 * core.BytesPerGiB, Source: "local_nic"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	legacyBillingBefore, _ := os.ReadFile(filepath.Join(dir, "billing.json"))

	s := NewServer(dir)

	code, boot := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/bootstrap failed: %d %+v", code, boot)
	}

	// Verify fleet_state.json materialized with 0600 permissions and legacy files left untouched.
	fi, err := os.Stat(s.fleetState.Path())
	if err != nil {
		t.Fatalf("expected fleet_state.json created on auto-migration: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("fleet_state.json perm = %o, want 0600", fi.Mode().Perm())
	}
	legacyBillingAfter, _ := os.ReadFile(filepath.Join(dir, "billing.json"))
	if !bytes.Equal(legacyBillingBefore, legacyBillingAfter) {
		t.Fatal("auto-migration modified legacy billing.json on disk")
	}

	// Verify migrated billing + telemetry + cloud usage + quota_state + daily history across HTTP outlets.
	hosts := boot["billing"].(map[string]any)["hosts"].(map[string]any)
	stA := hosts[hostA].(map[string]any)["status"].(map[string]any)
	assertNear(t, "migrated hostA remaining_balance", stA["remaining_balance"].(float64), 14.0, 0.0001)
	stB := hosts[hostB].(map[string]any)["status"].(map[string]any)
	assertNear(t, "migrated hostB cloud billed_gb", stB["billed_gb"].(float64), 90.0, 0.01)

	tr := boot["traffic"].(map[string]any)
	daily := tr["daily"].([]any)
	if len(daily) == 0 {
		t.Fatal("expected migrated traffic_history daily points in /api/bootstrap")
	}

	subCode, subBody := fetchTestSubV2Ray(t, s, tok)
	if subCode != http.StatusOK || !strings.Contains(subBody, hostA) || strings.Contains(subBody, hostB) {
		t.Fatalf("migrated quota_state must include hostA and exclude paused hostB (%d):\n%s", subCode, subBody)
	}
}

func TestFleetStateUsageJSONStrictBoundary(t *testing.T) {
	// Case A: fleet_state.json absent -> falls back to disk usage.json.
	dirA := t.TempDir()
	sA := NewServer(dirA)
	ts := time.Now().UTC().Format(time.RFC3339)
	if err := store.DumpJSON(sA.usagePath, map[string]any{
		"_ts":         ts,
		"203.0.113.1": map[string]any{"used": 12.5, "total": 100.0},
	}); err != nil {
		t.Fatal(err)
	}
	codeA, bodyA := doTestJSON(t, sA, http.MethodGet, "/api/usage.json", nil)
	if codeA != http.StatusOK || bodyA["_ts"] != ts {
		t.Fatalf("without fleet_state.json, /api/usage.json must fall back to disk usage.json: %d %+v", codeA, bodyA)
	}

	// Case B: fleet_state.json exists with empty CloudUsage AND stale usage.json exists on disk -> MUST return 404.
	dirB := t.TempDir()
	sB := NewServer(dirB)
	if _, err := sB.fleetState.UpdateQuotaState(func(qs *core.FleetQuotaState) error {
		qs.Stopped = []string{"203.0.113.99"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(sB.usagePath, map[string]any{
		"_ts":         ts,
		"203.0.113.1": map[string]any{"used": 99.0, "total": 100.0},
	}); err != nil {
		t.Fatal(err)
	}
	codeB, _ := doTestJSON(t, sB, http.MethodGet, "/api/usage.json", nil)
	if codeB != http.StatusNotFound {
		t.Fatalf("with fleet_state.json present and empty CloudUsage, /api/usage.json must return 404 (not stale usage.json), got %d", codeB)
	}

	// Case C: fleet_state.json has CloudUsage -> serves CloudUsage from fleet_state.json even if disk usage.json differs.
	if err := sB.fleetState.SetCloudUsage(map[string]any{
		"_ts":         ts,
		"203.0.113.2": map[string]any{"used": 44.0, "total": 500.0},
	}); err != nil {
		t.Fatal(err)
	}
	codeC, bodyC := doTestJSON(t, sB, http.MethodGet, "/api/usage.json", nil)
	if codeC != http.StatusOK {
		t.Fatalf("expected 200 when fleet_state.json CloudUsage non-empty, got %d %+v", codeC, bodyC)
	}
	if _, hasLive := bodyC["203.0.113.2"]; !hasLive {
		t.Fatalf("expected live CloudUsage from fleet_state.json, got %+v", bodyC)
	}
	if _, hasStale := bodyC["203.0.113.1"]; hasStale {
		t.Fatalf("must not serve stale disk usage.json when fleet_state.json exists, got %+v", bodyC)
	}
}

func TestFleetStateBackupRestoreAndValidationRollback(t *testing.T) {
	const (
		hostA  = "198.51.100.10"
		hostB  = "198.51.100.20"
		subTok = "0123456789abcdef0123456789abcdef"
	)
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	src, _ := newBillingTestServer(t, []core.Node{
		{
			Name: "node-a", Host: hostA, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "node-b", Host: hostB, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	tokA, err := src.agentTokens.Issue(hostA, now)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := doTestJSON(t, src, http.MethodPost, "/api/billing/rule", map[string]any{
		"host": hostA,
		"rule": map[string]any{
			"mode":              "prepaid",
			"direction":         "tx_only",
			"currency":          "USD",
			"balance_anchor":    map[string]any{"amount": 10.0},
			"unit_price_per_gb": 0.50,
			"min_balance_stop":  1.0,
			"auto_pause":        true,
		},
	}); code != http.StatusOK {
		t.Fatalf("set rule failed: %d", code)
	}
	if code, _ := postTestHeartbeat(t, src, hostA, tokA, nodeagent.HeartbeatRequest{
		Host: hostA, Seq: 1, TxDeltaBytes: 2 * core.BytesPerGiB, SingBoxActive: true,
	}); code != http.StatusOK {
		t.Fatalf("heartbeat failed: %d", code)
	}
	if err := src.fleetState.SetCloudUsage(map[string]any{
		"_ts": ts,
		hostB: map[string]any{"used": 25.0, "total": 200.0, "source": "tencent_api", "_ts": ts},
	}); err != nil {
		t.Fatal(err)
	}

	reqBkp := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/api/backup", nil)
	reqBkp.Host = "panel.example.invalid"
	wBkp := httptest.NewRecorder()
	src.ServeHTTP(wBkp, reqBkp)
	if wBkp.Code != http.StatusOK {
		t.Fatalf("GET /api/backup failed: %d %s", wBkp.Code, wBkp.Body.String())
	}
	rawBackup := wBkp.Body.String()
	if strings.Contains(rawBackup, tokA) || strings.Contains(rawBackup, "agent_tokens") || strings.Contains(rawBackup, "token_sha256") {
		t.Fatalf("SECURITY VIOLATION: /api/backup leaked agent_tokens material: %s", rawBackup)
	}
	var backup map[string]any
	if err := json.Unmarshal(wBkp.Body.Bytes(), &backup); err != nil {
		t.Fatal(err)
	}
	if backup["fleet_state"] == nil {
		t.Fatalf("expected fleet_state in /api/backup payload: %+v", backup)
	}

	// 1. Legacy backup without fleet_state must still restore cleanly.
	dstLegacy := NewServer(t.TempDir())
	legacyBackup := map[string]any{
		"nodes":     backup["nodes"],
		"sub_token": subTok,
	}
	if code, res := doTestJSON(t, dstLegacy, http.MethodPost, "/api/restore", legacyBackup); code != http.StatusOK || res["fleet_state_restored"] != false {
		t.Fatalf("legacy backup restore failed: %d %+v", code, res)
	}

	// 2. Full backup with fleet_state restores fleet_state.json (0600) and usage.json mirror (0600).
	dst := NewServer(t.TempDir())
	if code, res := doTestJSON(t, dst, http.MethodPost, "/api/restore", backup); code != http.StatusOK || res["fleet_state_restored"] != true {
		t.Fatalf("fleet_state backup restore failed: %d %+v", code, res)
	}
	fsInfo, err := os.Stat(dst.fleetState.Path())
	if err != nil || fsInfo.Mode().Perm() != 0o600 {
		t.Fatalf("restored fleet_state.json missing or wrong mode: err=%v info=%v", err, fsInfo)
	}
	uInfo, err := os.Stat(dst.usagePath)
	if err != nil || uInfo.Mode().Perm() != 0o600 {
		t.Fatalf("restored usage.json mirror missing or wrong mode: err=%v info=%v", err, uInfo)
	}
	_, dstBill := doTestJSON(t, dst, http.MethodGet, "/api/billing", nil)
	dstHosts := dstBill["hosts"].(map[string]any)
	assertNear(t, "restored hostA balance", dstHosts[hostA].(map[string]any)["status"].(map[string]any)["remaining_balance"].(float64), 9.0, 0.0001)
	assertNear(t, "restored hostB cloud billed", dstHosts[hostB].(map[string]any)["status"].(map[string]any)["billed_gb"].(float64), 25.0, 0.01)

	// 3. Restoring fleet_state with empty CloudUsage removes stale disk usage.json mirror.
	emptyUsageBackup := map[string]any{
		"nodes": backup["nodes"],
		"fleet_state": map[string]any{
			"version": 1,
			"hosts": map[string]any{
				hostA: map[string]any{
					"billing": map[string]any{
						"mode":             "package",
						"direction":        "tx_only",
						"package_limit_gb": 500.0,
						"auto_pause":       true,
					},
				},
			},
			"quota_state": map[string]any{"stopped_ips": []any{}},
		},
	}
	if code, _ := doTestJSON(t, dst, http.MethodPost, "/api/restore", emptyUsageBackup); code != http.StatusOK {
		t.Fatalf("empty CloudUsage restore failed: %d", code)
	}
	if _, err := os.Stat(dst.usagePath); !os.IsNotExist(err) {
		t.Fatalf("expected stale usage.json removed when restored CloudUsage is empty, err=%v", err)
	}

	// 4. Invalid fleet_state in backup must return 400 BEFORE mutating nodes.json, sub_token, or fleet_state.json.
	beforeNodes, _ := dst.nodes.List()
	beforeSettings, _ := dst.settings.LoadSettings()
	beforeFS, _ := dst.fleetState.LoadAll()
	invalidBackup := map[string]any{
		"nodes": []map[string]any{
			{"name": "should-not-save", "host": "203.0.113.99", "port": 443, "role": "exit", "type": "vless"},
		},
		"sub_token": "fedcba9876543210fedcba9876543210",
		"fleet_state": map[string]any{
			"version": 1,
			"hosts": map[string]any{
				hostA: map[string]any{
					"billing": map[string]any{
						"mode":             "package",
						"package_limit_gb": 0, // invalid: must be > 0 for package mode
					},
				},
			},
		},
	}
	if code, _ := doTestJSON(t, dst, http.MethodPost, "/api/restore", invalidBackup); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid fleet_state, got %d", code)
	}
	afterNodes, _ := dst.nodes.List()
	afterSettings, _ := dst.settings.LoadSettings()
	afterFS, _ := dst.fleetState.LoadAll()
	if len(afterNodes) != len(beforeNodes) || afterSettings["sub_token"] != beforeSettings["sub_token"] ||
		afterFS.Hosts[hostA].Billing.PackageLimitGB != beforeFS.Hosts[hostA].Billing.PackageLimitGB {
		t.Fatal("invalid fleet_state restore mutated state instead of rejecting before write")
	}

	// 5. Failure while syncing usage.json mirror must roll back nodes.json, sub_token, and fleet_state.json.
	// Make dst.usagePath a non-empty directory so os.Remove(dst.usagePath) fails!
	if err := os.MkdirAll(filepath.Join(dst.usagePath, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	rollbackBackup := map[string]any{
		"nodes": []map[string]any{
			{"name": "rollback-node", "host": "203.0.113.88", "port": 443, "role": "exit", "type": "vless", "enabled": true},
		},
		"sub_token": "11112222333344445555666677778888",
		"fleet_state": map[string]any{
			"version": 1,
			"hosts": map[string]any{
				"203.0.113.88": map[string]any{
					"billing": map[string]any{
						"mode":             "package",
						"direction":        "tx_only",
						"package_limit_gb": 123.0,
					},
				},
			},
			"quota_state": map[string]any{"stopped_ips": []any{}},
		},
	}
	if code, _ := doTestJSON(t, dst, http.MethodPost, "/api/restore", rollbackBackup); code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when usage.json mirror fails, got %d", code)
	}
	rolledNodes, _ := dst.nodes.List()
	rolledSettings, _ := dst.settings.LoadSettings()
	rolledFS, _ := dst.fleetState.LoadAll()
	if len(rolledNodes) != len(beforeNodes) || rolledNodes[0].Name != beforeNodes[0].Name {
		t.Fatalf("nodes.json was not rolled back: %+v", rolledNodes)
	}
	if rolledSettings["sub_token"] != beforeSettings["sub_token"] {
		t.Fatalf("sub_token was not rolled back: %v", rolledSettings["sub_token"])
	}
	if _, hasNew := rolledFS.Hosts["203.0.113.88"]; hasNew || rolledFS.Hosts[hostA].Billing.PackageLimitGB != 500.0 {
		t.Fatalf("fleet_state.json was not rolled back: %+v", rolledFS.Hosts)
	}
}

func TestFleetStateDevicesParityAndExternalInvalidation(t *testing.T) {
	const (
		hostA = "198.51.100.10"
		hostB = "198.51.100.20"
	)
	s, subToken := newBillingTestServer(t, []core.Node{
		{
			Name: "node-a", Host: hostA, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
		{
			Name: "node-b", Host: hostB, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	})
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	// Seed fleet_state.json with hostA paused and hostB healthy; plant misleading stale disk usage.json.
	if _, err := s.fleetState.ReplaceAll(core.FleetStateDoc{
		Version: 1,
		Hosts: map[string]core.FleetStateHost{
			hostB: {
				Billing: &core.HostBillingRule{
					Mode: core.BillingModePackage, Direction: core.DirectionTxOnly,
					PackageLimitGB: 100.0, AutoPause: true,
				},
			},
		},
		QuotaState: core.FleetQuotaState{
			Stopped: []string{hostA},
			Reasons: map[string]string{hostA: "manual_pause"},
		},
		CloudUsage: map[string]any{
			"_ts": ts,
			hostA: map[string]any{"used": 1.0, "total": 100.0, "_ts": ts},
		},
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := store.DumpJSON(s.usagePath, map[string]any{
		"_ts": ts,
		hostB: map[string]any{"used": 99.0, "total": 100.0, "_ts": ts},
	}); err != nil {
		t.Fatal(err)
	}

	// Pairing against paused hostA must be rejected, while hostB succeeds.
	if code, _ := doTestJSON(t, s, http.MethodPost, "/api/devices/pair", map[string]any{
		"confirm": true, "node": "node-a",
	}); code != http.StatusConflict {
		t.Fatalf("expected 409 for paused node-a in /api/devices/pair, got %d", code)
	}
	code, paired := doTestJSON(t, s, http.MethodPost, "/api/devices/pair", map[string]any{
		"confirm": true, "node": "node-b",
	})
	if code != http.StatusOK || paired["route_available"] != true {
		t.Fatalf("expected node-b pair 200 route_available=true, got %d %+v", code, paired)
	}
	codeDevs, devs := doTestJSON(t, s, http.MethodGet, "/api/devices", nil)
	if codeDevs != http.StatusOK || len(devs["devices"].([]any)) != 1 {
		t.Fatalf("unexpected /api/devices response: %d %+v", codeDevs, devs)
	}

	// Warm /api/bootstrap and /s/<token>, then edit fleet_state.json externally on disk.
	_, boot0 := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	subCode0, sub0 := fetchTestSubV2Ray(t, s, subToken)
	if subCode0 != http.StatusOK || strings.Contains(sub0, hostA) || !strings.Contains(sub0, hostB) {
		t.Fatalf("unexpected initial sub (%d): %s", subCode0, sub0)
	}

	fsDoc, err := s.fleetState.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	fsDoc.QuotaState = core.FleetQuotaState{Stopped: []string{}}
	fsDoc.CloudUsage = map[string]any{
		"_ts": ts,
		hostA: map[string]any{"used": 77.0, "total": 100.0, "_ts": ts},
	}
	raw, _ := json.Marshal(fsDoc)
	if err := os.WriteFile(s.fleetState.Path(), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	_, boot1 := doTestJSON(t, s, http.MethodGet, "/api/bootstrap", nil)
	gA := findGuardByIP(t, boot1["quota"].(map[string]any), hostA)
	if gA["paused"] != false || gA["used_gb"] != 77.0 {
		t.Fatalf("external fleet_state.json edit must bust bootstrap cache: before=%+v after=%+v", boot0["quota"], gA)
	}
	subCode1, sub1 := fetchTestSubV2Ray(t, s, subToken)
	if subCode1 != http.StatusOK || !strings.Contains(sub1, hostA) || !strings.Contains(sub1, hostB) {
		t.Fatalf("external fleet_state.json edit must bust subFastCache (%d): %s", subCode1, sub1)
	}
}

func TestCaddySensitiveFleetStateAndExportLegacyCLI(t *testing.T) {
	cfg := render.RenderCanonicalCaddyfile("panel.example.com", "$2a$14$dummyhash", "job1", false)
	if !strings.Contains(cfg, "@sensitive path /tc.json /nodes.json /fleet_state.json /retired-nodes-*.json") {
		t.Fatalf("Caddy @sensitive missing /fleet_state.json:\n%s", cfg)
	}

	dir := t.TempDir()
	const host = "198.51.100.10"
	now := time.Now().UTC()
	if err := core.NewNodeManager(dir).Add(core.Node{
		Name: "n1", Host: host, Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
		ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	fsStore := core.NewFleetStateStore(dir)
	if _, err := fsStore.ReplaceAll(core.FleetStateDoc{
		Version: 1,
		Hosts: map[string]core.FleetStateHost{
			host: {
				Billing: &core.HostBillingRule{
					Mode: core.BillingModePackage, Direction: core.DirectionTxOnly,
					PackageLimitGB: 100.0, AutoPause: true,
				},
			},
		},
		QuotaState: core.FleetQuotaState{Stopped: []string{}},
	}, now); err != nil {
		t.Fatal(err)
	}

	// 1. --keep-fleet-state writes legacy files while preserving fleet_state.json.
	cmdKeep := exec.Command("go", "run", "-mod=vendor", "../../cmd/ownlined", "export-legacy", "--data-dir", dir, "--keep-fleet-state")
	if out, err := cmdKeep.CombinedOutput(); err != nil {
		t.Fatalf("ownlined export-legacy --keep-fleet-state failed: %v\n%s", err, string(out))
	}
	if !fsStore.HasFleetStateFile() {
		t.Fatal("expected fleet_state.json preserved with --keep-fleet-state")
	}
	if _, err := os.Stat(filepath.Join(dir, "billing.json")); err != nil {
		t.Fatalf("expected legacy billing.json exported: %v", err)
	}

	// 2. Default export-legacy archives fleet_state.json to fleet_state.json.rollback-* so rollback edits re-migrate.
	cmdArchive := exec.Command("go", "run", "-mod=vendor", "../../cmd/ownlined", "export-legacy", "--data-dir", dir)
	if out, err := cmdArchive.CombinedOutput(); err != nil {
		t.Fatalf("ownlined export-legacy failed: %v\n%s", err, string(out))
	}
	if fsStore.HasFleetStateFile() {
		t.Fatal("expected fleet_state.json archived by default export-legacy")
	}
	matches, err := filepath.Glob(filepath.Join(dir, "fleet_state.json.rollback-*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected single fleet_state.json.rollback-* archive, got %v (err=%v)", matches, err)
	}

	// Mutate legacy billing.json while rolled back, then re-upgrade via NewServer -> auto-migrates latest state.
	bDoc, err := store.LoadJSON(filepath.Join(dir, "billing.json"), core.BillingDoc{})
	if err != nil {
		t.Fatal(err)
	}
	r := bDoc.Hosts[host]
	r.PackageLimitGB = 250.0
	bDoc.Hosts[host] = r
	if err := store.DumpJSON(filepath.Join(dir, "billing.json"), bDoc); err != nil {
		t.Fatal(err)
	}

	srv2 := NewServer(dir)
	_, bill := doTestJSON(t, srv2, http.MethodGet, "/api/billing", nil)
	gotLimit := bill["hosts"].(map[string]any)[host].(map[string]any)["status"].(map[string]any)["limit_gb"].(float64)
	assertNear(t, "re-migrated PackageLimitGB after rollback edit", gotLimit, 250.0, 0.01)
}
