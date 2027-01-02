package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func TestPBT_P20_CaddyfileCRLFIPv6AtomicChownAndLockFreeBcrypt(t *testing.T) {
	origCost := bcryptCost
	origReload := reloadCaddyFn
	origChown := chownCaddyFileFn
	origGen := bcryptGenerateFn
	bcryptCost = bcrypt.MinCost
	reloadCaddyFn = func(context.Context, string) error { return nil }
	t.Cleanup(func() {
		bcryptCost = origCost
		reloadCaddyFn = origReload
		chownCaddyFileFn = origChown
		bcryptGenerateFn = origGen
	})

	// 1. CRLF and LF managed Caddyfiles both accept credential updates with '$' passwords.
	for _, tc := range []struct {
		name string
		crlf bool
	}{
		{"LF", false},
		{"CRLF", true},
	} {
		t.Run("Credentials_"+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			caddyPath := filepath.Join(dir, "Caddyfile")
			oldPass := "Init$Pass!1"
			newPass := "Next$1Pass#2"
			oldHash, err := bcrypt.GenerateFromPassword([]byte(oldPass), bcrypt.MinCost)
			if err != nil {
				t.Fatal(err)
			}
			cfg := render.RenderCanonicalCaddyfile("panel.example.com", string(oldHash), "job-p20", false)
			if tc.crlf {
				cfg = strings.ReplaceAll(cfg, "\n", "\r\n")
			}
			if err := os.WriteFile(caddyPath, []byte(cfg), 0o640); err != nil {
				t.Fatal(err)
			}
			var chownCalls int
			chownCaddyFileFn = func(tmpPath string) error {
				chownCalls++
				if tmpPath == caddyPath {
					t.Fatalf("chown must run on temp file before rename, got target %q", tmpPath)
				}
				return nil
			}
			user, err := updateCaddyCredentials(context.Background(), dir, caddyPath, oldPass, newPass, "walker")
			if err != nil {
				t.Fatalf("updateCaddyCredentials(%s) failed: %v", tc.name, err)
			}
			if user != "walker" || chownCalls != 1 {
				t.Fatalf("unexpected user=%q chownCalls=%d", user, chownCalls)
			}
			raw, _ := os.ReadFile(caddyPath)
			_, gotUser, gotHash, ok := inspectCaddyCredentials(string(raw))
			if !ok || gotUser != "walker" {
				t.Fatalf("bad updated caddyfile (%s): ok=%v user=%q", tc.name, ok, gotUser)
			}
			if err := bcrypt.CompareHashAndPassword([]byte(gotHash), []byte(newPass)); err != nil {
				t.Fatalf("password mismatch (%s): %v", tc.name, err)
			}
		})
	}

	// 2. Atomic chown-before-rename applies on BOTH forward write and rollback write.
	t.Run("ChownBeforeRenameOnApplyAndRollback", func(t *testing.T) {
		dir := t.TempDir()
		caddyPath := filepath.Join(dir, "Caddyfile")
		oldHash, _ := bcrypt.GenerateFromPassword([]byte("OldPass!123"), bcrypt.MinCost)
		initial := render.RenderCanonicalCaddyfile("old.example.com", string(oldHash), "job-rb", false)
		if err := os.WriteFile(caddyPath, []byte(initial), 0o640); err != nil {
			t.Fatal(err)
		}
		var seenLive []string
		chownCaddyFileFn = func(tmpPath string) error {
			if tmpPath == caddyPath {
				t.Fatal("chown must happen strictly before rename")
			}
			live, err := os.ReadFile(caddyPath)
			if err != nil {
				return err
			}
			if strings.Contains(string(live), "old.example.com") {
				seenLive = append(seenLive, "old")
			} else if strings.Contains(string(live), "new.example.com") {
				seenLive = append(seenLive, "new")
			}
			return nil
		}
		reloadCaddyFn = func(context.Context, string) error { return errors.New("reload boom") }
		defer func() { reloadCaddyFn = func(context.Context, string) error { return nil } }()

		desired := rewriteCaddyDomain(initial, "new.example.com", false)
		if err := validateAndReloadCaddy(context.Background(), dir, caddyPath, []byte(desired)); err == nil {
			t.Fatal("expected reload error")
		}
		if len(seenLive) != 2 || seenLive[0] != "old" || seenLive[1] != "new" {
			t.Fatalf("expected chown before apply (live=old) and before rollback (live=new), got %v", seenLive)
		}
		after, _ := os.ReadFile(caddyPath)
		if string(after) != initial {
			t.Fatal("expected rollback to restore original caddyfile")
		}
	})

	// 3. updateCaddyCredentials must NOT hold caddyPath file lock during bcrypt hashing.
	t.Run("LockFreeBcryptHashing", func(t *testing.T) {
		dir := t.TempDir()
		caddyPath := filepath.Join(dir, "Caddyfile")
		oldPass := "OldPass!LockFree"
		oldHash, _ := bcrypt.GenerateFromPassword([]byte(oldPass), bcrypt.MinCost)
		if err := os.WriteFile(caddyPath, []byte(render.RenderCanonicalCaddyfile("panel.example.com", string(oldHash), "job-lf", false)), 0o640); err != nil {
			t.Fatal(err)
		}
		chownCaddyFileFn = func(string) error { return nil }
		entered := make(chan struct{})
		release := make(chan struct{})
		bcryptGenerateFn = func(pw []byte, cost int) ([]byte, error) {
			close(entered)
			<-release
			return bcrypt.GenerateFromPassword(pw, cost)
		}
		defer func() {
			bcryptGenerateFn = func(pw []byte, cost int) ([]byte, error) {
				return bcrypt.GenerateFromPassword(pw, cost)
			}
		}()

		done := make(chan error, 1)
		go func() {
			_, err := updateCaddyCredentials(context.Background(), dir, caddyPath, oldPass, "NewPass!LockFree", "admin")
			done <- err
		}()
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for bcrypt hook")
		}
		// While bcrypt is blocked, acquiring WithFileLock(caddyPath) must succeed immediately.
		lockErr := make(chan error, 1)
		go func() {
			lockErr <- store.WithFileLock(caddyPath, func(string) error { return nil })
		}()
		select {
		case err := <-lockErr:
			if err != nil {
				t.Fatalf("concurrent WithFileLock failed during bcrypt: %v", err)
			}
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("WithFileLock blocked by bcrypt hashing inside updateCaddyCredentials")
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("updateCaddyCredentials failed: %v", err)
		}
	})

	// 4. IPv4 / bare IPv6 / bracketed IPv6 / domain round-trip + @pubjson parity.
	t.Run("IPv6AndDomainRoundTripAndPubjsonParity", func(t *testing.T) {
		dir := t.TempDir()
		caddyPath := filepath.Join(dir, "Caddyfile")
		t.Setenv("LADDER_CADDYFILE", caddyPath)
		chownCaddyFileFn = func(string) error { return nil }
		reloadCaddyFn = func(context.Context, string) error { return nil }

		oldHash, _ := bcrypt.GenerateFromPassword([]byte("Pass!123456"), bcrypt.MinCost)
		initial := render.RenderCanonicalCaddyfile("panel.example.com", string(oldHash), "job-v6", false)
		if !strings.Contains(initial, "@pubjson path /status.json /servers.json /usage.json /quota.json /traffic_stats.json") {
			t.Fatalf("RenderCanonicalCaddyfile @pubjson missing /traffic_stats.json:\n%s", initial)
		}
		exampleBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "Caddyfile.example"))
		if err != nil {
			t.Fatalf("read deploy/Caddyfile.example: %v", err)
		}
		if !strings.Contains(string(exampleBytes), "@pubjson path /status.json /servers.json /usage.json /quota.json /traffic_stats.json") {
			t.Fatalf("deploy/Caddyfile.example @pubjson missing /traffic_stats.json:\n%s", string(exampleBytes))
		}
		if err := os.WriteFile(caddyPath, []byte(initial), 0o640); err != nil {
			t.Fatal(err)
		}
		srv := NewServer(dir)
		if _, err := srv.settings.SetSubToken("deadbeefdeadbeefdeadbeefdeadbeef"); err != nil {
			t.Fatal(err)
		}

		cases := []struct {
			input      string
			wantDomain string
			wantSite   string
			wantTLS    bool
		}{
			{"2001:db8::1", "2001:db8::1", "https://[2001:db8::1]:8443 {", true},
			{"[2001:db8::2]:8443", "2001:db8::2", "https://[2001:db8::2]:8443 {", true},
			{"v.example.org:8443", "v.example.org", "https://v.example.org:8443 {", false},
			{"198.51.100.42", "198.51.100.42", "https://198.51.100.42:8443 {", true},
		}
		for _, tc := range cases {
			body, _ := json.Marshal(map[string]any{"domain": tc.input})
			req := httptest.NewRequest(http.MethodPost, "/api/domain/change", bytes.NewReader(body))
			req.Host = "127.0.0.1:8099"
			req.Header.Set("Origin", "http://127.0.0.1:8099")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("domain change %q failed: %d %s", tc.input, rec.Code, rec.Body.String())
			}
			raw, _ := os.ReadFile(caddyPath)
			cfg := string(raw)
			if !strings.Contains(cfg, tc.wantSite) {
				t.Fatalf("input %q: expected site %q in Caddyfile:\n%s", tc.input, tc.wantSite, cfg)
			}
			if tc.wantTLS != strings.Contains(cfg, "tls internal") {
				t.Fatalf("input %q: wantTLS=%v mismatch in Caddyfile:\n%s", tc.input, tc.wantTLS, cfg)
			}
			_, _, subURL := srv.buildSubURL("127.0.0.1:8443")
			if tc.wantDomain == "2001:db8::1" && !strings.HasPrefix(subURL, "https://[2001:db8::1]:8443/s/") {
				t.Fatalf("IPv6 buildSubURL not bracketed: %q", subURL)
			}
			if tc.wantDomain == "2001:db8::2" && !strings.HasPrefix(subURL, "https://[2001:db8::2]:8443/s/") {
				t.Fatalf("IPv6 buildSubURL not bracketed: %q", subURL)
			}
		}

		// /api/restore must reject duplicate case-variant names and length-2 relay cycles.
		for _, bad := range []map[string]any{
			{
				"nodes": []map[string]any{
					{"name": "HK-1", "host": "198.51.100.1", "port": 443, "role": "exit", "type": "vless"},
					{"name": "hk-1", "host": "198.51.100.2", "port": 443, "role": "exit", "type": "vless"},
				},
			},
			{
				"nodes": []map[string]any{
					{"name": "r1", "host": "198.51.100.10", "port": 443, "role": "relay", "type": "vless", "landing": map[string]any{"name": "r2", "host": "198.51.100.20", "port": 443}},
					{"name": "r2", "host": "198.51.100.20", "port": 443, "role": "relay", "type": "vless", "landing": map[string]any{"name": "r1", "host": "198.51.100.10", "port": 443}},
				},
			},
		} {
			b, _ := json.Marshal(bad)
			req := httptest.NewRequest(http.MethodPost, "/api/restore", bytes.NewReader(b))
			req.Host = "127.0.0.1:8099"
			req.Header.Set("Origin", "http://127.0.0.1:8099")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected /api/restore 400 for invalid node set, got %d %s", rec.Code, rec.Body.String())
			}
		}
		if nodes, err := srv.nodes.List(); err != nil || len(nodes) != 0 {
			t.Fatalf("invalid /api/restore must not mutate nodes.json: len=%d err=%v", len(nodes), err)
		}
		if err := srv.nodes.Add(core.Node{Name: "clean", Host: "198.51.100.5", Port: 443, Role: "exit", Type: "vless", Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if h, isIP, ok := parseDomainOrIP("Https://V.Example.Org:8443/path"); !ok || isIP || h != "v.example.org" {
			t.Fatalf("mixed-case scheme parseDomainOrIP failed: h=%q isIP=%v ok=%v", h, isIP, ok)
		}
		unsetDir := t.TempDir()
		unsetSrv := NewServer(unsetDir)
		if _, err := unsetSrv.settings.SetSubToken("deadbeefdeadbeefdeadbeefdeadbeef"); err != nil {
			t.Fatal(err)
		}
		if dom, _, subURL := unsetSrv.buildSubURL("localhost:8099"); dom != "localhost" || subURL != "https://localhost/s/deadbeefdeadbeefdeadbeefdeadbeef" {
			t.Fatalf("unset domain buildSubURL(localhost:8099) mismatch: dom=%q subURL=%q", dom, subURL)
		}
	})
}
