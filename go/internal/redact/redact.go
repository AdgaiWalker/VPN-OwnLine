package redact

import (
	"regexp"
	"strings"
)

var (
	redactRules = []struct {
		re   *regexp.Regexp
		repl string
	}{
		{regexp.MustCompile(`(?is)-----BEGIN [^-]+-----.*?(?:-----END [^-]+-----|$)`), "[REDACTED]"},
		{regexp.MustCompile(`(?i)\b(Basic|Bearer)\s+[^\s"']+`), "$1 [REDACTED]"},
		{regexp.MustCompile(`(?i)curl\s+[^\r\n]*?/join/(?:attach/|attach-binary/)?[A-Za-z0-9._~-]{6,}\S*[^\r\n]*`), "[REDACTED]"},
		{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^\s/@'"]+):([^\s/@'"]+)@`), "${1}[REDACTED]@"},
		{regexp.MustCompile(`(^|[\s"'(\[{,;])([^\s:@'"/]{1,64}):([^\s:@'"/]{1,128})@([A-Za-z0-9.-]+:\d{1,5})\b`), "${1}[REDACTED]@${4}"},
		{regexp.MustCompile(`\b((?:\d{1,3}\.){3}\d{1,3}|[A-Za-z0-9.-]+\.[A-Za-z]{2,}):(\d{1,5}):([^\s:'"]+):([^\s'"]+)`), "${1}:${2}:[REDACTED]"},
		{regexp.MustCompile(`\bAKID[A-Za-z0-9]{10,}\b`), "[REDACTED]"},
		{regexp.MustCompile(`(?i)\b(?:vless|vmess|ss|ssr|trojan|hysteria2|socks5h?)://[^\s"']+`), "[REDACTED]"},
		{regexp.MustCompile(`https?://\S+/s/\S+`), "[REDACTED]"},
		{regexp.MustCompile(`(/s/)[A-Za-z0-9._~%-]{6,}`), "${1}[REDACTED]"},
		{regexp.MustCompile(`https?://\S+/join/(?:attach/|attach-binary/)?[A-Za-z0-9._~-]{6,}\S*`), "[REDACTED]"},
		{regexp.MustCompile(`(/join/(?:attach/|attach-binary/)?)[A-Za-z0-9._~-]{6,}`), "${1}[REDACTED]"},
		{regexp.MustCompile(`\b(?:vh|chk)_[A-Za-z0-9_-]+`), "[REDACTED]"},
		// 1. Unescaped JSON double-quoted key-value (preserves valid JSON).
		{regexp.MustCompile(`(?i)("(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)"\s*:\s*)(?:"[^"\\]*(?:\\.[^"\\]*)*"|[^,\s\}\]]+)`), `${1}"[REDACTED]"`},
		// 2. Escaped JSON \"key\": value (preserves escaped JSON).
		{regexp.MustCompile(`(?i)(\\"(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\\"\s*:\s*)(?:\\"[^"\\]*(?:\\.[^"\\]*)*\\"|[^,\s\}\]]+)`), `${1}\"[REDACTED]\"`},
		// 3. Single-quoted dict key 'key': value (preserves valid Python/JS single-quoted literal).
		{regexp.MustCompile(`(?i)('(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)'\s*:\s*)(?:'[^']*'[^\s,}\]]*|[^\s,}\]]+)`), `${1}'[REDACTED]'`},
		// 4. General KV (= with optional quoted key, or unquoted key + :) — fail-closed tail consumption.
		{regexp.MustCompile(`(?i)((?:\\?["'])?(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\b(?:\\?["'])?\s*=\s*|(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\b\s*:\s*)(?:\\?"[^"\\]*(?:\\.[^"\\]*)*\\?"\S*|'[^']*'\S*|\S+)`), `${1}[REDACTED]`},
	}

	safeMetaKeys = map[string]bool{
		"auth_type":       true,
		"credential_type": true,
		"token_ttl":       true,
	}

	secretKeyExact = map[string]bool{
		"token":         true,
		"auth":          true,
		"authorization": true,
		"api_key":       true,
		"api-key":       true,
		"apikey":        true,
		"join_token":    true,
		"join-token":    true,
		"agent_token":   true,
		"sub_url":       true,
		"vault_handle":  true,
	}

	diagOnlySensitiveKeys = map[string]bool{
		"command":     true,
		"check_token": true,
		"approval_id": true,
		"proof":       true,
	}

	secretKeySubstrs = []string{
		"password", "passwd", "passphrase", "private_key", "secret",
		"cookie", "credential", "sub_token", "proxy_url", "isp_proxy", "raw_input",
	}
)

// RedactText removes credentials, tokens, private keys, join/attach tokens,
// vault/check handles, curl join commands, and proxy URIs from text.
func RedactText(s string) string {
	out := s
	for _, r := range redactRules {
		out = r.re.ReplaceAllString(out, r.repl)
	}
	return out
}

// IsSecretKey reports whether a map/object key holds credential or secret material
// that must be rejected in non-vault requests and masked in logs/feedback.
func IsSecretKey(key string) bool {
	low := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "-", "_")
	if low == "" || safeMetaKeys[low] {
		return false
	}
	if secretKeyExact[low] {
		return true
	}
	for _, sub := range secretKeySubstrs {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return false
}

// IsDiagSensitiveKey reports whether a key must be redacted before persisting
// diagnostic event logs (superset of IsSecretKey including ephemeral handles/commands).
func IsDiagSensitiveKey(key string) bool {
	low := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "-", "_")
	return IsSecretKey(low) || diagOnlySensitiveKeys[low]
}
