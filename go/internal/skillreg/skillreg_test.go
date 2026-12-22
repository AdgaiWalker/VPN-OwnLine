package skillreg

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSetupEmptyHomeInstallsOnlyUniversalAgentsDir(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(t.TempDir(), "OwnLine-Setup")

	res := Setup(Options{HomeDir: home, ExecPath: exe, GOOS: "linux"})
	if !res.OK || !res.Registered || res.ManagedCount != 1 {
		t.Fatalf("expected 1 managed target, got %+v", res)
	}
	if len(res.Targets) != 1 || res.Targets[0].Host != "agents" || res.Targets[0].State != "installed" {
		t.Fatalf("unexpected targets: %+v", res.Targets)
	}
	for _, absent := range []string{".claude", ".gemini", ".codex"} {
		if _, err := os.Stat(filepath.Join(home, absent)); !os.IsNotExist(err) {
			t.Fatalf("must not create uninstalled host directory %s", absent)
		}
	}
	stubBytes, err := os.ReadFile(res.Targets[0].Path)
	if err != nil {
		t.Fatalf("read stub failed: %v", err)
	}
	stub := string(stubBytes)
	wantCmd := ShellCommand(exe, "linux") + " skill"
	if !strings.Contains(stub, OwnLineManagedMarker) || !strings.Contains(stub, wantCmd) {
		t.Fatalf("stub missing marker or executable command %q:\n%s", wantCmd, stub)
	}
	if res.BinLink == "" || res.BinLinkState != "linked" {
		t.Fatalf("expected ~/.local/bin/ownline link, got link=%q state=%q", res.BinLink, res.BinLinkState)
	}
}

