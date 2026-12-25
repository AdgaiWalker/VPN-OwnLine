package provenance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyLocalDualSignedManifestCrashRecovery(t *testing.T) {
	dataDir := t.TempDir()
	secret, err := LoadMasterSecret(dataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dataDir, "config.json")
	provPath := filepath.Join(dataDir, ".evergreen-provenance.json")

	prevCfg := []byte(`{"inbounds":[{"tag":"old"}]}`)
	nextCfg := []byte(`{"inbounds":[{"tag":"new"}]}`)
	tamperedCfg := []byte(`{"inbounds":[{"tag":"evil"}]}`)

	const installedAt int64 = 1700000000
	prevSHA := ComputeConfigSHA256(prevCfg)
	nextSHA := ComputeConfigSHA256(nextCfg)

	dual := SignProvenance("node-1", nextSHA, secret, installedAt, "ownlined")
	dual.PrevConfigSHA256 = prevSHA
	dual.PrevSignature = ComputeSignature("node-1", installedAt, prevSHA, secret)
	rawDual, err := json.MarshalIndent(dual, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, rawDual, 0o600); err != nil {
		t.Fatal(err)
	}

	// Crash point 1: crashed after writing dual manifest, before renaming live config.json (still prevCfg).
	if err := os.WriteFile(cfgPath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLocal(dataDir, provPath, cfgPath); err != nil {
		t.Fatalf("dual manifest must accept prevCfg on crash before swap: %v", err)
	}

	// Crash point 2: crashed after renaming live config.json to nextCfg, before committing single manifest.
	if err := os.WriteFile(cfgPath, nextCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLocal(dataDir, provPath, cfgPath); err != nil {
		t.Fatalf("dual manifest must accept nextCfg on crash after swap: %v", err)
	}

	// Security invariant: tampered config must still fail closed.
	if err := os.WriteFile(cfgPath, tamperedCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLocal(dataDir, provPath, cfgPath); err == nil {
		t.Fatal("dual manifest accepted tampered config")
	}

	// Forged prev_signature must be rejected even if prev_config_sha256 matches live config.
	if err := os.WriteFile(cfgPath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	dual.PrevSignature = "0000000000000000000000000000000000000000000000000000000000000000"
	badDual, _ := json.Marshal(dual)
	if err := os.WriteFile(provPath, badDual, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLocal(dataDir, provPath, cfgPath); err == nil {
		t.Fatal("dual manifest accepted forged prev_signature")
	}
}
