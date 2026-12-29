package httpapi

import (
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

// KernelTuningInfo reflects active Linux kernel congestion control and buffer settings.
type KernelTuningInfo struct {
	CongestionControl string `json:"congestion_control,omitempty"`
	Qdisc             string `json:"qdisc,omitempty"`
	RmemMax           int64  `json:"rmem_max,omitempty"`
	BBRActive         bool   `json:"bbr_active"`
}

// TCPProbeLeg measures multi-sample TCP reachability to the managed node port.
type TCPProbeLeg struct {
	OK      bool    `json:"ok"`
	Host    string  `json:"host"`
	Port    int     `json:"port"`
	Samples int     `json:"samples"`
	MinMs   float64 `json:"min_ms"`
	AvgMs   float64 `json:"avg_ms"`
	MaxMs   float64 `json:"max_ms"`
	Error   string  `json:"error,omitempty"`
}

// EgressProbeLeg measures cold TTFB, warm keep-alive RTT, PoP colo, and download speed.
type EgressProbeLeg struct {
	OK          bool    `json:"ok"`
	ExitIP      string  `json:"exit_ip,omitempty"`
	Colo        string  `json:"colo,omitempty"`
	HTTPStatus  int     `json:"http_status,omitempty"`
	RateLimited bool    `json:"rate_limited,omitempty"`
	ColdTTFBMs  float64 `json:"cold_ttfb_ms"`
	WarmRTTMs   float64 `json:"warm_rtt_ms"`
	AvgMbps     float64 `json:"avg_mbps"`
	SteadyMbps  float64 `json:"steady_mbps"`
	Bytes       int64   `json:"bytes"`
	Error       string  `json:"error,omitempty"`
}

// NetworkDiagVerdict classifies the dominant bottleneck across the 3 diagnostic legs.
type NetworkDiagVerdict struct {
	Code            string   `json:"code"`
	Severity        string   `json:"severity"`
	Summary         string   `json:"summary"`
	Warnings        []string `json:"warnings,omitempty"`
	Recommendations []string `json:"recommendations,omitempty"`
}

// NetworkDiagResult is the JSON payload returned by POST /api/node/diagnose.
type NetworkDiagResult struct {
	OK           bool               `json:"ok"`
	Node         string             `json:"node"`
	Host         string             `json:"host"`
	ProbeVantage string             `json:"probe_vantage"`
	HasISP       bool               `json:"has_isp"`
	ISPAIOnly    bool               `json:"isp_ai_only"`
	ISPUDP       bool               `json:"isp_udp"`
	KernelTuning *KernelTuningInfo  `json:"kernel_tuning,omitempty"`
	NodeTCP      TCPProbeLeg        `json:"node_tcp"`
	DirectEgress EgressProbeLeg     `json:"direct_egress"`
	ISPEgress    *EgressProbeLeg    `json:"isp_egress,omitempty"`
	Verdict      NetworkDiagVerdict `json:"verdict"`
}

var (
	diagTraceURL           = "https://speed.cloudflare.com/cdn-cgi/trace"
	diagDownloadBaseURL    = "https://speed.cloudflare.com/__down?bytes="
	diagReadKernelTuningFn = readLinuxKernelTuning
)

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

func redactDiagErr(err error, isp *core.ISPConfig) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if isp != nil {
		s = redactProbeDiag(s, isp)
	}
	return truncateProbeDiag(s, 180)
}

func readLinuxKernelTuning() *KernelTuningInfo {
	ccBytes, ccErr := os.ReadFile("/proc/sys/net/ipv4/tcp_congestion_control")
	qBytes, qErr := os.ReadFile("/proc/sys/net/core/default_qdisc")
	rBytes, rErr := os.ReadFile("/proc/sys/net/core/rmem_max")
	if ccErr != nil && qErr != nil && rErr != nil {
		return nil
	}
	cc := strings.TrimSpace(string(ccBytes))
	q := strings.TrimSpace(string(qBytes))
	rmem, _ := strconv.ParseInt(strings.TrimSpace(string(rBytes)), 10, 64)
	return &KernelTuningInfo{
		CongestionControl: cc,
		Qdisc:             q,
		RmemMax:           rmem,
		BBRActive:         strings.EqualFold(cc, "bbr"),
	}
}

