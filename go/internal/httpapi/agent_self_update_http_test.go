package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
)

func TestAgentSelfUpdateEndToEndSameArchAndCrossArchAndLegacy(t *testing.T) {
	origVer := CurrentVersion
	CurrentVersion = "v1.6.1"
	t.Cleanup(func() { CurrentVersion = origVer })

	s := NewServer(t.TempDir())
	wantSHA := strings.Repeat("a", 64)
	s.agentBinaryMetaFn = func() (string, string, error) {
		return "/fake/ownlined", wantSHA, nil
	}

	const (
		sameHost   = "198.51.100.10"
		crossHost  = "198.51.100.11"
		legacyHost = "198.51.100.12"
	)
	if err := s.nodes.AddBatch([]core.Node{
		{Name: "same-node", Host: sameHost, Port: 443, Role: "exit", Type: "vless", UUID: "11111111-1111-4111-8111-111111111111", Enabled: true, Source: "reverse_join"},
		{Name: "cross-node", Host: crossHost, Port: 443, Role: "exit", Type: "vless", UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", ShortID: "a1b2c3d4", SNI: "www.apple.com", Enabled: true, Source: "reverse_join"},
		{Name: "legacy-node", Host: legacyHost, Port: 443, Role: "exit", Type: "vless", UUID: "33333333-3333-4333-8333-333333333333", Enabled: true, Source: "reverse_join"},
	}); err != nil {
		t.Fatal(err)
	}

	sameTok, _ := s.agentTokens.Issue(sameHost, time.Now().UTC())
	crossTok, _ := s.agentTokens.Issue(crossHost, time.Now().UTC())
	legacyTok, _ := s.agentTokens.Issue(legacyHost, time.Now().UTC())

	postHB := func(host, tok string, body nodeagent.HeartbeatRequest) nodeagent.HeartbeatResponse {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/agent/heartbeat", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-OwnLine-Host", host)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("heartbeat %s expected 200, got %d: %s", host, rec.Code, rec.Body.String())
		}
		var out nodeagent.HeartbeatResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. Same-arch capable node on v1.6.0 receives master download_path + 15s acceleration.
	r1 := postHB(sameHost, sameTok, nodeagent.HeartbeatRequest{
		Host: sameHost, Seq: 1, SingBoxActive: true, AgentVersion: "v1.6.0", Arch: runtime.GOARCH,
		Capabilities: []string{nodeagent.CapabilityConfigPullV1, nodeagent.CapabilityAgentSelfUpdateV1},
	})
	if r1.DesiredUpgrade == nil || r1.DesiredUpgrade.Version != "v1.6.1" || r1.DesiredUpgrade.SHA256 != wantSHA || r1.DesiredUpgrade.DownloadPath != "/join/agent/binary?arch="+runtime.GOARCH {
		t.Fatalf("expected same-arch master desired_upgrade, got %+v", r1.DesiredUpgrade)
	}
	if r1.HeartbeatSec != nodeagent.MinHeartbeatIntervalSec {
		t.Fatalf("expected heartbeat_sec=%d while syncing, got %d", nodeagent.MinHeartbeatIntervalSec, r1.HeartbeatSec)
	}

	// 2. Cross-arch capable node receives GitHub release fallback without download_path.
	otherArch := "arm64"
	if runtime.GOARCH == "arm64" {
		otherArch = "amd64"
	}
	rCross := postHB(crossHost, crossTok, nodeagent.HeartbeatRequest{
		Host: crossHost, Seq: 1, SingBoxActive: true, AgentVersion: "v1.6.0", Arch: otherArch,
		Capabilities: []string{nodeagent.CapabilityAgentSelfUpdateV1},
	})
	if rCross.DesiredUpgrade == nil || rCross.DesiredUpgrade.DownloadPath != "" || rCross.DesiredUpgrade.ReleaseRepo != nodeagent.DefaultReleaseRepository || rCross.DesiredUpgrade.Arch != otherArch {
		t.Fatalf("expected cross-arch release fallback desired_upgrade, got %+v", rCross.DesiredUpgrade)
	}

	// 3. Legacy node (v1.5.2, no capability) receives NO desired_upgrade.
	rLegacy := postHB(legacyHost, legacyTok, nodeagent.HeartbeatRequest{
		Host: legacyHost, Seq: 1, SingBoxActive: true, AgentVersion: "v1.5.2",
	})
	if rLegacy.DesiredUpgrade != nil {
		t.Fatalf("legacy node must not receive desired_upgrade, got %+v", rLegacy.DesiredUpgrade)
	}

	// 4. GET /join/agent/binary allows valid Bearer auth, rejects invalid Bearer (401), preserves ?token=.
	badReq := httptest.NewRequest(http.MethodGet, "/join/agent/binary?arch="+runtime.GOARCH, nil)
	badReq.Header.Set("Authorization", "Bearer "+strings.Repeat("x", 64))
	badReq.Header.Set("X-OwnLine-Host", sameHost)
	badRec := httptest.NewRecorder()
	s.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid agent bearer, got %d: %s", badRec.Code, badRec.Body.String())
	}

	okReq := httptest.NewRequest(http.MethodGet, "/join/agent/binary?arch="+runtime.GOARCH, nil)
	okReq.Header.Set("Authorization", "Bearer "+sameTok)
	okReq.Header.Set("X-OwnLine-Host", sameHost)
	okRec := httptest.NewRecorder()
	s.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid agent bearer binary fetch, got %d: %s", okRec.Code, okRec.Body.String())
	}
	actualSum := sha256.Sum256(okRec.Body.Bytes())
	if got := strings.ToLower(okRec.Header().Get("X-OwnLine-SHA256")); got != hex.EncodeToString(actualSum[:]) {
		t.Fatalf("X-OwnLine-SHA256 header mismatch: got %q", got)
	}

	// 5. /api/billing reflects syncing (same-node), manual_upgrade_needed (legacy-node).
	checkBilling := func() map[string]map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/billing", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("billing expected 200, got %d", rec.Code)
		}
		var body struct {
			Hosts map[string]map[string]any `json:"hosts"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Hosts
	}
	hosts1 := checkBilling()
	if hosts1[sameHost]["agent_upgrade_status"] != "syncing" {
		t.Fatalf("expected sameHost syncing, got %+v", hosts1[sameHost]["agent_upgrade_status"])
	}
	if hosts1[legacyHost]["agent_upgrade_status"] != "manual_upgrade_needed" {
		t.Fatalf("expected legacyHost manual_upgrade_needed, got %+v", hosts1[legacyHost]["agent_upgrade_status"])
	}

	// 6. Failed upgrade report shows status=failed with error.
	_ = postHB(sameHost, sameTok, nodeagent.HeartbeatRequest{
		Host: sameHost, Seq: 2, SingBoxActive: true, AgentVersion: "v1.6.0", Arch: runtime.GOARCH,
		Capabilities: []string{nodeagent.CapabilityAgentSelfUpdateV1},
		LastUpgrade: &nodeagent.UpgradeReport{
			TargetVersion: "v1.6.1",
			Status:        nodeagent.UpgradeStatusFailed,
			Error:         "disk full",
		},
	})
	hostsFail := checkBilling()
	if hostsFail[sameHost]["agent_upgrade_status"] != "failed" || hostsFail[sameHost]["agent_upgrade_error"] != "disk full" {
		t.Fatalf("expected failed status + error, got status=%v err=%v", hostsFail[sameHost]["agent_upgrade_status"], hostsFail[sameHost]["agent_upgrade_error"])
	}

	// 7. After same-node upgrades to v1.6.1: desired_upgrade cleared, heartbeat 60s, billing up_to_date.
	r2 := postHB(sameHost, sameTok, nodeagent.HeartbeatRequest{
		Host: sameHost, Seq: 3, SingBoxActive: true, AgentVersion: "v1.6.1", Arch: runtime.GOARCH,
		Capabilities: []string{nodeagent.CapabilityConfigPullV1, nodeagent.CapabilityAgentSelfUpdateV1},
		LastUpgrade:  &nodeagent.UpgradeReport{TargetVersion: "v1.6.1", Status: nodeagent.UpgradeStatusApplied},
	})
	if r2.DesiredUpgrade != nil || r2.HeartbeatSec != nodeagent.DefaultHeartbeatIntervalSec {
		t.Fatalf("expected converged heartbeat without desired_upgrade at 60s, got upgrade=%+v sec=%d", r2.DesiredUpgrade, r2.HeartbeatSec)
	}
	hosts2 := checkBilling()
	if hosts2[sameHost]["agent_upgrade_status"] != "up_to_date" {
		t.Fatalf("expected sameHost up_to_date, got %+v", hosts2[sameHost]["agent_upgrade_status"])
	}

	// 8. When DesiredConfig is pending on the same tick, DesiredConfig takes precedence over DesiredUpgrade.
	if _, err := s.queueRemoteConfigPull(s.nodes, crossHost, "global"); err != nil {
		t.Fatal(err)
	}
	rMix := postHB(crossHost, crossTok, nodeagent.HeartbeatRequest{
		Host: crossHost, Seq: 2, SingBoxActive: true, AgentVersion: "v1.6.0", Arch: otherArch,
		Capabilities: []string{nodeagent.CapabilityConfigPullV1, nodeagent.CapabilityAgentSelfUpdateV1},
	})
	if rMix.DesiredConfig == nil {
		t.Fatalf("expected DesiredConfig queued")
	}
	if rMix.DesiredUpgrade != nil {
		t.Fatalf("expected DesiredUpgrade suppressed when DesiredConfig is dispatched in the same tick, got %+v", rMix.DesiredUpgrade)
	}
}
