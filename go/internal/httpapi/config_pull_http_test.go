package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"golang.org/x/crypto/curve25519"
)

func TestConfigPullEndToEndMixedFleetZeroSSH(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	if _, err := s.settings.SetDomain("panel.example.invalid"); err != nil {
		t.Fatal(err)
	}
	subTok := "0123456789abcdef0123456789abcdef"
	if _, err := s.settings.SetSubToken(subTok); err != nil {
		t.Fatal(err)
	}
	const pullHost = "198.51.100.40"
	const legacyHost = "198.51.100.41"
	const storedPrivKey = "MASTER_STORED_REALITY_PRIV_KEY_NEVER_SEND"
	edgePriv := make([]byte, curve25519.ScalarSize)
	edgePriv[0] = 17
	edgePub, err := curve25519.X25519(edgePriv, curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	edgePrivB64 := base64.RawURLEncoding.EncodeToString(edgePriv)
	edgePubB64 := base64.RawURLEncoding.EncodeToString(edgePub)
	if err := s.nodes.AddBatch([]core.Node{
		{
			Name: "pull-node", Host: pullHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: edgePubB64,
			PrivateKey: storedPrivKey,
			ShortID:    "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			ISP: &core.ISPConfig{Server: "203.0.113.50", ServerPort: 6174, Username: "u", Password: "p", AIOnly: false},
		},
		{
			Name: "legacy-node", Host: legacyHost, Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID: "11223344", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
			ISP: &core.ISPConfig{Server: "203.0.113.51", ServerPort: 6174, Username: "u", Password: "p", AIOnly: false},
		},
	}); err != nil {
		t.Fatal(err)
	}

	tokPull, err := s.agentTokens.Issue(pullHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	tokLegacy, err := s.agentTokens.Issue(legacyHost, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	// Guard: SSH functions and external exit probe MUST NOT hit network for config_pull_v1 test.
	origProbe := exitProbeFn
	origRead := remoteReadSingBoxConfigFn
	origWrite := remoteWriteSingBoxConfigFn
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "", nil }
	defer func() {
		exitProbeFn = origProbe
		remoteReadSingBoxConfigFn = origRead
		remoteWriteSingBoxConfigFn = origWrite
	}()
	sshCalls := 0
	remoteReadSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials) ([]byte, error) {
		sshCalls++
		return nil, nil
	}
	remoteWriteSingBoxConfigFn = func(context.Context, sshkit.Target, sshkit.Credentials, []byte, []byte) error {
		sshCalls++
		return nil
	}

	postHB := func(host, tok string, hb nodeagent.HeartbeatRequest) (int, nodeagent.HeartbeatResponse) {
		raw, _ := json.Marshal(hb)
		req := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/agent/heartbeat", bytes.NewReader(raw))
		req.Host = "panel.example.invalid"
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-OwnLine-Host", host)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		var out nodeagent.HeartbeatResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 1. Auth rejection on wrong bearer / host mismatch.
	if code, _ := postHB(pullHost, "bad-token", nodeagent.HeartbeatRequest{Host: pullHost, Seq: 1}); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad bearer, got %d", code)
	}
	if code, _ := postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{Host: legacyHost, Seq: 1}); code != http.StatusForbidden {
		t.Fatalf("expected 403 for host mismatch, got %d", code)
	}

	// 2. Register capabilities: pull-node has config_pull_v1, legacy-node does not.
	code, resp := postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host: pullHost, Seq: 1, SingBoxActive: true, Capabilities: []string{nodeagent.CapabilityConfigPullV1},
	})
	if code != http.StatusOK || !resp.OK || resp.DesiredConfig != nil || resp.HeartbeatSec != nodeagent.DefaultHeartbeatIntervalSec {
		t.Fatalf("expected steady-state pull heartbeat (60s, no bundle), got code=%d resp=%+v", code, resp)
	}
	code, resp = postHB(legacyHost, tokLegacy, nodeagent.HeartbeatRequest{
		Host: legacyHost, Seq: 1, SingBoxActive: true,
	})
	if code != http.StatusOK || !resp.OK || resp.DesiredConfig != nil {
		t.Fatalf("expected steady-state legacy heartbeat, got code=%d resp=%+v", code, resp)
	}

	// 3. Edit pull-node to ai_only: must return queued_pull with zero SSH dial.
	editBody, _ := json.Marshal(map[string]any{
		"name": "pull-node",
		"isp":  map[string]any{"server": "203.0.113.50", "server_port": 6174, "username": "u", "password": "p", "ai_only": true},
	})
	reqEdit := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/editnode", bytes.NewReader(editBody))
	reqEdit.Host = "panel.example.invalid"
	wEdit := httptest.NewRecorder()
	s.ServeHTTP(wEdit, reqEdit)
	if wEdit.Code != http.StatusOK {
		t.Fatalf("editnode failed: %d %s", wEdit.Code, wEdit.Body.String())
	}
	var editResp map[string]any
	_ = json.Unmarshal(wEdit.Body.Bytes(), &editResp)
	if editResp["mode"] != "queued_pull" || editResp["config_sync"] != "queued_pull" || sshCalls != 0 {
		t.Fatalf("expected queued_pull with 0 SSH calls for config_pull_v1 node, got %+v sshCalls=%d", editResp, sshCalls)
	}

	// 4. Before convergence: Clash subscription MUST keep udp: false.
	reqSub := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/"+subTok+"/clash", nil)
	reqSub.Host = "panel.example.invalid"
	wSub := httptest.NewRecorder()
	s.ServeHTTP(wSub, reqSub)
	if !strings.Contains(wSub.Body.String(), "udp: false") {
		t.Fatalf("expected Clash udp: false before convergence, got:\n%s", wSub.Body.String())
	}

	// 5. Heartbeat accelerates to 15s and delivers DesiredConfigBundle with REALITY placeholder.
	code, resp = postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host: pullHost, Seq: 2, SingBoxActive: true, Capabilities: []string{nodeagent.CapabilityConfigPullV1},
	})
	if code != http.StatusOK || resp.HeartbeatSec != nodeagent.MinHeartbeatIntervalSec || resp.DesiredConfig == nil {
		t.Fatalf("expected 15s + DesiredConfig on pending node, got code=%d sec=%d hasBundle=%t", code, resp.HeartbeatSec, resp.DesiredConfig != nil)
	}
	if !resp.DesiredConfig.PreserveRealityKey || !bytes.Contains(resp.DesiredConfig.ConfigJSON, []byte(nodeagent.RealityPrivateKeyPlaceholder)) {
		t.Fatalf("expected PreserveRealityKey placeholder bundle, got %+v", resp.DesiredConfig)
	}
	// P1 #5: master-stored REALITY PrivateKey MUST never appear in heartbeat response.
	if bytes.Contains(resp.DesiredConfig.ConfigJSON, []byte(storedPrivKey)) {
		t.Fatalf("REALITY PrivateKey leaked in DesiredConfigBundle")
	}

	// 6. Edge applies using SystemdConfigApplier + REALITY key hydration.
	edgeDir := t.TempDir()
	cfgPath := filepath.Join(edgeDir, "config.json")
	provPath := filepath.Join(edgeDir, ".evergreen-provenance.json")
	if err := os.WriteFile(cfgPath, []byte(`{"inbounds":[{"type":"vless","listen_port":443,"users":[{"uuid":"11111111-1111-4111-8111-111111111111"}],"tls":{"reality":{"private_key":"`+edgePrivB64+`"}}}]}`), 0o640); err != nil {
		t.Fatal(err)
	}
	applier := &nodeagent.SystemdConfigApplier{
		Host:           pullHost,
		ConfigPath:     cfgPath,
		ProvenancePath: provPath,
		LockPath:       filepath.Join(edgeDir, ".ownline-service.lock"),
		CheckFn:        func(context.Context, string) error { return nil },
		RestartFn:      func(context.Context) error { return nil },
		IsActiveFn:     func(context.Context) bool { return true },
	}
	rep := applier.Apply(context.Background(), *resp.DesiredConfig, nodeagent.ApplyOptions{})
	if rep.Status != nodeagent.ApplyStatusApplied {
		t.Fatalf("edge apply failed: %+v", rep)
	}

	// 7. Convergence heartbeat clears pending_apply, restores 60s, omits desired_config, and unlocks Clash udp: true.
	code, resp = postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host:                  pullHost,
		Seq:                   3,
		SingBoxActive:         true,
		ConfigSHA256:          rep.ConfigSHA256,
		AppliedTemplateSHA256: rep.AppliedTemplateSHA256,
		Capabilities:          []string{nodeagent.CapabilityConfigPullV1},
		LastApply:             &rep,
	})
	if code != http.StatusOK || resp.HeartbeatSec != nodeagent.DefaultHeartbeatIntervalSec || resp.DesiredConfig != nil {
		t.Fatalf("expected converged heartbeat (60s, nil bundle), got code=%d sec=%d hasBundle=%t", code, resp.HeartbeatSec, resp.DesiredConfig != nil)
	}
	wSub2 := httptest.NewRecorder()
	s.ServeHTTP(wSub2, reqSub)
	if !strings.Contains(wSub2.Body.String(), "udp: true") {
		t.Fatalf("expected Clash udp: true after convergence, got:\n%s", wSub2.Body.String())
	}

	// P2 #2: steady-state heartbeat MUST NOT rewrite remote_apply_state.json.
	beforeMeta := store.StatMeta(s.remoteApplyStatePath())
	code, resp = postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host:                  pullHost,
		Seq:                   4,
		SingBoxActive:         true,
		ConfigSHA256:          rep.ConfigSHA256,
		AppliedTemplateSHA256: rep.AppliedTemplateSHA256,
		Capabilities:          []string{nodeagent.CapabilityConfigPullV1},
	})
	afterMeta := store.StatMeta(s.remoteApplyStatePath())
	if code != http.StatusOK || resp.DesiredConfig != nil || resp.HeartbeatSec != nodeagent.DefaultHeartbeatIntervalSec {
		t.Fatalf("expected steady-state 60s nil bundle, got code=%d sec=%d", code, resp.HeartbeatSec)
	}
	if beforeMeta != afterMeta {
		t.Fatalf("steady-state heartbeat rewrote remote_apply_state.json: before=%+v after=%+v", beforeMeta, afterMeta)
	}

	// P1 #7: /reconcile/apply MUST return drifted when edge reports empty ConfigSHA256.
	_, _ = postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host:                  pullHost,
		Seq:                   5,
		SingBoxActive:         false,
		ConfigSHA256:          "",
		AppliedTemplateSHA256: rep.AppliedTemplateSHA256,
		Capabilities:          []string{nodeagent.CapabilityConfigPullV1},
	})
	recBody, _ := json.Marshal(map[string]any{"name": "pull-node", "dry_run": true})
	reqRec := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/reconcile/apply", bytes.NewReader(recBody))
	reqRec.Host = "panel.example.invalid"
	wRec := httptest.NewRecorder()
	s.ServeHTTP(wRec, reqRec)
	var recResp map[string]any
	_ = json.Unmarshal(wRec.Body.Bytes(), &recResp)
	if recResp["status"] != "drifted" {
		t.Fatalf("expected reconcile/apply drifted on empty disk SHA, got %+v", recResp)
	}

	// P1 #3: SSH recordRemoteApply MUST preserve Revision across fallback.
	stBeforeSSH, _ := s.loadRemoteApplyState()
	prevRev := stBeforeSSH[remoteHostKey(pullHost)].Revision
	if prevRev <= 0 {
		t.Fatalf("expected positive revision before SSH recordRemoteApply, got %d", prevRev)
	}
	if err := s.recordRemoteApply(pullHost, "ssh-sha", "203.0.113.50", true, "ai_only"); err != nil {
		t.Fatal(err)
	}
	stAfterSSH, _ := s.loadRemoteApplyState()
	if stAfterSSH[remoteHostKey(pullHost)].Revision != prevRev {
		t.Fatalf("SSH recordRemoteApply reset Revision: before=%d after=%d", prevRev, stAfterSSH[remoteHostKey(pullHost)].Revision)
	}

	// 8. Legacy node edit falls back to remote_manual_required with upgrade_agent_hint.
	legBody, _ := json.Marshal(map[string]any{
		"name": "legacy-node",
		"isp":  map[string]any{"server": "203.0.113.51", "server_port": 6174, "username": "u", "password": "p", "ai_only": true},
	})
	reqLeg := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/editnode", bytes.NewReader(legBody))
	reqLeg.Host = "panel.example.invalid"
	wLeg := httptest.NewRecorder()
	s.ServeHTTP(wLeg, reqLeg)
	var legResp map[string]any
	_ = json.Unmarshal(wLeg.Body.Bytes(), &legResp)
	if hint, ok := legResp["upgrade_agent_hint"].(string); legResp["config_sync"] != "remote_manual_required" || !ok || hint == "" {
		t.Fatalf("expected legacy remote_manual_required + non-empty string upgrade_agent_hint, got %+v", legResp)
	}

	// P3: legacy /reconcile/apply includes upgrade_agent_hint.
	legRecBody, _ := json.Marshal(map[string]any{"name": "legacy-node", "dry_run": true})
	reqLegRec := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/reconcile/apply", bytes.NewReader(legRecBody))
	reqLegRec.Host = "panel.example.invalid"
	wLegRec := httptest.NewRecorder()
	s.ServeHTTP(wLegRec, reqLegRec)
	var legRecResp map[string]any
	_ = json.Unmarshal(wLegRec.Body.Bytes(), &legRecResp)
	if hint, ok := legRecResp["upgrade_agent_hint"].(string); !ok || hint == "" {
		t.Fatalf("expected legacy reconcile/apply non-empty string upgrade_agent_hint, got %+v", legRecResp)
	}

	// P2 #4: POST /api/hy2/toggle with mismatched host still targets name's host (pullHost).
	hy2Body, _ := json.Marshal(map[string]any{"name": "pull-node", "host": legacyHost, "enabled": true})
	reqHy2 := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/hy2/toggle", bytes.NewReader(hy2Body))
	reqHy2.Host = "panel.example.invalid"
	wHy2 := httptest.NewRecorder()
	s.ServeHTTP(wHy2, reqHy2)
	if wHy2.Code != http.StatusOK {
		t.Fatalf("hy2/toggle failed: %d %s", wHy2.Code, wHy2.Body.String())
	}
	var hy2Resp map[string]any
	_ = json.Unmarshal(wHy2.Body.Bytes(), &hy2Resp)
	if hy2Resp["config_sync"] != "queued_pull" || hy2Resp["mode"] != "queued_pull" || sshCalls != 0 {
		t.Fatalf("expected hy2/toggle queued_pull targeting name's host with 0 SSH calls, got %+v sshCalls=%d", hy2Resp, sshCalls)
	}

	// P2 #1: removing ISP on pending node keeps Clash udp: false until convergence.
	rmISPBody, _ := json.Marshal(map[string]any{"name": "pull-node", "isp": nil})
	reqRmISP := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/editnode", bytes.NewReader(rmISPBody))
	reqRmISP.Host = "panel.example.invalid"
	wRmISP := httptest.NewRecorder()
	s.ServeHTTP(wRmISP, reqRmISP)
	if wRmISP.Code != http.StatusOK {
		t.Fatalf("remove ISP failed: %d %s", wRmISP.Code, wRmISP.Body.String())
	}
	// Mark AppliedMode as "global" to simulate prior global ISP not yet converged on edge.
	stTmp, _ := s.loadRemoteApplyState()
	rTmp := stTmp[remoteHostKey(pullHost)]
	rTmp.AppliedMode = "global"
	rTmp.PendingApply = true
	stTmp[remoteHostKey(pullHost)] = rTmp
	rawTmp, _ := json.Marshal(stTmp)
	_ = os.WriteFile(s.remoteApplyStatePath(), rawTmp, 0o600)
	s.invalidateSubCache()
	wSub3 := httptest.NewRecorder()
	s.ServeHTTP(wSub3, reqSub)
	if !strings.Contains(wSub3.Body.String(), "udp: false") {
		t.Fatalf("expected Clash udp: false while ISP removal pending, got:\n%s", wSub3.Body.String())
	}

	// P1-7: stale lower-seq heartbeat (Seq < LastSeq) MUST NOT overwrite ConfigSHA256 or clear pending_apply.
	_, _ = postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host:                  pullHost,
		Seq:                   1, // stale (< current LastSeq 5)
		SingBoxActive:         true,
		ConfigSHA256:          "stale-sha-should-be-ignored",
		AppliedTemplateSHA256: "stale-tmpl-should-be-ignored",
		Capabilities:          []string{nodeagent.CapabilityConfigPullV1},
	})
	docAfterStale, _ := s.fleetState.LoadAll()
	if docAfterStale.Hosts[remoteHostKey(pullHost)].Telemetry.ConfigSHA256 == "stale-sha-should-be-ignored" {
		t.Fatal("stale lower-seq heartbeat overwrote ConfigSHA256")
	}

	// P1-5: node with omitted Type ("") still masks REALITY PrivateKey in DesiredConfigBundle.
	if err := s.nodes.AddBatch([]core.Node{{
		Name: "omit-type-node", Host: "198.51.100.42", Port: 443, Role: "exit", Type: "",
		UUID: "33333333-3333-4333-8333-333333333333", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
		PrivateKey: "OMITTED_TYPE_SECRET_KEY_NEVER_LEAK", ShortID: "aabbccdd", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
	}}); err != nil {
		t.Fatal(err)
	}
	omitBundle, _, err := s.buildDesiredRemoteBundle(s.nodes, "198.51.100.42", 1)
	if err != nil {
		t.Fatalf("buildDesiredRemoteBundle omitted type failed: %v", err)
	}
	if !omitBundle.PreserveRealityKey || bytes.Contains(omitBundle.ConfigJSON, []byte("OMITTED_TYPE_SECRET_KEY_NEVER_LEAK")) {
		t.Fatalf("omitted-type VLESS node leaked PrivateKey in DesiredConfigBundle")
	}

	// AC-REL-01 P1 #1: staged / quota-paused / inactive heartbeat MUST keep PendingApply=true
	// until resumed with SingBoxActive=true and QuotaPaused=false.
	stBefore, _ := s.loadRemoteApplyState()
	recBefore := stBefore[remoteHostKey(pullHost)]
	stagedRep := nodeagent.ApplyReport{
		ConfigSHA256:          rep.ConfigSHA256,
		AppliedTemplateSHA256: recBefore.DesiredTemplateSHA256,
		Revision:              recBefore.Revision,
		Status:                nodeagent.ApplyStatusStaged,
	}
	_, _ = postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host:                  pullHost,
		Seq:                   6,
		SingBoxActive:         false,
		QuotaPaused:           true,
		ConfigSHA256:          rep.ConfigSHA256,
		AppliedTemplateSHA256: recBefore.DesiredTemplateSHA256,
		Capabilities:          []string{nodeagent.CapabilityConfigPullV1},
		LastApply:             &stagedRep,
	})
	stStaged, _ := s.loadRemoteApplyState()
	if !stStaged[remoteHostKey(pullHost)].PendingApply {
		t.Fatal("expected PendingApply to stay true while staged/quota-paused")
	}
	if stStaged[remoteHostKey(pullHost)].LastApplyStatus != nodeagent.ApplyStatusStaged {
		t.Fatalf("expected LastApplyStatus=staged, got %q", stStaged[remoteHostKey(pullHost)].LastApplyStatus)
	}
	// Resumed + active heartbeat clears PendingApply.
	appliedRep := stagedRep
	appliedRep.Status = nodeagent.ApplyStatusApplied
	_, _ = postHB(pullHost, tokPull, nodeagent.HeartbeatRequest{
		Host:                  pullHost,
		Seq:                   7,
		SingBoxActive:         true,
		QuotaPaused:           false,
		ConfigSHA256:          rep.ConfigSHA256,
		AppliedTemplateSHA256: recBefore.DesiredTemplateSHA256,
		Capabilities:          []string{nodeagent.CapabilityConfigPullV1},
		LastApply:             &appliedRep,
	})
	stResumed, _ := s.loadRemoteApplyState()
	if stResumed[remoteHostKey(pullHost)].PendingApply {
		t.Fatal("expected PendingApply cleared after active resumed heartbeat")
	}
}
