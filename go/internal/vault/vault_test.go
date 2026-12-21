package vault

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestVaultLifecycleAndNoSecretLeakInSummary(t *testing.T) {
	now := time.Unix(1700000000, 0)
	v := New(WithClock(func() time.Time { return now }), WithTTL(5*time.Minute), WithMaxHandles(2))

	h1, err := v.CreateHandle(SlotSSH, map[string]string{
		"host":     "203.0.113.10",
		"username": "ubuntu",
		"password": "super-secret-password-999",
	})
	if err != nil {
		t.Fatalf("CreateHandle ssh failed: %v", err)
	}
	rawSummary, _ := json.Marshal(h1)
	if strings.Contains(string(rawSummary), "super-secret-password-999") {
		t.Fatalf("secret leaked in handle summary: %s", rawSummary)
	}

	h2, err := v.CreateHandle(SlotTencentAPI, map[string]string{
		"secret_id":  "AKID1234567890WXYZ",
		"secret_key": "tencent-very-secret-key",
	})
	if err != nil {
		t.Fatalf("CreateHandle tencent failed: %v", err)
	}
	if h2.Summary["secret_id_masked"] != "AKID****WXYZ" {
		t.Fatalf("unexpected masked secret_id: %v", h2.Summary["secret_id_masked"])
	}

	// Capacity bound check.
	if _, err := v.CreateHandle(SlotPanelAuth, map[string]string{"password": "p1"}); err == nil {
		t.Fatalf("expected capacity error when vault is full")
	}

	slot, sec, err := v.Consume(h1.Handle)
	if err != nil || slot != SlotSSH || string(sec["password"]) != "super-secret-password-999" {
		t.Fatalf("Consume failed: slot=%s err=%v", slot, err)
	}
	// One-time consume: second call must fail.
	if _, _, err := v.Consume(h1.Handle); err == nil {
		t.Fatalf("expected second Consume to fail")
	}

	// Expiry purge check.
	now = now.Add(6 * time.Minute)
	if len(v.ListSummaries()) != 0 {
		t.Fatalf("expected expired handle to be purged")
	}
}

func TestVaultClearAll(t *testing.T) {
	v := New()
	if _, err := v.CreateHandle(SlotPanelAuth, map[string]string{"password": "pw"}); err != nil {
		t.Fatal(err)
	}
	if n := v.ClearAll(); n != 1 {
		t.Fatalf("expected 1 cleared, got %d", n)
	}
	if len(v.ListSummaries()) != 0 {
		t.Fatalf("expected empty vault after ClearAll")
	}
}

func TestVaultBindsSSHEndpoint(t *testing.T) {
	v := New()
	for _, p := range []string{"0", "99999", "-4", "22.1"} {
		if _, err := v.CreateHandle(SlotSSH, map[string]string{"host": "example.invalid", "ssh_port": p, "password": "fixture"}); err == nil {
			t.Fatal("invalid port accepted")
		}
	}
	h, err := v.CreateHandle(SlotSSH, map[string]string{"host": "example.invalid", "ssh_port": "2222", "password": "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := v.Borrow(h.Handle, SlotSSH)
	if err != nil || b["ssh_port"] != "2222" || h.Summary["ssh_port"] != 2222 {
		t.Fatal("SSH port was lost")
	}
	if _, err := v.CreateHandle(SlotPanelAuth, map[string]string{"dashboard_url": "https://example.invalid/s/marker", "password": "fixture"}); err == nil {
		t.Fatal("non-origin URL accepted")
	}
}

func TestConcurrentSubmissionCreatesOneHandle(t *testing.T) {
	v := New()
	r, err := v.CreateRequest(SlotSSH, "", "", 60)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan bool, 16)
	for i := 0; i < 16; i++ {
		go func() {
			_, err := v.SubmitRequest(r["request_id"].(string), map[string]string{"host": "example.invalid", "password": "fixture"})
			result <- err == nil
		}()
	}
	accepted := 0
	for i := 0; i < 16; i++ {
		if <-result {
			accepted++
		}
	}
	if accepted != 1 || len(v.ListSummaries()) != 1 {
		t.Fatal("multiple handles issued from a single credential request")
	}
}
