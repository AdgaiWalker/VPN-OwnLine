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
	preKVRuleIndices    = []int{0, 1, 2, 3, 4, 5, 7, 8, 9, 10, 11}
)

func findPreKVSecretSpans(s string) [][2]int {
	var spans [][2]int
	for _, idx := range preKVRuleIndices {
		for _, m := range redactRules[idx].re.FindAllStringIndex(s, -1) {
			spans = append(spans, [2]int{m[0], m[1]})
		}
	}
	if len(spans) <= 1 {
		return spans
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i][0] != spans[j][0] {
			return spans[i][0] < spans[j][0]
		}
		return spans[i][1] < spans[j][1]
	})
	merged := spans[:1]
	for _, sp := range spans[1:] {
		last := &merged[len(merged)-1]
		if sp[0] <= last[1] {
			if sp[1] > last[1] {
				last[1] = sp[1]
			}
			continue
		}
		merged = append(merged, sp)
	}
	return merged
}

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
		case '\\':
			if memo != nil {
				for _, f := range stack {
					memo[f.pos] = -1
				}
			}
			return -1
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

type quoteLineTable struct {
	isTok    []bool
	next     []int
	remCount []int
}

func (t *quoteLineTable) pairClose(idx int) int {
	if t == nil || idx < 0 || idx >= len(t.isTok) || !t.isTok[idx] {
		return -1
	}
	if t.remCount[idx]%2 == 0 && t.next[idx] >= 0 {
		return t.next[idx]
	}
	return -1
}

type quoteTables struct {
	s      string
	squote *quoteLineTable
	dquote *quoteLineTable
	esc    *quoteLineTable
}

func buildLineTableFromMarks(s string, isTok []bool) *quoteLineTable {
	n := len(s)
	next := make([]int, n)
	remCount := make([]int, n)
	lastIdx := -1
	count := 0
	for i := n - 1; i >= 0; i-- {
		if s[i] == '\n' || s[i] == '\r' {
			lastIdx = -1
			count = 0
			next[i] = -1
			remCount[i] = 0
			continue
		}
		if isTok[i] {
			count++
			next[i] = lastIdx
			remCount[i] = count
			lastIdx = i
		} else {
			next[i] = lastIdx
			remCount[i] = count
		}
	}
	return &quoteLineTable{isTok: isTok, next: next, remCount: remCount}
}

func isFieldBoundary(b byte) bool {
	return isSpaceByte(b) || b == ',' || b == ';' || b == '}' || b == ']' || b == ')'
}

func isASCIIKeyByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func precededByFieldAssign(s string, openPos int) bool {
	p := openPos - 1
	for p >= 0 && (s[p] == ' ' || s[p] == '\t') {
		p--
	}
	if p < 0 || (s[p] != '=' && s[p] != ':') {
		return false
	}
	sep := s[p]
	p--
	for p >= 0 && (s[p] == ' ' || s[p] == '\t') {
		p--
	}
	var keyQuote byte
	if sep == ':' && p >= 0 && (s[p] == '\'' || s[p] == '"') {
		keyQuote = s[p]
		p--
	}
	keyEnd := p
	for p >= 0 && isASCIIKeyByte(s[p]) {
		p--
	}
	if p == keyEnd {
		return false
	}
	if keyQuote != 0 {
		if p < 0 || s[p] != keyQuote {
			return false
		}
		p--
		if keyQuote == '"' && p >= 0 && s[p] == '\\' {
			p--
		}
	}
	if p < 0 {
		return true
	}
	b := s[p]
	return b == '\n' || b == '\r' || isSpaceByte(b) || b == ',' || b == ';' || b == '{' || b == '[' || b == '('
}

func (qt *quoteTables) ensureAll() {
	if qt.squote != nil {
		return
	}
	n := len(qt.s)
	sTok := make([]bool, n)
	dTok := make([]bool, n)
	eTok := make([]bool, n)
	bs := 0
	for i := 0; i < n; i++ {
		ch := qt.s[i]
		if ch == '\n' || ch == '\r' {
			bs = 0
			continue
		}
		if ch == '\\' {
			bs++
			continue
		}
		if ch == '\'' {
			sTok[i] = true
		} else if ch == '"' {
			if bs%2 == 0 {
				dTok[i] = true
			} else if bs%4 == 1 {
				eTok[i] = true
			}
		}
		bs = 0
	}
	rawS := buildLineTableFromMarks(qt.s, sTok)
	rawD := buildLineTableFromMarks(qt.s, dTok)
	rawE := buildLineTableFromMarks(qt.s, eTok)

	for i := 0; i < n; i++ {
		if sTok[i] && precededByFieldAssign(qt.s, i) {
			q := rawS.next[i]
			if q >= 0 && (q+1 == n || isFieldBoundary(qt.s[q+1])) {
				for k := i + 1; k < q; k++ {
					dTok[k] = false
					eTok[k] = false
				}
				i = q
			}
		}
	}
	for i := 0; i < n; i++ {
		if dTok[i] && precededByFieldAssign(qt.s, i) {
			q := rawD.next[i]
			if q >= 0 && (q+1 == n || isFieldBoundary(qt.s[q+1])) {
				for k := i + 1; k < q; k++ {
					sTok[k] = false
				}
				i = q
			}
		}
	}
	for i := 0; i < n; i++ {
		if eTok[i] && i > 0 && qt.s[i-1] == '\\' && precededByFieldAssign(qt.s, i-1) {
			q := rawE.next[i]
			if q >= 0 && (q+1 == n || isFieldBoundary(qt.s[q+1])) {
				for k := i + 1; k < q; k++ {
					sTok[k] = false
				}
				i = q
			}
		}
	}

	qt.squote = buildLineTableFromMarks(qt.s, sTok)
	qt.dquote = buildLineTableFromMarks(qt.s, dTok)
	qt.esc = buildLineTableFromMarks(qt.s, eTok)
}

