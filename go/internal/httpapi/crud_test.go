package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func postJSON(srv *Server, path, body string) (int, map[string]any) {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestPostAddNodeRejectsDuplicateNameBeforeProvisioning(t *testing.T) {
	srv := NewServer(t.TempDir())
	if err := srv.nodes.Add(core.Node{Name: "dup", Host: "203.0.113.10", Port: 443}); err != nil {
		t.Fatal(err)
	}
	code, out := postJSON(srv, "/api/addnode", `{"name":"dup","host":"203.0.113.11","password":"x"}`)
	if code != http.StatusConflict || out["code"] != "NODE_EXISTS" {
		t.Fatalf("expected 409 NODE_EXISTS, got %d %+v", code, out)
	}
	if err := srv.nodes.Add(core.Node{Name: "hk-HY2", Host: "203.0.113.12", Port: 443, Type: "hysteria2"}); err != nil {
		t.Fatal(err)
	}
	code, out = postJSON(srv, "/api/addnode", `{"name":"hk","host":"203.0.113.13","password":"x"}`)
	if code != http.StatusConflict || out["code"] != "NODE_EXISTS" {
		t.Fatalf("companion HY2 name collision must be rejected, got %d %+v", code, out)
	}
}

func TestPostEditNodePersistsCountryRoleAndRenamesCompanion(t *testing.T) {
	srv := NewServer(t.TempDir())
	if err := srv.nodes.Add(core.Node{Name: "sv", Host: "198.51.100.10", Port: 443, Type: "vless", Role: "standalone", Country: "HK"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.nodes.Add(core.Node{Name: "sv-HY2", Host: "198.51.100.10", Port: 443, Type: "hysteria2"}); err != nil {
		t.Fatal(err)
	}
	code, out := postJSON(srv, "/api/editnode", `{"name":"sv","new_name":"sv2","country":"US","role":"relay"}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("edit failed: %d %+v", code, out)
	}
	primary, found, _ := srv.nodes.Get("sv2")
	if !found || primary.Country != "US" || primary.Role != "relay" {
		t.Fatalf("edit did not persist country/role/name: %+v found=%v", primary, found)
	}
	companion, found, _ := srv.nodes.Get("sv2-HY2")
	if !found || companion.Name != "sv2-HY2" {
		t.Fatalf("companion HY2 was not renamed: %+v found=%v", companion, found)
	}
	if _, oldFound, _ := srv.nodes.Get("sv-HY2"); oldFound {
		t.Fatal("stale companion name still present")
	}
}

func TestPostRemoveNodeCascadesAndStopsLastLocalDataPlane(t *testing.T) {
	srv := NewServer(t.TempDir())
	if err := srv.nodes.Add(core.Node{Name: "sv", Host: "198.51.100.10", Port: 443, Type: "vless", Local: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := srv.nodes.Add(core.Node{Name: "sv-HY2", Host: "198.51.100.10", Port: 443, Type: "hysteria2", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := srv.nodes.Add(core.Node{Name: "jp", Host: "198.51.100.20", Port: 443, Type: "vless"}); err != nil {
		t.Fatal(err)
	}

	code, out := postJSON(srv, "/api/removenode", `{"name":"sv"}`)
	if code != http.StatusConflict || out["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("expected 409 confirmation required, got %d %+v", code, out)
	}

	origStop := stopSingBoxFn
	origApply := singBoxCheckFn
	t.Cleanup(func() { stopSingBoxFn = origStop; singBoxCheckFn = origApply })
	stopCalls := 0
	stopSingBoxFn = func(context.Context, string) error { stopCalls++; return nil }
	singBoxCheckFn = func(context.Context, string, string) error { return nil }

	code, out = postJSON(srv, "/api/removenode", `{"name":"sv","cleanup_confirmed":true}`)
	if code != http.StatusOK || out["ok"] != true || out["config_sync"] != "stopped_local" {
		t.Fatalf("expected stopped_local success, got %d %+v", code, out)
	}
	if stopCalls != 1 {
		t.Fatalf("expected sing-box stop when last local server removed, got %d", stopCalls)
	}
	nodes, _ := srv.nodes.List()
	if len(nodes) != 1 || nodes[0].Name != "jp" {
		t.Fatalf("expected primary+companion removed and other server kept, got %+v", nodes)
	}

	// Stop failure must roll back the deletion so the live service is never orphaned.
	if err := srv.nodes.Add(core.Node{Name: "only", Host: "198.51.100.30", Port: 443, Type: "vless", Local: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	stopSingBoxFn = func(context.Context, string) error { return context.DeadlineExceeded }
	code, out = postJSON(srv, "/api/removenode", `{"name":"only","cleanup_confirmed":true}`)
	if code != http.StatusInternalServerError || out["ok"] != false {
		t.Fatalf("expected 500 on stop failure, got %d %+v", code, out)
	}
	if _, found, _ := srv.nodes.Get("only"); !found {
		t.Fatal("node must be restored when data-plane stop fails")
	}
}
