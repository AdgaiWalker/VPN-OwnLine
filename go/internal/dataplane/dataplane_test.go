package dataplane

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveServiceLockPathAndSerialize(t *testing.T) {
	dir := t.TempDir()
	got := ResolveServiceLockPath(dir)
	if got != SharedServiceLockPath && got != filepath.Join(dir, ".ownline-service.lock") {
		t.Fatalf("unexpected resolved lock path: %q", got)
	}
	if explicit := ResolveServiceLockPathExplicit("/tmp/custom.lock", dir); explicit != "/tmp/custom.lock" {
		t.Fatalf("expected explicit lock path preserved, got %q", explicit)
	}

	release := make(chan struct{})
	locked := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- WithServiceLockCtx(context.Background(), dir, func() error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := WithServiceLockCtx(ctx, dir, func() error {
		t.Fatal("second caller bypassed held service lock")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first lock caller failed: %v", err)
	}
}

func TestParseExpectedEndpointsAndVerifyPID(t *testing.T) {
	cfg := []byte(`{"inbounds":[
		{"type":"vless","listen":"0.0.0.0","listen_port":443},
		{"type":"hysteria2","listen":"::","listen_port":8443},
		{"type":"shadowsocks","network":"udp","listen":"127.0.0.1","listen_port":9000},
		{"type":"mixed","listen":"[::1]","listen_port":1080}
	]}`)
	eps := ParseExpectedEndpoints(cfg)
	want := []ExpectedEndpoint{
		{Proto: "tcp", Listen: "0.0.0.0", Port: 443},
		{Proto: "udp", Listen: "::", Port: 8443},
		{Proto: "udp", Listen: "127.0.0.1", Port: 9000},
		{Proto: "tcp", Listen: "::1", Port: 1080},
	}
	if len(eps) != len(want) {
		t.Fatalf("want %+v, got %+v", want, eps)
	}
	for i := range want {
		if eps[i] != want[i] {
			t.Fatalf("endpoint %d: want %+v, got %+v", i, want[i], eps[i])
		}
	}

	procRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procRoot, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	fdDir := filepath.Join(procRoot, "100", "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink("socket:[1001]", filepath.Join(fdDir, "0"))
	_ = os.Symlink("socket:[1002]", filepath.Join(fdDir, "1"))

	tcpTable := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 1001 1 0 100 0",
	}, "\n") + "\n"
	udp6Table := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000000000000000000000000000:20FB 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000   998        0 1002 2 0 0",
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(procRoot, "net", "tcp"), []byte(tcpTable), 0o600)
	_ = os.WriteFile(filepath.Join(procRoot, "net", "udp6"), []byte(udp6Table), 0o600)

	readyCfg := []byte(`{"inbounds":[
		{"type":"vless","listen":"0.0.0.0","listen_port":443},
		{"type":"hysteria2","listen":"::","listen_port":8443}
	]}`)
	err := VerifySingBoxReady(context.Background(), procRoot, readyCfg, 10*time.Millisecond, func(context.Context) (string, string, int, error) {
		return "active", "running", 100, nil
	}, func(string) error { return nil })
	if err != nil {
		t.Fatalf("expected ready check pass, got %v", err)
	}

	if err := DefaultVerifySingBoxActive(context.Background(), procRoot, readyCfg, true); err != nil {
		t.Fatalf("expected quotaPaused verify to return nil, got %v", err)
	}
}

