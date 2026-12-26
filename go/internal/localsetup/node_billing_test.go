package localsetup

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

func TestNodeBillingHelpersAndRoutes(t *testing.T) {
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/billing":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "hosts": map[string]any{}, "sub_token": "should-be-stripped"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/billing/rule":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "updated": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/billing/topup":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "balance": 10.5})
		case r.Method == http.MethodPost && r.URL.Path == "/api/billing/calibrate":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "calibrated": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/billing/resume":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "paused": false})
		case r.Method == http.MethodPost && r.URL.Path == "/api/node/attach-agent":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node": "jp-exit", "host": "203.0.113.50", "master_url": "https://panel.example",
				"command": "curl -fsSL https://panel.example/join/attach/aaaaaaaaaaaaaaaa | bash",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
		}
	}))
	defer panel.Close()

	srv, err := NewServer(ServerOptions{
		Port:           0,
		PanelTransport: panel.Client().Transport,
		OpenLocal:      func(string) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })

	// Forbidden key rejection.
	resp, raw := doReq(t, srv, http.MethodPost, "/api/agent/node-billing", map[string]any{"action": "status", "password": "secret"}, true, true)
	if resp.StatusCode != http.StatusBadRequest || !jsonContainsCode(raw, "INVALID_ARGS") {
		t.Fatalf("expected 400 INVALID_ARGS, got %d %s", resp.StatusCode, raw)
	}

	// Missing panel_auth opens pending vault request.
	resp, raw = doReq(t, srv, http.MethodPost, "/api/agent/node-billing", map[string]any{"action": "status"}, true, true)
	if resp.StatusCode != http.StatusOK || !jsonContainsCode(raw, "CREDENTIAL_PENDING") {
		t.Fatalf("expected CREDENTIAL_PENDING, got %d %s", resp.StatusCode, raw)
	}

	// Create panel_auth handle and exercise all proxied billing actions + reverse attach_agent.
	if _, err := srv.Vault.CreateHandle(vault.SlotPanelAuth, map[string]string{
		"dashboard_url": panel.URL + "/",
		"username":      "admin",
		"password":      "pw-fixture",
	}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"action": "status"}, `"ok":true`},
		{map[string]any{"action": "set", "host": "203.0.113.50", "rule": map[string]any{"mode": "package"}}, `"updated":true`},
		{map[string]any{"action": "topup", "host": "203.0.113.50", "amount": 5.5}, `"balance":10.5`},
		{map[string]any{"action": "calibrate", "host": "203.0.113.50", "target_total_gb": 100.0}, `"calibrated":true`},
		{map[string]any{"action": "resume", "host": "203.0.113.50", "paused": false}, `"paused":false`},
		{map[string]any{"action": "attach_agent", "mode": "reverse", "name": "jp-exit"}, `"code":"ATTACH_AGENT_ISSUED"`},
	}
	for _, tc := range cases {
		resp, raw = doReq(t, srv, http.MethodPost, "/api/agent/node-billing", tc.body, true, true)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), tc.want) {
			t.Fatalf("action %v: got %d %s (want %s)", tc.body["action"], resp.StatusCode, raw, tc.want)
		}
		if strings.Contains(string(raw), "should-be-stripped") {
			t.Fatalf("billing response leaked forbidden key: %s", raw)
		}
	}
	// Invalid args return 400 CLI_INVALID_ARGS.
	resp, raw = doReq(t, srv, http.MethodPost, "/api/agent/node-billing", map[string]any{"action": "topup", "host": "203.0.113.50", "amount": -1}, true, true)
	if resp.StatusCode != http.StatusBadRequest || !jsonContainsCode(raw, "CLI_INVALID_ARGS") {
		t.Fatalf("expected 400 CLI_INVALID_ARGS for negative topup, got %d %s", resp.StatusCode, raw)
	}
}

func jsonContainsCode(raw []byte, code string) bool {
	var m map[string]any
	return json.Unmarshal(raw, &m) == nil && m["code"] == code
}
