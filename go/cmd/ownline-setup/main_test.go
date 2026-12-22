package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupHelpFlagsDoNotLaunchUI(t *testing.T) {
	t.Setenv("OWNLINE_HEADLESS", "1")
	cases := []struct {
		args     []string
		contains string
	}{
		{[]string{"--help"}, "usage: ownline-setup"},
		{[]string{"-h"}, "usage: ownline-setup"},
		{[]string{"-help"}, "usage: ownline-setup"},
		{[]string{"help"}, "usage: ownline-setup"},
		{[]string{"help", "help"}, "usage: ownline-setup"},
		{[]string{"help", "serve"}, "usage: ownline-setup serve"},
		{[]string{"help", "skill"}, "usage: ownline-setup skill"},
		{[]string{"skill", "--help"}, "usage: ownline-setup skill"},
		{[]string{"serve", "--help"}, "-state-file"},
		{[]string{"serve", "-h"}, "-force-new"},
		{[]string{"ui", "--help"}, "usage: ownline-setup ui"},
		{[]string{"ui", "-h"}, "-no-browser"},
		{[]string{"doctor", "--help"}, "usage: ownline-setup doctor"},
		{[]string{"version", "--help"}, "usage: ownline-setup version"},
		{[]string{"install", "--help"}, "usage: ownline-setup install"},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		rc := runWithIO(tc.args, &stdout, &stderr)
		if rc != 0 {
			t.Fatalf("%v exited %d, want 0 (stdout=%q stderr=%q)", tc.args, rc, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), tc.contains) {
			t.Fatalf("%v stdout %q missing %q", tc.args, stdout.String(), tc.contains)
		}
		if stderr.Len() != 0 {
			t.Fatalf("%v wrote unexpected stderr: %q", tc.args, stderr.String())
		}
		if strings.Contains(stdout.String()+stderr.String(), "flag: help requested") {
			t.Fatalf("%v printed raw flag help error instead of usage", tc.args)
		}
		if len(tc.args) == 1 && (tc.args[0] == "--help" || tc.args[0] == "-h" || tc.args[0] == "help") && strings.Contains(strings.ToLower(stdout.String()), "mcp") {
			t.Fatalf("%v stdout unexpectedly mentions mcp: %q", tc.args, stdout.String())
		}
	}
	for _, args := range [][]string{{"mcp"}, {"mcp", "--mock"}, {"mcp", "--read-only"}, {"mcp", "--help"}, {"help", "mcp"}} {
		var stdout, stderr bytes.Buffer
		rc := runWithIO(args, &stdout, &stderr)
		if rc == 0 || !strings.Contains(stdout.String(), "CLI_UNKNOWN_COMMAND") {
			t.Fatalf("%v got rc=%d stdout=%q stderr=%q, want non-zero with CLI_UNKNOWN_COMMAND", args, rc, stdout.String(), stderr.String())
		}
	}
}

func TestSetupUnknownFlagsReturnErrorWithoutLaunchingUI(t *testing.T) {
	t.Setenv("OWNLINE_HEADLESS", "1")
	for _, args := range [][]string{{"--unknown-flag"}, {"-x"}, {"serve", "--bogus"}, {"ui", "--bogus"}} {
		var stdout, stderr bytes.Buffer
		rc := runWithIO(args, &stdout, &stderr)
		if rc != 2 {
			t.Fatalf("%v exited %d, want 2 (stdout=%q stderr=%q)", args, rc, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "usage: ownline-setup") {
			t.Fatalf("%v stderr %q missing usage text", args, stderr.String())
		}
	}
}

func TestUnifiedSetupSupportsSkillAndFullCLICommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OWNLINE_LOCAL_STATE", filepath.Join(home, "state.json"))
	t.Setenv("OWNLINE_DIAG_LOG", filepath.Join(t.TempDir(), "diag.jsonl"))
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if rc := runWithIO([]string{"skill"}, &stdout, &stderr); rc != 0 || !strings.Contains(stdout.String(), "OwnLine Runtime Skill Manual") || !strings.Contains(stdout.String(), "OwnLine 本地助手") {
		t.Fatalf("skill guide failed: rc=%d out=%q err=%q", rc, stdout.String(), stderr.String())
	}

	stdout.Reset()
	if rc := runWithIO([]string{"skill", "setup", "--json"}, &stdout, &stderr); rc != 0 {
		t.Fatalf("skill setup failed: rc=%d out=%q", rc, stdout.String())
	}
	var setupRes map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &setupRes); err != nil || setupRes["ok"] != true || setupRes["registered"] != true {
		t.Fatalf("unexpected skill setup json: %v / %s", err, stdout.String())
	}

	stdout.Reset()
	if rc := runWithIO([]string{"skill", "status", "--json"}, &stdout, &stderr); rc != 0 || !strings.Contains(stdout.String(), `"managed_count": 2`) {
		t.Fatalf("skill status failed: rc=%d out=%s", rc, stdout.String())
	}

	stdout.Reset()
	if rc := runWithIO([]string{"skill", "remove", "--json"}, &stdout, &stderr); rc != 0 || !strings.Contains(stdout.String(), `"registered": false`) {
		t.Fatalf("skill remove failed: rc=%d out=%s", rc, stdout.String())
	}

	stdout.Reset()
	if rc := runWithIO([]string{"plan", "--list", "--json"}, &stdout, &stderr); rc != 0 || !strings.Contains(stdout.String(), "budget_basic") {
		t.Fatalf("unified plan --list failed: rc=%d out=%s", rc, stdout.String())
	}
}
