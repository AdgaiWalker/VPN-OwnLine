package redact

import (
	"encoding/json"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const maxRedactDepth = 16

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
		{regexp.MustCompile(`(^|[^A-Za-z0-9])(?:vh|chk)_[A-Za-z0-9_-]+`), "${1}[REDACTED]"},
		// 1. Unescaped JSON double-quoted key-value (preserves valid JSON).
		{regexp.MustCompile(`(?i)("(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)"\s*:\s*)(?:"[^"\\]*(?:\\.[^"\\]*)*"|[^,\s\}\]]+)`), `${1}"[REDACTED]"`},
		// 2. Escaped JSON \"key\": value (terminates cleanly before ,\"ok\":true and handles \\\" inside values).
		{regexp.MustCompile(`(?i)(\\"(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\\"\s*:\s*)(?:\\"(?:[^"\\]|\\\\\\"|\\[^"])*\\"|[^,\s\}\]]+)`), `${1}\"[REDACTED]\"`},
		// 3. Single-quoted dict key 'key': value (preserves valid Python/JS single-quoted literal).
		{regexp.MustCompile(`(?i)('(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)'\s*:\s*)(?:'[^']*'[^\s,}\]]*|[^\s,}\]]+)`), `${1}'[REDACTED]'`},
		// 4. General KV (= with optional quoted key, or unquoted key + :) — fail-closed tail consumption.
		{regexp.MustCompile(`(?i)((?:\\?["'])?(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\b(?:\\?["'])?[ \t\r\n\f\v]*=[ \t\r\n\f\v]*|(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\b[ \t\r\n\f\v]*:[ \t\r\n\f\v]*)(?:\\?"[^"\\]*(?:\\.[^"\\]*)*\\?"[^ \t\r\n\f\v]*|'[^']*'[^ \t\r\n\f\v]*|[^ \t\r\n\f\v]+)`), `${1}[REDACTED]`},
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
	jsonSecretKeyRe     = regexp.MustCompile(`(?i)^(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)$`)
	sensitiveKVAssignRe = regexp.MustCompile(`(?i)(?:\\?["'])?(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\b(?:\\?["'])?[ \t\r\n\f\v]*[=:][ \t\r\n\f\v]*`)
)

// RedactMapKeys inserts visited map entries deterministically without allowing
// redacted keys to overwrite literal keys or collide with one another.
func RedactMapKeys(keys []string, visit func(rawKey string) (redactedKey string, val any, keep bool)) map[string]any {
	sorted := make([]string, len(keys))
	copy(sorted, keys)
	sort.Strings(sorted)

	type entry struct {
		raw string
		rk  string
		val any
	}
	entries := make([]entry, 0, len(sorted))
	for _, k := range sorted {
		rk, val, keep := visit(k)
		if !keep {
			continue
		}
		entries = append(entries, entry{raw: k, rk: rk, val: val})
	}
	out := make(map[string]any, len(entries))
	// Pass 1: keep untouched literal keys first so literal "[REDACTED]" is never clobbered.
	for _, e := range entries {
		if e.rk == e.raw {
			out[e.raw] = e.val
		}
	}
	// Pass 2: insert transformed keys in sorted order with deterministic collision suffixes.
	for _, e := range entries {
		if e.rk == e.raw {
			continue
		}
		target := e.rk
		if _, exists := out[target]; exists {
			for idx := 1; ; idx++ {
				cand := e.rk + "_" + strconv.Itoa(idx)
				if _, taken := out[cand]; !taken {
					target = cand
					break
				}
			}
		}
		out[target] = e.val
	}
	return out
}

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
	if depth > maxRedactDepth {
		return "[REDACTED]"
	}
	switch val := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		return RedactMapKeys(keys, func(k string) (string, any, bool) {
			rk := redactTextDepth(k, depth+1)
			if isJSONSecretKey(k) {
				return rk, "[REDACTED]", true
			}
			return rk, redactJSONValue(val[k], depth+1), true
		})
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
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return "", false
	}
	if depth > maxRedactDepth {
		return "[REDACTED]", true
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
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') || !strings.Contains(s, `\"`) {
		return "", false
	}
	if depth >= maxRedactDepth {
		return "[REDACTED]", true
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

type bracketFrame struct {
	pos int
	ch  byte
}

func findBalancedJSONEnd(s string, start int, memo []int) int {
	if start >= len(s) || (s[start] != '{' && s[start] != '[') {
		return -1
	}
	if memo != nil && memo[start] != 0 {
		return memo[start]
	}
	stack := []bracketFrame{{pos: start, ch: s[start]}}
	inStr := false
	escaped := false
	for j := start + 1; j < len(s); j++ {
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
		case '{', '[':
			stack = append(stack, bracketFrame{pos: j, ch: ch})
		case '}', ']':
			if len(stack) == 0 {
				if memo != nil {
					memo[start] = -1
				}
				return -1
			}
			top := stack[len(stack)-1]
			if (ch == '}' && top.ch != '{') || (ch == ']' && top.ch != '[') {
				if memo != nil {
					for _, f := range stack {
						memo[f.pos] = -1
					}
				}
				return -1
			}
			if memo != nil {
				memo[top.pos] = j + 1
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return j + 1
			}
		}
	}
	if memo != nil {
		for _, f := range stack {
			memo[f.pos] = -1
		}
	}
	return -1
}