func TestApplySingBoxConfigRollbackAndReconcileSafety(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	provPath := filepath.Join(dir, "prov.json")
	crtPath := filepath.Join(dir, "hy2.crt")
	keyPath := filepath.Join(dir, "hy2.key")
	prevCfg := []byte(`{"inbounds":[{"type":"vless"}]}`)
	prevProv := []byte(`{"config_sha256":"old"}` + "\n")
	dualProv := []byte(`{"config_sha256":"new","prev_config_sha256":"old"}` + "\n")
	finalProv := []byte(`{"config_sha256":"new"}` + "\n")
	desiredCfg := []byte(`{"inbounds":[{"type":"hysteria2","tls":{"server_name":"a.example","certificate_path":"` + filepath.ToSlash(crtPath) + `","key_path":"` + filepath.ToSlash(keyPath) + `"}}]}`)

	if err := os.WriteFile(cfgPath, prevCfg, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provPath, prevProv, 0o600); err != nil {
		t.Fatal(err)
	}

	pairs, err := StageMissingHY2Pairs(desiredCfg)
	if err != nil || len(pairs) != 1 {
		t.Fatalf("expected 1 staged HY2 pair, got %d err=%v", len(pairs), err)
	}

	// 1. Check failure leaves all live files untouched.
	err = ApplySingBoxConfig(context.Background(), SingBoxApplySpec{
		ConfigPath:      cfgPath,
		ProvenancePath:  provPath,
		PrevConfig:      prevCfg,
		HadPrevConfig:   true,
		PrevManifest:    prevProv,
		HadPrevManifest: true,
		DesiredConfig:   desiredCfg,
		DualManifest:    dualProv,
		FinalManifest:   finalProv,
		HY2Pairs:        pairs,
		CheckFn:         func(context.Context, string) error { return errors.New("bad cfg") },
	})
	if err == nil {
		t.Fatal("expected check error")
	}
	if _, err := os.Stat(crtPath); !os.IsNotExist(err) {
		t.Fatalf("expected hy2.crt untouched on check fail, err=%v", err)
	}

	// 2. Restart failure rolls back config, manifest, and HY2 files, then restarts prev config.
	restarts := 0
	errRestart := errors.New("restart boom")
	err = ApplySingBoxConfig(context.Background(), SingBoxApplySpec{
		ConfigPath:      cfgPath,
		ProvenancePath:  provPath,
		PrevConfig:      prevCfg,
		HadPrevConfig:   true,
		PrevManifest:    prevProv,
		HadPrevManifest: true,
		DesiredConfig:   desiredCfg,
		DualManifest:    dualProv,
		FinalManifest:   finalProv,
		HY2Pairs:        pairs,
		CheckFn:         func(context.Context, string) error { return nil },
		RestartFn: func(context.Context) error {
			restarts++
			if restarts == 1 {
				return errRestart
			}
			return nil
		},
		VerifyReadyFn: func(context.Context, []byte) error { return nil },
	})
	if !errors.Is(err, errRestart) || errors.Is(err, ErrStateReconcileRequired) || restarts != 2 {
		t.Fatalf("expected clean rollback with 2 restarts, got restarts=%d err=%v", restarts, err)
	}
	if b, _ := os.ReadFile(cfgPath); !bytes.Equal(b, prevCfg) {
		t.Fatalf("expected config restored, got %q", string(b))
	}
	if b, _ := os.ReadFile(provPath); !bytes.Equal(b, prevProv) {
		t.Fatalf("expected manifest restored, got %q", string(b))
	}
	if _, err := os.Stat(crtPath); !os.IsNotExist(err) {
		t.Fatalf("expected hy2.crt removed on rollback, err=%v", err)
	}

	// 3. Config restore failure keeps dual manifest + HY2 TLS material and returns ErrStateReconcileRequired.
	chownCalls := 0
	errRestore := errors.New("restore chown boom")
	restarts = 0
	err = ApplySingBoxConfig(context.Background(), SingBoxApplySpec{
		ConfigPath:      cfgPath,
		ProvenancePath:  provPath,
		PrevConfig:      prevCfg,
		HadPrevConfig:   true,
		PrevManifest:    prevProv,
		HadPrevManifest: true,
		DesiredConfig:   desiredCfg,
		DualManifest:    dualProv,
		FinalManifest:   finalProv,
		HY2Pairs:        pairs,
		SkipCheck:       true,
		ChownConfigFn: func(string) error {
			chownCalls++
			if chownCalls >= 3 {
				return errRestore
			}
			return nil
		},
		RestartFn: func(context.Context) error {
			restarts++
			return errRestart
		},
		VerifyReadyFn: func(context.Context, []byte) error { return nil },
	})
	if !errors.Is(err, ErrStateReconcileRequired) || !errors.Is(err, errRestart) || !errors.Is(err, errRestore) {
		t.Fatalf("expected ErrStateReconcileRequired + restart + restore errors, got %v", err)
	}
	if restarts != 1 {
		t.Fatalf("must skip recovery restart when config restore fails, got %d", restarts)
	}
	if b, _ := os.ReadFile(provPath); !bytes.Equal(b, dualProv) {
		t.Fatalf("expected dual manifest preserved, got %q", string(b))
	}
	if b, _ := os.ReadFile(crtPath); !bytes.Equal(b, pairs[0].CertPEM) {
		t.Fatalf("expected hy2.crt preserved for unrecovered config")
	}

	// 4. Single-manifest path (nodeagent): config restore failure preserves finalProv
	// so provenance still matches the unrecovered config on disk.
	_ = os.WriteFile(cfgPath, prevCfg, 0o640)
	_ = os.WriteFile(provPath, prevProv, 0o600)
	chownCalls = 0
	restarts = 0
	err = ApplySingBoxConfig(context.Background(), SingBoxApplySpec{
		ConfigPath:      cfgPath,
		ProvenancePath:  provPath,
		PrevConfig:      prevCfg,
		HadPrevConfig:   true,
		PrevManifest:    prevProv,
		HadPrevManifest: true,
		DesiredConfig:   desiredCfg,
		FinalManifest:   finalProv,
		SkipCheck:       true,
		ChownConfigFn: func(string) error {
			chownCalls++
			if chownCalls >= 2 {
				return errRestore
			}
			return nil
		},
		RestartFn: func(context.Context) error {
			restarts++
			return errRestart
		},
		VerifyReadyFn: func(context.Context, []byte) error { return nil },
	})
	if !errors.Is(err, ErrStateReconcileRequired) || !errors.Is(err, errRestart) || !errors.Is(err, errRestore) {
		t.Fatalf("expected single-manifest ErrStateReconcileRequired + restart + restore errors, got %v", err)
	}
	if restarts != 1 {
		t.Fatalf("single-manifest must skip recovery restart when config restore fails, got %d", restarts)
	}
	if b, _ := os.ReadFile(provPath); !bytes.Equal(b, finalProv) {
		t.Fatalf("expected final manifest preserved for unrecovered config, got %q", string(b))
	}
}
