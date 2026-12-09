package main

import (
	"context"
	"net"
	"testing"
)

func TestDesktopAppBindings(t *testing.T) {
	app := NewApp()
	app.Startup(context.Background())

	doc := app.Doctor()
	if ok, _ := doc["ok"].(bool); !ok {
		t.Fatalf("expected Doctor ok=true, got %+v", doc)
	}
	if ready, _ := doc["contracts_ready"].(bool); !ready {
		t.Fatalf("expected contracts_ready=true, got %+v", doc)
	}

	parsed := app.ParsePaste("ssh -p 2222 ubuntu@203.0.113.20\nPassword: Strong#Pass9988")
	if parsed.Host != "203.0.113.20" || parsed.Port != 2222 || parsed.Username != "ubuntu" || !parsed.HasSecret {
		t.Fatalf("unexpected ParsePaste result: %+v", parsed)
	}

	if weak := app.ValidatePassword("password1234"); weak.Valid || weak.Code != "ERR_WEAK_PASSWORD" {
		t.Fatalf("expected weak password rejection, got %+v", weak)
	}
	if strong := app.ValidatePassword("K9#mP2$vL7@qR4xW"); !strong.Valid {
		t.Fatalf("expected strong password accepted, got %+v", strong)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	probes := app.ProbePorts("127.0.0.1", port)
	if len(probes) != 5 || probes[0].Port != port || probes[0].Status != "open" {
		t.Fatalf("expected 5 probes with ssh port open, got %+v", probes)
	}

	if nodes := app.GetNodes(); len(nodes) != 0 {
		t.Fatalf("expected empty nodes list, got %+v", nodes)
	}
	if st := app.GetStatus(); st["service_active"] != false {
		t.Fatalf("unexpected status: %+v", st)
	}
	if qg := app.GetQuotaGuard(); qg["usage_fresh"] != false {
		t.Fatalf("unexpected quota guard: %+v", qg)
	}

	summary, err := app.VaultCreateHandle("ssh", map[string]string{
		"host":     "203.0.113.10",
		"username": "root",
		"password": "SecretValue123",
	})
	if err != nil || summary.Handle == "" {
		t.Fatalf("VaultCreateHandle failed: %v %+v", err, summary)
	}
	if len(app.VaultList()) != 1 {
		t.Fatalf("expected 1 vault handle")
	}
	app.Shutdown(context.Background())
	if len(app.VaultList()) != 0 {
		t.Fatalf("expected Shutdown to wipe all vault handles")
	}
}
