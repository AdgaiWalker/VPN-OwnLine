package nodeagent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/dataplane"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
)

func makeTestBundle(t *testing.T, host string, rev int64, cfg []byte, preserve bool) DesiredConfigBundle {
	t.Helper()
	tmplSHA := provenance.ComputeConfigSHA256(cfg)
	secret := bytes.Repeat([]byte{0x42}, 32)
	man := provenance.SignProvenance(host, tmplSHA, secret, time.Now().Unix(), "ownlined")
	mb, err := json.Marshal(man)
	if err != nil {
		t.Fatal(err)
	}
	b := DesiredConfigBundle{
		Revision:           rev,
		TemplateSHA256:     tmplSHA,
		PreserveRealityKey: preserve,
		ConfigJSON:         cfg,
		ManifestJSON:       mb,
	}
	if !preserve {
		b.ConfigSHA256 = tmplSHA
	}
	return b
}

func TestProtocolBackwardCompatibilityAndSteadyStateOmission(t *testing.T) {
	// Legacy heartbeat request deserializes cleanly into new struct.
	legacyReqJSON := `{"host":"198.51.100.1","seq":3,"rx_delta_bytes":10,"tx_delta_bytes":20,"sample_window_sec":60,"singbox_active":true,"quota_paused":false}`
	var req HeartbeatRequest
	if err := json.Unmarshal([]byte(legacyReqJSON), &req); err != nil {
		t.Fatalf("legacy request failed to decode: %v", err)
	}
	if len(req.Capabilities) != 0 || req.LastApply != nil || req.AppliedTemplateSHA256 != "" {
		t.Fatalf("unexpected non-zero new fields on legacy req: %+v", req)
	}

	// Steady-state response omits desired_config and pending_task.
	steady := HeartbeatResponse{OK: true, AckedSeq: 3, HeartbeatSec: 60, DesiredService: ServiceStateRunning}
	raw, err := json.Marshal(steady)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "desired_config") || strings.Contains(string(raw), "pending_task") {
		t.Fatalf("steady-state response leaked optional fields: %s", string(raw))
	}

	// New response with desired_config decodes cleanly into a legacy struct ignoring unknown fields.
	type legacyResp struct {
		OK       bool   `json:"ok"`
		AckedSeq uint64 `json:"acked_seq"`
	}
	newResp := HeartbeatResponse{
		OK:            true,
		AckedSeq:      4,
		DesiredConfig: &DesiredConfigBundle{Revision: 1, TemplateSHA256: "abc", ConfigJSON: []byte(`{"a":1}`), ManifestJSON: []byte(`{"b":2}`)},
		PendingTask:   &DiagTask{ID: "t1", Kind: "probe"},
	}
	newRaw, err := json.Marshal(newResp)
	if err != nil {
		t.Fatal(err)
	}
	var lr legacyResp
	if err := json.Unmarshal(newRaw, &lr); err != nil || !lr.OK || lr.AckedSeq != 4 {
		t.Fatalf("legacy response decode failed: %+v err=%v", lr, err)
	}
	// Verify ConfigJSON serialized as Base64 (byte-exact roundtrip).
	if !strings.Contains(string(newRaw), `"config_json":"eyJhIjoxfQ=="`) {
		t.Fatalf("expected Base64 config_json, got %s", string(newRaw))
	}
}

func TestDesiredConfigBundleSizeLimit(t *testing.T) {
	okCfg := bytes.Repeat([]byte("a"), 1024)
	okBundle := DesiredConfigBundle{Revision: 1, TemplateSHA256: "x", ConfigJSON: okCfg, ManifestJSON: []byte("{}")}
	if err := okBundle.ValidateSize(); err != nil {
		t.Fatalf("expected small bundle accepted, got %v", err)
	}
	bigCfg := bytes.Repeat([]byte("a"), MaxDesiredConfigBundleBytes)
	bigBundle := DesiredConfigBundle{Revision: 1, TemplateSHA256: "x", ConfigJSON: bigCfg, ManifestJSON: []byte("{}")}
	if err := bigBundle.ValidateSize(); err == nil {
		t.Fatal("expected > 128 KiB bundle rejected")
	}
}

