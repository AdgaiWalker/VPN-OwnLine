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
