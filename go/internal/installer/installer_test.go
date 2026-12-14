package installer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
)

func TestParseArgsAndSetupStdin(t *testing.T) {
	job := strings.Repeat("a", 32)
	tok := strings.Repeat("b", 64)
	hash := "$2a$10$" + strings.Repeat("c", 53)
	in := strings.Join([]string{job, tok, hash, "demo.example.com", "198.51.100.1"}, "\n") + "\n"

	cfg, err := ParseArgs([]string{"--setup-stdin", "--tls-internal", "--repo", "/tmp/r"}, strings.NewReader(in))
	if err != nil {
		t.Fatalf("ParseArgs failed: %v", err)
	}
	if cfg.SetupJob != job || cfg.SetupToken != tok || cfg.SetupHash != hash || cfg.Domain != "demo.example.com" || cfg.SetupPublicIP != "198.51.100.1" || !cfg.TLSInternal || cfg.RepoDir != "/tmp/r" {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}

	_, err = ParseArgs([]string{"--setup-stdin"}, strings.NewReader("bad\n"))
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 2 {
		t.Fatalf("expected exit code 2 for invalid stdin, got: %v", err)
	}

	cfg2, err := ParseArgs([]string{"example.org", "--dry-run"}, nil)
	if err != nil || cfg2.Domain != "example.org" || !cfg2.DryRun {
		t.Fatalf("positional domain parse failed: %+v, err=%v", cfg2, err)
	}
}

func TestCheckInstallationConflict(t *testing.T) {
	root := t.TempDir()
	inactive := func(string) bool { return false }

	if msg, conflict := CheckInstallationConflict(root, inactive); conflict {
		t.Fatalf("expected blank root to have no conflict, got %q", msg)
	}

	caddyPath := filepath.Join(root, "etc", "caddy", "Caddyfile")
	if err := os.MkdirAll(filepath.Dir(caddyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caddyPath, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, conflict := CheckInstallationConflict(root, inactive)
	if !conflict || !strings.Contains(msg, "/etc/caddy/Caddyfile") {
		t.Fatalf("expected /etc/caddy/Caddyfile conflict, got conflict=%v msg=%q", conflict, msg)
	}
	_ = os.Remove(caddyPath)

	activeSingBox := func(svc string) bool { return svc == "sing-box" }
	msg, conflict = CheckInstallationConflict(root, activeSingBox)
	if !conflict || !strings.Contains(msg, "sing-box") {
		t.Fatalf("expected sing-box active conflict, got conflict=%v msg=%q", conflict, msg)
	}
}

func TestCheckDeliveryHTTPStatusAndStrictTLS(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/s/secret-token" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()

	code, err := CheckDeliveryHTTPStatus(context.Background(), ts.URL+"/s/secret-token", "")
	if err != nil || code != 200 {
		t.Fatalf("expected 200, got code=%d err=%v", code, err)
	}

	// Pin arbitrary hostname to test server IP:port
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	code, err = CheckDeliveryHTTPStatus(context.Background(), "http://panel.invalid:"+port+"/", "panel.invalid:"+port+":127.0.0.1")
	if err != nil || code != 401 {
		t.Fatalf("expected pinned 401, got code=%d err=%v", code, err)
	}

	// Self-signed TLS server must fail strict TLS verification (never InsecureSkipVerify)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer tlsSrv.Close()
	if _, err := CheckDeliveryHTTPStatus(context.Background(), tlsSrv.URL, ""); err == nil {
		t.Fatal("expected strict TLS check to reject untrusted self-signed cert")
	}
}

func TestCheckDeliveryDNSMatches(t *testing.T) {
	lookup := func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("198.51.100.1")}, nil
	}
	if !CheckDeliveryDNSMatches(context.Background(), "example.test", "198.51.100.1", lookup) {
		t.Fatal("expected DNS match")
	}
	if CheckDeliveryDNSMatches(context.Background(), "example.test", "198.51.100.2", lookup) {
		t.Fatal("expected DNS mismatch")
	}
}

func TestVerifyFileHashAndExtractTarGzFile(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := []byte("caddy-binary-content")
	if err := tw.WriteHeader(&tar.Header{Name: "caddy", Mode: 0o755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()

	arc := filepath.Join(dir, "caddy.tar.gz")
	if err := os.WriteFile(arc, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	s256 := sha256.Sum256(buf.Bytes())
	s512 := sha512.Sum512(buf.Bytes())
	if ok, err := VerifyFileHash(arc, "sha256", hex.EncodeToString(s256[:])); err != nil || !ok {
		t.Fatalf("sha256 verify failed: ok=%v err=%v", ok, err)
	}
	if ok, err := VerifyFileHash(arc, "sha512", hex.EncodeToString(s512[:])); err != nil || !ok {
		t.Fatalf("sha512 verify failed: ok=%v err=%v", ok, err)
	}
	dest := filepath.Join(dir, "out", "caddy")
	if err := ExtractTarGzFile(arc, "caddy", dest, 0o755); err != nil {
		t.Fatalf("ExtractTarGzFile failed: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("extracted content mismatch: %q err=%v", string(got), err)
	}
}

func TestCanonicalCaddyfileStealthInvariants(t *testing.T) {
	cfg := httpapi.RenderCanonicalCaddyfile("v.example.com", "$2a$10$hash", "job123", false)
	for _, want := range []string{"handle_errors {", "header -Server", "handle_path /api/*", "# ownline-managed-password-v1"} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("canonical Caddyfile missing %q", want)
		}
	}
	if strings.Contains(cfg, ":80 {") {
		t.Fatal("canonical Caddyfile must not bind plaintext :80")
	}
}
