package httpapi

import (
	"encoding/base64"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestPBT_P19_DevicePairingStateMachineAndNoOpFsync(t *testing.T) {
	s := deviceServer(t)
	rng := rand.New(rand.NewSource(2026122919))

	// Warm and verify deviceRoutes() cache hits without mutating nodes.json,
	// then invalidates immediately on a nodes.json write.
	r1, err := s.deviceRoutes()
	if err != nil || len(r1.byID) != 2 {
		t.Fatalf("expected 2 initial device routes, got len=%d err=%v", len(r1.byID), err)
	}
	s.subCacheMu.RLock()
	cachedEntry := s.deviceRoutesCache
	s.subCacheMu.RUnlock()
	if !cachedEntry.valid {
		t.Fatal("expected deviceRoutesCache to be populated after first call")
	}
	r2, err := s.deviceRoutes()
	if err != nil || r2.preferred != r1.preferred || len(r2.byID) != len(r1.byID) {
		t.Fatalf("cached deviceRoutes mismatch: %v", err)
	}
	if err := s.nodes.Add(core.Node{
		Name: "third", Host: "203.0.113.88", Port: 443, Type: "vless", Role: "exit", UUID: "third-uuid", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	r3, err := s.deviceRoutes()
	if err != nil || len(r3.byID) != 3 {
		t.Fatalf("expected deviceRoutesCache invalidated to 3 routes after nodes.json write, got len=%d err=%v", len(r3.byID), err)
	}

	// Idempotent pair / resume / repeat acknowledge / repeat revoke must NOT bump PathEpoch.
	id, cookie, feedURL := claimTestPhone(t, s, "job-p19-main", directSource)
	u, err := url.Parse(feedURL)
	if err != nil {
		t.Fatal(err)
	}
	feedPath := u.Path

	epBeforePairDup := store.PathEpoch(s.devicePath())
	dupResp := deviceJSON(t, deviceHTTP(s, "/api/devices/pair", directSource, map[string]any{"job_id": "job-p19-main", "confirm": true}, nil), 200)
	if dupResp["device_id"] != id {
		t.Fatalf("duplicate job_id returned different device: got %v want %v", dupResp["device_id"], id)
	}
	if epAfter := store.PathEpoch(s.devicePath()); epAfter != epBeforePairDup {
		t.Fatalf("duplicate pair bumped device PathEpoch: before=%d after=%d", epBeforePairDup, epAfter)
	}
	// Duplicate job_id with a different route scope must fail 409 without mutation.
	deviceJSON(t, deviceHTTP(s, "/api/devices/pair", directSource, map[string]any{"job_id": "job-p19-main", "node": "other", "confirm": true}, nil), 409)

	// Resume must be strictly read-only (no PathEpoch bump).
	epBeforeResume := store.PathEpoch(s.devicePath())
	deviceJSON(t, deviceHTTP(s, "/s/device/resume", directSource, map[string]any{"device_id": id}, cookie), 200)
	if epAfter := store.PathEpoch(s.devicePath()); epAfter != epBeforeResume {
		t.Fatalf("device resume bumped PathEpoch: before=%d after=%d", epBeforeResume, epAfter)
	}

	// Fetch feed once to transition to subscription_fetched.
	feedRec := deviceHTTP(s, feedPath, selectedExit, nil, nil)
	if feedRec.Code != http.StatusOK {
		t.Fatalf("initial feed fetch failed: code=%d", feedRec.Code)
	}
	decodedFeed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(feedRec.Body.String()))
	if err != nil || !strings.Contains(string(decodedFeed), "vless://") {
		t.Fatalf("decoded feed missing vless://: err=%v body=%q", err, string(decodedFeed))
	}

	// Acknowledge sequence: first transition writes, repeat does NOT bump PathEpoch.
	for _, step := range []string{"import", "permission", "tunnel"} {
		payload := map[string]any{"device_id": id, "step": step, "confirm": true}
		deviceJSON(t, deviceHTTP(s, "/s/device/acknowledge", selectedExit, payload, cookie), 200)
		epBeforeRepeat := store.PathEpoch(s.devicePath())
		deviceJSON(t, deviceHTTP(s, "/s/device/acknowledge", selectedExit, payload, cookie), 200)
		if epAfter := store.PathEpoch(s.devicePath()); epAfter != epBeforeRepeat {
			t.Fatalf("repeat acknowledge(%s) bumped PathEpoch: before=%d after=%d", step, epBeforeRepeat, epAfter)
		}
	}

	// Challenge/prove: single-use challenge cannot be replayed.
	chResp := deviceJSON(t, deviceHTTP(s, "/s/device/challenge", directSource, map[string]any{"device_id": id, "confirm": true}, cookie), 200)
	ch := chResp["challenge"].(string)
	proveResp := deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, map[string]any{"device_id": id, "challenge": ch}, cookie), 200)
	if proveResp["phase"] != "egress_verified" {
		t.Fatalf("expected egress_verified, got %v", proveResp["phase"])
	}
	deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, map[string]any{"device_id": id, "challenge": ch}, cookie), 404)

	// Revoke once, then verify repeat revoke does NOT bump PathEpoch and all endpoints fail 404.
	deviceJSON(t, deviceHTTP(s, "/api/devices/revoke", directSource, map[string]any{"device_id": id, "confirm": true}, nil), 200)
	epBeforeRevokeDup := store.PathEpoch(s.devicePath())
	deviceJSON(t, deviceHTTP(s, "/api/devices/revoke", directSource, map[string]any{"device_id": id, "confirm": true}, nil), 200)
	if epAfter := store.PathEpoch(s.devicePath()); epAfter != epBeforeRevokeDup {
		t.Fatalf("repeat revoke bumped PathEpoch: before=%d after=%d", epBeforeRevokeDup, epAfter)
	}
	if rec := deviceHTTP(s, feedPath, selectedExit, nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("revoked feed must return 404, got %d", rec.Code)
	}
	deviceJSON(t, deviceHTTP(s, "/s/device/resume", selectedExit, map[string]any{"device_id": id}, cookie), 404)

	// Randomized state-machine fuzz: single-use grants and revocation isolation.
	for i := 0; i < 12; i++ {
		job := "job-p19-fuzz-" + deviceSecret(4)
		devID, grant := pairTestPhone(t, s, job)
		switch rng.Intn(3) {
		case 0: // Claim once, replay fails
			claimPayload := map[string]any{"device_id": devID, "grant": grant}
			deviceJSON(t, deviceHTTP(s, "/s/device/claim", directSource, claimPayload, nil), 200)
			deviceJSON(t, deviceHTTP(s, "/s/device/claim", directSource, claimPayload, nil), 404)
		case 1: // Expire before claim
			editDevice(t, s, devID, func(d *deviceRecord) { d.Expires = 1 })
			deviceJSON(t, deviceHTTP(s, "/s/device/claim", directSource, map[string]any{"device_id": devID, "grant": grant}, nil), 404)
		case 2: // Revoke before claim
			deviceJSON(t, deviceHTTP(s, "/api/devices/revoke", directSource, map[string]any{"device_id": devID, "confirm": true}, nil), 200)
			deviceJSON(t, deviceHTTP(s, "/s/device/claim", directSource, map[string]any{"device_id": devID, "grant": grant}, nil), 404)
		}
	}
}