func TestSystemdConfigApplierRealityHydrationSecurityAndRollback(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	provPath := filepath.Join(dir, ".evergreen-provenance.json")
	lockPath := filepath.Join(dir, ".ownline-service.lock")
	const liveSecret = "LIVE_REALITY_PRIV_KEY_DO_NOT_LEAK_999"
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"` + liveSecret + `"}}}],"marker":"old"}`)
	oldProv := []byte(`{"system":"Evergreen-OwnLine","node_id":"198.51.100.5","config_sha256":"old","signature":"sig"}`)
	if err := os.WriteFile(cfgPath, oldCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, oldProv, 0o600); err != nil {
		t.Fatal(err)
	}
	oldSHA := provenance.ComputeConfigSHA256(oldCfg)

	var restarts int
	applier := &SystemdConfigApplier{
		Host:           "198.51.100.5",
		ConfigPath:     cfgPath,
		ProvenancePath: provPath,
		LockPath:       lockPath,
		CheckFn:        func(context.Context, string) error { return nil },
		RestartFn:      func(context.Context) error { restarts++; return nil },
		IsActiveFn:     func(context.Context) bool { return true },
		NowFn:          func() time.Time { return time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC) },
	}

	tmplCfg := []byte(`{"inbounds":[{"type":"vless","tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}}],"marker":"new"}`)
	bundle := makeTestBundle(t, "198.51.100.5", 2, tmplCfg, true)

	// 1. Tampered 1-byte ConfigJSON rejected without touching disk.
	tampered := bundle
	tampered.ConfigJSON = append([]byte(nil), bundle.ConfigJSON...)
	tampered.ConfigJSON[0] = ' '
	rep := applier.Apply(context.Background(), tampered, ApplyOptions{CurrentDiskSHA: oldSHA})
	if rep.Status != ApplyStatusFailed || restarts != 0 {
		t.Fatalf("expected tampered bundle failed with 0 restarts, got %+v restarts=%d", rep, restarts)
	}
	if got, _ := os.ReadFile(cfgPath); !bytes.Equal(got, oldCfg) {
		t.Fatal("tampered bundle mutated config.json")
	}

	// 2. Wrong NodeID rejected.
	wrongNode := makeTestBundle(t, "203.0.113.99", 2, tmplCfg, true)
	rep = applier.Apply(context.Background(), wrongNode, ApplyOptions{CurrentDiskSHA: oldSHA})
	if rep.Status != ApplyStatusFailed || restarts != 0 {
		t.Fatalf("expected wrong node_id rejected, got %+v", rep)
	}

	// 3. Wrong System identifier rejected.
	badSys := bundle
	var man provenance.Manifest
	_ = json.Unmarshal(badSys.ManifestJSON, &man)
	man.System = "OtherSystem"
	badSys.ManifestJSON, _ = json.Marshal(man)
	rep = applier.Apply(context.Background(), badSys, ApplyOptions{CurrentDiskSHA: oldSHA})
	if rep.Status != ApplyStatusFailed || restarts != 0 {
		t.Fatalf("expected wrong system rejected, got %+v", rep)
	}

	// 4. Check failure leaves live files untouched.
	applier.CheckFn = func(context.Context, string) error { return errors.New("syntax error") }
	rep = applier.Apply(context.Background(), bundle, ApplyOptions{CurrentDiskSHA: oldSHA})
	if rep.Status != ApplyStatusRolledBack || restarts != 0 {
		t.Fatalf("expected check failure rolled_back with 0 restarts, got %+v restarts=%d", rep, restarts)
	}
	if got, _ := os.ReadFile(cfgPath); !bytes.Equal(got, oldCfg) {
		t.Fatal("check failure mutated config.json")
	}

	// 5. Restart failure triggers LIFO rollback restoring config, manifest, AND restarting sing-box on prevCfg.
	applier.CheckFn = func(context.Context, string) error { return nil }
	firstRestart := true
	restarts = 0
	applier.RestartFn = func(context.Context) error {
		restarts++
		if firstRestart {
			firstRestart = false
			return errors.New("restart failed")
		}
		return nil
	}
	rep = applier.Apply(context.Background(), bundle, ApplyOptions{CurrentDiskSHA: oldSHA})
	if rep.Status != ApplyStatusRolledBack || restarts != 2 {
		t.Fatalf("expected restart failure rolled_back with 2 restarts (apply + rollback), got %+v restarts=%d", rep, restarts)
	}
	if got, _ := os.ReadFile(cfgPath); !bytes.Equal(got, oldCfg) {
		t.Fatalf("config.json not restored after rollback: %s", string(got))
	}
	if got, _ := os.ReadFile(provPath); !bytes.Equal(got, oldProv) {
		t.Fatalf("manifest not restored after rollback: %s", string(got))
	}
	if strings.Contains(rep.Error, liveSecret) {
		t.Fatalf("live REALITY private key leaked in report error: %s", rep.Error)
	}

	// 5b. Invalid signature hex / length rejected before touching disk.
	badSig := bundle
	var bsm provenance.Manifest
	_ = json.Unmarshal(badSig.ManifestJSON, &bsm)
	bsm.Signature = "not-valid-hex"
	badSig.ManifestJSON, _ = json.Marshal(bsm)
	if r := applier.Apply(context.Background(), badSig, ApplyOptions{CurrentDiskSHA: oldSHA}); r.Status != ApplyStatusFailed {
		t.Fatalf("expected invalid signature rejected, got %+v", r)
	}

	// 5c. HY2 inbound without hy2.crt/hy2.key generates cert/key atomically and removes them on rollback.
	hy2Crt := filepath.Join(dir, "hy2.crt")
	hy2Key := filepath.Join(dir, "hy2.key")
	hy2Cfg := []byte(`{"inbounds":[{"type":"hysteria2","tls":{"server_name":"www.apple.com","certificate_path":"` + filepath.ToSlash(hy2Crt) + `","key_path":"` + filepath.ToSlash(hy2Key) + `"}}]}`)
	hy2Bundle := makeTestBundle(t, "198.51.100.5", 3, hy2Cfg, false)
	restarts = 0
	firstHY2 := true
	applier.RestartFn = func(context.Context) error {
		restarts++
		if firstHY2 {
			firstHY2 = false
			return errors.New("hy2 restart fail")
		}
		return nil
	}
	repHY2 := applier.Apply(context.Background(), hy2Bundle, ApplyOptions{CurrentDiskSHA: oldSHA})
	if repHY2.Status != ApplyStatusRolledBack {
		t.Fatalf("expected hy2 rollback, got %+v", repHY2)
	}
	if _, err := os.Stat(hy2Crt); !os.IsNotExist(err) {
		t.Fatalf("expected hy2.crt cleaned up on rollback, err=%v", err)
	}
	if _, err := os.Stat(hy2Key); !os.IsNotExist(err) {
		t.Fatalf("expected hy2.key cleaned up on rollback, err=%v", err)
	}
	// Successful HY2 apply creates both files with 0644/0640 permissions.
	applier.RestartFn = func(context.Context) error { restarts++; return nil }
	repHY2OK := applier.Apply(context.Background(), hy2Bundle, ApplyOptions{CurrentDiskSHA: oldSHA})
	if repHY2OK.Status != ApplyStatusApplied {
		t.Fatalf("expected hy2 apply success, got %+v", repHY2OK)
	}
	if ci, err := os.Stat(hy2Crt); err != nil || ci.Mode().Perm() != 0o644 {
		t.Fatalf("expected hy2.crt 0644, got %v err=%v", ci.Mode().Perm(), err)
	}
	if ki, err := os.Stat(hy2Key); err != nil || ki.Mode().Perm() != 0o640 {
		t.Fatalf("expected hy2.key 0640, got %v err=%v", ki.Mode().Perm(), err)
	}
	// Restore old config for step 6 hydration test.
	_ = os.WriteFile(cfgPath, oldCfg, 0o640)
	_ = os.WriteFile(provPath, oldProv, 0o600)

	// 6. QuotaPaused writes config + manifest without restarting sing-box and reports staged (not applied).
	restarts = 0
	applier.RestartFn = func(context.Context) error { restarts++; return nil }
	rep = applier.Apply(context.Background(), bundle, ApplyOptions{QuotaPaused: true, CurrentDiskSHA: oldSHA})
	if rep.Status != ApplyStatusStaged || restarts != 0 {
		t.Fatalf("expected quota-paused staged with 0 restarts, got %+v restarts=%d", rep, restarts)
	}
	// 6b. VerifyReadyFn failure triggers ApplyTxn rollback.
	applier.VerifyReadyFn = func(context.Context, []byte) error { return errors.New("listener not ready") }
	repNotReady := applier.Apply(context.Background(), bundle, ApplyOptions{CurrentDiskSHA: rep.ConfigSHA256})
	applier.VerifyReadyFn = nil
	if repNotReady.Status != ApplyStatusRolledBack {
		t.Fatalf("expected rolled_back when VerifyReadyFn fails, got %+v", repNotReady)
	}
	gotCfg, _ := os.ReadFile(cfgPath)
	if !bytes.Contains(gotCfg, []byte(liveSecret)) || !bytes.Contains(gotCfg, []byte(`"marker":"new"`)) {
		t.Fatalf("expected hydrated REALITY key on disk, got %s", string(gotCfg))
	}
	if rep.ConfigSHA256 != provenance.ComputeConfigSHA256(gotCfg) || rep.AppliedTemplateSHA256 != bundle.TemplateSHA256 {
		t.Fatalf("unexpected SHAs in report: %+v", rep)
	}
	repRaw, _ := json.Marshal(rep)
	if strings.Contains(string(repRaw), liveSecret) {
		t.Fatalf("REALITY private key leaked in ApplyReport: %s", string(repRaw))
	}

	// Verify file modes and lock fallback path.
	cfgInfo, err := os.Stat(cfgPath)
	if err != nil || cfgInfo.Mode().Perm() != 0o640 {
		t.Fatalf("expected config mode 0640, got %v err=%v", cfgInfo.Mode().Perm(), err)
	}
	provInfo, err := os.Stat(provPath)
	if err != nil || provInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected provenance mode 0600, got %v err=%v", provInfo.Mode().Perm(), err)
	}
	if got := dataplane.ResolveServiceLockPathExplicit("", dir); !strings.HasSuffix(got, ".ownline-service.lock") && got != dataplane.SharedServiceLockPath {
		t.Fatalf("unexpected resolved lock path: %s", got)
	}
}

func TestMultiVLESSPerInboundHydrationAndMultiHY2Rollback(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	provPath := filepath.Join(dir, ".evergreen-provenance.json")
	lockPath := filepath.Join(dir, ".ownline-service.lock")

	live := []byte(`{"inbounds":[` +
		`{"type":"vless","tag":"v-443","listen_port":443,"users":[{"uuid":"11111111-1111-1111-1111-111111111111"}],"tls":{"reality":{"private_key":"KEY_443_UNIQUE"}}},` +
		`{"type":"vless","tag":"v-8443","listen_port":8443,"users":[{"uuid":"22222222-2222-2222-2222-222222222222"}],"tls":{"reality":{"private_key":"KEY_8443_UNIQUE"}}}` +
		`]}`)
	if err := os.WriteFile(cfgPath, live, 0o640); err != nil {
		t.Fatal(err)
	}
	tmpl := []byte(`{"inbounds":[` +
		`{"type":"vless","tag":"v-443","listen_port":443,"users":[{"uuid":"11111111-1111-1111-1111-111111111111"}],"tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}},` +
		`{"type":"vless","tag":"v-8443","listen_port":8443,"users":[{"uuid":"22222222-2222-2222-2222-222222222222"}],"tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}}` +
		`]}`)
	hydrated, err := hydrateRealityPrivateKey(tmpl, live, nil)
	if err != nil {
		t.Fatalf("multi-inbound hydration failed: %v", err)
	}
	if !bytes.Contains(hydrated, []byte("KEY_443_UNIQUE")) || !bytes.Contains(hydrated, []byte("KEY_8443_UNIQUE")) {
		t.Fatalf("expected distinct keys hydrated per port, got %s", string(hydrated))
	}
	// Missing key for 2nd inbound port MUST fail rather than duplicating first key.
	tmplMissing := []byte(`{"inbounds":[` +
		`{"type":"vless","tag":"v-443","listen_port":443,"users":[{"uuid":"11111111-1111-1111-1111-111111111111"}],"tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}},` +
		`{"type":"vless","tag":"v-9999","listen_port":9999,"users":[{"uuid":"99999999-9999-9999-9999-999999999999"}],"tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}}` +
		`]}`)
	if _, err := hydrateRealityPrivateKey(tmplMissing, live, nil); err == nil {
		t.Fatal("expected error when 2nd VLESS inbound has no matching local key")
	}
	// Port reassignment on logical identity (UUID + tag "v-443" -> 8443) must preserve KEY_443_UNIQUE (not steal KEY_8443_UNIQUE).
	tmplReassigned := []byte(`{"inbounds":[{"type":"vless","tag":"v-443","listen_port":8443,"users":[{"uuid":"11111111-1111-1111-1111-111111111111"}],"tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}}]}`)
	hydratedReassigned, err := hydrateRealityPrivateKey(tmplReassigned, live, nil)
	if err != nil {
		t.Fatalf("port-reassigned hydration failed: %v", err)
	}
	if !bytes.Contains(hydratedReassigned, []byte("KEY_443_UNIQUE")) || bytes.Contains(hydratedReassigned, []byte("KEY_8443_UNIQUE")) {
		t.Fatalf("expected identity-matched key KEY_443_UNIQUE after port change, got %s", string(hydratedReassigned))
	}
	// Disabling the 1st of two VLESS inbounds causes the 2nd inbound to inherit positional tag "v-443":
	// hydration MUST use UUID/port/pbk identity and pick KEY_8443_UNIQUE (NOT KEY_443_UNIQUE).
	tmplFirstDisabled := []byte(`{"inbounds":[{"type":"vless","tag":"v-443","listen_port":8443,"users":[{"uuid":"22222222-2222-2222-2222-222222222222"}],"tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}}]}`)
	hydratedSecond, err := hydrateRealityPrivateKey(tmplFirstDisabled, live, nil)
	if err != nil {
		t.Fatalf("first-disabled hydration failed: %v", err)
	}
	if !bytes.Contains(hydratedSecond, []byte("KEY_8443_UNIQUE")) || bytes.Contains(hydratedSecond, []byte("KEY_443_UNIQUE")) {
		t.Fatalf("surviving inbound stole disabled inbound key via positional tag: %s", string(hydratedSecond))
	}
	// Mismatched expected X25519 public key MUST fail closed.
	privA := make([]byte, 32)
	privA[0] = 7
	privB := make([]byte, 32)
	privB[0] = 9
	privAB64 := base64.RawURLEncoding.EncodeToString(privA)
	privBB64 := base64.RawURLEncoding.EncodeToString(privB)
	pubBB64, _ := deriveRealityPublicKey(privBB64)
	liveX := []byte(`{"inbounds":[{"type":"vless","tag":"vless-reality","listen_port":443,"users":[{"uuid":"u-a"}],"tls":{"reality":{"private_key":"` + privAB64 + `"}}}]}`)
	tmplX := []byte(`{"inbounds":[{"type":"vless","tag":"vless-reality","listen_port":443,"users":[{"uuid":"u-a"}],"tls":{"reality":{"private_key":"` + RealityPrivateKeyPlaceholder + `"}}}]}`)
	if _, err := hydrateRealityPrivateKey(tmplX, liveX, map[int]string{443: pubBB64}); err == nil {
		t.Fatal("expected error when hydrated X25519 public key mismatches expected pbk")
	}

	// Multi-HY2 distinct cert paths are both generated atomically and removed on rollback.
	c1, k1 := filepath.Join(dir, "hy2-1.crt"), filepath.Join(dir, "hy2-1.key")
	c2, k2 := filepath.Join(dir, "hy2-2.crt"), filepath.Join(dir, "hy2-2.key")
	multiHY2 := []byte(`{"inbounds":[` +
		`{"type":"hysteria2","tls":{"server_name":"a.example","certificate_path":"` + filepath.ToSlash(c1) + `","key_path":"` + filepath.ToSlash(k1) + `"}},` +
		`{"type":"hysteria2","tls":{"server_name":"b.example","certificate_path":"` + filepath.ToSlash(c2) + `","key_path":"` + filepath.ToSlash(k2) + `"}}` +
		`]}`)
	applier := &SystemdConfigApplier{
		Host:           "198.51.100.5",
		ConfigPath:     cfgPath,
		ProvenancePath: provPath,
		LockPath:       lockPath,
		CheckFn:        func(context.Context, string) error { return nil },
		RestartFn:      func(context.Context) error { return errors.New("boom") },
		IsActiveFn:     func(context.Context) bool { return true },
	}
	rep := applier.Apply(context.Background(), makeTestBundle(t, "198.51.100.5", 2, multiHY2, false), ApplyOptions{})
	if rep.Status != ApplyStatusRolledBack {
		t.Fatalf("expected multi-hy2 rollback, got %+v", rep)
	}
	for _, p := range []string{c1, k1, c2, k2} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed on rollback, err=%v", p, err)
		}
	}
}
