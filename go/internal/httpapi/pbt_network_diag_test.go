package httpapi

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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
			ISP: &core.ISPConfig{Type: "socks", Server: "198.51.100.90", ServerPort: 6174, Username: "alice", Password: "secret-isp-pw", UDP: true, AIOnly: false},
		},
		{
			Name: "or-vless-HY2", Host: "198.51.100.50", Port: 443, Role: "exit", Type: "hysteria2", Enabled: true,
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

	// Toggle true -> preserves credentials and syncs to companion HY2 sibling.
	rec := doJSONReq(t, s, http.MethodPost, "/api/editnode", nil, map[string]any{"name": "or-vless", "isp_ai_only": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("isp_ai_only=true failed: %d %s", rec.Code, rec.Body.String())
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
}

func TestNodeDiagnoseTriangleRoutingRateLimitAndRedaction(t *testing.T) {
	origTrace := diagTraceURL
	origDL := diagDownloadBaseURL
	origKernel := diagReadKernelTuningFn
	t.Cleanup(func() {
		diagTraceURL = origTrace
		diagDownloadBaseURL = origDL
		diagReadKernelTuningFn = origKernel
	})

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

	ispStatus := http.StatusOK
	ispTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(90 * time.Millisecond)
		switch {
		case strings.HasPrefix(r.URL.Path, "/cdn-cgi/trace"):
			_, _ = w.Write([]byte("ip=168.158.184.163\ncolo=EWR\n"))
		case strings.HasPrefix(r.URL.Path, "/__down"):
			if ispStatus == http.StatusTooManyRequests {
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
		Name: "or-node", Host: directHost, Port: directPort, Role: "exit", Type: "vless", Enabled: true,
		ISP: &core.ISPConfig{Type: "socks", Server: "127.0.0.1", ServerPort: socksPort, Username: "diaguser", Password: "secret-diag-pw", UDP: false, AIOnly: false},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Triangle routing (SJC direct vs EWR ISP with +90ms RTT).
	rec := doJSONReq(t, s, http.MethodPost, "/api/node/diagnose", nil, map[string]any{"name": "or-node", "download_mb": 1})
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
	if !res.OK || !res.HasISP || res.ISPAIOnly || res.DirectEgress.Colo != "SJC" || res.ISPEgress == nil || res.ISPEgress.Colo != "EWR" {
		t.Fatalf("unexpected diagnose result: %+v", res)
	}
	if res.Verdict.Code != "triangle_routing" || res.Verdict.Severity != "warn" {
		t.Fatalf("expected triangle_routing verdict, got %+v", res.Verdict)
	}
	joinedRecs := strings.Join(res.Verdict.Recommendations, " | ")
	if !strings.Contains(joinedRecs, "AI-only") || !strings.Contains(joinedRecs, "BBR") {
		t.Fatalf("expected AI-only and BBR recommendations, got %q", joinedRecs)
	}
	logRaw, _ := os.ReadFile(filepath.Join(dir, "events.log"))
	if strings.Contains(string(logRaw), "secret-diag-pw") {
		t.Fatal("SECURITY VIOLATION: proxy password leaked into events.log")
	}

	// 2. Shared IP HTTP 429 detection.
	ispStatus = http.StatusTooManyRequests
	rec429 := doJSONReq(t, s, http.MethodPost, "/api/node/diagnose", nil, map[string]any{"name": "or-node", "download_mb": 1})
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
			HasISP:    rng.Intn(2) == 1,
			ISPAIOnly: rng.Intn(2) == 1,
			ISPUDP:    rng.Intn(2) == 1,
			DirectEgress: EgressProbeLeg{
				OK:         rng.Intn(5) != 0,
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
	}
}
