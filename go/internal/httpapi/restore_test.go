package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestPostRestoreRemoteNodesReportsManualConfig(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	body := `{"nodes":[{"name":"n1","host":"203.0.113.10","port":443,"type":"vless","local":false,"enabled":true}],"sub_token":"0123456789abcdef0123456789abcdef"}`
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/restore", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status %d body %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["ok"] != true {
		t.Fatalf("restore not ok: %v", payload)
	}
	if payload["config_sync"] != "remote_manual_required" {
		t.Fatalf("expected remote_manual_required, got %v", payload["config_sync"])
	}
	if payload["restored_count"] != float64(1) {
		t.Fatalf("unexpected restored_count %v", payload["restored_count"])
	}
	n, found, err := srv.nodes.Get("n1")
	if err != nil || !found || n.Host != "203.0.113.10" || n.Port != 443 {
		t.Fatalf("restored node not persisted correctly: found=%v err=%v node=%+v", found, err, n)
	}
}

func TestPostRestoreRejectsInvalidPayload(t *testing.T) {
	srv := NewServer(t.TempDir())
	for _, body := range []string{
		`{"nodes":[]}`,
		`{"nodes":[{"host":"203.0.113.10","port":70000}]}`,
		`{"nodes":[{"host":"203.0.113.10","port":443}],"sub_token":"not-hex"}`,
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/restore", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s expected 400, got %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestPostRestoreIdenticalLocalNodesSkipsRestart(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	node := core.Node{
		Name: "sv-local", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		Local: true, Enabled: true,
	}
	if err := srv.nodes.Add(node); err != nil {
		t.Fatal(err)
	}
	origRestart := restartSingBoxFn
	origVerify := verifySingBoxActiveFn
	verifySingBoxActiveFn = func(context.Context, string, []byte) error { return nil }
	t.Cleanup(func() { restartSingBoxFn = origRestart; verifySingBoxActiveFn = origVerify })
	restarts := 0
	restartSingBoxFn = func(context.Context, string) error { restarts++; return nil }

	body, _ := json.Marshal(map[string]any{"nodes": []core.Node{node}})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/restore", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status %d body %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["config_sync"] != "unchanged_local" {
		t.Fatalf("identical restore must skip data-plane apply, got %v", payload["config_sync"])
	}
	if restarts != 0 {
		t.Fatalf("identical restore must not restart sing-box, restarts=%d", restarts)
	}
}