func parseCloudflareTrace(body string) (ip, colo string) {
	for _, line := range strings.Split(body, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "ip":
			ip = strings.TrimSpace(v)
		case "colo":
			colo = strings.TrimSpace(v)
		}
	}
	return ip, colo
}

func probeTCPReachability(ctx context.Context, host string, port, samples int) TCPProbeLeg {
	if samples <= 0 {
		samples = 3
	}
	leg := TCPProbeLeg{Host: host, Port: port, Samples: samples}
	addr := net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port))
	var sum float64
	okCount := 0
	var lastErr string
	for i := 0; i < samples; i++ {
		d := &net.Dialer{Timeout: 3 * time.Second}
		start := time.Now()
		conn, err := d.DialContext(ctx, "tcp", addr)
		ms := float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			lastErr = truncateProbeDiag(err.Error(), 160)
			continue
		}
		_ = conn.Close()
		okCount++
		sum += ms
		if okCount == 1 || ms < leg.MinMs {
			leg.MinMs = ms
		}
		if ms > leg.MaxMs {
			leg.MaxMs = ms
		}
	}
	if okCount == 0 {
		leg.Error = lastErr
		return leg
	}
	leg.OK = true
	leg.Samples = okCount
	leg.MinMs = round1(leg.MinMs)
	leg.AvgMs = round1(sum / float64(okCount))
	leg.MaxMs = round1(leg.MaxMs)
	return leg
}

func buildDiagTransport(isp *core.ISPConfig) *http.Transport {
	dialer := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 15 * time.Second}
	if isp == nil {
		return &http.Transport{
			DialContext:         dialer.DialContext,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     30 * time.Second,
		}
	}
	proxyAddr := net.JoinHostPort(strings.TrimSpace(isp.Server), strconv.Itoa(isp.ServerPort))
	if strings.EqualFold(strings.TrimSpace(isp.Type), "http") {
		pu := &url.URL{Scheme: "http", Host: proxyAddr}
		if isp.Username != "" || isp.Password != "" {
			pu.User = url.UserPassword(isp.Username, isp.Password)
		}
		return &http.Transport{
			Proxy:               http.ProxyURL(pu),
			DialContext:         dialer.DialContext,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     30 * time.Second,
		}
	}
	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return socks5DialContext(ctx, proxyAddr, isp.Username, isp.Password, addr)
		},
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	}
}

func fetchDiagTrace(ctx context.Context, client *http.Client) (ip, colo string, ttfbMs float64, status int, err error) {
	var firstByte time.Time
	start := time.Now()
	tctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotFirstResponseByte: func() { firstByte = time.Now() },
	})
	req, err := http.NewRequestWithContext(tctx, http.MethodGet, diagTraceURL, nil)
	if err != nil {
		return "", "", 0, 0, err
	}
	req.Header.Set("User-Agent", "ownlined-network-diag")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, 0, err
	}
	defer resp.Body.Close()
	if firstByte.IsZero() {
		firstByte = time.Now()
	}
	ttfbMs = float64(firstByte.Sub(start).Microseconds()) / 1000.0
	status = resp.StatusCode
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", "", ttfbMs, status, err
	}
	if status != http.StatusOK {
		return "", "", ttfbMs, status, fmt.Errorf("trace http status %d", status)
	}
	ip, colo = parseCloudflareTrace(string(raw))
	return ip, colo, ttfbMs, status, nil
}

