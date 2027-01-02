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
	rePEMPrivateKey    = regexp.MustCompile(`(?is)-----BEGIN [^-]+-----.*?(?:-----END [^-]+-----|$)`)
	reSchemeUserPass   = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^\s/@'"]+):([^\s/@'"]+)@`)
	reUserPassHostPort = regexp.MustCompile(`(^|[\s"'(\[{,;])([^\s:@'"/]{1,64}):([^\s:@'"/]{1,128})@([A-Za-z0-9.-]+:\d{1,5})\b`)
	reHostPortUserPass = regexp.MustCompile(`\b((?:\d{1,3}\.){3}\d{1,3}|[A-Za-z0-9.-]+\.[A-Za-z]{2,}):(\d{1,5}):([^\s:'"]+):([^\s'"]+)`)
	reAKID             = regexp.MustCompile(`\bAKID[A-Za-z0-9]{10,}\b`)
	reProxyURI         = regexp.MustCompile(`(?i)\b(?:vless|vmess|ss|ssr|trojan|hysteria2|socks5h?)://[^\s"']+`)

	// Raw secret value patterns shared with CLI pre-flight validation.
	// Opaque vh_/chk_ handles and /s/ paths are intentionally excluded so
	// legitimate CLI vault handles are accepted.
	rawSecretValueRules = []*regexp.Regexp{
		rePEMPrivateKey,
		reSchemeUserPass,
		reUserPassHostPort,
		reHostPortUserPass,
		reAKID,
		reProxyURI,
	}

	// Pre-JSON proxy credential rules run before embedded JSON splitting so a
	// bracketed fragment inside a raw proxy password cannot split the credential.
	preJSONProxyRules = []struct {
		guard func(string) bool
		re    *regexp.Regexp
		repl  string
	}{
		{hasSchemeAndAt, reSchemeUserPass, "${1}[REDACTED]@"},
		{hasAtAndColon, reUserPassHostPort, "${1}[REDACTED]@${4}"},
		{hasColon, reHostPortUserPass, "${1}:${2}:[REDACTED]"},
		{hasScheme, reProxyURI, "[REDACTED]"},
	}

	redactRules = []struct {
		guard func(string) bool
		re    *regexp.Regexp
		repl  string
	}{
		{hasPEMDash, rePEMPrivateKey, "[REDACTED]"},
		{hasAuthSchemeCandidate, regexp.MustCompile(`(?i)(^|[\s(\[{,;"':])(Basic|Bearer)\s+[^\s"']+`), "${1}${2} [REDACTED]"},
		{hasJoinPath, regexp.MustCompile(`(?i)curl\s+[^\r\n]*?/join/(?:attach/|attach-binary/)?[A-Za-z0-9._~-]{6,}\S*[^\r\n]*`), "[REDACTED]"},
		{hasSchemeAndAt, reSchemeUserPass, "${1}[REDACTED]@"},
		{hasAtAndColon, reUserPassHostPort, "${1}[REDACTED]@${4}"},
		{hasColon, reHostPortUserPass, "${1}:${2}:[REDACTED]"},
		{hasAKID, reAKID, "[REDACTED]"},
		{hasScheme, reProxyURI, "[REDACTED]"},
		{hasSubPath, regexp.MustCompile(`https?://\S+/s/\S+`), "[REDACTED]"},
		{hasSubPath, regexp.MustCompile(`(/s/)[A-Za-z0-9._~%-]{6,}`), "${1}[REDACTED]"},
		{hasJoinPath, regexp.MustCompile(`https?://\S+/join/(?:attach/|attach-binary/)?[A-Za-z0-9._~-]{6,}\S*`), "[REDACTED]"},
		{hasJoinPath, regexp.MustCompile(`(/join/(?:attach/|attach-binary/)?)[A-Za-z0-9._~-]{6,}`), "${1}[REDACTED]"},
		{hasHandlePrefix, regexp.MustCompile(`(^|[^A-Za-z0-9])(?:vh|chk)_[A-Za-z0-9_-]+`), "${1}[REDACTED]"},
		// 1. Unescaped JSON double-quoted key-value (preserves valid JSON).
		{hasDQuoteAndColon, regexp.MustCompile(`(?i)("(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)"\s*:\s*)(?:"[^"\\]*(?:\\.[^"\\]*)*"|[^,\s\}\]]+)`), `${1}"[REDACTED]"`},
		// 2. Escaped JSON \"key\": value (terminates cleanly before ,\"ok\":true and handles \\\" inside values).
		{hasEscQuoteAndColon, regexp.MustCompile(`(?i)(\\"(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\\"\s*:\s*)(?:\\"(?:[^"\\]|\\\\\\"|\\[^"])*\\"|[^,\s\}\]]+)`), `${1}\"[REDACTED]\"`},
		// 3. Single-quoted dict key 'key': value (preserves valid Python/JS single-quoted literal).
		{hasSQuoteAndColon, regexp.MustCompile(`(?i)('(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)'\s*:\s*)(?:'[^']*'[^\s,}\]]*|[^\s,}\]]+)`), `${1}'[REDACTED]'`},
		// 4. General KV (= with optional quoted key, or unquoted key + :) — fail-closed tail consumption.
		{hasEqOrColon, regexp.MustCompile(`(?i)((?:\\?["'])?(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\b(?:\\?["'])?[ \t\r\n\f\v]*=[ \t\r\n\f\v]*|(?:[A-Za-z0-9_]*_)?(?:password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|private_key|temp_password|sub[_-]?token|agent_token|join[_-]token|api[_-]?key|token)\b[ \t\r\n\f\v]*:[ \t\r\n\f\v]*)(?:\\?"[^"\\]*(?:\\.[^"\\]*)*\\?"[^ \t\r\n\f\v]*|'[^']*'[^ \t\r\n\f\v]*|[^ \t\r\n\f\v]+)`), `${1}[REDACTED]`},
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

func findLastUnescapedDQuote(s string) int {
	last := -1
	bs := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' {
			bs++
			continue
		}
		if ch == '"' && bs%2 == 0 {
			last = i
		}
		bs = 0
	}
	return last
}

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

