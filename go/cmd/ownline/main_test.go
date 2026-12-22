package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func execCLI(args []string, stdin string) (int, string) {
	var out bytes.Buffer
	rc := runWithIO(args, strings.NewReader(stdin), &out)
	return rc, out.String()
}

func TestDoctorPlanEventsErrorsVersionStatusUpdateCheck(t *testing.T) {
	diagPath := filepath.Join(t.TempDir(), "diag.jsonl")
	t.Setenv("OWNLINE_DIAG_LOG", diagPath)

	rc, out := execCLI([]string{"doctor", "--json"}, "")
	if rc != 0 {
		t.Fatalf("doctor failed (%d): %s", rc, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc["ok"] != true {
		t.Fatalf("invalid doctor json: %v / %s", err, out)
	}

	rc, out = execCLI([]string{"plan", "--list", "--json"}, "")
	if rc != 0 {
		t.Fatalf("plan --list failed: %s", out)
	}
	var pl map[string]any
	if err := json.Unmarshal([]byte(out), &pl); err != nil || pl["ok"] != true {
		t.Fatalf("invalid plan --list json: %s", out)
	}
	presets := pl["presets"].(map[string]any)
	for _, k := range []string{"budget_basic", "ai_clean_ip", "peak_stable", "full_stack"} {
		if _, ok := presets[k]; !ok {
			t.Fatalf("missing preset %s", k)
		}
	}

	rc, out = execCLI([]string{"plan", "--intent", "ChatGPT 晚高峰稳定", "--json"}, "")
	if rc != 0 {
		t.Fatalf("plan --intent failed: %s", out)
	}
	var intentRes map[string]any
	if err := json.Unmarshal([]byte(out), &intentRes); err != nil || intentRes["preset"] != "full_stack" {
		t.Fatalf("expected full_stack preset, got %s", out)
	}

	rc, out = execCLI([]string{"events", "--json"}, "")
	if rc != 0 || !strings.Contains(out, "local_cli_doctor") {
		t.Fatalf("events --json failed: %s", out)
	}
	rc, out = execCLI([]string{"events", "--markdown"}, "")
	if rc != 0 || !strings.Contains(out, "| `local_cli_doctor` |") {
		t.Fatalf("events --markdown failed: %s", out)
	}

	rc, out = execCLI([]string{"errors", "--json"}, "")
	if rc != 0 || !strings.Contains(out, "ERR_WEAK_PASSWORD") {
		t.Fatalf("errors --json failed: %s", out)
	}

	rc, out = execCLI([]string{"cap", "list", "--json"}, "")
	if rc != 0 || !strings.Contains(out, "topology-verify") {
		t.Fatalf("cap list --json failed: %s", out)
	}

	rc, out = execCLI([]string{"vault", "list", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"handles"`) {
		t.Fatalf("vault list failed: rc=%d out=%s", rc, out)
	}
	rc, out = execCLI([]string{"vault", "clear", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"cleared"`) {
		t.Fatalf("vault clear failed: rc=%d out=%s", rc, out)
	}

	rc, out = execCLI([]string{"logs", "--limit", "5", "--json"}, "")
	if rc != 0 {
		t.Fatalf("logs failed: %s", out)
	}
	var logsRes map[string]any
	if err := json.Unmarshal([]byte(out), &logsRes); err != nil || logsRes["ok"] != true {
		t.Fatalf("invalid logs json: %s", out)
	}
	evList := logsRes["events"].([]any)
	if len(evList) < 1 {
		t.Fatalf("expected doctor event in logs, got %s", out)
	}

	rc, out = execCLI([]string{"status", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"daemon_running"`) {
		t.Fatalf("status failed: %s", out)
	}

	rc, out = execCLI([]string{"update-check", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"current_version"`) {
		t.Fatalf("update-check failed: rc=%d out=%s", rc, out)
	}

	rc, out = execCLI([]string{"version", "--json"}, "")
	if rc != 0 || !strings.Contains(out, Version) {
		t.Fatalf("version failed: %s", out)
	}

	rc, out = execCLI([]string{"unknown-cmd-xyz"}, "")
	if rc == 0 || !strings.Contains(out, "CLI_UNKNOWN_COMMAND") {
		t.Fatalf("expected non-zero unknown command error, got %d / %s", rc, out)
	}
	for _, args := range [][]string{{"mcp"}, {"mcp", "--mock"}, {"mcp", "--read-only"}} {
		rc, out = execCLI(args, "")
		if rc == 0 || !strings.Contains(out, "CLI_UNKNOWN_COMMAND") {
			t.Fatalf("%v should fail with CLI_UNKNOWN_COMMAND, got %d / %s", args, rc, out)
		}
	}
}

func TestParsePasteAndProbePortsAndApplyDryRun(t *testing.T) {
	rc, out := execCLI([]string{"parse-paste", "--json"}, "IP: 203.0.113.55\nuser: ubuntu\npassword: SecretValue#999")
	if rc != 0 {
		t.Fatalf("parse-paste failed: %s", out)
	}
	if strings.Contains(out, "SecretValue#999") {
		t.Fatalf("parse-paste leaked raw password: %s", out)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	rc, out = execCLI([]string{"probe-ports", "--host", "127.0.0.1", "--ports", fmt.Sprintf("%d/tcp", port), "--timeout", "500", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"open"`) {
		t.Fatalf("probe-ports failed: %d / %s", rc, out)
	}

	// Apply dry-run valid plan
	validPlan := `{"rotate_initial_password":{"new_panel_handle":"vh_123"},"verify":{"quick":true}}`
	rc, out = execCLI([]string{"apply", "--plan-json", validPlan, "--dry-run", "--json"}, "")
	if rc != 0 {
		t.Fatalf("apply dry-run failed: %d / %s", rc, out)
	}
	var dryRes map[string]any
	if err := json.Unmarshal([]byte(out), &dryRes); err != nil || dryRes["dry_run"] != true {
		t.Fatalf("unexpected apply dry-run output: %s", out)
	}

	// Apply must reject raw secrets without echoing them
	badPlan := `{"password":"TopSecretLeak123!","verify":true}`
	rc, out = execCLI([]string{"apply", "--plan-json", badPlan, "--dry-run", "--json"}, "")
	if rc == 0 || !strings.Contains(out, "RAW_SECRET_FORBIDDEN") {
		t.Fatalf("expected RAW_SECRET_FORBIDDEN, got %d / %s", rc, out)
	}
	if strings.Contains(out, "TopSecretLeak123!") {
		t.Fatalf("apply echoed raw secret in error output: %s", out)
	}

	// Logs redacts secret keys if present on disk
	diagPath := filepath.Join(t.TempDir(), "secret_diag.jsonl")
	_ = os.WriteFile(diagPath, []byte(`{"event":"test","password":"ShouldNotAppear"}`+"\n"), 0o600)
	t.Setenv("OWNLINE_DIAG_LOG", diagPath)
	rc, out = execCLI([]string{"logs", "--limit", "5", "--json"}, "")
	if rc != 0 || strings.Contains(out, "ShouldNotAppear") {
		t.Fatalf("logs leaked secret value: %s", out)
	}
}

func TestCLIHelpFlagsReturnZeroWithUsage(t *testing.T) {
	cases := []struct {
		args     []string
		contains string
	}{
		{[]string{"--help"}, "usage: ownline <command>"},
		{[]string{"-h"}, "usage: ownline <command>"},
		{[]string{"-help"}, "usage: ownline <command>"},
		{[]string{"help"}, "usage: ownline <command>"},
		{[]string{"help", "help"}, "usage: ownline <command>"},
		{[]string{"help", "install"}, "usage: ownline install"},
		{[]string{"help", "vault", "request"}, "usage: ownline vault request"},
		{[]string{"install", "--help"}, "usage: ownline install"},
		{[]string{"install", "-h"}, "-step"},
		{[]string{"install", "--step", "prepare", "--help"}, "usage: ownline install"},
		{[]string{"status", "--help"}, "usage: ownline status"},
		{[]string{"stop", "--help"}, "-state-file"},
		{[]string{"serve", "--help"}, "-state-file"},
		{[]string{"ui", "--help"}, "-port"},
		{[]string{"doctor", "--help"}, "usage: ownline doctor"},
		{[]string{"plan", "--help"}, "-intent"},
		{[]string{"events", "--help"}, "-markdown"},
		{[]string{"errors", "--help"}, "usage: ownline errors"},
		{[]string{"parse-paste", "--help"}, "usage: ownline parse-paste"},
		{[]string{"probe-ports", "--help"}, "-host"},
		{[]string{"vault", "--help"}, "usage: ownline vault"},
		{[]string{"vault", "request", "--help"}, "-slot"},
		{[]string{"vault", "list", "--help"}, "usage: ownline vault list"},
		{[]string{"vault", "clear", "--help"}, "-handle"},
		{[]string{"check", "--help"}, "-vault-handle"},
		{[]string{"tencent-instances", "--help"}, "-vault-handle"},
		{[]string{"cap", "--help"}, "usage: ownline cap"},
		{[]string{"cap", "list", "--help"}, "usage: ownline cap list"},
		{[]string{"apply", "--help"}, "-plan-json"},
		{[]string{"logs", "--help"}, "-limit"},
		{[]string{"update-check", "--help"}, "-force"},
		{[]string{"skill", "--help"}, "usage: ownline skill"},
		{[]string{"help", "skill"}, "usage: ownline skill"},
		{[]string{"skill", "setup", "--help"}, "usage: ownline skill setup"},
		{[]string{"version", "--help"}, "usage: ownline version"},
	}
	for _, tc := range cases {
		rc, out := execCLI(tc.args, "")
		if rc != 0 {
			t.Fatalf("%v exited %d, want 0 (out=%q)", tc.args, rc, out)
		}
		if !strings.Contains(out, tc.contains) {
			t.Fatalf("%v output %q missing %q", tc.args, out, tc.contains)
		}
		if strings.Contains(out, "CLI_UNKNOWN_COMMAND") || strings.Contains(out, "CLI_INVALID_ARGS") {
			t.Fatalf("%v returned error code instead of help: %q", tc.args, out)
		}
		if len(tc.args) == 1 && (tc.args[0] == "--help" || tc.args[0] == "-h" || tc.args[0] == "help") && strings.Contains(strings.ToLower(out), "mcp") {
			t.Fatalf("%v help output unexpectedly mentions mcp: %q", tc.args, out)
		}
	}
	for _, args := range [][]string{{"mcp"}, {"mcp", "--mock"}, {"mcp", "--read-only"}, {"mcp", "--help"}, {"help", "mcp"}, {"help", "nonexistent-subcmd"}} {
		rc, out := execCLI(args, "")
		if rc == 0 || !strings.Contains(out, "CLI_UNKNOWN_COMMAND") {
			t.Fatalf("%v got rc=%d out=%q, want non-zero with CLI_UNKNOWN_COMMAND", args, rc, out)
		}
	}
}

func TestStopHonorsStateFileAndEnvFallback(t *testing.T) {
	newStubDaemon := func(t *testing.T, statePath, token string, quitHits *atomic.Int32) {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/status":
				_, _ = w.Write([]byte(`{"state":"idle"}`))
			case "/api/quit":
				quitHits.Add(1)
				_, _ = w.Write([]byte(`{"message":"stopped"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(map[string]any{
			"pid":        os.Getpid(),
			"port":       port,
			"origin":     fmt.Sprintf("http://127.0.0.1:%d", port),
			"token":      token,
			"started_at": "2026-12-21T00:00:00Z",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	dir := t.TempDir()
	envState := filepath.Join(dir, "env_state.json")
	flagState := filepath.Join(dir, "flag_state.json")
	t.Setenv("OWNLINE_LOCAL_STATE", envState)

	var flagHits, envHits atomic.Int32
	newStubDaemon(t, flagState, "tok-flag-state", &flagHits)
	newStubDaemon(t, envState, "tok-env-state", &envHits)

	rc, out := execCLI([]string{"stop", "--state-file", flagState, "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"stopped": true`) || flagHits.Load() != 1 || envHits.Load() != 0 {
		t.Fatalf("stop --state-file failed: rc=%d flagHits=%d envHits=%d out=%s", rc, flagHits.Load(), envHits.Load(), out)
	}

	rc, out = execCLI([]string{"stop", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"stopped": true`) || envHits.Load() != 1 {
		t.Fatalf("stop env fallback failed: rc=%d envHits=%d out=%s", rc, envHits.Load(), out)
	}
}

func TestSkillSubcommandsIsolatedHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OWNLINE_LOCAL_STATE", filepath.Join(home, "state.json"))

	rc, out := execCLI([]string{"skill"}, "")
	if rc != 0 || !strings.Contains(out, "OwnLine Runtime Skill Manual") || !strings.Contains(out, "OwnLine 本地助手") {
		t.Fatalf("skill failed: rc=%d out=%s", rc, out)
	}
	rc, out = execCLI([]string{"skill", "setup", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"registered": true`) {
		t.Fatalf("skill setup failed: rc=%d out=%s", rc, out)
	}
	rc, out = execCLI([]string{"skill", "status", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"registered": true`) {
		t.Fatalf("skill status failed: rc=%d out=%s", rc, out)
	}
	rc, out = execCLI([]string{"skill", "remove", "--json"}, "")
	if rc != 0 || !strings.Contains(out, `"registered": false`) {
		t.Fatalf("skill remove failed: rc=%d out=%s", rc, out)
	}
}
