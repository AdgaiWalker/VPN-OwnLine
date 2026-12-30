package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestEditNodeISPAIOnlyToggleAndSiblingSync(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	if err := s.nodes.AddBatch([]core.Node{
		{
			Name: "or-vless", Host: "198.51.100.50", Port: 443, Role: "exit", Type: "vless", Enabled: true,
			PrivateKey: "priv-secret-key",
			ISP:        &core.ISPConfig{Type: "socks", Server: "198.51.100.90", ServerPort: 6174, Username: "alice", Password: "secret-isp-pw", UDP: true, AIOnly: false},
		},
		{
			Name: "or-vless-HY2", Host: "198.51.100.50", Port: 443, Role: "exit", Type: "hysteria2", Enabled: true,
			Password: "hy2-secret-pw", ObfsPassword: "hy2-obfs-pw",
			ISP: &core.ISPConfig{Type: "socks", Server: "198.51.100.90", ServerPort: 6174, Username: "alice", Password: "secret-isp-pw", UDP: true, AIOnly: false},
		},
		{
			Name: "plain-node", Host: "198.51.100.51", Port: 443, Role: "exit", Type: "vless", Enabled: true,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Reject isp_ai_only when node has no ISP or wrong type.
	if rec := doJSONReq(t, s, http.MethodPost, "/api/editnode", nil, map[string]any{"name": "plain-node", "isp_ai_only": true}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for isp_ai_only without ISP, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSONReq(t, s, http.MethodPost, "/api/editnode", nil, map[string]any{"name": "or-vless", "isp_ai_only": "yes"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-bool isp_ai_only, got %d: %s", rec.Code, rec.Body.String())
	}

	// Toggle true -> preserves stored credentials, syncs companion HY2 sibling, and strips secrets from response.
	rec := doJSONReq(t, s, http.MethodPost, "/api/editnode", nil, map[string]any{"name": "or-vless", "isp_ai_only": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("isp_ai_only=true failed: %d %s", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	for _, secret := range []string{"secret-isp-pw", "priv-secret-key", `"username":"alice"`} {
		if strings.Contains(bodyStr, secret) {
			t.Fatalf("SECURITY VIOLATION: /api/editnode leaked %q in %s", secret, bodyStr)
		}
	}
	nodes, err := s.nodes.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, nm := range []string{"or-vless", "or-vless-HY2"} {
		found := false
		for _, n := range nodes {
			if n.Name == nm {
				found = true
				if n.ISP == nil || !n.ISP.AIOnly || n.ISP.Password != "secret-isp-pw" || !n.ISP.UDP || n.ISP.Server != "198.51.100.90" {
					t.Fatalf("%s ISP state unexpected after toggle: %+v", nm, n.ISP)
				}
			}
		}
		if !found {
			t.Fatalf("missing node %s", nm)
		}
	}

	// Same-value retry is idempotent and returns unchanged (no redundant restart/apply).
	recSame := doJSONReq(t, s, http.MethodPost, "/api/editnode", nil, map[string]any{"name": "or-vless", "isp_ai_only": true})
	if recSame.Code != http.StatusOK || !strings.Contains(recSame.Body.String(), `"config_sync":"unchanged"`) {
		t.Fatalf("expected same-value isp_ai_only to return unchanged, got %d %s", recSame.Code, recSame.Body.String())
	}

	// /api/nodes and /api/bootstrap public projections must strip all node and ISP credentials.
	for _, path := range []string{"/api/nodes", "/api/bootstrap"} {
		grec := httptest.NewRecorder()
		s.ServeHTTP(grec, httptest.NewRequest(http.MethodGet, path, nil))
		if grec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d", path, grec.Code)
		}
		for _, secret := range []string{"secret-isp-pw", "priv-secret-key", "hy2-secret-pw", "hy2-obfs-pw", `"username":"alice"`} {
			if strings.Contains(grec.Body.String(), secret) {
				t.Fatalf("SECURITY VIOLATION: GET %s leaked %q", path, secret)
			}
		}
	}
}

func TestToggleHY2InheritsHostISP(t *testing.T) {
	dir := t.TempDir()
	nm := core.NewNodeManager(dir)
	if err := nm.Add(core.Node{
		Name: "or-vless", Host: "198.51.100.60", Port: 443, Role: "exit", Type: "vless", Enabled: true,
		ExitIP: "203.0.113.88",
		ISP:    &core.ISPConfig{Type: "socks", Server: "203.0.113.77", ServerPort: 6174, Username: "u", Password: "p", AIOnly: true},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := nm.ToggleHY2("or-vless", "198.51.100.60", true); err != nil {
		t.Fatal(err)
	}
	hy, ok, err := nm.Get("or-vless-HY2")
	if err != nil || !ok {
		t.Fatalf("expected companion HY2 node, ok=%t err=%v", ok, err)
	}
	if hy.ISP == nil || hy.ISP.Server != "203.0.113.77" || !hy.ISP.AIOnly || hy.ISP.Password != "p" || hy.ExitIP != "203.0.113.88" {
		t.Fatalf("HY2 creation must inherit ISP and ExitIP, got isp=%+v exit_ip=%q", hy.ISP, hy.ExitIP)
	}
}

func TestNodeDiagnoseTriangleRoutingRateLimitAndRedaction(t *testing.T) {
	origTrace := diagTraceURL
	origDL := diagDownloadBaseURL
	origKernel := diagReadKernelTuningFn
	origAllowPriv := diagAllowPrivateForTest
	origCooldown := diagHostCooldown
	t.Cleanup(func() {
		diagTraceURL = origTrace
		diagDownloadBaseURL = origDL
		diagReadKernelTuningFn = origKernel
		diagAllowPrivateForTest = origAllowPriv
		diagHostCooldown = origCooldown
	})
	diagAllowPrivateForTest = true
	diagHostCooldown = 0

	diagReadKernelTuningFn = func() *KernelTuningInfo {
		return &KernelTuningInfo{CongestionControl: "cubic", Qdisc: "fq_codel", RmemMax: 212992, BBRActive: false}
	}

	payload := bytes.Repeat([]byte("a"), 1_000_000)
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/cdn-cgi/trace"):
			_, _ = w.Write([]byte("ip=136.67.3.190\ncolo=SJC\n"))
		case strings.HasPrefix(r.URL.Path, "/__down"):
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer directSrv.Close()

	var ispStatus atomic.Int32
	ispStatus.Store(http.StatusOK)
	ispTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(90 * time.Millisecond)
		switch {
		case strings.HasPrefix(r.URL.Path, "/cdn-cgi/trace"):
			_, _ = w.Write([]byte("ip=168.158.184.163\ncolo=EWR\n"))
		case strings.HasPrefix(r.URL.Path, "/__down"):
			if ispStatus.Load() == http.StatusTooManyRequests {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ispTarget.Close()

	ispURL, _ := url.Parse(ispTarget.URL)
	_, socksPort := startFakeSOCKS5(t, "diaguser", "secret-diag-pw", ispURL.Host)

	diagTraceURL = directSrv.URL + "/cdn-cgi/trace"
	diagDownloadBaseURL = directSrv.URL + "/__down?bytes="

	dir := t.TempDir()
	s := NewServer(dir)
	directURL, _ := url.Parse(directSrv.URL)
	directHost, directPortStr, _ := splitHostPortDefault(directURL.Host)
	directPort := 443
	if p, err := strconvAtoi(directPortStr); err == nil {
		directPort = p
	}
	if err := s.nodes.Add(core.Node{
		Name: "local-node", Host: directHost, Port: directPort, Role: "exit", Type: "vless", Local: true, Enabled: true,
		ISP: &core.ISPConfig{Type: "socks", Server: "127.0.0.1", ServerPort: socksPort, Username: "diaguser", Password: "secret-diag-pw", UDP: false, AIOnly: false},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Local node triangle routing (SJC direct vs EWR ISP with +90ms RTT).
	rec := doJSONReq(t, s, http.MethodPost, "/api/node/diagnose", nil, map[string]any{"name": "local-node", "download_mb": 1})
	if rec.Code != http.StatusOK {
		t.Fatalf("diagnose status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret-diag-pw") {
		t.Fatal("SECURITY VIOLATION: proxy password leaked in diagnose response")
	}
	var res NetworkDiagResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.RemoteNode || !res.HasISP || res.ISPAIOnly || res.DirectEgress.Colo != "SJC" || res.ISPEgress == nil || res.ISPEgress.Colo != "EWR" {
		t.Fatalf("unexpected diagnose result: %+v", res)
	}
	if !res.DirectEgress.WarmOK || !res.ISPEgress.WarmOK || res.NodeTCP.Attempted != 3 || res.NodeTCP.Succeeded != 3 {
		t.Fatalf("expected warm RTT and attempted/succeeded TCP counts: %+v", res)
	}
	if res.KernelTuning == nil || !res.KernelTuning.IsSystemDefault || res.KernelTuning.HostScope != "local" {
		t.Fatalf("expected kernel tuning host scope metadata: %+v", res.KernelTuning)
	}
	if res.Verdict.Code != "triangle_routing" || res.Verdict.Severity != "warn" {
		t.Fatalf("expected triangle_routing verdict, got %+v", res.Verdict)
	}
	joinedRecs := strings.Join(res.Verdict.Recommendations, " | ")
	if !strings.Contains(joinedRecs, "AI-only") || !strings.Contains(joinedRecs, "BBR") {
		t.Fatalf("expected AI-only and BBR recommendations, got %q", joinedRecs)
	}
	logRaw, err := os.ReadFile(filepath.Join(dir, "events.log"))
	if err == nil && strings.Contains(string(logRaw), "secret-diag-pw") {
		t.Fatal("SECURITY VIOLATION: proxy password leaked into events.log")
	}

	// 2. Shared IP HTTP 429 detection.
	ispStatus.Store(http.StatusTooManyRequests)
	rec429 := doJSONReq(t, s, http.MethodPost, "/api/node/diagnose", nil, map[string]any{"name": "local-node", "download_mb": 1})
	if rec429.Code != http.StatusOK {
		t.Fatalf("diagnose 429 status=%d body=%s", rec429.Code, rec429.Body.String())
	}
	var res429 NetworkDiagResult
	if err := json.Unmarshal(rec429.Body.Bytes(), &res429); err != nil {
		t.Fatal(err)
	}
	if res429.ISPEgress == nil || !res429.ISPEgress.RateLimited || res429.Verdict.Code != "shared_ip_rate_limited" {
		t.Fatalf("expected shared_ip_rate_limited verdict, got %+v", res429)
	}
}

func TestDiagnoseLimitsDialPolicyAndRedaction(t *testing.T) {
	// 1. Concurrency cap and host cooldown return 429.
	s := NewServer(t.TempDir())
	if err := s.nodes.Add(core.Node{Name: "n1", Host: "198.51.100.1", Port: 443, Role: "exit", Type: "vless", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	s.diagSem <- struct{}{}
	s.diagSem <- struct{}{}
	if rec := doJSONReq(t, s, http.MethodPost, "/api/node/diagnose", nil, map[string]any{"name": "n1"}); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when diag concurrency full, got %d", rec.Code)
	}
	<-s.diagSem
	<-s.diagSem

	origCooldown := diagHostCooldown
	t.Cleanup(func() { diagHostCooldown = origCooldown })
	diagHostCooldown = 10 * time.Second
	release, code, _ := s.acquireDiagSlot("198.51.100.1")
	if code != 0 {
		t.Fatalf("first slot acquire failed: %d", code)
	}
	release()
	if _, code2, _ := s.acquireDiagSlot("198.51.100.1"); code2 != http.StatusTooManyRequests {
		t.Fatalf("expected cooldown 429 on second immediate acquire, got %d", code2)
	}

	// 2. Dial policy blocks loopback, RFC1918 (when allowPrivate=false), and cloud metadata always.
	d := &net.Dialer{Timeout: time.Second}
	for _, blocked := range []string{"127.0.0.1:80", "169.254.169.254:80", "10.0.0.1:80", "0.0.0.0:80"} {
		if _, err := dialWithPolicy(context.Background(), d, "tcp", blocked, false); err == nil {
			t.Fatalf("expected dial policy to block %s", blocked)
		}
	}
	if _, err := dialWithPolicy(context.Background(), d, "tcp", "169.254.169.254:80", true); err == nil {
		t.Fatal("expected metadata link-local to be blocked even when allowPrivate=true")
	}

	// 3. HTTP proxy error redaction returns fixed category and scrubs encoded/base64 credentials.
	isp := &core.ISPConfig{Type: "http", Username: "u+1", Password: "p/w=secret"}
	rawErr := errors.New("proxy response 407 user=" + url.QueryEscape(isp.Username) + " pass=" + url.QueryEscape(isp.Password) + " basic=" + base64.StdEncoding.EncodeToString([]byte(isp.Username+":"+isp.Password)))
	if got := redactDiagErr(rawErr, isp); got != "proxy auth failed" {
		t.Fatalf("expected safe fixed HTTP proxy error, got %q", got)
	}
	scrubbed := redactProbeDiag(rawErr.Error(), isp)
	if strings.Contains(scrubbed, url.QueryEscape(isp.Password)) || strings.Contains(scrubbed, base64.StdEncoding.EncodeToString([]byte(isp.Username+":"+isp.Password))) {
		t.Fatalf("encoded or base64 credentials leaked after redactProbeDiag: %q", scrubbed)
	}
}

func TestSOCKS5DialContextCancelsSilentProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		accepted <- struct{}{}
		buf := make([]byte, 16)
		_, _ = conn.Read(buf)
		time.Sleep(5 * time.Second)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, derr := socks5DialContext(ctx, ln.Addr().String(), "", "", "198.51.100.1:443")
	if derr == nil {
		t.Fatal("expected error from silent SOCKS5 proxy on ctx timeout")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("socks5DialContext ignored context timeout (took %v)", time.Since(start))
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Fatal("proxy never accepted connection")
	}
}

func TestClassifyNetworkDiagnosisTruthTable(t *testing.T) {
	cases := []struct {
		name     string
		res      NetworkDiagResult
		wantCode string
		wantSev  string
	}{
		{
			name:     "tcp_unreachable_vless",
			res:      NetworkDiagResult{NodeType: "vless", NodeTCP: TCPProbeLeg{OK: false, Error: "refused"}},
			wantCode: "node_tcp_unreachable", wantSev: "bad",
		},
		{
			name:     "tcp_unreachable_hy2",
			res:      NetworkDiagResult{NodeType: "hysteria2", NodeTCP: TCPProbeLeg{OK: false}},
			wantCode: "hy2_udp_not_probed", wantSev: "warn",
		},
		{
			name:     "remote_master_vantage_only",
			res:      NetworkDiagResult{RemoteNode: true, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true}, ISPEgress: &EgressProbeLeg{OK: true}},
			wantCode: "master_vantage_only", wantSev: "ok",
		},
		{
			name:     "remote_isp_failed_from_master",
			res:      NetworkDiagResult{RemoteNode: true, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true}, ISPEgress: &EgressProbeLeg{OK: false, Error: "auth failed"}},
			wantCode: "isp_probe_failed_from_master", wantSev: "warn",
		},
		{
			name:     "local_direct_failed_even_if_isp_ok",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: false}, ISPEgress: &EgressProbeLeg{OK: true}},
			wantCode: "direct_egress_failed", wantSev: "bad",
		},
		{
			name:     "local_isp_timeout",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true}, ISPEgress: &EgressProbeLeg{OK: false, TimedOut: true}},
			wantCode: "probe_timeout", wantSev: "warn",
		},
		{
			name:     "local_triangle_routing_requires_warm_ok",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true, WarmOK: true, Colo: "SJC", WarmRTTMs: 120}, ISPEgress: &EgressProbeLeg{OK: true, WarmOK: true, Colo: "EWR", WarmRTTMs: 220}},
			wantCode: "triangle_routing", wantSev: "warn",
		},
		{
			name:     "local_no_triangle_when_warm_missing",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true, WarmOK: false, Colo: "SJC", WarmRTTMs: 0}, ISPEgress: &EgressProbeLeg{OK: true, WarmOK: true, Colo: "EWR", WarmRTTMs: 220}},
			wantCode: "healthy", wantSev: "ok",
		},
		{
			name:     "local_isp_throughput_bottleneck",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true, SteadyMbps: 100}, ISPEgress: &EgressProbeLeg{OK: true, SteadyMbps: 30}},
			wantCode: "isp_proxy_bottleneck", wantSev: "warn",
		},
		{
			name:     "local_isp_high_latency",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true, WarmOK: true, Colo: "SJC", WarmRTTMs: 100}, ISPEgress: &EgressProbeLeg{OK: true, WarmOK: true, Colo: "SJC", WarmRTTMs: 200}},
			wantCode: "isp_high_latency", wantSev: "warn",
		},
		{
			name:     "local_shared_ip_429",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: true, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true}, ISPEgress: &EgressProbeLeg{RateLimited: true}},
			wantCode: "shared_ip_rate_limited", wantSev: "warn",
		},
		{
			name:     "local_healthy",
			res:      NetworkDiagResult{RemoteNode: false, HasISP: false, NodeTCP: TCPProbeLeg{OK: true}, DirectEgress: EgressProbeLeg{OK: true, SteadyMbps: 100}},
			wantCode: "healthy", wantSev: "ok",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := classifyNetworkDiagnosis(&tc.res)
			if v.Code != tc.wantCode || v.Severity != tc.wantSev {
				t.Fatalf("got (%s, %s), want (%s, %s) summary=%q", v.Code, v.Severity, tc.wantCode, tc.wantSev, v.Summary)
			}
		})
	}
}

