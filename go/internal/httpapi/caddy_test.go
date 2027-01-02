package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"golang.org/x/crypto/bcrypt"
)

func TestUpdateCaddyCredentialsPreservesLiteralBcryptHash(t *testing.T) {
	origCost := bcryptCost
	origReload := reloadCaddyFn
	bcryptCost = bcrypt.MinCost
	reloadCaddyFn = func(context.Context, string) error { return nil }
	t.Cleanup(func() {
		bcryptCost = origCost
		reloadCaddyFn = origReload
	})

	dir := t.TempDir()
	caddyPath := filepath.Join(dir, "Caddyfile")

	oldPass := "OldStrongPass!2026"
	newPass := "NewStrongPass#2026"
	oldHash, err := bcrypt.GenerateFromPassword([]byte(oldPass), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash old pass: %v", err)
	}
	initial := render.RenderCanonicalCaddyfile("198.51.100.10", string(oldHash), "test-job", true)
	if err := os.WriteFile(caddyPath, []byte(initial), 0o640); err != nil {
		t.Fatalf("write caddyfile: %v", err)
	}

	user, err := updateCaddyCredentials(context.Background(), dir, caddyPath, oldPass, newPass, "dora")
	if err != nil {
		t.Fatalf("updateCaddyCredentials failed: %v", err)
	}
	if user != "dora" {
		t.Fatalf("expected user dora, got %q", user)
	}

	updatedBytes, err := os.ReadFile(caddyPath)
	if err != nil {
		t.Fatalf("read updated caddyfile: %v", err)
	}
	updated := string(updatedBytes)
	matches := caddyBasicAuthRe.FindAllStringSubmatch(updated, -1)
	if len(matches) != 6 {
		t.Fatalf("expected 6 valid basic_auth blocks after update, got %d:\n%s", len(matches), updated)
	}
	if !strings.Contains(updated, "@immutableAssets path /assets/*.js /assets/*.css") {
		t.Fatalf("expected @immutableAssets matcher in Caddyfile:\n%s", updated)
	}
	if !strings.Contains(updated, `header Cache-Control "public, max-age=31536000, immutable"`) {
		t.Fatalf("expected immutable Cache-Control header in Caddyfile:\n%s", updated)
	}
	idxImm := strings.Index(updated, "handle @immutableAssets {")
	idxNext := strings.Index(updated[idxImm:], "\n\thandle {")
	if idxImm < 0 || idxNext < 0 || strings.Contains(updated[idxImm:idxImm+idxNext], "/password-gate") {
		t.Fatalf("@immutableAssets must NOT use forward_auth /password-gate so /change-password can load shared chunks")
	}
	for i, m := range matches {
		if m[2] != "dora" {
			t.Fatalf("block %d user=%q want dora", i, m[2])
		}
		if err := bcrypt.CompareHashAndPassword([]byte(m[3]), []byte(newPass)); err != nil {
			t.Fatalf("block %d hash failed to verify new password (bcrypt '$' expansion regression?): %v (hash=%q)", i, err, m[3])
		}
		if err := bcrypt.CompareHashAndPassword([]byte(m[3]), []byte(oldPass)); err == nil {
			t.Fatalf("block %d hash unexpectedly still matches old password", i)
		}
	}
}

func TestValidateAndReloadCaddyRollsBackOnReloadFailure(t *testing.T) {
	origReload := reloadCaddyFn
	reloadCaddyFn = func(context.Context, string) error { return errors.New("simulated reload failure") }
	t.Cleanup(func() { reloadCaddyFn = origReload })

	dir := t.TempDir()
	caddyPath := filepath.Join(dir, "Caddyfile")
	oldHash, _ := bcrypt.GenerateFromPassword([]byte("OldPass123456!"), bcrypt.MinCost)
	original := render.RenderCanonicalCaddyfile("old.example.com", string(oldHash), "job1", false)
	if err := os.WriteFile(caddyPath, []byte(original), 0o640); err != nil {
		t.Fatalf("write original: %v", err)
	}

	desired := strings.ReplaceAll(original, "old.example.com", "new.example.com")
	if err := validateAndReloadCaddy(context.Background(), dir, caddyPath, []byte(desired)); err == nil {
		t.Fatalf("expected error when reload fails")
	}
	after, err := os.ReadFile(caddyPath)
	if err != nil {
		t.Fatalf("read after rollback: %v", err)
	}
	if string(after) != original {
		t.Fatalf("expected caddyfile rolled back to original")
	}

	// When no previous Caddyfile existed, a failed reload must remove the newly created file.
	newPath := filepath.Join(dir, "Caddyfile.new")
	if err := validateAndReloadCaddy(context.Background(), dir, newPath, []byte(desired)); err == nil {
		t.Fatalf("expected error when reload fails on new caddyfile")
	}
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatalf("expected newly created caddyfile removed on rollback, got err=%v", err)
	}
}