func findBalancedEscapedJSONEnd(s string, start int, memo []int) int {
	if start >= len(s) || (s[start] != '{' && s[start] != '[') {
		return -1
	}
	if memo != nil && memo[start] != 0 {
		return memo[start]
	}
	stack := []bracketFrame{{pos: start, ch: s[start]}}
	inEscStr := false
	for j := start + 1; j < len(s); j++ {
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
		if ch == '{' || ch == '[' {
			stack = append(stack, bracketFrame{pos: j, ch: ch})
		} else if ch == '}' || ch == ']' {
			if len(stack) == 0 {
				if memo != nil {
					memo[start] = -1
				}
				return -1
			}
			top := stack[len(stack)-1]
			if (ch == '}' && top.ch != '{') || (ch == ']' && top.ch != '[') {
				if memo != nil {
					for _, f := range stack {
						memo[f.pos] = -1
					}
				}
				return -1
			}
			if memo != nil {
				memo[top.pos] = j + 1
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return j + 1
			}
		}
	}
	if memo != nil {
		for _, f := range stack {
			memo[f.pos] = -1
		}
	}
	return -1
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == '\v'
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isApostropheContraction(s string, idx int) bool {
	if idx <= 0 || idx >= len(s) || s[idx] != '\'' || !isASCIIAlpha(s[idx-1]) {
		return false
	}
	end := idx + 1
	for end < len(s) && end-idx <= 3 && isASCIIAlpha(s[end]) {
		end++
	}
	if end == idx+1 || (end < len(s) && !isSpaceByte(s[end])) {
		return false
	}
	switch strings.ToLower(s[idx+1 : end]) {
	case "t", "s", "m", "d", "ll", "re", "ve":
		return true
	default:
		return false
	}
}

func consumeSensitiveKVValue(s string, pos int, quotedColon bool, jsonMemo, escMemo []int, hasEscQuote bool) int {
	n := len(s)
	j := pos
	for j < n && !isSpaceByte(s[j]) {
		if quotedColon && (s[j] == ',' || s[j] == '}' || s[j] == ']') {
			break
		}
		atValueStart := j == pos || s[j-1] == '=' || s[j-1] == ':'
		validClosingQuote := func(closePos int) bool {
			return atValueStart || (closePos > 0 && s[closePos-1] != '=' && s[closePos-1] != ':')
		}
		switch s[j] {
		case '\'':
			if atValueStart || !isApostropheContraction(s, j) {
				end := j + 1
				found := -1
				for end < n && s[end] != '\n' && s[end] != '\r' {
					if s[end] == '\'' {
						found = end
						break
					}
					end++
				}
				if found >= 0 && validClosingQuote(found) {
					j = found + 1
					continue
				}
			}
			j++
		case '"':
			end := j + 1
			escaped := false
			found := -1
			for end < n && s[end] != '\n' && s[end] != '\r' {
				if escaped {
					escaped = false
					end++
					continue
				}
				if s[end] == '\\' {
					escaped = true
					end++
					continue
				}
				if s[end] == '"' {
					found = end
					break
				}
				end++
			}
			if found >= 0 && validClosingQuote(found) {
				j = found + 1
				continue
			}
			j++
		case '\\':
			if j+1 < n && s[j+1] == '"' {
				end := j + 2
				found := -1
				for end < n && s[end] != '\n' && s[end] != '\r' {
					if s[end] == '"' {
						bs := 0
						for k := end - 1; k >= j && s[k] == '\\'; k-- {
							bs++
						}
						if bs%4 == 1 {
							found = end
							break
						}
					}
					end++
				}
				if found >= 0 && validClosingQuote(found) {
					j = found + 1
					continue
				}
			}
			j++
		case '{', '[':
			if atValueStart {
				if end := findBalancedJSONEnd(s, j, jsonMemo); end != -1 {
					j = end
					continue
				}
				if hasEscQuote {
					if end := findBalancedEscapedJSONEnd(s, j, escMemo); end != -1 {
						j = end
						continue
					}
				}
			}
			j++
		default:
			j++
		}
	}
	return j
}

func redactTextDepth(s string, depth int) string {
	if depth > maxRedactDepth {
		return "[REDACTED]"
	}
	if out, ok := tryRedactJSONDepth(s, depth); ok {
		return out
	}
	if out, ok := tryRedactEscapedJSONDepth(s, depth); ok {
		return out
	}
	if !strings.ContainsAny(s, "{[") {
		return redactRegexRules(s)
	}
	var b strings.Builder
	kvMatches := sensitiveKVAssignRe.FindAllStringIndex(s, -1)
	hasEscQuote := strings.Contains(s, `\"`)
	jsonMemo := make([]int, len(s))
	var escMemo []int
	if hasEscQuote {
		escMemo = make([]int, len(s))
	}
	proseStart := 0
	n := len(s)
	k := 0
	for i := 0; i < n; {
		for k < len(kvMatches) && kvMatches[k][0] < i {
			k++
		}
		// Case A: sensitive KV assignment — consume its full value atomically so
		// bracket suffixes, quoted spaces, and chained structured values never split.
		if k < len(kvMatches) && i == kvMatches[k][0] {
			valStart := kvMatches[k][1]
			isQuotedColon := (s[i] == '"' || s[i] == '\'' || strings.HasPrefix(s[i:], `\"`)) && strings.Contains(s[i:valStart], ":")
			valEnd := consumeSensitiveKVValue(s, valStart, isQuotedColon, jsonMemo, escMemo, hasEscQuote)
			for !isQuotedColon && k+1 < len(kvMatches) && kvMatches[k+1][0] < valEnd {
				k++
				if kvMatches[k][1] >= valEnd {
					if nextEnd := consumeSensitiveKVValue(s, kvMatches[k][1], false, jsonMemo, escMemo, hasEscQuote); nextEnd > valEnd {
						valEnd = nextEnd
					}
				}
			}
			if valEnd > valStart {
				b.WriteString(redactRegexRules(s[proseStart:i]))
				b.WriteString(redactRegexRules(s[i:valStart]))
				if isQuotedColon {
					switch {
					case s[i] == '"' && s[valStart] == '"':
						b.WriteString(`"[REDACTED]"`)
					case strings.HasPrefix(s[i:], `\"`) && strings.HasPrefix(s[valStart:], `\"`):
						b.WriteString(`\"[REDACTED]\"`)
					case s[i] == '\'' && s[valStart] == '\'':
						b.WriteString(`'[REDACTED]'`)
					default:
						b.WriteString("[REDACTED]")
					}
				} else {
					b.WriteString("[REDACTED]")
				}
				i = valEnd
				proseStart = valEnd
				k++
				continue
			}
			i = valStart
			k++
			continue
		}
		// Case B: standalone embedded JSON / escaped-JSON object or array.
		if s[i] == '{' || s[i] == '[' {
			matchedEnd := -1
			matchedRedacted := ""
			if end := findBalancedJSONEnd(s, i, jsonMemo); end != -1 {
				if redacted, ok := tryRedactJSONDepth(s[i:end], depth+1); ok {
					matchedEnd = end
					matchedRedacted = redacted
				}
			}
			if matchedEnd == -1 && hasEscQuote {
				if end := findBalancedEscapedJSONEnd(s, i, escMemo); end != -1 {
					if redacted, ok := tryRedactEscapedJSONDepth(s[i:end], depth+1); ok {
						matchedEnd = end
						matchedRedacted = redacted
					}
				}
			}
			if matchedEnd != -1 {
				b.WriteString(redactRegexRules(s[proseStart:i]))
				b.WriteString(matchedRedacted)
				i = matchedEnd
				proseStart = matchedEnd
				continue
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
