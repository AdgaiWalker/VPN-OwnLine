package core

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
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

func TestNodeManagerPreservesUnknownLegacyPythonFieldsAndDefaultEnabledTrue(t *testing.T) {
	dir := t.TempDir()
	// Exact shape of live walker-sv VLESS node (omits "enabled"!) + companion HY2 node sharing group_id
	seed := `[
		{
			"name": "legacy-us",
			"host": "203.0.113.55",
			"port": 443,
			"role": "exit",
			"group_id": "grp-sv-1",
			"local": true,
			"hy2_enabled": true,
			"warp_enabled": false,
			"control_secret": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			"provenance_id": "legacy-us-prov",
			"ssh_user": "ubuntu",
			"ssh_port": 2222,
			"os": "linux",
			"warp": {"enabled": false, "server_port": 40000},
			"hy2": {"enabled": true, "port": 443},
			"custom_future_field": "preserve-me"
		},
		{
			"name": "legacy-us-HY2",
			"host": "203.0.113.55",
			"port": 443,
			"role": "exit",
			"type": "hysteria2",
			"group_id": "grp-sv-1",
			"local": true,
			"enabled": true,
			"password": "hy2-pass-value",
			"obfs_password": "hy2-obfs-value"
		}
	]`
	nodesPath := filepath.Join(dir, "nodes.json")
	if err := os.WriteFile(nodesPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	nm := NewNodeManager(dir)
	loaded, err := nm.List()
	if err != nil || len(loaded) != 2 {
		t.Fatalf("List failed: len=%d err=%v", len(loaded), err)
	}
	if !loaded[0].Enabled {
		t.Fatalf("omitted enabled field MUST default to true for live Python nodes.json compatibility")
	}
	if loaded[0].GroupID != "grp-sv-1" || !loaded[0].Local {
		t.Fatalf("expected group_id and local preserved, got %+v", loaded[0])
	}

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
	if len(persisted) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(persisted))
	}
	first := persisted[0]
	for _, key := range []string{"control_secret", "provenance_id", "ssh_user", "ssh_port", "os", "warp", "hy2", "group_id", "custom_future_field"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("legacy field %q was dropped on round-trip: %+v", key, first)
		}
	}
	if first["display_name"] != "US West Updated" {
		t.Fatalf("expected updated display_name, got %v", first["display_name"])
	}
}