func TestSetupDetectsInstalledHostsAndRefreshesMovedPath(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{".claude", filepath.Join(".gemini", "config"), ".codex"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe1 := filepath.Join(t.TempDir(), "Apps Folder", "OwnLine-Setup")
	res1 := Setup(Options{HomeDir: home, ExecPath: exe1, GOOS: "darwin"})
	if !res1.OK || res1.ManagedCount != 4 || len(res1.Targets) != 4 {
		t.Fatalf("expected 4 targets, got %+v", res1)
	}
	for _, tg := range res1.Targets {
		if tg.State != "installed" || !tg.Managed {
			t.Fatalf("expected installed target, got %+v", tg)
		}
	}
	raw, _ := os.ReadFile(res1.Targets[0].Path)
	if !strings.Contains(string(raw), "'"+exe1+"' skill") {
		t.Fatalf("expected shell-quoted path with spaces in stub:\n%s", string(raw))
	}

	// Second call with same path is unchanged (idempotent).
	res2 := Setup(Options{HomeDir: home, ExecPath: exe1, GOOS: "darwin"})
	if !res2.OK || res2.ManagedCount != 4 || res2.BinLinkState != "unchanged" {
		t.Fatalf("expected idempotent unchanged result, got %+v", res2)
	}
	for _, tg := range res2.Targets {
		if tg.State != "unchanged" {
			t.Fatalf("expected unchanged target, got %+v", tg)
		}
	}

	// Moving app to a new path refreshes all managed stubs and symlink.
	exe2 := filepath.Join(t.TempDir(), "Applications", "OwnLine-Setup")
	res3 := Setup(Options{HomeDir: home, ExecPath: exe2, GOOS: "darwin"})
	if !res3.OK || res3.ManagedCount != 4 || res3.BinLinkState != "linked" {
		t.Fatalf("expected updated result after move, got %+v", res3)
	}
	for _, tg := range res3.Targets {
		if tg.State != "updated" {
			t.Fatalf("expected updated target, got %+v", tg)
		}
	}
	if target, err := os.Readlink(res3.BinLink); err != nil || target != exe2 {
		t.Fatalf("expected bin link -> %q, got %q (err=%v)", exe2, target, err)
	}
}

func TestSetupAndRemoveNeverOverwriteUnmanagedSkillOrForeignBin(t *testing.T) {
	home := t.TempDir()
	claudeSkillDir := filepath.Join(home, ".claude", "skills", OwnLineSkillName)
	if err := os.MkdirAll(claudeSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manualContent := "---\nname: ownline-local\n---\n# My custom manual skill\n"
	manualPath := filepath.Join(claudeSkillDir, "SKILL.md")
	if err := os.WriteFile(manualPath, []byte(manualContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-existing non-ownline file in ~/.local/bin/ownline must not be clobbered.
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreignBin := filepath.Join(binDir, "ownline")
	if err := os.WriteFile(foreignBin, []byte("#!/bin/sh\necho custom\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	exe := filepath.Join(t.TempDir(), "OwnLine-Setup")
	res := Setup(Options{HomeDir: home, ExecPath: exe, GOOS: "linux"})
	if !res.OK || res.ManagedCount != 1 || res.BinLinkState != "conflict" {
		t.Fatalf("expected agents installed + claude unmanaged + bin conflict, got %+v", res)
	}
	for _, tg := range res.Targets {
		if tg.Host == "claude" && (tg.State != "unmanaged" || tg.Managed) {
			t.Fatalf("expected claude unmanaged, got %+v", tg)
		}
	}
	gotManual, _ := os.ReadFile(manualPath)
	if string(gotManual) != manualContent {
		t.Fatalf("unmanaged SKILL.md was modified")
	}

	rem := Remove(Options{HomeDir: home, ExecPath: exe, GOOS: "linux"})
	if !rem.OK || rem.Registered {
		t.Fatalf("remove failed: %+v", rem)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", OwnLineSkillName, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("managed agents SKILL.md was not removed")
	}
	if gotManual2, err := os.ReadFile(manualPath); err != nil || string(gotManual2) != manualContent {
		t.Fatalf("remove touched unmanaged SKILL.md")
	}
	if gotBin, err := os.ReadFile(foreignBin); err != nil || !strings.Contains(string(gotBin), "echo custom") {
		t.Fatalf("remove touched unrelated ~/.local/bin/ownline")
	}
}

func TestAppTranslocationSkipsWritingBrokenPath(t *testing.T) {
	home := t.TempDir()
	translocated := "/private/var/folders/xx/abc/T/AppTranslocation/1234-5678/d/OwnLine-Setup.app/Contents/MacOS/OwnLine-Setup"
	if !IsTranslocatedPath(translocated) {
		t.Fatalf("expected IsTranslocatedPath true")
	}
	res := Setup(Options{HomeDir: home, ExecPath: translocated, GOOS: "darwin"})
	if res.OK || !res.Translocated || res.Registered {
		t.Fatalf("expected translocated refusal, got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", OwnLineSkillName, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("must not write SKILL.md from translocated path")
	}
}

func TestEnsureHonorsOptOutEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv(SkipAutoSetupEnvVar, "1")
	res := Ensure(Options{HomeDir: home, ExecPath: filepath.Join(t.TempDir(), "OwnLine-Setup"), GOOS: runtime.GOOS})
	if !res.Skipped || res.Registered {
		t.Fatalf("expected Ensure to skip when %s=1, got %+v", SkipAutoSetupEnvVar, res)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", OwnLineSkillName, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("Ensure wrote file despite opt-out env")
	}
}

func TestFormatGuideStripsFrontmatterAndInjectsExecutable(t *testing.T) {
	raw := "---\nname: ownline-local\ndescription: demo\n---\n\n# Guide Body\nHello\n"
	out := FormatGuide(raw, "v1.3.13", "/Applications/OwnLine-Setup.app/Contents/MacOS/OwnLine-Setup", "darwin")
	if strings.Contains(out, "description: demo") {
		t.Fatalf("expected YAML frontmatter stripped:\n%s", out)
	}
	if !strings.Contains(out, "(v1.3.13)") || !strings.Contains(out, "/Applications/OwnLine-Setup.app/Contents/MacOS/OwnLine-Setup") || !strings.Contains(out, "# Guide Body") {
		t.Fatalf("unexpected formatted guide:\n%s", out)
	}
	if strings.Contains(strings.ToLower(out), "mcp") {
		t.Fatalf("FormatGuide output must not mention mcp:\n%s", out)
	}
}

func TestWindowsPathQuotingAndSymlinkProtection(t *testing.T) {
	winPath := `C:\Program Files\OwnLine\OwnLine-Setup-Windows.exe`
	if got := ShellCommand(winPath, "windows"); got != `"`+winPath+`"` {
		t.Fatalf("unexpected windows command quoting: %s", got)
	}
	home := t.TempDir()
	res := Setup(Options{HomeDir: home, ExecPath: winPath, GOOS: "windows"})
	if !res.OK || res.BinLink != "" || res.BinLinkState != "skipped" {
		t.Fatalf("windows setup should skip unix bin symlink, got %+v", res)
	}

	if runtime.GOOS != "windows" {
		home2 := t.TempDir()
		realSkillDir := filepath.Join(t.TempDir(), "manual-skill")
		if err := os.MkdirAll(realSkillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(realSkillDir, "SKILL.md"), []byte(OwnLineManagedMarker+"\n# symlinked\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		agentsSkills := filepath.Join(home2, ".agents", "skills")
		if err := os.MkdirAll(agentsSkills, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realSkillDir, filepath.Join(agentsSkills, OwnLineSkillName)); err != nil {
			t.Fatal(err)
		}
		setupRes := Setup(Options{HomeDir: home2, ExecPath: "/opt/OwnLine-Setup", GOOS: "linux"})
		if setupRes.Registered || len(setupRes.Targets) != 1 || setupRes.Targets[0].State != "unmanaged" {
			t.Fatalf("must treat symlinked skill dir as unmanaged, got %+v", setupRes)
		}
		remRes := Remove(Options{HomeDir: home2, ExecPath: "/opt/OwnLine-Setup", GOOS: "linux"})
		if len(remRes.Targets) != 1 || remRes.Targets[0].State != "unmanaged" {
			t.Fatalf("remove must not delete symlinked skill dir, got %+v", remRes)
		}
	}
}

func TestOptOutPersistsAcrossEnsureUntilExplicitSetup(t *testing.T) {
	home := t.TempDir()
	optOut := filepath.Join(t.TempDir(), "ownline", "skill-optout")
	exe := filepath.Join(t.TempDir(), "OwnLine-Setup")
	opts := Options{HomeDir: home, ExecPath: exe, GOOS: "darwin", OptOutFile: optOut}

	if res := Ensure(opts); !res.OK || !res.Registered {
		t.Fatalf("initial Ensure failed: %+v", res)
	}
	if rem := Remove(opts); !rem.OK || rem.Registered {
		t.Fatalf("Remove failed: %+v", rem)
	}
	// Subsequent automatic Ensure must honor the user's explicit removal.
	if res := Ensure(opts); !res.Skipped || res.Registered {
		t.Fatalf("Ensure must skip after explicit Remove, got %+v", res)
	}
	// Explicit Setup clears the opt-out and re-registers.
	if res := Setup(opts); !res.OK || !res.Registered {
		t.Fatalf("explicit Setup must re-register, got %+v", res)
	}
	// YAML frontmatter description with special characters is quoted cleanly.
	raw, _ := os.ReadFile(filepath.Join(home, ".agents", "skills", OwnLineSkillName, "SKILL.md"))
	if !strings.Contains(string(raw), `description: "`) {
		t.Fatalf("expected quoted YAML description for spec with '&':\n%s", string(raw))
	}
}
