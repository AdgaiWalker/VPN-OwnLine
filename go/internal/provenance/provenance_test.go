package provenance

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestProvenanceSignVerifyAndPythonParity(t *testing.T) {
	secretHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	secret, _ := hex.DecodeString(secretHex)
	cfgHash := ComputeConfigSHA256([]byte(`{"inbounds":[]}`))
	m := SignProvenance("203.0.113.10", cfgHash, secret, 1700000000, "walker-master-01")

	// Cross-check exact formula: HMAC-SHA256(secret, "Evergreen-OwnLine:<node_id>:<installed_at>:<config_sha256>")
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("Evergreen-OwnLine:203.0.113.10:1700000000:" + cfgHash))
	want := hex.EncodeToString(mac.Sum(nil))
	if m.Signature != want {
		t.Fatalf("signature mismatch: got %s want %s", m.Signature, want)
	}
	if ok, msg := VerifyProvenance(m, secret); !ok {
		t.Fatalf("expected valid provenance, got %s", msg)
	}

	m.ConfigSHA256 = "0000"
	if ok, _ := VerifyProvenance(m, secret); ok {
		t.Fatalf("expected tampered provenance to fail")
	}
}

func TestLoadMasterSecretModeCheck(t *testing.T) {
	dir := t.TempDir()
	sec, err := LoadMasterSecret(dir, true)
	if err != nil || len(sec) != 32 {
		t.Fatalf("LoadMasterSecret create failed: len=%d err=%v", len(sec), err)
	}
	if runtime.GOOS != "windows" {
		p := filepath.Join(dir, "master_secret")
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadMasterSecret(dir, false); err == nil {
			t.Fatalf("expected error on 0644 master_secret")
		}
	}
}
