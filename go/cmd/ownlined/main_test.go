package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunSelfCheck(t *testing.T) {
	res, err := runSelfCheck()
	if err != nil {
		t.Fatalf("runSelfCheck failed: %v", err)
	}
	if res["ok"] != true || res["version"] != Version || res["binary"] != "ownlined" || res["self_check"] != "ok" {
		t.Fatalf("unexpected self-check payload: %+v", res)
	}
}

func TestRunSeedIdempotent(t *testing.T) {
	dir := t.TempDir()
	rc := runSeed([]string{"--data-dir", dir, "--pub-ip", "203.0.113.10", "--domain", "v.example.com", "--require-initial-password"})
	if rc != 0 {
		t.Fatalf("runSeed failed with rc=%d", rc)
	}
	for _, f := range []string{"master_secret", "settings.json", "nodes.json", ".initial-password-required"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("expected seeded file %s: %v", f, err)
		}
	}
}