func probeEgressLeg(ctx context.Context, isp *core.ISPConfig, downloadBytes int64) EgressProbeLeg {
	tr := buildDiagTransport(isp)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 18 * time.Second}

	var leg EgressProbeLeg
	ip, colo, coldMs, status, err := fetchDiagTrace(ctx, client)
	leg.HTTPStatus = status
	leg.ColdTTFBMs = round1(coldMs)
	if status == http.StatusTooManyRequests {
		leg.RateLimited = true
	}
	if err != nil {
		leg.Error = redactDiagErr(err, isp)
		return leg
	}
	leg.ExitIP = ip
	leg.Colo = colo

	if _, _, warmMs, _, werr := fetchDiagTrace(ctx, client); werr == nil {
		leg.WarmRTTMs = round1(warmMs)
	} else {
		leg.WarmRTTMs = leg.ColdTTFBMs
	}

	var firstByte time.Time
	start := time.Now()
	dctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotFirstResponseByte: func() { firstByte = time.Now() },
	})
	dlURL := diagDownloadBaseURL + strconv.FormatInt(downloadBytes, 10)
	req, rerr := http.NewRequestWithContext(dctx, http.MethodGet, dlURL, nil)
	if rerr != nil {
		leg.Error = redactDiagErr(rerr, isp)
		return leg
	}
	req.Header.Set("User-Agent", "ownlined-network-diag")
	resp, derr := client.Do(req)
	if derr != nil {
		leg.Error = redactDiagErr(derr, isp)
		return leg
	}
	defer resp.Body.Close()
	if firstByte.IsZero() {
		firstByte = time.Now()
	}
	leg.HTTPStatus = resp.StatusCode
	if resp.StatusCode == http.StatusTooManyRequests {
		leg.RateLimited = true
		leg.Error = "http 429 rate limited"
		return leg
	}
	if resp.StatusCode != http.StatusOK {
		leg.Error = fmt.Sprintf("download http status %d", resp.StatusCode)
		return leg
	}
	n, cerr := io.Copy(io.Discard, io.LimitReader(resp.Body, downloadBytes+65536))
	total := time.Since(start)
	steady := time.Since(firstByte)
	if cerr != nil && n == 0 {
		leg.Error = redactDiagErr(cerr, isp)
		return leg
	}
	leg.OK = true
	leg.Bytes = n
	if total > 0 {
		leg.AvgMbps = round2(float64(n*8) / total.Seconds() / 1e6)
	}
	if steady > 10*time.Millisecond {
		leg.SteadyMbps = round2(float64(n*8) / steady.Seconds() / 1e6)
	} else {
		leg.SteadyMbps = leg.AvgMbps
	}
	return leg
}

