package localsetup

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactDiagDetailCoversAllNineSampleClasses(t *testing.T) {
	input := map[string]any{
		"akid":              "tencent err AKIDCANARY0123456789",
		"vless":             "link vless://vless-canary-uuid@203.0.113.10:443?security=reality",
		"hysteria2":         "link hysteria2://hy2-canary-pass@203.0.113.11:443?insecure=1",
		"socks5":            "upstream socks5://u:socks-canary-pass@203.0.113.12:1080",
		"userpass_hostport": "dial user1:up-canary-pass@203.0.113.13:8080",
		"hostport_userpass": "proxy 203.0.113.14:6174:ispuser:hp-canary-pass",
		"pem":               "key -----BEGIN PRIVATE KEY-----\npem-canary-body\n-----END PRIVATE KEY-----",
		"sub_path":          "fetch https://panel.example/s/sub-canary-token123",
		"join_path":         "fetch https://panel.example/join/join-canary-token123",
		"curl_cmd":          "curl -fsSL https://panel.example/join/curl-canary-tok | bash",
		"handle":            "ref vh_handleCanary chk_checkCanary",
		"auth_type":         "password",
		"credential_type":   "ssh_key",
		"token_ttl":         3600,
		"password":          "direct-key-canary",
	}

	got := RedactDiagDetail(input)
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	encoded := string(raw)

	forbidden := []string{
		"AKIDCANARY0123456789",
		"vless-canary-uuid",
		"hy2-canary-pass",
		"socks-canary-pass",
		"up-canary-pass",
		"hp-canary-pass",
		"pem-canary-body",
		"sub-canary-token123",
		"join-canary-token123",
		"curl-canary-tok",
		"vh_handleCanary",
		"chk_checkCanary",
		"direct-key-canary",
	}
	for _, needle := range forbidden {
		if strings.Contains(encoded, needle) {
			t.Fatalf("RedactDiagDetail leaked %q: %s", needle, encoded)
		}
	}

	if got["auth_type"] != "password" || got["credential_type"] != "ssh_key" || got["token_ttl"] != 3600 {
		t.Fatalf("safeMetaKeys were falsely masked: %+v", got)
	}
	if got["password"] != "[REDACTED]" {
		t.Fatalf("expected secret key password to be [REDACTED], got %v", got["password"])
	}
}