func (qt *quoteTables) singleQuotePairClose(idx int) int {
	qt.ensureAll()
	return qt.squote.pairClose(idx)
}

func (qt *quoteTables) doubleQuotePairClose(idx int) int {
	qt.ensureAll()
	return qt.dquote.pairClose(idx)
}

func (qt *quoteTables) escQuotePairClose(quoteIdx int) int {
	qt.ensureAll()
	return qt.esc.pairClose(quoteIdx)
}

func consumeSensitiveKVValue(s string, pos int, quotedColon bool, jsonMemo, escMemo []int, hasBracket, hasEscQuote bool, lastDQuote int, qt *quoteTables) (int, bool) {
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
		}
	}
	if j == pos && j < n && hasBracket && (s[j] == '{' || s[j] == '[') {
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
	for j < n && !isSpaceByte(s[j]) {
		atValueStart := j > pos && (s[j-1] == '=' || s[j-1] == ':')
		switch s[j] {
		case '\'':
			if atValueStart {
				end := findMultilineSingleQuote(s, j)
				if end < 0 {
					return n, false
				}
				j = end + 1
				continue
			}
			if end := qt.singleQuotePairClose(j); end >= 0 {
				j = end + 1
				continue
			}
			j++
		case '"':
			if atValueStart {
				end := findMultilineDoubleQuote(s, j)
				if end < 0 {
					return n, false
				}
				j = end + 1
				continue
			}
			if end := qt.doubleQuotePairClose(j); end >= 0 {
				j = end + 1
				continue
			}
			j++
		case '\\':
			if j+1 < n && s[j+1] == '"' {
				if atValueStart {
					end := findMultilineEscapedQuote(s, j)
					if end < 0 {
						return n, false
					}
					j = end + 1
					continue
				}
				if end := qt.escQuotePairClose(j + 1); end >= 0 {
					j = end + 1
					continue
				}
			}
			j++
		case '{', '[':
			if hasBracket && (j == pos || atValueStart) {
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
		default:
			j++
		}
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
	hasBracket := strings.ContainsAny(s, "{[")
	kvMatches := sensitiveKVAssignRe.FindAllStringIndex(s, -1)
	if len(kvMatches) > 0 {
		preKVSpans := findPreKVSecretSpans(s)
		if len(preKVSpans) > 0 {
			filtered := kvMatches[:0]
			sp := 0
			for _, m := range kvMatches {
				for sp < len(preKVSpans) && preKVSpans[sp][1] <= m[0] {
					sp++
				}
				if sp < len(preKVSpans) && preKVSpans[sp][0] <= m[0] && m[0] < preKVSpans[sp][1] {
					continue
				}
				filtered = append(filtered, m)
			}
			kvMatches = filtered
		}
	}
	if !hasBracket && len(kvMatches) == 0 {
		return redactRegexRules(s)
	}
	var b strings.Builder
	hasEscQuote := strings.Contains(s, `\"`)
	var jsonMemo, escMemo []int
	lastDQuote := -1
	if hasBracket {
		jsonMemo = make([]int, len(s))
		lastDQuote = findLastUnescapedDQuote(s)
		if hasEscQuote {
			escMemo = make([]int, len(s))
		}
	}
	qt := &quoteTables{s: s}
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
			valEnd, stoppedAtDelim := consumeSensitiveKVValue(s, valStart, isQuotedColon, jsonMemo, escMemo, hasBracket, hasEscQuote, lastDQuote, qt)
			for !stoppedAtDelim && k+1 < len(kvMatches) && kvMatches[k+1][0] < valEnd {
				k++
				if kvMatches[k][1] >= valEnd {
					nextEnd, nextStopped := consumeSensitiveKVValue(s, kvMatches[k][1], false, jsonMemo, escMemo, hasBracket, hasEscQuote, lastDQuote, qt)
					if nextEnd > valEnd {
						valEnd = nextEnd
						stoppedAtDelim = nextStopped
					}
				}
			}
			if valEnd > valStart {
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
			i = valStart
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
