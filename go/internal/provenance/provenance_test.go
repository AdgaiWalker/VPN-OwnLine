package provenance

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestVerifyTargetPOSIXAndRemoteKernelUpgradeScript(t *testing.T) {
	secret, _ := hex.DecodeString("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	cfg := []byte(`{"log":{"level":"info"}}`)
	m := SignProvenance("203.0.113.44", ComputeConfigSHA256(cfg), secret, 1700000000, "walker-master-01")
	mBytes, _ := json.Marshal(m)

	var seenCmd string
	snap, err := VerifyTargetPOSIX("203.0.113.44", secret, "/opt/sing-box/config.json", ProvenancePathLinux, func(cmd string) (string, int, error) {
		seenCmd = cmd
		return base64.StdEncoding.EncodeToString(cfg) + "\n" + base64.StdEncoding.EncodeToString(mBytes) + "\n", 0, nil
	})
	if err != nil {
		t.Fatalf("VerifyTargetPOSIX failed: %v", err)
	}
	if strings.Contains(seenCmd, "python") {
		t.Fatalf("VerifyTargetPOSIX must not require python on target: %s", seenCmd)
	}
	script, err := RemoteKernelUpgradeScript(snap, true)
	if err != nil {
		t.Fatalf("RemoteKernelUpgradeScript failed: %v", err)
	}
	if !strings.Contains(script, "flock -x") || !strings.Contains(script, "check -c") || !strings.Contains(script, "ROLLBACK_TRIGGERED") {
		t.Fatalf("unexpected upgrade script: %s", script)
	}
}

func TestVerifyLocalOwnershipAndDigest(t *testing.T) {
	d := t.TempDir()
	key, err := LoadMasterSecret(d, true)
	if err != nil {
		t.Fatal(err)
	}
	p, cfg := filepath.Join(d, "signed.json"), filepath.Join(d, "config.json")
	write := func(path string, data []byte) {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	live := []byte("{}")
	write(cfg, live)
	manifest := SignProvenance("local", ComputeConfigSHA256(live), key, 1700000000, "test")
	valid, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	write(p, valid)
	if err := VerifyLocal(d, p, cfg); err != nil {
		t.Fatal(err)
	}
	write(cfg, []byte("{ }"))
	if VerifyLocal(d, p, cfg) == nil {
		t.Fatal("changed sing-box configuration accepted")
	}
	manifest.Signature = "invalid"
	bad, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	write(p, bad)
	if VerifyLocal(d, p, "") == nil {
		t.Fatal("Caddy accepted invalid service ownership")
	}
}