func classifyNetworkDiagnosis(res *NetworkDiagResult) NetworkDiagVerdict {
	v := NetworkDiagVerdict{Code: "healthy", Severity: "ok", Summary: "direct and egress paths look healthy"}
	if res.HasISP && res.ISPEgress != nil {
		isp := res.ISPEgress
		dir := res.DirectEgress
		switch {
		case isp.RateLimited:
			v.Code, v.Severity = "shared_ip_rate_limited", "warn"
			v.Summary = "residential ISP exit returned HTTP 429 rate limit"
			v.Warnings = append(v.Warnings, "Shared egress IP is being rate-limited by upstream CDN or target.")
		case !isp.OK:
			v.Code, v.Severity = "isp_unreachable", "bad"
			v.Summary = "residential ISP proxy leg failed during probe"
			if isp.Error != "" {
				v.Warnings = append(v.Warnings, isp.Error)
			}
		case dir.Colo != "" && isp.Colo != "" && dir.Colo != isp.Colo && (isp.WarmRTTMs-dir.WarmRTTMs) >= 50:
			v.Code, v.Severity = "triangle_routing", "warn"
			v.Summary = fmt.Sprintf("cross-region detour detected (%s -> %s, +%.0f ms RTT)", dir.Colo, isp.Colo, isp.WarmRTTMs-dir.WarmRTTMs)
			v.Warnings = append(v.Warnings, "Residential ISP backhaul exits in a different CDN PoP from the direct VPS path.")
		case dir.SteadyMbps > 0 && isp.SteadyMbps > 0 && isp.SteadyMbps < dir.SteadyMbps*0.5:
			v.Code, v.Severity = "isp_proxy_bottleneck", "warn"
			v.Summary = fmt.Sprintf("ISP proxy steady throughput (%.1f Mbps) is under half of direct (%.1f Mbps)", isp.SteadyMbps, dir.SteadyMbps)
			v.Warnings = append(v.Warnings, "Throughput bottleneck is on the residential ISP leg, not the VPS NIC.")
		case dir.OK && (isp.WarmRTTMs-dir.WarmRTTMs) >= 80:
			v.Code, v.Severity = "isp_high_latency", "warn"
			v.Summary = fmt.Sprintf("ISP proxy adds +%.0f ms warm RTT over direct egress", isp.WarmRTTMs-dir.WarmRTTMs)
			v.Warnings = append(v.Warnings, "Multi-hop ISP backhaul significantly inflates single-flow RTT and cold TTFB.")
		}
		if !res.ISPAIOnly {
			v.Recommendations = append(v.Recommendations, "Switch ISP mode to AI-only split so general traffic uses direct VPS egress.")
		}
		if !res.ISPUDP {
			v.Recommendations = append(v.Recommendations, "UDP is disabled for this ISP outbound; enabling AI-only split restores HTTP/3 on general traffic.")
		}
	} else if !res.DirectEgress.OK {
		v.Code, v.Severity = "direct_egress_failed", "bad"
		v.Summary = "direct egress probe failed from probe vantage"
	}
	if res.KernelTuning != nil && res.KernelTuning.CongestionControl != "" && !res.KernelTuning.BBRActive {
		v.Recommendations = append(v.Recommendations, fmt.Sprintf("Kernel congestion control is %s; enable BBR + fq for high-RTT links.", res.KernelTuning.CongestionControl))
	}
	return v
}

func (s *Server) handlePostNodeDiagnose(w http.ResponseWriter, r *http.Request, body map[string]any) {
	name := stringField(body, "name")
	n, found, err := s.nodes.Get(name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeErr(w, http.StatusNotFound, "node not found")
		return
	}
	dlMB, ok := intFromAny(body["download_mb"], 4)
	if !ok || dlMB < 1 {
		dlMB = 1
	} else if dlMB > 10 {
		dlMB = 10
	}
	dlBytes := int64(dlMB) * 1_000_000

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	vantage := "master"
	if n.Local {
		vantage = "local"
	}
	res := NetworkDiagResult{
		OK:           true,
		Node:         n.Name,
		Host:         n.Host,
		ProbeVantage: vantage,
		HasISP:       n.ISP != nil && strings.TrimSpace(n.ISP.Server) != "",
		KernelTuning: diagReadKernelTuningFn(),
		NodeTCP:      probeTCPReachability(ctx, n.Host, n.Port, 3),
		DirectEgress: probeEgressLeg(ctx, nil, dlBytes),
	}
	if res.HasISP {
		res.ISPAIOnly = n.ISP.AIOnly
		res.ISPUDP = n.ISP.UDP
		ispLeg := probeEgressLeg(ctx, n.ISP, dlBytes)
		res.ISPEgress = &ispLeg
	}
	res.Verdict = classifyNetworkDiagnosis(&res)

	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "network_diag", n.Host,
		fmt.Sprintf("node=%s vantage=%s verdict=%s direct_colo=%s direct_mbps=%.1f isp=%t ai_only=%t",
			n.Name, res.ProbeVantage, res.Verdict.Code, res.DirectEgress.Colo, res.DirectEgress.SteadyMbps, res.HasISP, res.ISPAIOnly))
	writeJSON(w, http.StatusOK, res)
}
