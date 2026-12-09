package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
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
	if rc == 0 || !strings.Contains(out, "NOT_IMPLEMENTED") {
		t.Fatalf("expected honest NOT_IMPLEMENTED for vault list, got rc=%d out=%s", rc, out)
	}
	rc, out = execCLI([]string{"vault", "clear", "--json"}, "")
	if rc == 0 || !strings.Contains(out, "NOT_IMPLEMENTED") {
		t.Fatalf("expected honest NOT_IMPLEMENTED for vault clear, got rc=%d out=%s", rc, out)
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
	if rc == 0 || !strings.Contains(out, "NOT_IMPLEMENTED") {
		t.Fatalf("expected honest NOT_IMPLEMENTED for update-check, got rc=%d out=%s", rc, out)
	}

	rc, out = execCLI([]string{"version", "--json"}, "")
	if rc != 0 || !strings.Contains(out, Version) {
		t.Fatalf("version failed: %s", out)
	}

	rc, out = execCLI([]string{"unknown-cmd-xyz"}, "")
	if rc == 0 || !strings.Contains(out, "CLI_UNKNOWN_COMMAND") {
		t.Fatalf("expected non-zero unknown command error, got %d / %s", rc, out)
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
