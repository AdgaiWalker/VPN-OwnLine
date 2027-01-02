package redact

import (
	"encoding/json"
	"io"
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
		// 2. Escaped JSON \"key\": value (terminates cleanly before ,\"ok\":true and handles \\\" inside values).
		{regexp.MustCompile(`(?i)(\\"(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\\"\s*:\s*)(?:\\"(?:[^"\\]|\\\\\\"|\\[^"])*\\"|[^,\s\}\]]+)`), `${1}\"[REDACTED]\"`},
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
	jsonSecretKeyRe = regexp.MustCompile(`(?i)^(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)$`)
)

func isJSONSecretKey(key string) bool {
	low := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "-", "_")
	if low == "" || safeMetaKeys[low] {
		return false
	}
	return IsSecretKey(low) || jsonSecretKeyRe.MatchString(low)
}

func redactRegexRules(s string) string {
	out := s
	for _, r := range redactRules {
		out = r.re.ReplaceAllString(out, r.repl)
	}
	return out
}

func redactJSONValue(v any, depth int) any {
	if depth > 4 {
		return "[REDACTED]"
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			if isJSONSecretKey(k) {
				out[k] = "[REDACTED]"
				continue
			}
			rk := redactRegexRules(k)
			out[rk] = redactJSONValue(item, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = redactJSONValue(item, depth+1)
		}
		return out
	case string:
		return redactTextDepth(val, depth+1)
	default:
		return v
	}
}

func tryRedactJSONDepth(s string, depth int) (string, bool) {
	if depth > 4 {
		return "", false
	}
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return "", false
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return "", false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return "", false
	}
	redacted := redactJSONValue(parsed, depth)
	out, err := json.Marshal(redacted)
	if err != nil {
		return "", false
	}
	return string(out), true
}

func tryRedactEscapedJSONDepth(s string, depth int) (string, bool) {
	if depth > 4 || !strings.Contains(s, `\"`) {
		return "", false
	}
	var unescaped string
	if err := json.Unmarshal([]byte(`"`+s+`"`), &unescaped); err != nil {
		return "", false
	}
	redacted, ok := tryRedactJSONDepth(unescaped, depth+1)
	if !ok {
		return "", false
	}
	encoded, err := json.Marshal(redacted)
	if err != nil || len(encoded) < 2 {
		return "", false
	}
	return string(encoded[1 : len(encoded)-1]), true
}

func findBalancedJSONEnd(s string, start int) int {
	braceDepth := 0
	inStr := false
	escaped := false
	for j := start; j < len(s); j++ {
		ch := s[j]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			braceDepth++
		case '}':
			braceDepth--
			if braceDepth == 0 {
				return j + 1
			}
		}
	}
	return -1
}

func findBalancedEscapedJSONEnd(s string, start int) int {
	if start >= len(s) || s[start] != '{' {
		return -1
	}
	braceDepth := 0
	inEscStr := false
	for j := start; j < len(s); j++ {
		ch := s[j]
		if ch == '"' {
			bs := 0
			for k := j - 1; k >= start && s[k] == '\\'; k-- {
				bs++
			}
			if bs%4 == 1 {
				inEscStr = !inEscStr
			}
			continue
		}
		if inEscStr {
			continue
		}
		if ch == '{' {
			braceDepth++
		} else if ch == '}' {
			braceDepth--
			if braceDepth == 0 {
				return j + 1
			}
		}
	}
	return -1
}

func redactTextDepth(s string, depth int) string {
	if depth > 4 {
		return redactRegexRules(s)
	}
	if out, ok := tryRedactJSONDepth(s, depth); ok {
		return out
	}
	if out, ok := tryRedactEscapedJSONDepth(s, depth); ok {
		return out
	}
	if !strings.ContainsRune(s, '{') {
		return redactRegexRules(s)
	}
	var b strings.Builder
	proseStart := 0
	n := len(s)
	for i := 0; i < n; {
		if s[i] == '{' {
			if end := findBalancedJSONEnd(s, i); end != -1 {
				if redacted, ok := tryRedactJSONDepth(s[i:end], depth+1); ok {
					b.WriteString(redactRegexRules(s[proseStart:i]))
					b.WriteString(redacted)
					i = end
					proseStart = end
					continue
				}
			}
			if end := findBalancedEscapedJSONEnd(s, i); end != -1 {
				if redacted, ok := tryRedactEscapedJSONDepth(s[i:end], depth+1); ok {
					b.WriteString(redactRegexRules(s[proseStart:i]))
					b.WriteString(redacted)
					i = end
					proseStart = end
					continue
				}
			}
		}
		i++
	}
	b.WriteString(redactRegexRules(s[proseStart:]))
	return b.String()
}

// RedactText removes credentials, tokens, private keys, join/attach tokens,
// vault/check handles, curl join commands, and proxy URIs from text.
func RedactText(s string) string {
	return redactTextDepth(s, 0)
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
