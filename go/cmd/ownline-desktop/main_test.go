package main

import (
	"encoding/json"
	"net"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

func TestDesktopAppBindings(t *testing.T) {
	app := NewApp()
	defer app.Shutdown()

	doc := app.Doctor()
	if doc["ok"] != true || doc["contracts_ready"] != true {
		t.Fatalf("unexpected Doctor result: %+v", doc)
	}

	ob, err := app.Onboarding()
	if err != nil || len(ob.VPSOptions) == 0 {
		t.Fatalf("Onboarding failed: %v / %+v", err, ob)
	}

	errSpec, found, err := app.LookupError("ERR_WEAK_PASSWORD")
	if err != nil || !found || errSpec.Title == "" {
		t.Fatalf("LookupError failed: found=%v err=%v spec=%+v", found, err, errSpec)
	}

	// ValidatePassword
	weak := app.ValidatePassword("12345678")
	if weak.Valid || weak.Code != sshkit.ErrWeakPassword {
		t.Fatalf("expected weak password rejection, got %+v", weak)
	}
	strong := app.ValidatePassword("OwnLine#Desktop2026")
	if !strong.Valid || strong.Code != "" {
		t.Fatalf("expected strong password acceptance, got %+v", strong)
	}

	// ParsePaste (must not serialize secret)
	parsed := app.ParsePaste("IP: 198.51.100.42\nuser: ubuntu\npassword: NeverSerializeMe!")
	if parsed.Host != "198.51.100.42" || !parsed.HasSecret {
		t.Fatalf("unexpected ParsePaste result: %+v", parsed)
	}
	parsedJSON, _ := json.Marshal(parsed)
	if strings.Contains(string(parsedJSON), "NeverSerializeMe!") {
		t.Fatalf("ParsePaste leaked password into JSON")
	}

	// ProbePorts against loopback TCP listener
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	tcpPort := ln.Addr().(*net.TCPAddr).Port
	probeRes := app.ProbePorts("127.0.0.1", tcpPort)
	if len(probeRes) != 5 || probeRes[0].Port != tcpPort || probeRes[0].Status != "open" {
		t.Fatalf("unexpected ProbePorts result: %+v", probeRes)
	}
	if len(app.GetNodes()) != 0 {
		t.Fatalf("expected empty GetNodes before binding")
	}
	if st := app.GetStatus(); st["connected"] != false {
		t.Fatalf("expected disconnected GetStatus, got %+v", st)
	}
	if qg := app.GetQuotaGuard(); qg["ok"] != false {
		t.Fatalf("expected unconfigured GetQuotaGuard, got %+v", qg)
	}

	// VaultCreateHandle -> VaultList -> VaultClear -> VaultClearAll -> Shutdown
	h1, err := app.VaultCreateHandle(vault.SlotSSH, map[string]string{
		"host":     "203.0.113.10",
		"username": "root",
		"password": "DesktopSecretValue#1",
	})
	if err != nil || !strings.HasPrefix(h1.Handle, "vh_") {
		t.Fatalf("VaultCreateHandle h1 failed: %v / %+v", err, h1)
	}
	h1JSON, _ := json.Marshal(h1)
	if strings.Contains(string(h1JSON), "DesktopSecretValue#1") {
		t.Fatalf("VaultCreateHandle leaked secret in summary JSON")
	}

	h2, err := app.VaultCreateHandle(vault.SlotPanelAuth, map[string]string{
		"username": "admin",
		"password": "PanelSecretValue#2",
	})
	if err != nil {
		t.Fatalf("VaultCreateHandle h2 failed: %v", err)
	}

	list := app.VaultList()
	if len(list) != 2 {
		t.Fatalf("expected 2 handles, got %d", len(list))
	}

	if !app.VaultClear(h1.Handle) {
		t.Fatalf("expected VaultClear(%s) to return true", h1.Handle)
	}
	if app.VaultClear(h1.Handle) {
		t.Fatalf("expected second VaultClear(%s) to return false", h1.Handle)
	}
	if len(app.VaultList()) != 1 {
		t.Fatalf("expected 1 handle remaining")
	}

	if cleared := app.VaultClearAll(); cleared != 1 {
		t.Fatalf("expected VaultClearAll to clear 1 handle, got %d", cleared)
	}
	if len(app.VaultList()) != 0 {
		t.Fatalf("expected 0 handles after VaultClearAll")
	}

	// Shutdown clears any remaining handles
	_, err = app.VaultCreateHandle(vault.SlotPanelAuth, map[string]string{
		"password": "PanelSecretValue#3",
	})
	if err != nil {
		t.Fatal(err)
	}
	app.Shutdown()
	if len(app.VaultList()) != 0 {
		t.Fatalf("expected 0 handles after Shutdown, got %d", len(app.VaultList()))
	}
	_ = h2
}
