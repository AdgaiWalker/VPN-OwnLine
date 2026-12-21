package localsetup

import (
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

var bridgeDeviceID = regexp.MustCompile("^[0-9a-f]{32}$")

// The private invitation stays in the authenticated browser. Only a public
// record ID and bounded observations cross from the panel to the local agent.
func (s *Server) handleDeviceBridge(w http.ResponseWriter, r *http.Request, body map[string]any) {
	fail := func(status int, code string) { s.writeJSON(w, status, map[string]any{"ok": false, "code": code}) }
	job, _ := body["job_id"].(string)
	handle, _ := body["panel_handle"].(string)
	target, _ := body["expected_panel_digest"].(string)
	id, _ := body["device_id"].(string)
	if _, ok := bindingOf(body); !ok || !onlyKeys(body, "job_id", "plan_digest", "expected_panel_digest", "panel_handle", "device_id", "approval_id") {
		fail(400, "INVALID_JOB")
		return
	}
	auth, err := s.Vault.Borrow(handle, vault.SlotPanelAuth)
	if err != nil {
		fail(403, "PANEL_AUTH_REQUIRED")
		return
	}
	origin, err := sshkit.PanelOrigin(auth["dashboard_url"])
	if err != nil {
		fail(400, "INVALID_PANEL_ORIGIN")
		return
	}
	if shaDigest(origin) != target {
		fail(409, "PANEL_TARGET_CHANGED")
		return
	}
	pair := r.URL.Path == "/api/agent/devices/pair"
	method, path := http.MethodGet, "/api/devices/status?id="+url.QueryEscape(id)
	var payload any
	if pair {
		if !s.requireApproval(w, body, "pair", auth["dashboard_url"], "", "") {
			return
		}
		method, path = http.MethodPost, "/api/devices/pair"
		payload = map[string]any{"job_id": job, "confirm": true}
	} else if !bridgeDeviceID.MatchString(id) {
		fail(400, "INVALID_DEVICE")
		return
	}
	v, status, err := s.panelJSON(r.Context(), auth, method, path, payload)
	if status == 401 || status == 403 {
		fail(403, "PANEL_AUTH_REQUIRED")
		return
	}
	if status == 404 || status == 405 {
		fail(409, "DEVICE_API_UNAVAILABLE")
		return
	}
	if err != nil || status < 200 || status >= 300 || v["ok"] != true {
		fail(502, "DEVICE_REQUEST_FAILED")
		return
	}
	got, _ := v["device_id"].(string)
	if !bridgeDeviceID.MatchString(got) || (!pair && id != got) || v["job_id"] != job {
		fail(409, "DEVICE_MISMATCH")
		return
	}
	phase, _ := v["phase"].(string)
	switch phase {
	case "pairing_created", "paired", "subscription_fetched", "challenge_pending", "egress_verified", "expired", "revoked":
	default:
		fail(502, "DEVICE_STATE_UNKNOWN")
		return
	}
	verifiedAt, _ := v["verified_at"].(float64)
	expiresAt, _ := v["expires_at"].(float64)
	observed := v["subscription_fetched"] == true
	verified := phase == "egress_verified" && observed && v["egress_verified"] == true && verifiedAt > float64(time.Now().Unix()-300) && verifiedAt <= float64(time.Now().Unix()+5)
	if phase == "egress_verified" && !verified {
		fail(409, "DEVICE_EVIDENCE_MISSING")
		return
	}
	if pair && s.openLocal != nil {
		s.openLocal(origin + "/#device=" + got)
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "job_id": job, "device_id": got, "phase": phase,
		"client_confirmed": v["client_confirmed"] == true, "route_available": v["route_available"] == true, "subscription_fetched": observed, "egress_verified": verified, "verified_at": verifiedAt, "expires_at": expiresAt})
}