func splitHostPortDefault(hostport string) (string, string, error) {
	i := strings.LastIndexByte(hostport, ':')
	if i < 0 {
		return hostport, "", nil
	}
	return hostport[:i], hostport[i+1:], nil
}

func strconvAtoi(s string) (int, error) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, os.ErrInvalid
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func TestPBT_ClassifyNetworkDiagnosisInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(2026122923))
	colos := []string{"", "SJC", "LAX", "EWR", "ORD"}
	ccs := []string{"", "cubic", "bbr", "reno"}
	for i := 0; i < 200; i++ {
		res := &NetworkDiagResult{
			RemoteNode: rng.Intn(2) == 1,
			HasISP:     rng.Intn(2) == 1,
			ISPAIOnly:  rng.Intn(2) == 1,
			ISPUDP:     rng.Intn(2) == 1,
			NodeTCP: TCPProbeLeg{
				OK: rng.Intn(5) != 0,
			},
			DirectEgress: EgressProbeLeg{
				OK:         rng.Intn(5) != 0,
				WarmOK:     rng.Intn(3) != 0,
				Colo:       colos[rng.Intn(len(colos))],
				WarmRTTMs:  float64(rng.Intn(400)),
				SteadyMbps: float64(rng.Intn(200)),
			},
			KernelTuning: &KernelTuningInfo{
				CongestionControl: ccs[rng.Intn(len(ccs))],
			},
		}
		res.KernelTuning.BBRActive = res.KernelTuning.CongestionControl == "bbr"
		if res.HasISP {
			res.ISPEgress = &EgressProbeLeg{
				OK:          rng.Intn(4) != 0,
				WarmOK:      rng.Intn(3) != 0,
				RateLimited: rng.Intn(8) == 0,
				Colo:        colos[rng.Intn(len(colos))],
				WarmRTTMs:   float64(rng.Intn(700)),
				SteadyMbps:  float64(rng.Intn(200)),
			}
		}
		v := classifyNetworkDiagnosis(res)
		if v.Code == "" || v.Summary == "" {
			t.Fatalf("iter %d: empty code or summary: %+v", i, v)
		}
		if v.Severity != "ok" && v.Severity != "warn" && v.Severity != "bad" {
			t.Fatalf("iter %d: invalid severity %q", i, v.Severity)
		}
		if !res.NodeTCP.OK && v.Code == "healthy" {
			t.Fatalf("iter %d: TCP failure must never classify healthy: %+v", i, v)
		}
		if !res.RemoteNode && res.NodeTCP.OK && !res.DirectEgress.OK && v.Code == "healthy" {
			t.Fatalf("iter %d: local direct failure must never classify healthy: %+v", i, v)
		}
	}
}
