package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const (
	directSource   = "192.0.2.41"
	selectedExit   = "198.51.100.9"
	deviceTestHost = "panel.example.invalid:8443"
)

func deviceServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(t.TempDir())
	if _, err := s.settings.SetSubToken("mock-global-subscription"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.settings.SetDomain("panel.example.invalid"); err != nil {
		t.Fatal(err)
	}
	if err := s.nodes.AddBatch([]core.Node{
		{Name: "other", Host: "203.0.113.54", Port: 443, Type: "vless", Role: "exit", UUID: "other-test-uuid", Enabled: true},
		{Name: "primary", Host: selectedExit, Port: 443, Type: "vless", Role: "exit", UUID: "primary-test-uuid", Local: true, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func deviceHTTP(s *Server, path, source string, body map[string]any, cookie *http.Cookie) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	method := "POST"
	if body == nil {
		method = "GET"
	}
	r := httptest.NewRequest(method, "https://"+deviceTestHost+path, bytes.NewReader(b))
	r.RemoteAddr = "127.0.0.1:9345"
	r.Header.Set("Origin", "https://"+deviceTestHost)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-For", source)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	return rec
}

func deviceJSON(t *testing.T, rec *httptest.ResponseRecorder, want int) map[string]any {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status %d want %d", rec.Code, want)
	}
	var data map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatal("invalid JSON")
	}
	return data
}

func pairTestPhone(t *testing.T, s *Server, job string) (string, string) {
	t.Helper()
	res := deviceJSON(t, deviceHTTP(s, "/api/devices/pair", directSource, map[string]any{"job_id": job, "confirm": true}, nil), 200)
	id := res["device_id"].(string)
	if !deviceIDPattern.MatchString(id) || res["phase"] != "pairing_created" || res["egress_verified"] != false {
		t.Fatal("unexpected pair status")
	}
	// Simulate decoding the QR in an isolated camera. Seed an equivalent grant
	// without exposing any raw grant through the admin API or the logs.
	grant := deviceSecret(32)
	editDevice(t, s, id, func(d *deviceRecord) { d.PairDigest = deviceDigest(grant) })
	return id, grant
}

func editDevice(t *testing.T, s *Server, id string, edit func(*deviceRecord)) {
	t.Helper()
	_, err := store.UpdateJSON(s.devicePath(), deviceRecords{}, func(db deviceRecords) (deviceRecords, error) {
		d := db[id]
		edit(&d)
		db[id] = d
		return db, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func claimTestPhone(t *testing.T, s *Server, job, source string) (string, *http.Cookie, string) {
	t.Helper()
	id, grant := pairTestPhone(t, s, job)
	payload := map[string]any{"device_id": id, "grant": grant}
	rec := deviceHTTP(s, "/s/device/claim", source, payload, nil)
	data := deviceJSON(t, rec, 200)
	if data["phase"] != "paired" || data["egress_verified"] != false {
		t.Fatal("claimed pairing should not be verified")
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/" {
		t.Fatal("device cookie policy")
	}
	deviceJSON(t, deviceHTTP(s, "/s/device/claim", source, payload, nil), 404)
	encoded, _, _ := strings.Cut(strings.TrimPrefix(data["import_url"].(string), "shadowrocket://add/sub://"), "?")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal("invalid handoff URL")
	}
	u, err := url.Parse(string(raw))
	if err != nil || u.Scheme != "https" || u.Host != "panel.example.invalid" || !strings.HasPrefix(u.Path, "/s/device/feed/"+id+"/") {
		t.Fatal("unexpected origin or path")
	}
	for _, p := range []string{"/api/devices/status?id=" + id, "/devices/status?id=" + id, "/api/devices", "/devices"} {
		w := deviceHTTP(s, p, source, nil, nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), "import_url") || strings.Contains(w.Body.String(), "Digest") {
			t.Fatal("unsafe admin result")
		}
		for _, value := range []string{grant, cookies[0].Value, source, selectedExit, "mock-global-subscription", "primary-test-uuid", u.Path} {
			if strings.Contains(w.Body.String(), value) {
				t.Fatal("admin view contained sensitive material")
			}
		}
	}
	onDisk, err := os.ReadFile(s.devicePath())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{grant, cookies[0].Value, source, selectedExit, "mock-global-subscription", u.Path[strings.LastIndex(u.Path, "/")+1:]} {
		if bytes.Contains(onDisk, []byte(value)) {
			t.Fatal("device store contained raw authorization or address")
		}
	}
	if info, err := os.Stat(s.devicePath()); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("device state permissions")
	}
	return id, cookies[0], u.Path
}

func TestDevicePairingContractAndIdempotence(t *testing.T) {
	s := deviceServer(t)
	deviceJSON(t, deviceHTTP(s, "/devices/pair", directSource, map[string]any{}, nil), 409)
	deviceJSON(t, deviceHTTP(s, "/devices/pair", directSource, map[string]any{"confirm": true, "node": "missing"}, nil), 409)
	deviceJSON(t, deviceHTTP(s, "/api/devices/pair", directSource, map[string]any{"confirm": true, "job_id": "not/a/job"}, nil), 400)
	req := map[string]any{"confirm": true, "job_id": "job_1"}
	data := deviceJSON(t, deviceHTTP(s, "/devices/pair", directSource, req, nil), 200)
	id := data["device_id"].(string)
	if got := deviceJSON(t, deviceHTTP(s, "/api/devices/pair", directSource, req, nil), 200); got["device_id"] != id {
		t.Fatal("same job made a duplicate")
	}
	req["node"] = "other"
	deviceJSON(t, deviceHTTP(s, "/devices/pair", directSource, req, nil), 409)
	code := deviceJSON(t, deviceHTTP(s, "/api/devices/code", directSource, map[string]any{"device_id": id}, nil), 200)
	if !strings.HasPrefix(code["image"].(string), "data:image/png;base64,iVBOR") {
		t.Fatal("missing QR PNG")
	}
	page := deviceHTTP(s, "/s/device/join", directSource, nil, nil)
	if page.Code != 200 || !strings.Contains(page.Header().Get("Content-Security-Policy"), "script-src 'nonce-") || strings.Contains(page.Body.String(), "__NONCE__") || !strings.Contains(page.Body.String(), "history.replaceState") || page.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("unprotected handoff")
	}
	id2, grant := pairTestPhone(t, s, "job_2")
	editDevice(t, s, id2, func(d *deviceRecord) { d.Expires = time.Now().Unix() - 1 })
	deviceJSON(t, deviceHTTP(s, "/s/device/claim", directSource, map[string]any{"device_id": id2, "grant": grant}, nil), 404)
	if stale := deviceJSON(t, deviceHTTP(s, "/devices/status?id="+id2, directSource, nil, nil), 200); stale["phase"] != "expired" {
		t.Fatal("expired grant reported active")
	}
}

