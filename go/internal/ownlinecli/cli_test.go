package ownlinecli

import "testing"

func TestAssertNoRawSecretsUsesSharedRedactSSOT(t *testing.T) {
	rejected := []any{
		"AKIDTEST1234567890",
		"webu:webpw@198.51.100.8:8080",
		"198.51.100.8:8080:webu:webpw",
		"vless://11111111-1111-4111-8111-111111111111@198.51.100.8:443#n1",
		"socks5://198.51.100.8:1080",
		map[string]any{"agent_token": "tok"},
		map[string]any{"sub_token": "tok"},
		map[string]any{"api_key": "k"},
		map[string]any{"current": "oldpw"},
		map[string]any{"new": "newpw"},
		map[string]any{"confirm": "newpw"},
		map[string]any{"rotate_initial_password": map[string]any{"password": "raw"}},
	}
	for _, tc := range rejected {
		if msg, ok := assertNoRawSecrets(tc, "plan"); ok {
			t.Fatalf("expected assertNoRawSecrets(%#v) to reject, got ok (msg=%q)", tc, msg)
		}
	}

	accepted := map[string]any{
		"rotate_initial_password": map[string]any{"new_panel_handle": "vh_123456"},
		"vault_handle":            "vh_654321",
		"check_token":             "chk_abcdef",
		"include_sub_url":         false,
	}
	if msg, ok := assertNoRawSecrets(accepted, "plan"); !ok {
		t.Fatalf("expected legitimate CLI plan to pass, got %q", msg)
	}
}
