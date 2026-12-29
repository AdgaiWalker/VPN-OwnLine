package core

import "regexp"

var redactRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`), "[REDACTED]"},
	{regexp.MustCompile(`(?i)\b(Basic|Bearer)\s+[^\s"';,]{4,}`), "$1 [REDACTED]"},
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^\s/@'"]+):([^\s/@'"]+)@`), "${1}[REDACTED]@"},
	{regexp.MustCompile(`(^|[\s"'(\[{,;])([^\s:@'"/]{1,64}):([^\s:@'"/]{1,128})@([A-Za-z0-9.-]+:\d{1,5})\b`), "${1}[REDACTED]@${4}"},
	{regexp.MustCompile(`\b((?:\d{1,3}\.){3}\d{1,3}|[A-Za-z0-9.-]+\.[A-Za-z]{2,}):(\d{1,5}):([^\s:'"]+):([^\s'"]+)`), "${1}:${2}:[REDACTED]"},
	{regexp.MustCompile(`\bAKID[A-Za-z0-9]{10,}\b`), "[REDACTED]"},
	{regexp.MustCompile(`(?i)\b(?:vless|vmess|ss|ssr|trojan|hysteria2|socks5h?)://[^\s"']+`), "[REDACTED]"},
	{regexp.MustCompile(`(/s/)[A-Za-z0-9_%-]{8,}`), "${1}[REDACTED]"},
	{regexp.MustCompile(`(/join/(?:attach/|attach-binary/)?)[0-9a-fA-F]{16,}`), "${1}[REDACTED]"},
	{regexp.MustCompile(`(?i)((?:\\?["'])?(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret_key|secret_id|secretkey|secretid|secret|private_key|temp_password|sub_token|agent_token|token)\b(?:\\?["'])?\s*[=:]\s*)(?:\\?["'])?([^\s,;'"}\]]{1,256})(?:\\?["'])?`), "${1}[REDACTED]"},
}

// RedactText removes credentials, tokens, private keys, join/attach tokens, and proxy URIs from text.
func RedactText(s string) string {
	out := s
	for _, r := range redactRules {
		out = r.re.ReplaceAllString(out, r.repl)
	}
	return out
}