func TestDeviceCodeDoesNotPersistGrantWithoutPublicOrigin(t *testing.T) {
	s := deviceServer(t)
	paired := deviceJSON(t, deviceHTTP(s, "/api/devices/pair", directSource, map[string]any{
		"job_id": "job_missing_origin", "confirm": true,
	}, nil), http.StatusOK)
	id := paired["device_id"].(string)
	if _, err := s.settings.SetDomain(""); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]any{"device_id": id})
	r := httptest.NewRequest(http.MethodPost, "https://127.0.0.1/api/devices/code", bytes.NewReader(body))
	r.Host = "127.0.0.1"
	r.RemoteAddr = directSource + ":443"
	r.Header.Set("Origin", "https://127.0.0.1")
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	if rec.Code != http.StatusConflict {
		t.Fatalf("missing public origin status %d, want %d", rec.Code, http.StatusConflict)
	}
	var records deviceRecords
	data, err := os.ReadFile(s.devicePath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &records); err != nil {
		t.Fatal(err)
	}
	if records[id].PairDigest != "" {
		t.Fatal("failed QR request persisted a pairing grant")
	}
}

func confirmMobile(t *testing.T, s *Server, id string, cookie *http.Cookie) {
	t.Helper()
	body := map[string]any{"device_id": id, "confirm": true}
	body["step"] = "tunnel"
	deviceJSON(t, deviceHTTP(s, "/s/device/acknowledge", directSource, body, cookie), 404)
	for _, step := range []string{"import", "permission", "tunnel"} {
		body["step"] = step
		data := deviceJSON(t, deviceHTTP(s, "/s/device/acknowledge", directSource, body, cookie), 200)
		if data[step+"_confirmed_at"] == nil || data["egress_verified"] != false || data["client_confirmed"] != (step == "tunnel") {
			t.Fatal("unverified client step reported incorrectly")
		}
	}
}

