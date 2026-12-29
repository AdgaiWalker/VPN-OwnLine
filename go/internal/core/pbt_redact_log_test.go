package core

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func TestPBT_P11_RedactTextNoSecretLeakage(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(2026122911))
	keys := []string{
		"password", "passwd", "passphrase", "secret_key", "secret_id",
		"secret", "private_key", "temp_password", "sub_token", "agent_token",
		"token", "join_token", "attach_token", "ssh_password", "api_token",
		"proxy_password", "custom_secret", "backup_passphrase",
		"my_api_token", "vps_ssh_password",
	}
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	randVal := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		return string(b)
	}

	for iter := 0; iter < 150; iter++ {
		val := "CANARY" + randVal(16)
		key := keys[rng.Intn(len(keys))]
		sep := "="
		if rng.Intn(2) == 0 {
			sep = ": "
		}
		cases := []string{
			fmt.Sprintf("%s%s%s", key, sep, val),
			fmt.Sprintf(`{"%s":"%s"}`, key, val),
			fmt.Sprintf("Authorization: Bearer %s", val),
			fmt.Sprintf("Authorization: Basic %s", val),
			fmt.Sprintf("https://panel.example.invalid/s/%s", val),
			fmt.Sprintf("https://panel.example.invalid/join/attach/%s", fmt.Sprintf("%016x%016x", rng.Uint64(), rng.Uint64())),
			fmt.Sprintf("vless://%s@203.0.113.1:443?security=reality", val),
			fmt.Sprintf("socks5://user:%s@203.0.113.2:1080", val),
			fmt.Sprintf("-----BEGIN OPENSSH PRIVATE KEY-----\n%s\n-----END OPENSSH PRIVATE KEY-----", val),
		}
		for ci, input := range cases {
			out := RedactText(input)
			if strings.Contains(out, val) {
				t.Fatalf("iter %d case %d: secret leaked! input=%q output=%q", iter, ci, input, out)
			}
		}
		// Non-secret status flags with trailing suffix must not be mangled.
		keep := "sub_token_restored=true"
		if got := RedactText(keep); got != keep {
			t.Fatalf("iter %d: non-secret flag falsely redacted: %q -> %q", iter, keep, got)
		}
	}
}
