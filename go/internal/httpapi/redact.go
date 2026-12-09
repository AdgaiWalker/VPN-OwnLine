package httpapi

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var (
	redactRules = []struct {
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
		{regexp.MustCompile(`(?i)((?:\\?["'])?\b(?:password|passwd|passphrase|secret_key|secret_id|secretkey|secretid|secret|private_key|temp_password|sub_token|token)\b(?:\\?["'])?\s*[=:]\s*)(?:\\?["'])?([^\s,;'"}\]]{1,256})(?:\\?["'])?`), "${1}[REDACTED]"},
	}

	secretKeySubstrs = []string{
		"password", "passwd", "passphrase", "private_key", "secret",
		"cookie", "credential", "sub_token", "proxy_url", "isp_proxy", "raw_input",
	}

	safeMetaKeys = map[string]bool{
		"auth_type":       true,
		"credential_type": true,
		"token_ttl":       true,
	}

	feedbackDropKeys = map[string]bool{
		"ip":        true,
		"client_ip": true,
		"host":      true,
		"exit_ip":   true,
		"server":    true,
		"sub_url":   true,
		"sub_token": true,
	}
)

func isSecretKey(key string) bool {
	low := strings.ToLower(strings.TrimSpace(key))
	if low == "" || safeMetaKeys[low] {
		return false
	}
	if low == "token" || low == "auth" || low == "authorization" {
		return true
	}
	for _, sub := range secretKeySubstrs {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return false
}

// RedactText removes credentials, tokens, private keys, and proxy URIs from text.
func RedactText(s string) string {
	out := s
	for _, r := range redactRules {
		out = r.re.ReplaceAllString(out, r.repl)
	}
	return out
}

func sanitizeFeedbackValue(v any, depth int) any {
	if depth > 6 {
		return "[REDACTED]"
	}
	switch val := v.(type) {
	case nil, bool, float64, int, int64:
		return val
	case string:
		return RedactText(val)
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			low := strings.ToLower(strings.TrimSpace(k))
			if feedbackDropKeys[low] {
				continue
			}
			if isSecretKey(low) {
				out[k] = "[REDACTED]"
				continue
			}
			out[k] = sanitizeFeedbackValue(item, depth+1)
		}
		return out
	case []any:
		limit := len(val)
		if limit > 30 {
			limit = 30
		}
		out := make([]any, 0, limit)
		for i := 0; i < limit; i++ {
			out = append(out, sanitizeFeedbackValue(val[i], depth+1))
		}
		return out
	default:
		return RedactText("")
	}
}

func sanitizeDiagnostics(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return map[string]any{}
	}
	cleaned, ok := sanitizeFeedbackValue(m, 0).(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return cleaned
}

func appendBoundedJSONL(path string, entry map[string]any, maxLines int, maxBytes int) error {
	lineBytes, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	line := string(lineBytes)

	return store.WithFileLock(path, func(abs string) error {
		var lines []string
		if f, err := os.Open(abs); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for sc.Scan() {
				t := strings.TrimSpace(sc.Text())
				if t != "" {
					lines = append(lines, t)
				}
			}
			_ = f.Close()
		}

		lines = append(lines, line)
		if len(lines) > maxLines {
			lines = lines[len(lines)-maxLines:]
		}
		for len(lines) > 1 {
			total := 0
			for _, ln := range lines {
				total += len(ln) + 1
			}
			if total <= maxBytes {
				break
			}
			lines = lines[1:]
		}

		content := strings.Join(lines, "\n") + "\n"
		tmp, err := os.CreateTemp(filepath.Dir(abs), "."+filepath.Base(abs)+"-*")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tmpName)
			}
		}()
		if _, err := tmp.WriteString(content); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := os.Chmod(tmpName, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmpName, abs); err != nil {
			return err
		}
		cleanup = false
		return nil
	})
}

func readBoundedJSONL(path string, limit int) []map[string]any {
	var out []map[string]any
	_ = store.WithFileLock(path, func(abs string) error {
		f, err := os.Open(abs)
		if err != nil {
			return nil
		}
		defer f.Close()

		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			t := strings.TrimSpace(sc.Text())
			if t == "" {
				continue
			}
			var m map[string]any
			if json.Unmarshal([]byte(t), &m) == nil && m != nil {
				out = append(out, m)
			}
		}
		if limit > 0 && len(out) > limit {
			out = out[len(out)-limit:]
		}
		return nil
	})
	if out == nil {
		return []map[string]any{}
	}
	return out
}
