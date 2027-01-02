package contracts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEmbeddedContracts(t *testing.T) {
	ob, err := LoadOnboarding()
	if err != nil {
		t.Fatalf("LoadOnboarding failed: %v", err)
	}
	if ob.SchemaVersion != 1 || len(ob.VPSOptions) == 0 || ob.AgentBrief == "" {
		t.Fatalf("unexpected onboarding payload: %+v", ob)
	}

	spec, ok, err := LookupError("ERR_PORT_80_BLOCKED")
	if err != nil || !ok {
		t.Fatalf("LookupError ERR_PORT_80_BLOCKED failed: ok=%v err=%v", ok, err)
	}
	if !spec.Uncertain || len(spec.Steps) == 0 || spec.CloudHints["tencent"] == "" {
		t.Fatalf("unexpected error spec: %+v", spec)
	}

	ai, err := LoadAIDomains()
	if err != nil {
		t.Fatalf("LoadAIDomains failed: %v", err)
	}
	if len(ai.Keywords) == 0 || len(ai.Suffixes) == 0 {
		t.Fatalf("unexpected ai domains: %+v", ai)
	}

	deps, err := LoadDependencies()
	if err != nil {
		t.Fatalf("LoadDependencies failed: %v", err)
	}
	sb, okSB := deps.Components["sing-box"]
	cd, okCD := deps.Components["caddy"]
	if !okSB || !okCD || sb.Version == "" || cd.Version == "" {
		t.Fatalf("unexpected dependencies payload: %+v", deps)
	}
	if len(sb.Checksums["amd64"]) != 64 || len(sb.Checksums["arm64"]) != 64 {
		t.Fatalf("invalid sing-box sha256 checksums: %+v", sb.Checksums)
	}
	if len(cd.Checksums["amd64"]) != 128 || len(cd.Checksums["arm64"]) != 128 {
		t.Fatalf("invalid caddy sha512 checksums: %+v", cd.Checksums)
	}

	ux, err := LoadUXSchema()
	if err != nil {
		t.Fatalf("LoadUXSchema failed: %v", err)
	}
	if ux.SchemaVersion != 1 || len(ux.Episodes) == 0 || len(ux.Outcomes) != 9 || len(ux.Triggers) == 0 {
		t.Fatalf("unexpected ux schema payload: %+v", ux)
	}
	if Version == "" || Version[0] != 'v' {
		t.Fatalf("unexpected embedded Version: %q", Version)
	}
}

func TestOverrideDirFallback(t *testing.T) {
	dir := t.TempDir()
	custom := `{"schema_version":1,"updated_at":"2026-12-08","keywords":["custom"],"suffixes":["example.com"]}`
	if err := os.WriteFile(filepath.Join(dir, "ai-domains.json"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	ai, err := LoadAIDomains(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ai.Keywords) != 1 || ai.Keywords[0] != "custom" {
		t.Fatalf("expected override keywords, got %+v", ai.Keywords)
	}
	// Missing file in override dir falls back to embedded.
	ob, err := LoadOnboarding(dir)
	if err != nil || len(ob.VPSOptions) == 0 {
		t.Fatalf("expected fallback to embedded onboarding, got err=%v", err)
	}
}