func TestHandlePostDomainChangeUpdatesDomainAndStripsTLSInternal(t *testing.T) {
	origReload := reloadCaddyFn
	reloadCaddyFn = func(context.Context, string) error { return nil }
	t.Cleanup(func() { reloadCaddyFn = origReload })

	dir := t.TempDir()
	caddyPath := filepath.Join(dir, "Caddyfile")
	t.Setenv("LADDER_CADDYFILE", caddyPath)

	oldHash, _ := bcrypt.GenerateFromPassword([]byte("OldPass123456!"), bcrypt.MinCost)
	initial := render.RenderCanonicalCaddyfile("198.51.100.10", string(oldHash), "job1", true)
	if err := os.WriteFile(caddyPath, []byte(initial), 0o640); err != nil {
		t.Fatalf("write initial: %v", err)
	}

	srv := NewServer(dir)

	// Switch IP -> custom domain: must strip tls internal
	body, _ := json.Marshal(map[string]any{"domain": "panel.example.com"})
	req := httptest.NewRequest(http.MethodPost, "/api/domain/change", bytes.NewReader(body))
	req.Host = "127.0.0.1:8099"
	req.Header.Set("Origin", "http://127.0.0.1:8099")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("domain change status=%d body=%s", rec.Code, rec.Body.String())
	}
	cfgAfterDomain, _ := os.ReadFile(caddyPath)
	if !strings.Contains(string(cfgAfterDomain), "https://panel.example.com:8443 {") {
		t.Fatalf("expected updated domain in Caddyfile:\n%s", cfgAfterDomain)
	}
	if strings.Contains(string(cfgAfterDomain), "tls internal") {
		t.Fatalf("expected tls internal stripped for real custom domain:\n%s", cfgAfterDomain)
	}

	// Switch custom domain -> IP: must restore tls internal
	body2, _ := json.Marshal(map[string]any{"domain": "198.51.100.20"})
	req2 := httptest.NewRequest(http.MethodPost, "/api/domain/change", bytes.NewReader(body2))
	req2.Host = "127.0.0.1:8099"
	req2.Header.Set("Origin", "http://127.0.0.1:8099")
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("ip domain change status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	cfgAfterIP, _ := os.ReadFile(caddyPath)
	if !strings.Contains(string(cfgAfterIP), "https://198.51.100.20:8443 {") || !strings.Contains(string(cfgAfterIP), "tls internal") {
		t.Fatalf("expected IP site with tls internal:\n%s", cfgAfterIP)
	}
}

func TestValidateAndReloadCaddyAbortsOnReadError(t *testing.T) {
	origReload := reloadCaddyFn
	reloadCaddyFn = func(context.Context, string) error {
		t.Fatal("reload must not run when existing caddyfile cannot be read")
		return nil
	}
	t.Cleanup(func() { reloadCaddyFn = origReload })

	dir := t.TempDir()
	// Directory at caddyPath triggers non-ENOENT read error (EISDIR).
	caddyPath := filepath.Join(dir, "Caddyfile")
	if err := os.Mkdir(caddyPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := validateAndReloadCaddy(context.Background(), dir, caddyPath, []byte("https://example.com { }")); err == nil {
		t.Fatal("expected read error to abort")
	}
	fi, err := os.Stat(caddyPath)
	if err != nil || !fi.IsDir() {
		t.Fatalf("existing path must not be removed or replaced, err=%v", err)
	}
}

func TestValidateAndReloadCaddySecondaryReloadFailureRequiresReconcile(t *testing.T) {
	origReload := reloadCaddyFn
	errReload := errors.New("reload boom")
	reloadCalls := 0
	reloadCaddyFn = func(context.Context, string) error {
		reloadCalls++
		return errReload
	}
	t.Cleanup(func() { reloadCaddyFn = origReload })

	dir := t.TempDir()
	caddyPath := filepath.Join(dir, "Caddyfile")
	oldHash, _ := bcrypt.GenerateFromPassword([]byte("OldPass123456!"), bcrypt.MinCost)
	original := render.RenderCanonicalCaddyfile("old.example.com", string(oldHash), "job1", false)
	if err := os.WriteFile(caddyPath, []byte(original), 0o640); err != nil {
		t.Fatal(err)
	}
	desired := strings.ReplaceAll(original, "old.example.com", "new.example.com")
	err := validateAndReloadCaddy(context.Background(), dir, caddyPath, []byte(desired))
	if !errors.Is(err, errStateReconcileRequired) || !errors.Is(err, errReload) {
		t.Fatalf("expected errStateReconcileRequired + errReload, got %v", err)
	}
	if reloadCalls != 2 {
		t.Fatalf("expected 2 reload calls (apply + rollback), got %d", reloadCalls)
	}
}