func TestDeviceEvidenceAndRevocation(t *testing.T) {
	s := deviceServer(t)
	id, cookie, feed := claimTestPhone(t, s, "job_1", directSource)
	_, otherCookie, otherFeed := claimTestPhone(t, s, "job_2", directSource)
	req := map[string]any{"device_id": id, "confirm": true}
	deviceJSON(t, deviceHTTP(s, "/s/device/challenge", directSource, req, cookie), 404)
	if w := deviceHTTP(s, feed, directSource, nil, nil); w.Code != 200 {
		t.Fatal("expected device subscription")
	} else {
		content, err := base64.StdEncoding.DecodeString(w.Body.String())
		if err != nil || !bytes.Contains(content, []byte("primary-test-uuid")) || bytes.Contains(content, []byte("other-test-uuid")) {
			t.Fatal("incorrect subscription scope")
		}
	}
	s = NewServer(s.dataDir)
	confirmMobile(t, s, id, cookie)
	createChallenge := func() map[string]any {
		data := deviceJSON(t, deviceHTTP(s, "/s/device/challenge", directSource, req, cookie), 200)
		if data["phase"] != "challenge_pending" || data["client_confirmed"] != true || data["egress_verified"] != false {
			t.Fatal("challenge incorrectly treated as verification")
		}
		return map[string]any{"device_id": id, "challenge": data["challenge"], "ip": selectedExit}
	}
	proof := createChallenge()
	deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, proof, otherCookie), 404)
	deviceJSON(t, deviceHTTP(s, "/s/device/prove", directSource, proof, cookie), 409)
	deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, proof, cookie), 404)
	proof = createChallenge()
	editDevice(t, s, id, func(d *deviceRecord) { d.ChallengeExpiry = time.Now().Unix() - 1 })
	deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, proof, cookie), 404)
	proof = createChallenge()
	proved := deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, proof, cookie), 200)
	if proved["phase"] != "egress_verified" || proved["egress_verified"] != true || proved["evidence"] != "paired_browser_exit_match" || proved["job_id"] != "job_1" {
		t.Fatal("missing verification evidence")
	}
	deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, proof, cookie), 404)
	editDevice(t, s, id, func(d *deviceRecord) { d.Verified -= int64(evidenceLifetime.Seconds()) + 1 })
	if got := deviceJSON(t, deviceHTTP(s, "/api/devices/status?id="+id, directSource, nil, nil), 200); got["egress_verified"] != false || got["verified_at"] != nil {
		t.Fatal("stale proof remains positive")
	}
	deviceJSON(t, deviceHTTP(s, "/devices/revoke", directSource, map[string]any{"device_id": id}, nil), 409)
	deviceJSON(t, deviceHTTP(s, "/api/devices/revoke", directSource, req, nil), 200)
	deviceJSON(t, deviceHTTP(s, feed, directSource, nil, nil), 404)
	deviceJSON(t, deviceHTTP(s, "/s/device/resume", directSource, req, cookie), 404)
	if w := deviceHTTP(s, otherFeed, directSource, nil, nil); w.Code != 200 {
		t.Fatal("revocation affected another device")
	}
	if w := deviceHTTP(s, "/s/mock-global-subscription/shadowrocket", directSource, nil, nil); w.Code != 200 {
		t.Fatal("device revocation affected existing subscription")
	}
	if _, err := s.settings.SetSubToken("other-global-generation"); err != nil {
		t.Fatal(err)
	}
	deviceJSON(t, deviceHTTP(s, otherFeed, directSource, nil, nil), 404)
}

