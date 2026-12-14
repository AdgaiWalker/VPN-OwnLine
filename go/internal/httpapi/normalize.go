package httpapi

import (
	"regexp"
	"strings"
)

var multiSlashRe = regexp.MustCompile(`/{2,}`)

// NormalizeAPIPath strips /api prefixes and trailing slashes for dual-prefix route parity.
func NormalizeAPIPath(path string) string {
	p := strings.TrimRight(multiSlashRe.ReplaceAllString(strings.TrimSpace(path), "/"), "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	for strings.HasPrefix(p, "/api/") {
		p = p[4:]
	}
	if p == "/api" {
		return ""
	}
	return p
}
