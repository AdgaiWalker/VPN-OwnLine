package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactTextCoversAllSecretClasses(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{"akid", "err=AKIDABCDEF1234567890", "AKIDABCDEF1234567890"},
		{"vless", "uri=vless://uuid-canary-111@203.0.113.10:443?security=reality", "uuid-canary-111"},
		{"hysteria2", "uri=hysteria2://hy2passcanary@203.0.113.11:8443?insecure=1", "hy2passcanary"},
		{"socks5", "proxy=socks5://alice:sockscanary@203.0.113.12:1080", "sockscanary"},
		{"userpass_hostport", "dial usercanary:passcanary@203.0.113.13:8080 failed", "passcanary"},
		{"hostport_userpass", "isp=203.0.113.14:6174:ispuser:isppasscanary", "isppasscanary"},
		{"pem", "-----BEGIN OPENSSH PRIVATE KEY-----\npemsecretcanary\n-----END OPENSSH PRIVATE KEY-----", "pemsecretcanary"},
		{"sub_path", "GET https://panel.invalid/s/subtokencanary123", "subtokencanary123"},
		{"join_path", "POST https://panel.invalid/join/jointokencanary123", "jointokencanary123"},
		{"join_attach", "GET https://panel.invalid/join/attach/0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdef"},
		{"curl_join", "curl -fsSL https://panel.invalid/join/abc123def456 | bash", "curl -fsSL"},
		{"vh_handle", "handle=vh_secretHandle123", "vh_secretHandle123"},
		{"chk_handle", "tok=chk_secretCheck456", "chk_secretCheck456"},
		{"api_key", "api_key=apikeycanary999", "apikeycanary999"},
		{"password_leading_semi", "password=;FAKE_CANARY", "FAKE_CANARY"},
		{"password_inner_semi", "password=alpha;FAKE_CANARY", "FAKE_CANARY"},
		{"password_quoted_suffix", "password='Alpha1234'FAKE_CANARY", "FAKE_CANARY"},
		{"password_quoted_semi", "password='Alpha1234';FAKE_CANARY", "FAKE_CANARY"},
		{"password_quoted_comma", "password='Alpha1234',FAKE_CANARY", "FAKE_CANARY"},
		{"password_dquoted_semi", `password="Alpha1234";FAKE_CANARY`, "FAKE_CANARY"},
		{"password_dquoted_key_eq", `"password"=FAKE_CANARY`, "FAKE_CANARY"},
		{"password_squoted_dict", `{'password': 'FAKE_CANARY'}`, "FAKE_CANARY"},
		{"password_squoted_dict_multi", `{'password': 'FAKE_CANARY', 'ok': true}`, "FAKE_CANARY"},
		{"short_bearer", "Authorization: Bearer x", "Bearer x"},
		{"join_hyphen_token", "join-token: joinhyphcanary888", "joinhyphcanary888"},
		{"bearer", "Authorization: Bearer bearercanary777", "bearercanary777"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := RedactText(tc.input)
			if strings.Contains(out, tc.secret) {
				t.Fatalf("secret %q leaked in output %q (input %q)", tc.secret, out, tc.input)
			}
		})
	}

	keep := "sub_token_restored=true /join/agent/heartbeat https://panel.invalid/join/agent/heartbeat"
	if got := RedactText(keep); got != keep {
		t.Fatalf("non-secret text falsely redacted: %q -> %q", keep, got)
	}
	if got := RedactText(`password='alpha beta'; next`); got != `password=[REDACTED] next` {
		t.Fatalf("expected fail-closed redaction preserving next token, got %q", got)
	}
	jsonOut := RedactText(`{"password":"secret_canary","ok":true}`)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("redacted JSON is not valid JSON: %q err=%v", jsonOut, err)
	}
	if parsed["password"] != "[REDACTED]" || parsed["ok"] != true {
		t.Fatalf("unexpected redacted JSON payload: %+v (raw=%q)", parsed, jsonOut)
	}
}

func TestIsSecretKeyAndSafeMetaKeys(t *testing.T) {
	secrets := []string{
		"password", "ssh_password", "passwd", "passphrase", "private_key",
		"secret", "secret_id", "secret_key", "token", "auth", "authorization",
		"api_key", "api-key", "apikey",
		"join_token", "join-token", "agent_token", "sub_token", "sub-token", "sub_url",
		"cookie", "credential", "credentials", "proxy_url", "isp_proxy",
		"raw_input", "vault_handle",
	}
	for _, k := range secrets {
		if !IsSecretKey(k) || !IsDiagSensitiveKey(k) {
			t.Fatalf("expected IsSecretKey/IsDiagSensitiveKey(%q) == true", k)
		}
	}
	diagOnly := []string{"command", "check_token", "approval_id", "proof"}
	for _, k := range diagOnly {
		if IsSecretKey(k) {
			t.Fatalf("expected IsSecretKey(%q) == false", k)
		}
		if !IsDiagSensitiveKey(k) {
			t.Fatalf("expected IsDiagSensitiveKey(%q) == true", k)
		}
	}
	safe := []string{"", "auth_type", "credential_type", "token_ttl", "status", "node_name", "confirm"}
	for _, k := range safe {
		if IsSecretKey(k) || IsDiagSensitiveKey(k) {
			t.Fatalf("expected IsSecretKey/IsDiagSensitiveKey(%q) == false", k)
		}
	}
}