func TestDeviceProofNoSourceChangeAndProxySpoofing(t *testing.T) {
	s := deviceServer(t)
	id, cookie, feed := claimTestPhone(t, s, "job_static", selectedExit)
	if w := deviceHTTP(s, feed, selectedExit, nil, nil); w.Code != 200 {
		t.Fatal("unexpected feed status")
	}
	req := map[string]any{"device_id": id, "confirm": true}
	confirmMobile(t, s, id, cookie)
	data := deviceJSON(t, deviceHTTP(s, "/s/device/challenge", selectedExit, req, cookie), 200)
	req["challenge"] = data["challenge"]
	deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, req, cookie), 409)
	r := httptest.NewRequest("POST", "https://"+deviceTestHost+"/s/device/prove", nil)
	r.RemoteAddr = directSource + ":8443"
	r.Header.Set("X-Forwarded-For", selectedExit)
	if browserOrigin(r) != directSource {
		t.Fatal("trusted spoofed forwarding header")
	}
	r.RemoteAddr = "127.0.0.1:443"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-For", selectedExit+", "+directSource)
	if browserOrigin(r) != "" {
		t.Fatal("ambiguous proxy address used as proof")
	}
	r.Header.Set("Origin", "https://other.invalid")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Fatal("foreign origin accepted")
	}
}

func TestDeviceChallengeWithoutManualCheckboxes(t *testing.T) {
	s := deviceServer(t)
	id, cookie, feed := claimTestPhone(t, s, "job_direct_probe", directSource)
	req := map[string]any{"device_id": id, "confirm": true}
	// Still blocked before the subscription feed is fetched.
	deviceJSON(t, deviceHTTP(s, "/s/device/challenge", directSource, req, cookie), 404)
	if w := deviceHTTP(s, feed, directSource, nil, nil); w.Code != 200 {
		t.Fatal("expected device subscription")
	}
	ch := deviceJSON(t, deviceHTTP(s, "/s/device/challenge", directSource, req, cookie), 200)
	if ch["phase"] != "challenge_pending" || ch["client_confirmed"] != false || ch["egress_verified"] != false {
		t.Fatal("challenge should not fabricate manual confirmations or egress proof")
	}
	proved := deviceJSON(t, deviceHTTP(s, "/s/device/prove", selectedExit, map[string]any{
		"device_id": id, "challenge": ch["challenge"],
	}, cookie), 200)
	if proved["phase"] != "egress_verified" || proved["egress_verified"] != true || proved["client_confirmed"] != false {
		t.Fatal("direct exit proof failed without manual checkboxes")
	}
}

func TestDeviceConcurrentClaimAndInvalidStore(t *testing.T) {
	s := deviceServer(t)
	id, grant := pairTestPhone(t, s, "job_concurrent")
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			w := deviceHTTP(s, "/s/device/claim", directSource, map[string]any{"device_id": id, "grant": grant}, nil)
			if w.Code == 200 {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("grant had %d winners", wins.Load())
	}
	if err := os.WriteFile(s.devicePath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	deviceJSON(t, deviceHTTP(s, "/api/devices/pair", directSource, map[string]any{"confirm": true}, nil), 503)
	if b, _ := os.ReadFile(s.devicePath()); string(b) != "{" {
		t.Fatal("invalid device store overwritten")
	}
}
