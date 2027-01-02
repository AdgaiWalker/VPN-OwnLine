package localsetup_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

// Check the first-login gate against the real HTTP handler. Caddy's HTTPS and
// Basic Auth are represented by httptest, no public host or daemon is touched.
func TestFirstBootDeliveryThroughPasswordGate(t *testing.T) {
	dir := t.TempDir()
	const token = "1234567890abcdef1234567890abcdef"
	if _, err := core.NewSettingsStore(dir).SetSubToken(token); err != nil {
		t.Fatal(err)
	}
	if err := core.NewNodeManager(dir).Add(core.Node{Name: "fixture", Host: "192.0.2.4", Port: 443, Enabled: true, Role: "exit", Type: "vless", UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "fixture", ShortID: "abcd1234", SNI: "example.invalid"}); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, ".initial-password-required")
	if err := os.WriteFile(marker, []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := render.RenderCanonicalCaddyfile("example.invalid", "fixture", "sample", false)
	for _, route := range []string{"handle /s/* {", "handle /api/password/* {", "handle /change-password {", "uri /password-gate"} {
		if !strings.Contains(cfg, route) {
			t.Fatal("required delivery route missing")
		}
	}
	handler := httpapi.NewServer(dir)
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/s/") {
			if u, p, ok := r.BasicAuth(); !ok || u != "admin" || p != "fixture" {
				w.WriteHeader(401)
				return
			}
		}
		if r.URL.Path == "/change-password" || r.URL.Path == "/" {
			io.WriteString(w, "<!doctype html><html></html>")
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer panel.Close()
	client, err := sshkit.NewPanelClient(map[string]string{"dashboard_url": panel.URL, "username": "admin", "password": "fixture"}, panel.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	ev := client.Verify(t.Context(), token)
	if !ev.Verified() || !ev.RequiresChange {
		t.Fatalf("first boot not verifiable: %+v", ev)
	}
	if ev := client.Verify(t.Context(), ""); ev.Verified() || !ev.RequiresChange {
		t.Fatal("password gate bypass")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	ev = client.Verify(t.Context(), "")
	if !ev.Verified() || ev.RequiresChange || len(ev.Nodes) != 1 || !ev.Nodes[0].Enabled {
		t.Fatalf("existing panel not verifiable: %+v", ev)
	}
}