func TestRelayBindSwitchUnbindAutoPairAndSettingsSeed(t *testing.T) {
	dir := t.TempDir()
	nm := NewNodeManager(dir)
	ss := NewSettingsStore(dir)

	if err := nm.Add(Node{Name: "cn-relay", Host: "198.51.100.1", Port: 8443, Role: "relay", Type: "vless", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := nm.Add(Node{Name: "us-exit-1", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless", UUID: "u1", PublicKey: "p1", ShortID: "s1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := nm.Add(Node{Name: "jp-exit-2", Host: "203.0.113.20", Port: 443, Role: "exit", Type: "vless", UUID: "u2", PublicKey: "p2", ShortID: "s2", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	ap, err := nm.AutoPairRelay()
	if err != nil || ap["paired"] != true || ap["active_target"] != "203.0.113.10" {
		t.Fatalf("AutoPairRelay unexpected: %+v err=%v", ap, err)
	}
	sw, err := nm.SwitchRelay("cn-relay", "jp-exit-2")
	if err != nil || sw["active_target"] != "203.0.113.20" {
		t.Fatalf("SwitchRelay unexpected: %+v err=%v", sw, err)
	}
	ub, err := nm.UnbindRelay("cn-relay")
	if err != nil || ub["unbound"] != true {
		t.Fatalf("UnbindRelay unexpected: %+v err=%v", ub, err)
	}

	seeded, err := ss.Seed(nm, SeedOptions{PubIP: "203.0.113.10", Domain: "v.example.com", SubPort: 8443, RequireInitPass: true})
	if err != nil || seeded["ok"] != true {
		t.Fatalf("Seed failed: %+v err=%v", seeded, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".initial-password-required")); err != nil {
		t.Fatalf("expected .initial-password-required marker: %v", err)
	}

	certPEM, keyPEM, err := GenerateSelfSignedCertPEM("www.apple.com")
	if err != nil {
		t.Fatalf("GenerateSelfSignedCertPEM failed: %v", err)
	}
	blk, _ := pem.Decode(certPEM)
	if blk == nil {
		t.Fatal("failed to decode cert PEM")
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil || cert.Subject.CommonName != "www.apple.com" {
		t.Fatalf("unexpected cert: %v", err)
	}
	if len(keyPEM) < 1000 {
		t.Fatalf("expected >= 2048-bit RSA key PEM, got %d bytes", len(keyPEM))
	}
}

func TestRemoveServerCascadesCompanionProtocolsByHost(t *testing.T) {
	nm := NewNodeManager(t.TempDir())
	if err := nm.Add(Node{Name: "sv", Host: "203.0.113.10", Port: 443}); err != nil {
		t.Fatal(err)
	}
	if err := nm.Add(Node{Name: "sv-HY2", Host: "203.0.113.10", Port: 443, Type: "hysteria2"}); err != nil {
		t.Fatal(err)
	}
	if err := nm.Add(Node{Name: "jp", Host: "203.0.113.20", Port: 443}); err != nil {
		t.Fatal(err)
	}
	if err := nm.Add(Node{Name: "relay", Host: "203.0.113.30", Port: 443, Role: "relay", Landing: &LandingTarget{Name: "sv", Host: "203.0.113.10", Port: 443}, LandingPolicy: map[string]any{"active_target": "203.0.113.10"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := nm.RemoveServer("sv", false); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("expected confirmation guard, got %v", err)
	}
	removed, err := nm.RemoveServer("sv", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 || removed[0] != "sv" || removed[1] != "sv-HY2" {
		t.Fatalf("expected primary+companion removed, got %v", removed)
	}
	nodes, err := nm.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Name != "jp" || nodes[1].Name != "relay" {
		t.Fatalf("expected different-host nodes to remain, got %+v", nodes)
	}
	if nodes[1].Landing != nil || nodes[1].LandingPolicy != nil {
		t.Fatalf("relay binding to removed server must be cleared, got %+v", nodes[1])
	}
	if _, err := nm.RemoveServer("missing", true); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("expected ErrNodeNotFound, got %v", err)
	}
}

func TestAddBatchRejectsCompanionConflictAtomically(t *testing.T) {
	nm := NewNodeManager(t.TempDir())
	if err := nm.Add(Node{Name: "new-HY2", Host: "prior"}); err != nil {
		t.Fatal(err)
	}
	err := nm.AddBatch([]Node{{Name: "new", Host: "next"}, {Name: "new-HY2", Host: "next"}})
	if !errors.Is(err, ErrNodeExists) {
		t.Fatalf("unexpected batch outcome: %v", err)
	}
	nodes, err := nm.List()
	if err != nil || len(nodes) != 1 || nodes[0].Host != "prior" {
		t.Fatal("partial node batch was committed")
	}
}

func TestWriterCannotBeLostDuringRollback(t *testing.T) {
	d := t.TempDir()
	nm, other := NewNodeManager(d), NewNodeManager(d)
	if err := nm.Add(Node{Name: "original", Host: "before"}); err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	done := make(chan error, 1)
	err := nm.WithExclusive(func(tx *NodeManager) error {
		before, err := tx.List()
		if err != nil {
			return err
		}
		if _, err := tx.Edit("original", func(n *Node) error { n.Host = "pending"; return nil }); err != nil {
			return err
		}
		go func() { close(ready); done <- other.Add(Node{Name: "added", Host: "concurrent"}) }()
		<-ready
		return tx.SaveAll(before)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	nodes, err := nm.List()
	if err != nil || len(nodes) != 2 || nodes[0].Host != "before" || nodes[1].Name != "added" {
		t.Fatal("rollback lost concurrent update")
	}
}
