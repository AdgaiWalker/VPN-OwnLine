package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ops"
)

// startFakeSOCKS5 runs a minimal SOCKS5 server requiring user/pass auth that
// tunnels every CONNECT to tunnelAddr, regardless of the requested target.
func startFakeSOCKS5(t *testing.T, user, pass, tunnelAddr string) (addr string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(c, methods); err != nil {
					return
				}
				offersAuth := false
				for _, m := range methods {
					if m == 0x02 {
						offersAuth = true
					}
				}
				if !offersAuth {
					_, _ = c.Write([]byte{0x05, 0xff})
					return
				}
				_, _ = c.Write([]byte{0x05, 0x02})
				ah := make([]byte, 2)
				if _, err := io.ReadFull(c, ah); err != nil {
					return
				}
				u := make([]byte, int(ah[1]))
				if _, err := io.ReadFull(c, u); err != nil {
					return
				}
				pl := make([]byte, 1)
				if _, err := io.ReadFull(c, pl); err != nil {
					return
				}
				p := make([]byte, int(pl[0]))
				if _, err := io.ReadFull(c, p); err != nil {
					return
				}
				if string(u) != user || string(p) != pass {
					_, _ = c.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = c.Write([]byte{0x01, 0x00})
				rh := make([]byte, 4)
				if _, err := io.ReadFull(c, rh); err != nil {
					return
				}
				var skip int
				switch rh[3] {
				case 0x01:
					skip = 4
				case 0x04:
					skip = 16
				case 0x03:
					lb := make([]byte, 1)
					if _, err := io.ReadFull(c, lb); err != nil {
						return
					}
					skip = int(lb[0])
				default:
					return
				}
				if _, err := io.ReadFull(c, make([]byte, skip+2)); err != nil {
					return
				}
				up, err := net.Dial("tcp", tunnelAddr)
				if err != nil {
					_, _ = c.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				go func() { _, _ = io.Copy(up, c) }()
				_, _ = io.Copy(c, up)
			}(conn)
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(portStr)
	return ln.Addr().String(), p
}

func TestProbeISPExitIPThroughSOCKS5(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("203.0.113.55\n"))
	}))
	defer echo.Close()
	echoURL, _ := url.Parse(echo.URL)

	_, socksPort := startFakeSOCKS5(t, "user1", "pass1", echoURL.Host)

	origEndpoints := ops.ExitProbeEndpoints
	origAllowPriv := ops.AllowPrivateDialForTest
	t.Cleanup(func() {
		ops.ExitProbeEndpoints = origEndpoints
		ops.AllowPrivateDialForTest = origAllowPriv
	})
	ops.AllowPrivateDialForTest = true
	ops.ExitProbeEndpoints = []string{echo.URL + "/ip"}

	isp := &core.ISPConfig{Type: "socks", Server: "127.0.0.1", ServerPort: socksPort, Username: "user1", Password: "pass1"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got := ops.ProbeISPExitIP(ctx, isp); got != "203.0.113.55" {
		t.Fatalf("SOCKS5 probe got %q, want 203.0.113.55", got)
	}

	bad := &core.ISPConfig{Type: "socks", Server: "127.0.0.1", ServerPort: socksPort, Username: "user1", Password: "wrong"}
	if got := ops.ProbeISPExitIP(ctx, bad); got != "" {
		t.Fatalf("bad credentials must yield empty exit IP, got %q", got)
	}
}

func TestProbeISPExitIPThroughHTTPProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte("203.0.113.66"))
		}
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	host, portStr, _ := net.SplitHostPort(pu.Host)
	port, _ := strconv.Atoi(portStr)

	origEndpoints := ops.ExitProbeEndpoints
	origAllowPriv := ops.AllowPrivateDialForTest
	t.Cleanup(func() {
		ops.ExitProbeEndpoints = origEndpoints
		ops.AllowPrivateDialForTest = origAllowPriv
	})
	ops.AllowPrivateDialForTest = true
	ops.ExitProbeEndpoints = []string{"http://ip-echo.invalid/ip"}

	isp := &core.ISPConfig{Type: "http", Server: host, ServerPort: port}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got := ops.ProbeISPExitIP(ctx, isp); got != "203.0.113.66" {
		t.Fatalf("HTTP proxy probe got %q, want 203.0.113.66", got)
	}
}

func TestPostPingRefreshesVerifiedExitIP(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	if err := srv.nodes.Add(core.Node{
		Name: "sv", Host: "127.0.0.1", Port: 1, Type: "vless", Role: "exit",
		Local: true, Enabled: true,
		ISP: &core.ISPConfig{Type: "socks", Server: "198.51.100.20", ServerPort: 6000, Username: "u", Password: "p"},
	}); err != nil {
		t.Fatal(err)
	}
	origProbe := exitProbeFn
	t.Cleanup(func() { exitProbeFn = origProbe })
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "168.158.185.30", []string{"ok"} }

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ping", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ping status %d body %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["exit_ip_updated"] != true {
		t.Fatalf("expected exit_ip_updated=true, got %v", payload["exit_ip_updated"])
	}
	list, err := srv.nodes.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("nodes list error: %v len=%d", err, len(list))
	}
	if list[0].ExitIP != "168.158.185.30" {
		t.Fatalf("expected ExitIP refreshed to verified egress, got %q", list[0].ExitIP)
	}
	if list[0].ISP == nil || list[0].ISP.Server != "198.51.100.20" {
		t.Fatalf("ISP ingress must be preserved separately, got %+v", list[0].ISP)
	}

	// A subsequent probe failure must not erase the verified egress IP.
	exitProbeFn = func(context.Context, *core.ISPConfig) (string, []string) { return "", []string{"failed"} }
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ping", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("second ping status %d", rec.Code)
	}
	list, _ = srv.nodes.List()
	if list[0].ExitIP != "168.158.185.30" {
		t.Fatalf("failed probe must keep previous ExitIP, got %q", list[0].ExitIP)
	}
}

func TestExitProbeRedactionLongestFirstAndFixedHTTPErrors(t *testing.T) {
	isp := &core.ISPConfig{Type: "http", Server: "127.0.0.1", ServerPort: 1, Username: "ab+c", Password: "p/w=secret"}
	encPass := url.QueryEscape(isp.Password)
	encUser := url.QueryEscape(isp.Username)
	raw := "proxy err raw=" + isp.Password + " enc=" + encPass + " user=" + encUser
	got := ops.RedactProbeDiag(raw, isp)
	for _, leak := range []string{isp.Password, encPass, encUser, "%2F", "%3D", "%2B"} {
		if strings.Contains(got, leak) {
			t.Fatalf("credential fragment %q leaked in RedactProbeDiag: %q", leak, got)
		}
	}
	origEndpoints := ops.ExitProbeEndpoints
	origAllowPriv := ops.AllowPrivateDialForTest
	t.Cleanup(func() {
		ops.ExitProbeEndpoints = origEndpoints
		ops.AllowPrivateDialForTest = origAllowPriv
	})
	ops.AllowPrivateDialForTest = true
	ops.ExitProbeEndpoints = []string{"http://ip-echo.invalid/ip"}
	ip, attempts := ops.ProbeISPExitIPDetailed(context.Background(), isp)
	if ip != "" || len(attempts) != 1 || !strings.Contains(attempts[0], "proxy connection refused") {
		t.Fatalf("expected fixed HTTP proxy error category, got ip=%q attempts=%v", ip, attempts)
	}
}
