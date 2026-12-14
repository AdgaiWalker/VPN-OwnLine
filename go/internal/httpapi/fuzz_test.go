package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func FuzzNormalizeAndRedact(f *testing.F) {
	f.Add("/api/nodes", "AKID1234567890ABCDEF password=TopSecret99")
	f.Add("/api/api///status.json/", "webu:webpass123@198.51.100.9:8080")
	f.Add("/", "-----BEGIN OPENSSH PRIVATE KEY-----\nBODY\n-----END OPENSSH PRIVATE KEY-----")
	f.Add("", "normal text")

	f.Fuzz(func(t *testing.T, path, text string) {
		norm := NormalizeAPIPath(path)
		if strings.Contains(norm, "//") {
			t.Fatalf("NormalizeAPIPath produced double slash: %q -> %q", path, norm)
		}
		_ = RedactText(text)
	})
}

func FuzzRouteDispatch(f *testing.F) {
	f.Add("GET", "/ping", "")
	f.Add("GET", "/api/nodes", "")
	f.Add("GET", "/s/deadbeef/clash", "")
	f.Add("POST", "/api/feedback", `{"message":"hi"}`)
	f.Add("POST", "/api/rotate", `{"dry_run":true}`)
	f.Add("POST", "/api/removenode", `{"name":"x"}`)

	dir := f.TempDir()
	srv := NewServer(dir)

	f.Fuzz(func(t *testing.T, method, path, body string) {
		if method != "GET" && method != "POST" && method != "HEAD" {
			method = "GET"
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		if strings.ContainsAny(path, "\r\n\x00 ?#") {
			return
		}
		req, err := http.NewRequest(method, "http://127.0.0.1:8099"+path, strings.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code < 100 || rec.Code > 599 {
			t.Fatalf("invalid HTTP status %d for %s %s", rec.Code, method, path)
		}
	})
}