func redactKVPrefix(prefix string) string {
	if !strings.Contains(prefix, "vh_") && !strings.Contains(prefix, "chk_") && !strings.Contains(prefix, "AKID") {
		return prefix
	}
	return redactRegexRules(prefix)
}

func hasPEMDash(s string) bool             { return strings.Contains(s, "-----") }
func hasAuthSchemeCandidate(s string) bool { return strings.ContainsAny(s, "Bb") && strings.ContainsAny(s, " \t\r\n\f\v") }
func hasScheme(s string) bool              { return strings.Contains(s, "://") }
func hasSchemeAndAt(s string) bool         { return strings.Contains(s, "://") && strings.IndexByte(s, '@') >= 0 }
func hasAtAndColon(s string) bool          { return strings.IndexByte(s, '@') >= 0 && strings.IndexByte(s, ':') >= 0 }
func hasColon(s string) bool               { return strings.IndexByte(s, ':') >= 0 }
func hasAKID(s string) bool                { return strings.Contains(s, "AKID") }
func hasSubPath(s string) bool             { return strings.Contains(s, "/s/") }
func hasJoinPath(s string) bool            { return strings.Contains(s, "/join/") }
func hasHandlePrefix(s string) bool        { return strings.Contains(s, "vh_") || strings.Contains(s, "chk_") }
func hasDQuoteAndColon(s string) bool      { return strings.IndexByte(s, '"') >= 0 && strings.IndexByte(s, ':') >= 0 }
func hasEscQuoteAndColon(s string) bool    { return strings.Contains(s, `\"`) && strings.IndexByte(s, ':') >= 0 }
func hasSQuoteAndColon(s string) bool      { return strings.IndexByte(s, '\'') >= 0 && strings.IndexByte(s, ':') >= 0 }
func hasEqOrColon(s string) bool           { return strings.ContainsAny(s, "=:") }

