package localsetup

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/skillreg"
)

func TestSkillAutoRegisterAndLocalAPIs(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "OwnLine-Setup")

	srv, err := NewServer(ServerOptions{
		Port:              0,
		NoBrowser:         true,
		DiagLogPath:       filepath.Join(t.TempDir(), "diag.jsonl"),
		AutoRegisterSkill: true,
		SkillOptions:      &skillreg.Options{HomeDir: home, ExecPath: exe, GOOS: "darwin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	doReq := func(method, path string, body []byte) (*http.Response, skillreg.Result) {
		t.Helper()
		req, err := http.NewRequest(method, srv.Guard.Origin+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Cookie", srv.Guard.CookieName()+"="+srv.Guard.Token)
		if method == http.MethodPost {
			req.Header.Set("Origin", srv.Guard.Origin)
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var res skillreg.Result
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			t.Fatal(err)
		}
		return resp, res
	}

	resp, st := doReq(http.MethodGet, "/api/skill/status", nil)
	if resp.StatusCode != 200 || !st.Registered || st.ManagedCount != 2 {
		t.Fatalf("expected auto-registered status with 2 targets, got code=%d res=%+v", resp.StatusCode, st)
	}

	resp, rem := doReq(http.MethodPost, "/api/skill/remove", []byte("{}"))
	if resp.StatusCode != 200 || !rem.OK || rem.Registered {
		t.Fatalf("expected clean remove, got code=%d res=%+v", resp.StatusCode, rem)
	}

	resp, stAfter := doReq(http.MethodGet, "/api/skill/status", nil)
	if resp.StatusCode != 200 || stAfter.Registered || stAfter.ManagedCount != 0 {
		t.Fatalf("expected unregistered status after remove, got code=%d res=%+v", resp.StatusCode, stAfter)
	}

	resp, setupRes := doReq(http.MethodPost, "/api/skill/setup", []byte("{}"))
	if resp.StatusCode != 200 || !setupRes.OK || !setupRes.Registered || setupRes.ManagedCount != 2 {
		t.Fatalf("expected re-registered status after setup, got code=%d res=%+v", resp.StatusCode, setupRes)
	}
}
