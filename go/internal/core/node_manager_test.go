package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNodeManagerCRUDAndConfirmationRedline(t *testing.T) {
	nm := NewNodeManager(t.TempDir())
	nodes, err := nm.List()
	if err != nil || len(nodes) != 0 {
		t.Fatalf("expected empty list, got len=%d err=%v", len(nodes), err)
	}

	if err := nm.Upsert(Node{Name: "us-west", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	n, ok, err := nm.Get("us-west")
	if err != nil || !ok || n.Host != "203.0.113.10" {
		t.Fatalf("Get failed: ok=%v node=%+v err=%v", ok, n, err)
	}

	// Unconfirmed delete must be rejected.
	if err := nm.Remove("us-west", false); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("expected ErrConfirmationRequired, got %v", err)
	}
	if err := nm.Remove("us-west", true); err != nil {
		t.Fatalf("confirmed Remove failed: %v", err)
	}
	nodes, _ = nm.List()
	if len(nodes) != 0 {
		t.Fatalf("expected 0 nodes after confirmed delete")
	}
}

func TestNodeManagerPreservesUnknownLegacyPythonFields(t *testing.T) {
	dir := t.TempDir()
	seed := `[{
		"name": "legacy-us",
		"host": "203.0.113.55",
		"port": 443,
		"role": "exit",
		"type": "vless",
		"enabled": true,
		"control_secret": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"provenance_id": "legacy-us-prov",
		"ssh_user": "ubuntu",
		"ssh_port": 2222,
		"os": "linux",
		"warp": {"enabled": true, "server_port": 40000},
		"hy2": {"enabled": true, "port": 443}
	}]`
	nodesPath := filepath.Join(dir, "nodes.json")
	if err := os.WriteFile(nodesPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	nm := NewNodeManager(dir)
	if _, err := nm.Edit("legacy-us", func(n *Node) error {
		n.DisplayName = "US West Updated"
		return nil
	}); err != nil {
		t.Fatalf("Edit failed: %v", err)
	}
	if err := nm.Upsert(Node{Name: "second-node", Host: "198.51.100.2", Port: 443, Role: "exit", Type: "vless", Enabled: true}); err != nil {
		t.Fatalf("Upsert failed: %v", err)
	}

	raw, err := os.ReadFile(nodesPath)
	if err != nil {
		t.Fatal(err)
	}
	var persisted []map[string]any
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(persisted))
	}
	first := persisted[0]
	for _, key := range []string{"control_secret", "provenance_id", "ssh_user", "ssh_port", "os", "warp", "hy2"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("legacy field %q was dropped on round-trip: %+v", key, first)
		}
	}
	if first["display_name"] != "US West Updated" {
		t.Fatalf("expected updated display_name, got %v", first["display_name"])
	}
}