func redactRegexRules(s string) string {
	hasNonSpace := false
	for i := 0; i < len(s); i++ {
		if !isSpaceByte(s[i]) {
			hasNonSpace = true
			break
		}
	}
	if !hasNonSpace {
		return s
	}
	out := s
	for _, r := range redactRules {
		if r.guard != nil && !r.guard(out) {
			continue
		}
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

func findBalancedJSONEnd(s string, start int, memo []int, lastDQuote int) int {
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
			if j >= lastDQuote {
				if memo != nil {
					for _, f := range stack {
						memo[f.pos] = -1
					}
				}
				return -1
			}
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
	bs := 0
	for j := start + 1; j < len(s); j++ {
		ch := s[j]
		if ch == '\\' {
			bs++
			continue
		}
		if ch == '"' {
			if bs%4 == 1 {
				inEscStr = !inEscStr
			}
			bs = 0
			continue
		}
		bs = 0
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

func findMultilineSingleQuote(s string, start int) int {
	for j := start + 1; j < len(s); j++ {
		if s[j] == '\'' {
			return j
		}
	}
	return -1
}

func findMultilineDoubleQuote(s string, start int) int {
	escaped := false
	for j := start + 1; j < len(s); j++ {
		if escaped {
			escaped = false
			continue
		}
		if s[j] == '\\' {
			escaped = true
			continue
		}
		if s[j] == '"' {
			return j
		}
	}
	return -1
}

func findMultilineEscapedQuote(s string, start int) int {
	bs := 0
	for j := start + 2; j < len(s); j++ {
		if s[j] == '\\' {
			bs++
			continue
		}
		if s[j] == '"' && bs%4 == 1 {
			return j
		}
		bs = 0
	}
	return -1
}

func consumeSimpleKVValue(s string, pos int, quotedColon bool, jsonMemo, escMemo []int, hasEscQuote bool, lastDQuote int) (int, bool) {
	n := len(s)
	j := pos
	if j < n {
		closed := -1
		isOpeningQuote := false
		switch s[j] {
		case '\'':
			isOpeningQuote = true
			closed = findMultilineSingleQuote(s, j)
		case '"':
			isOpeningQuote = true
			closed = findMultilineDoubleQuote(s, j)
		case '\\':
			if j+1 < n && s[j+1] == '"' {
				isOpeningQuote = true
				closed = findMultilineEscapedQuote(s, j)
			}
		}
		if isOpeningQuote {
			if closed < 0 {
				return n, false
			}
			j = closed + 1
			if quotedColon && j < n && (s[j] == ',' || s[j] == '}' || s[j] == ']') {
				return j, true
			}
		} else if s[j] == '{' || s[j] == '[' {
			end := findBalancedJSONEnd(s, j, jsonMemo, lastDQuote)
			if end == -1 && hasEscQuote {
				end = findBalancedEscapedJSONEnd(s, j, escMemo)
			}
			if end != -1 {
				j = end
				if quotedColon && j < n && (s[j] == ',' || s[j] == '}' || s[j] == ']') {
					return j, true
				}
			}
		}
	}
	for j < n && !isSpaceByte(s[j]) {
		if (s[j] == '{' || s[j] == '[') && j > pos && (s[j-1] == '=' || s[j-1] == ':') {
			if end := findBalancedJSONEnd(s, j, jsonMemo, lastDQuote); end != -1 {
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
	}
	return j, false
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
	for _, rule := range preJSONProxyRules {
		if rule.guard != nil && !rule.guard(s) {
			continue
		}
		s = rule.re.ReplaceAllString(s, rule.repl)
	}
	if !strings.ContainsAny(s, "{[") {
		return redactRegexRules(s)
	}
	var b strings.Builder
	kvMatches := sensitiveKVAssignRe.FindAllStringIndex(s, -1)
	hasEscQuote := strings.Contains(s, `\"`)
	jsonMemo := make([]int, len(s))
	lastDQuote := findLastUnescapedDQuote(s)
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
		// Case A: sensitive KV assignment whose value contains brackets/JSON —
		// consume its full value atomically so nested/chained structures never split.
		// Non-bracket KV assignments stay in prose so redactRegexRules handles
		// Bearer, Basic, URLs, and standard KV delimiters without cross-token splits.
		if k < len(kvMatches) && i == kvMatches[k][0] {
			valStart := kvMatches[k][1]
			isQuotedColon := (s[i] == '"' || s[i] == '\'' || strings.HasPrefix(s[i:], `\"`)) && strings.Contains(s[i:valStart], ":")
			valEnd, stoppedAtDelim := consumeSimpleKVValue(s, valStart, isQuotedColon, jsonMemo, escMemo, hasEscQuote, lastDQuote)
			for !stoppedAtDelim && k+1 < len(kvMatches) && kvMatches[k+1][0] < valEnd {
				k++
				if kvMatches[k][1] >= valEnd {
					nextEnd, nextStopped := consumeSimpleKVValue(s, kvMatches[k][1], false, jsonMemo, escMemo, hasEscQuote, lastDQuote)
					if nextEnd > valEnd {
						valEnd = nextEnd
						stoppedAtDelim = nextStopped
					}
				}
			}
			if valEnd > valStart && strings.ContainsAny(s[valStart:valEnd], "{[") {
				b.WriteString(redactRegexRules(s[proseStart:i]))
				b.WriteString(redactKVPrefix(s[i:valStart]))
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
			i = valEnd
			k++
			continue
		}
		// Case B: standalone embedded JSON / escaped-JSON object or array.
		if s[i] == '{' || s[i] == '[' {
			matchedEnd := -1
			matchedRedacted := ""
			if end := findBalancedJSONEnd(s, i, jsonMemo, lastDQuote); end != -1 {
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

// ContainsRawSecret reports whether s contains a raw credential value such as
// a PEM private key, AKID, proxy credential, or proxy share URI. Opaque vault
// and check handles (vh_*/chk_*) are excluded.
func ContainsRawSecret(s string) bool {
	if s == "" {
		return false
	}
	for _, re := range rawSecretValueRules {
		if re.MatchString(s) {
			return true
		}
	}
	return false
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
