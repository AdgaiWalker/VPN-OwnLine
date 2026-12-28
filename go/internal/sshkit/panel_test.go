package sshkit

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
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

type errRoundTripper struct {
	err error
}

func (e errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, e.err
}

func TestClassifyPanelRequestErrorAndNoLeak(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"canceled", fmt.Errorf("wrap: %w", context.Canceled), "canceled"},
		{"deadline", fmt.Errorf("wrap: %w", context.DeadlineExceeded), "timeout"},
		{"eof", io.ErrUnexpectedEOF, "eof"},
		{"tls_x509", x509.UnknownAuthorityError{}, "tls"},
		{"tls_text", errors.New("tls: handshake failure against 198.51.100.77 secret=pw123"), "tls"},
		{"connect", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused 198.51.100.77")}, "connect"},
		{"other", errors.New("Get https://secret.example.invalid/api?token=abcd1234"), "network"},
	}
	for _, tc := range cases {
		if got := classifyPanelRequestError(tc.err); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}

	sensitive := errors.New("Get https://198.51.100.77:8443/api/nodes: tls: bad cert pw=CANARY_SECRET_999")
	pc, err := NewPanelClient(map[string]string{
		"dashboard_url": "https://panel.example.invalid",
		"username":      "admin",
		"password":      "fixture",
	}, errRoundTripper{err: sensitive})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pc.ListNodes(context.Background())
	if err == nil {
		t.Fatal("expected error from ListNodes")
	}
	var prob *Problem
	if !errors.As(err, &prob) || prob.Code != "PANEL_REQUEST_FAILED" {
		t.Fatalf("expected PANEL_REQUEST_FAILED Problem, got %v", err)
	}
	if !strings.Contains(prob.Message, "(tls)") {
		t.Fatalf("expected safe (tls) tag in message, got %q", prob.Message)
	}
	for _, leak := range []string{"198.51.100.77", "CANARY_SECRET_999", "bad cert"} {
		if strings.Contains(prob.Message, leak) || strings.Contains(err.Error(), leak) {
			t.Fatalf("sensitive string %q leaked in %q / %q", leak, prob.Message, err.Error())
		}
	}
}
