package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestInvariantI3ConcurrentCaseInsensitiveJoinAndTokenPreservation(t *testing.T) {
	s := NewServer(t.TempDir())
	rec1 := s.joinTokens.Create("", "exit", 443, nil, 900)
	rec2 := s.joinTokens.Create("", "exit", 443, nil, 900)

	makeJoinReq := func(tok, name, host string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"token": tok,
			"name":  name,
			"role":  "exit",
			"host":  host,
			"port":  443,
			"uuid":  "11111111-1111-1111-1111-111111111111",
			"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			"sid":   "aabbccdd",
			"sni":   "www.apple.com",
		})
		r := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/register", bytes.NewReader(body))
		r.RemoteAddr = "127.0.0.1:43210"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}

	var okCount, conflictCount atomic.Int32
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		w := makeJoinReq(rec1.Token, "HK-Node-1", "198.51.100.11")
		if w.Code == http.StatusOK {
			okCount.Add(1)
		} else if w.Code == http.StatusConflict {
			conflictCount.Add(1)
		}
	}()
	go func() {
		defer wg.Done()
		w := makeJoinReq(rec2.Token, "hk-node-1", "198.51.100.12")
		if w.Code == http.StatusOK {
			okCount.Add(1)
		} else if w.Code == http.StatusConflict {
			conflictCount.Add(1)
		}
	}()
	wg.Wait()

	if okCount.Load() != 1 || conflictCount.Load() != 1 {
		t.Fatalf("expected exactly 1 success and 1 conflict, got ok=%d conflict=%d", okCount.Load(), conflictCount.Load())
	}
	// The losing token must NOT have been burned by the name conflict.
	_, tok1Alive := s.joinTokens.Lookup(rec1.Token, false)
	_, tok2Alive := s.joinTokens.Lookup(rec2.Token, false)
	if tok1Alive == tok2Alive {
		t.Fatalf("expected exactly one surviving token after conflict, got tok1=%v tok2=%v", tok1Alive, tok2Alive)
	}
}

func TestInvariantI5ExitModeMutualExclusionOnAddAndRestore(t *testing.T) {
	s := NewServer(t.TempDir())
	badNode := core.Node{
		Name:        "conflict-node",
		Host:        "203.0.113.20",
		Port:        443,
		Role:        "exit",
		WARPEnabled: true,
		ISP:         &core.ISPConfig{Type: "socks", Server: "198.51.100.5", ServerPort: 1080},
	}
	if err := s.nodes.AddBatch([]core.Node{badNode}); err == nil {
		t.Fatal("AddBatch accepted node with both WARPEnabled and ISP")
	}

	payload, _ := json.Marshal(map[string]any{
		"nodes": []any{
			map[string]any{
				"name":         "restored-conflict",
				"host":         "203.0.113.21",
				"port":         443,
				"role":         "exit",
				"warp_enabled": true,
				"isp":          map[string]any{"type": "socks", "server": "198.51.100.5", "server_port": 1080},
			},
		},
	})
	r := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/restore", bytes.NewReader(payload))
	r.Host = "panel.example.invalid"
	r.Header.Set("Origin", "https://panel.example.invalid")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on conflicting exit modes in /api/restore, got %d: %s", w.Code, w.Body.String())
	}
}

func TestInvariantI6ExtractClientIPIgnoresSpoofedXFFFromNonLoopback(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://panel.example.invalid/s/test", nil)
	r.RemoteAddr = "198.51.100.77:54321"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := extractClientIP(r); got != "198.51.100.77" {
		t.Fatalf("non-loopback peer must ignore X-Forwarded-For, got %q", got)
	}

	r.RemoteAddr = "127.0.0.1:54321"
	if got := extractClientIP(r); got != "1.2.3.4" {
		t.Fatalf("loopback proxy peer should honor X-Forwarded-For, got %q", got)
	}
}

func TestInvariantWARPRequiresLiveLoopbackVerification(t *testing.T) {
	s := NewServer(t.TempDir())
	if err := s.nodes.AddBatch([]core.Node{{
		Name:    "local-exit",
		Host:    "203.0.113.30",
		Port:    443,
		Role:    "exit",
		Type:    "vless",
		Enabled: true,
		Local:   true,
	}}); err != nil {
		t.Fatal(err)
	}
	origVerify := verifyWARPFn
	defer func() { verifyWARPFn = origVerify }()

	var probedPort int
	verifyWARPFn = func(_ context.Context, port int) error {
		probedPort = port
		return fmt.Errorf("loopback socks5 proxy on port %d unreachable", port)
	}

	payload, _ := json.Marshal(map[string]any{"name": "local-exit", "enabled": true})
	r := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/api/warp/toggle", bytes.NewReader(payload))
	r.Host = "panel.example.invalid"
	r.Header.Set("Origin", "https://panel.example.invalid")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when loopback WARP proxy is unreachable, got %d: %s", w.Code, w.Body.String())
	}
	if probedPort != 40000 {
		t.Fatalf("expected default WARP loopback port 40000 to be verified, got %d", probedPort)
	}
	n, found, err := s.nodes.Get("local-exit")
	if err != nil || !found || n.WARPEnabled {
		t.Fatalf("WARP must remain disabled after failed verification, got found=%v enabled=%v err=%v", found, n.WARPEnabled, err)
	}
}

func seedBenchmarkServer(b *testing.B, nodeCount int) *Server {
	b.Helper()
	s := NewServer(b.TempDir())
	if _, err := s.settings.SetDomain("bench.example.invalid"); err != nil {
		b.Fatal(err)
	}
	if _, err := s.settings.SetSubToken("0123456789abcdef0123456789abcdef"); err != nil {
		b.Fatal(err)
	}
	nodes := make([]core.Node, 0, nodeCount)
	for i := 0; i < nodeCount; i++ {
		nodes = append(nodes, core.Node{
			Name:      fmt.Sprintf("node-%02d", i),
			Host:      fmt.Sprintf("203.0.113.%d", (i%200)+1),
			Port:      443,
			Role:      "exit",
			Type:      "vless",
			UUID:      "11111111-1111-1111-1111-111111111111",
			PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
			ShortID:   "aabbccdd",
			SNI:       "www.apple.com",
			Enabled:   true,
			Local:     i == 0,
		})
	}
	if err := s.nodes.AddBatch(nodes); err != nil {
		b.Fatal(err)
	}
	return s
}

func BenchmarkBootstrap(b *testing.B) {
	s := seedBenchmarkServer(b, 20)
	// Warm caches once before timing.
	warmReq := httptest.NewRequest(http.MethodGet, "https://bench.example.invalid/api/bootstrap", nil)
	s.ServeHTTP(httptest.NewRecorder(), warmReq)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "https://bench.example.invalid/api/bootstrap", nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("unexpected status %d", w.Code)
		}
	}
}

func BenchmarkSubscription(b *testing.B) {
	s := seedBenchmarkServer(b, 20)
	warmReq := httptest.NewRequest(http.MethodGet, "https://bench.example.invalid/s/0123456789abcdef0123456789abcdef", nil)
	warmReq.RemoteAddr = "127.0.0.1:40000"
	s.ServeHTTP(httptest.NewRecorder(), warmReq)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "https://bench.example.invalid/s/0123456789abcdef0123456789abcdef", nil)
		// Rotate XFF via loopback to avoid hitting publicRL (60 req/60s) during benchmark.
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.%d.%d.%d", (i>>16)&255, (i>>8)&255, i&255))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("unexpected status %d: %s", w.Code, w.Body.String())
		}
	}
}
