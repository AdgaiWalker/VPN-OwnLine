package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"golang.org/x/crypto/bcrypt"
)

// Invariant I7: remote apply script must back up AND roll back BOTH config.json and
// .evergreen-provenance.json on restart failure, and guard with /run/ownline-service.lock.
func TestInvariantI7RemoteApplyScriptRollsBackProvenanceAndUsesLock(t *testing.T) {
	script := buildRemoteApplyScript([]byte(`{"inbounds":[]}`), []byte(`{"signature":"abc"}`))
	for _, mustHave := range []string{
		"flock -x -w 15 9",
		"/run/ownline-service.lock",
		"prev_prov=",
		"rollback_all()",
		`cp -p "$prev_prov" "$prov"`,
		`chmod 600 "$prov"`,
	} {
		if !strings.Contains(script, mustHave) {
			t.Fatalf("remote apply script missing required I7 guard %q", mustHave)
		}
	}
}

// Invariant I8: remote SSH credentials cached in Server must expire after TTL and be bounded.
func TestInvariantI8RemoteSSHCredTTLAndCapacity(t *testing.T) {
	s := NewServer(t.TempDir())
	s.rememberRemoteSSHCred("198.51.100.1", sshkit.Target{Host: "198.51.100.1"}, sshkit.Credentials{Password: "pw1"})
	if _, ok := s.remoteSSHCredFor("198.51.100.1"); !ok {
		t.Fatal("expected freshly stored remote SSH cred to be present")
	}
	// Force expiry and verify purge on lookup.
	s.remoteSSHMu.Lock()
	c := s.remoteSSH["198.51.100.1"]
	c.expiresAt = time.Now().Add(-time.Second)
	s.remoteSSH["198.51.100.1"] = c
	s.remoteSSHMu.Unlock()

	if _, ok := s.remoteSSHCredFor("198.51.100.1"); ok {
		t.Fatal("expired remote SSH cred must not be returned")
	}

	// Capacity bound check.
	for i := 0; i < maxRemoteSSHCreds+10; i++ {
		h := fmt.Sprintf("198.51.100.%d", i+1)
		s.rememberRemoteSSHCred(h, sshkit.Target{Host: h}, sshkit.Credentials{Password: "pw"})
	}
	s.remoteSSHMu.Lock()
	n := len(s.remoteSSH)
	s.remoteSSHMu.Unlock()
	if n > maxRemoteSSHCreds {
		t.Fatalf("remoteSSH map exceeded cap %d: got %d", maxRemoteSSHCreds, n)
	}
}

// Property F7 + Invariant I9: passwords containing '$', '$1', quotes, and backslashes
// must survive bcrypt + Caddyfile regex replacement intact across all basic_auth blocks.
func TestPBT_F7_CaddyPasswordSpecialCharsAndLock(t *testing.T) {
	origCost := bcryptCost
	origReload := reloadCaddyFn
	bcryptCost = bcrypt.MinCost
	reloadCaddyFn = func(context.Context, string) error { return nil }
	t.Cleanup(func() {
		bcryptCost = origCost
		reloadCaddyFn = origReload
	})

	dir := t.TempDir()
	caddyPath := filepath.Join(dir, "Caddyfile")
	initHash, err := bcrypt.GenerateFromPassword([]byte("InitPass#1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caddyPath, []byte(render.RenderCanonicalCaddyfile("panel.example.invalid", string(initHash), "job1", false)), 0o640); err != nil {
		t.Fatal(err)
	}

	curPass := "InitPass#1"
	for _, nextPass := range []string{`p$1a$2b$c`, `x'y"z\w$0`, `$$$dollar$$$`, `Final#Pass99`} {
		if _, err := updateCaddyCredentials(context.Background(), dir, caddyPath, curPass, nextPass, "admin"); err != nil {
			t.Fatalf("updateCaddyCredentials(%q -> %q) failed: %v", curPass, nextPass, err)
		}
		raw, err := os.ReadFile(caddyPath)
		if err != nil {
			t.Fatal(err)
		}
		_, user, hash, ok := inspectCaddyCredentials(string(raw))
		if !ok || user != "admin" {
			t.Fatalf("corrupted caddyfile after password %q", nextPass)
		}
		if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(nextPass)); err != nil {
			t.Fatalf("bcrypt mismatch after regex replace for %q: %v", nextPass, err)
		}
		curPass = nextPass
	}
}

func TestReadTailMatchingLogsChronologicalAndFiltered(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.log")
	var sb strings.Builder
	for i := 0; i < 500; i++ {
		lvl := "INFO"
		if i%10 == 0 {
			lvl = "ERROR"
		}
		fmt.Fprintf(&sb, "{\"seq\":%d,\"level\":\"%s\",\"src\":\"CORE\",\"msg\":\"event-%d\"}\n", i, lvl, i)
	}
	if err := os.WriteFile(logPath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	logs, err := readTailMatchingLogs(logPath, 5, "ERROR", "ALL")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 5 {
		t.Fatalf("expected 5 error logs, got %d", len(logs))
	}
	wantSeqs := []float64{450, 460, 470, 480, 490}
	for i, want := range wantSeqs {
		if got, _ := logs[i]["seq"].(float64); got != want {
			t.Fatalf("index %d: got seq=%v want %v", i, got, want)
		}
	}
}

func BenchmarkGetLogs5MB(b *testing.B) {
	dir := b.TempDir()
	s := NewServer(dir)
	var sb strings.Builder
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(&sb, "{\"seq\":%d,\"level\":\"INFO\",\"src\":\"SYSTEM\",\"msg\":\"benchmark-log-payload-line-%06d\"}\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.log"), []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/api/logs?limit=100", nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status %d", w.Code)
		}
		var out struct {
			Logs []any `json:"logs"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Logs) != 100 {
			b.Fatalf("unexpected logs len=%d err=%v", len(out.Logs), err)
		}
	}
}
