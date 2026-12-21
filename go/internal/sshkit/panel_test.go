package sshkit

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPanelDeliveryRequiresTrustAuthAndSubscription(t *testing.T) {
	for _, tc := range []struct {
		scenario                   string
		https, login, subscription bool
	}{
		{"valid", true, true, true}, {"first-login", true, true, true},
		{"untrusted-certificate", false, false, false}, {"redirect", true, false, false},
		{"bad-login", true, false, false}, {"unauthenticated", true, false, false},
		{"malformed", true, false, false}, {"empty", true, true, false},
		{"missing-token", true, true, false}, {"no-usable-nodes", true, true, false},
		{"bad-uri", true, true, false}, {"sub-not-found", true, true, false},
		{"auth-redirect", true, false, false}, {"initial-change-required", true, true, false},
		{"html-unavailable", true, false, false},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			var calls atomic.Int32
			panel := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				user, pw, auth := r.BasicAuth()
				if r.URL.Path == "/api/password/state" && !auth {
					switch tc.scenario {
					case "redirect":
						http.Redirect(w, r, "/forbidden", http.StatusFound)
					case "unauthenticated":
						io.WriteString(w, `{"ok":true,"required":false}`)
					default:
						w.WriteHeader(http.StatusUnauthorized)
					}
					return
				}
				if strings.HasPrefix(r.URL.Path, "/s/") {
					if auth {
						t.Error("subscription received admin credentials")
					}
					switch tc.scenario {
					case "empty":
						return
					case "bad-uri":
						io.WriteString(w, base64.StdEncoding.EncodeToString([]byte("https://example.invalid/")))
					case "sub-not-found":
						w.WriteHeader(http.StatusNotFound)
					default:
						io.WriteString(w, base64.StdEncoding.EncodeToString([]byte("vless://fixture@example.invalid:443?security=reality")))
					}
					return
				}
				if !auth || user != "admin" || pw != "fixture" || tc.scenario == "bad-login" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				switch r.URL.Path {
				case "/api/password/state":
					if tc.scenario == "auth-redirect" {
						http.Redirect(w, r, "/forbidden", http.StatusFound)
						return
					}
					if tc.scenario == "malformed" {
						io.WriteString(w, "<html>")
						return
					}
					fmt.Fprintf(w, `{"ok":true,"required":%t}`, tc.scenario == "first-login" || tc.scenario == "initial-change-required")
				case "/", "/change-password":
					if tc.scenario == "html-unavailable" {
						w.WriteHeader(503)
						return
					}
					io.WriteString(w, "<!doctype html><title>OwnLine</title>")
				case "/api/bootstrap":
					token := "abcdef0000000000"
					if tc.scenario == "missing-token" {
						token = ""
					}
					fmt.Fprintf(w, `{"ok":true,"settings":{"sub_token":%q,"sub_url":"https://unused.invalid/"},"nodes":[{"name":"private-marker","role":"private-marker","type":"private-marker","password":"private-marker","enabled":%t}]}`, token, tc.scenario != "no-usable-nodes")
				default:
					t.Error("unexpected request or redirect")
					w.WriteHeader(404)
				}
			}))
			panel.Config.ErrorLog = log.New(io.Discard, "", 0)
			panel.StartTLS()
			defer panel.Close()
			tr := panel.Client().Transport
			if tc.scenario == "untrusted-certificate" {
				tr = nil
			}
			client, err := NewPanelClient(map[string]string{"dashboard_url": panel.URL, "username": "admin", "password": "fixture"}, tr)
			if err != nil {
				t.Fatal(err)
			}
			initial := ""
			if tc.scenario == "first-login" {
				initial = "abcdef0000000000"
			}
			ev := client.Verify(t.Context(), initial)
			if ev.HTTPS != tc.https || ev.Login != tc.login || ev.Subscription != tc.subscription || ev.Verified() != (tc.https && tc.login && tc.subscription) {
				t.Fatalf("unexpected delivery evidence %v", ev)
			}
			if !tc.https && calls.Load() != 0 {
				t.Fatal("untrusted certificate received HTTP data")
			}
			raw, _ := json.Marshal(ev.Nodes)
			if strings.Contains(string(raw), "private-marker") || strings.Contains(string(raw), "password") {
				t.Fatal("unsafe node projection")
			}
			if tc.scenario == "valid" && (len(ev.Nodes) != 1 || len(ev.Nodes[0].ID) != 32 || ev.Nodes[0].Role != "other" || ev.Nodes[0].Protocol != "other") {
				t.Fatal("missing safe node view")
			}
		})
	}
}

func TestPanelRejectsUntrustedOrigin(t *testing.T) {
	for _, raw := range []string{"", "http://example.invalid", "https://x:y@example.invalid", "https://example.invalid/s/value", "https://example.invalid/?private=marker", "https://example.invalid/#marker", "https://example.invalid:99999"} {
		if _, err := PanelOrigin(raw); err == nil {
			t.Fatal("unsafe origin accepted")
		}
	}
	got, err := PanelOrigin("https://EXAMPLE.INVALID:8443/")
	if err != nil || got != "https://example.invalid:8443" {
		t.Fatal("unexpected origin normalization")
	}
}
