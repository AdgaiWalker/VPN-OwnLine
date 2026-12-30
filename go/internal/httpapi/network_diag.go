package httpapi

import (
	"context"
	"errors"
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

// KernelTuningInfo reflects default Linux kernel congestion control and buffer settings
// on the machine executing the diagnostic (master or local node).
type KernelTuningInfo struct {
	CongestionControl string `json:"congestion_control,omitempty"`
	Qdisc             string `json:"qdisc,omitempty"`
	RmemMax           int64  `json:"rmem_max,omitempty"`
	BBRActive         bool   `json:"bbr_active"`
	HostScope         string `json:"host_scope,omitempty"`
	IsSystemDefault   bool   `json:"is_system_default"`
}

// TCPProbeLeg measures multi-sample TCP reachability to the managed node port.
type TCPProbeLeg struct {
	OK           bool    `json:"ok"`
	Host         string  `json:"host"`
	Port         int     `json:"port"`
	Samples      int     `json:"samples"`
	Planned      int     `json:"planned"`
	Attempted    int     `json:"attempted"`
	Succeeded    int     `json:"succeeded"`
	ProtocolNote string  `json:"protocol_note,omitempty"`
	MinMs        float64 `json:"min_ms"`
	AvgMs        float64 `json:"avg_ms"`
	MaxMs        float64 `json:"max_ms"`
	TimedOut     bool    `json:"timed_out,omitempty"`
	Error        string  `json:"error,omitempty"`
}

// EgressProbeLeg measures cold TTFB, reused-connection TTFB, PoP colo, and post-TTFB average download throughput.
type EgressProbeLeg struct {
	OK            bool    `json:"ok"`
	Vantage       string  `json:"vantage,omitempty"`
	FailureStage  string  `json:"failure_stage,omitempty"`
	ExitIP        string  `json:"exit_ip,omitempty"`
	Colo          string  `json:"colo,omitempty"`
	HTTPStatus    int     `json:"http_status,omitempty"`
	RateLimited   bool    `json:"rate_limited,omitempty"`
	ColdTTFBMs    float64 `json:"cold_ttfb_ms"`
	WarmRTTMs     float64 `json:"warm_rtt_ms"`
	WarmAttempted bool    `json:"warm_attempted,omitempty"`
	WarmOK        bool    `json:"warm_ok,omitempty"`
	ReusedConn    bool    `json:"reused_conn,omitempty"`
	AvgMbps       float64 `json:"avg_mbps"`
	SteadyMbps    float64 `json:"steady_mbps"`
	Bytes         int64   `json:"bytes"`
	ExpectedBytes int64   `json:"expected_bytes,omitempty"`
	TimedOut      bool    `json:"timed_out,omitempty"`
	Error         string  `json:"error,omitempty"`
}

// NetworkDiagVerdict classifies observed diagnostic results without overclaiming causation.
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
	NodeType     string             `json:"node_type,omitempty"`
	Host         string             `json:"host"`
	ProbeVantage string             `json:"probe_vantage"`
	RemoteNode   bool               `json:"remote_node"`
	PendingApply bool               `json:"pending_apply,omitempty"`
	ScopeNote    string             `json:"scope_note,omitempty"`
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
	diagTraceURL            = "https://speed.cloudflare.com/cdn-cgi/trace"
	diagDownloadBaseURL     = "https://speed.cloudflare.com/__down?bytes="
	diagReadKernelTuningFn  = readLinuxKernelTuning
	diagAllowPrivateForTest = false
	diagHostCooldown        = 5 * time.Second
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

func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func redactDiagErr(err error, isp *core.ISPConfig) string {
	if err == nil {
		return ""
	}
	if isp != nil && strings.EqualFold(strings.TrimSpace(isp.Type), "http") {
		raw := strings.ToLower(err.Error())
		switch {
		case errors.Is(err, context.DeadlineExceeded) || strings.Contains(raw, "timeout") || strings.Contains(raw, "deadline"):
			return "proxy timeout"
		case strings.Contains(raw, "407") || strings.Contains(raw, "proxy auth") || strings.Contains(raw, "authentication"):
			return "proxy auth failed"
		case strings.Contains(raw, "connection refused"):
			return "proxy connection refused"
		case strings.Contains(raw, "blocked by dial policy"):
			return "proxy address blocked by dial policy"
		case strings.Contains(raw, "redirect"):
			return "unexpected redirect rejected"
		default:
			return "proxy connect failed"
		}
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
		IsSystemDefault:   true,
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

func probeTCPReachability(ctx context.Context, host, nodeType string, port, planned int) TCPProbeLeg {
	if planned <= 0 {
		planned = 3
	}
	leg := TCPProbeLeg{
		Host:      host,
		Port:      port,
		Samples:   0,
		Planned:   planned,
		Attempted: 0,
		Succeeded: 0,
	}
	if strings.EqualFold(strings.TrimSpace(nodeType), "hysteria2") {
		leg.ProtocolNote = "tcp_only_udp_quic_not_probed"
	}
	addr := net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port))
	var sum float64
	okCount := 0
	var lastErr string
	for i := 0; i < planned; i++ {
		if ctx.Err() != nil {
			leg.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
			lastErr = truncateProbeDiag(ctx.Err().Error(), 160)
			break
		}
		leg.Attempted++
		d := &net.Dialer{Timeout: 3 * time.Second}
		start := time.Now()
		// Managed nodes may legally reside on private networks, while link-local/metadata remain blocked.
		conn, err := dialWithPolicy(ctx, d, "tcp", addr, true)
		ms := float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			if isTimeoutErr(err) {
				leg.TimedOut = true
			}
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
	leg.Succeeded = okCount
	leg.Samples = okCount
	if okCount == 0 {
		leg.Error = lastErr
		return leg
	}
	leg.OK = true
	leg.MinMs = round1(leg.MinMs)
	leg.AvgMs = round1(sum / float64(okCount))
	leg.MaxMs = round1(leg.MaxMs)
	return leg
}

func buildDiagTransport(isp *core.ISPConfig) *http.Transport {
	dialer := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 15 * time.Second}
	allowPriv := diagAllowPrivateForTest
	if isp == nil {
		return &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialWithPolicy(ctx, dialer, network, addr, allowPriv)
			},
			MaxIdleConnsPerHost:    2,
			IdleConnTimeout:        30 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
		}
	}
	proxyAddr := net.JoinHostPort(strings.TrimSpace(isp.Server), strconv.Itoa(isp.ServerPort))
	if strings.EqualFold(strings.TrimSpace(isp.Type), "http") {
		pu := &url.URL{Scheme: "http", Host: proxyAddr}
		if isp.Username != "" || isp.Password != "" {
			pu.User = url.UserPassword(isp.Username, isp.Password)
		}
		return &http.Transport{
			Proxy: http.ProxyURL(pu),
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialWithPolicy(ctx, dialer, network, addr, allowPriv)
			},
			MaxIdleConnsPerHost:    2,
			IdleConnTimeout:        30 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
		}
	}
	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return socks5DialWithDialer(ctx, func(dctx context.Context, netw, paddr string) (net.Conn, error) {
				return dialWithPolicy(dctx, dialer, netw, paddr, allowPriv)
			}, proxyAddr, isp.Username, isp.Password, addr)
		},
		MaxIdleConnsPerHost:    2,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
}

func fetchDiagTrace(ctx context.Context, client *http.Client) (ip, colo string, ttfbMs float64, status int, reused bool, err error) {
	var firstByte time.Time
	start := time.Now()
	tctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn:              func(info httptrace.GotConnInfo) { reused = info.Reused },
		GotFirstResponseByte: func() { firstByte = time.Now() },
	})
	req, err := http.NewRequestWithContext(tctx, http.MethodGet, diagTraceURL, nil)
	if err != nil {
		return "", "", 0, 0, false, err
	}
	req.Header.Set("User-Agent", "ownlined-network-diag")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, 0, reused, err
	}
	defer resp.Body.Close()
	if firstByte.IsZero() {
		firstByte = time.Now()
	}
	ttfbMs = float64(firstByte.Sub(start).Microseconds()) / 1000.0
	status = resp.StatusCode
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", "", ttfbMs, status, reused, err
	}
	if status != http.StatusOK {
		return "", "", ttfbMs, status, reused, fmt.Errorf("trace http status %d", status)
	}
	ip, colo = parseCloudflareTrace(string(raw))
	return ip, colo, ttfbMs, status, reused, nil
}

func probeEgressLeg(ctx context.Context, vantage string, isp *core.ISPConfig, downloadBytes int64) EgressProbeLeg {
	tr := buildDiagTransport(isp)
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	leg := EgressProbeLeg{
		Vantage:       vantage,
		ExpectedBytes: downloadBytes,
	}
	ip, colo, coldMs, status, _, err := fetchDiagTrace(ctx, client)
	leg.HTTPStatus = status
	leg.ColdTTFBMs = round1(coldMs)
	if status == http.StatusTooManyRequests {
		leg.RateLimited = true
	}
	if err != nil {
		leg.TimedOut = isTimeoutErr(err)
		if status > 0 {
			leg.FailureStage = "trace"
		} else {
			leg.FailureStage = "proxy_dial"
		}
		leg.Error = redactDiagErr(err, isp)
		return leg
	}
	leg.ExitIP = ip
	leg.Colo = colo

	leg.WarmAttempted = true
	if _, _, warmMs, wstatus, reused, werr := fetchDiagTrace(ctx, client); werr == nil && wstatus == http.StatusOK {
		leg.ReusedConn = reused
		if reused {
			leg.WarmOK = true
			leg.WarmRTTMs = round1(warmMs)
		}
	} else if wstatus == http.StatusTooManyRequests {
		leg.RateLimited = true
	}

	var firstByte time.Time
	start := time.Now()
	dctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotFirstResponseByte: func() { firstByte = time.Now() },
	})
	dlURL := diagDownloadBaseURL + strconv.FormatInt(downloadBytes, 10)
	req, rerr := http.NewRequestWithContext(dctx, http.MethodGet, dlURL, nil)
	if rerr != nil {
		leg.FailureStage = "download"
		leg.Error = redactDiagErr(rerr, isp)
		return leg
	}
	req.Header.Set("User-Agent", "ownlined-network-diag")
	resp, derr := client.Do(req)
	if derr != nil {
		leg.TimedOut = isTimeoutErr(derr)
		leg.FailureStage = "download"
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
		leg.FailureStage = "download"
		leg.Error = "http 429 rate limited"
		return leg
	}
	if resp.StatusCode != http.StatusOK {
		leg.FailureStage = "download"
		leg.Error = fmt.Sprintf("download http status %d", resp.StatusCode)
		return leg
	}
	n, cerr := io.Copy(io.Discard, io.LimitReader(resp.Body, downloadBytes+65536))
	total := time.Since(start)
	steady := time.Since(firstByte)
	leg.Bytes = n
	if cerr != nil {
		leg.TimedOut = isTimeoutErr(cerr)
		leg.FailureStage = "download"
		leg.Error = redactDiagErr(cerr, isp)
		return leg
	}
	if n < downloadBytes || n <= 0 {
		leg.FailureStage = "download"
		leg.Error = fmt.Sprintf("incomplete download (%d/%d bytes)", n, downloadBytes)
		return leg
	}
	leg.OK = true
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
	v := NetworkDiagVerdict{Code: "healthy", Severity: "ok", Summary: "observed legs completed without detected bottleneck"}
	isHY2 := strings.EqualFold(strings.TrimSpace(res.NodeType), "hysteria2")
	appendModeRecs := func() {
		if res.PendingApply {
			v.Recommendations = append(v.Recommendations, "Remote configuration has pending unapplied changes; supply one-time SSH credentials or apply manually before re-measuring.")
		}
		if res.HasISP && !res.ISPAIOnly {
			v.Recommendations = append(v.Recommendations, "Consider switching ISP mode to AI-only split so general traffic exits directly from the VPS.")
		}
		if res.HasISP && !res.ISPUDP {
			v.Recommendations = append(v.Recommendations, "UDP is disabled for this ISP outbound; AI-only split keeps UDP available for non-AI traffic.")
		}
	}

	if !res.NodeTCP.OK {
		if !isHY2 {
			v.Code, v.Severity = "node_tcp_unreachable", "bad"
			v.Summary = "node TCP port probe failed from probe vantage"
			if res.NodeTCP.Error != "" {
				v.Warnings = append(v.Warnings, res.NodeTCP.Error)
			}
			appendModeRecs()
			return v
		}
		// For Hysteria 2, TCP failure is advisory only; still evaluate outbound egress legs below.
		v.Warnings = append(v.Warnings, "Hysteria 2 uses UDP/QUIC; TCP probe did not reach the port.")
	}

	// For remote nodes, probes run on the master host and cannot speak for the remote VPS NIC, egress, or kernel.
	if res.RemoteNode {
		directFailed := res.DirectEgress.TimedOut || !res.DirectEgress.OK
		ispFailed := res.HasISP && res.ISPEgress != nil && (res.ISPEgress.RateLimited || res.ISPEgress.TimedOut || !res.ISPEgress.OK)
		switch {
		case res.HasISP && res.ISPEgress != nil && res.ISPEgress.RateLimited:
			v.Code, v.Severity = "shared_ip_rate_limited", "warn"
			v.Summary = "upstream returned HTTP 429 during ISP probe from master"
			v.Warnings = append(v.Warnings, "Probe ran from master host; single HTTP 429 cannot isolate shared IP vs target policy.")
		case directFailed && res.DirectEgress.TimedOut:
			v.Code, v.Severity = "probe_timeout", "warn"
			v.Summary = "master direct probe timed out; remote VPS egress was not measured"
		case directFailed:
			v.Code, v.Severity = "direct_egress_failed", "bad"
			v.Summary = "direct egress probe failed from master vantage"
			if res.DirectEgress.Error != "" {
				v.Warnings = append(v.Warnings, res.DirectEgress.Error)
			}
		case ispFailed && res.ISPEgress.TimedOut:
			v.Code, v.Severity = "probe_timeout", "warn"
			v.Summary = "ISP probe from master timed out"
		case ispFailed && res.ISPEgress.FailureStage == "download":
			v.Code, v.Severity = "isp_download_failed", "warn"
			v.Summary = "ISP trace succeeded from master, but download probe failed"
			if res.ISPEgress.Error != "" {
				v.Warnings = append(v.Warnings, res.ISPEgress.Error)
			}
		case ispFailed:
			v.Code, v.Severity = "isp_probe_failed_from_master", "warn"
			v.Summary = "ISP probe failed from master (proxy may allowlist only the remote VPS IP)"
			if res.ISPEgress.Error != "" {
				v.Warnings = append(v.Warnings, res.ISPEgress.Error)
			}
		case isHY2 && !res.NodeTCP.OK:
			v.Code, v.Severity = "hy2_udp_not_probed", "warn"
			v.Summary = "Hysteria 2 uses UDP/QUIC; master outbound probes succeeded"
		default:
			v.Code, v.Severity = "master_vantage_only", "ok"
			v.Summary = "probe ran from master host only; remote VPS egress and kernel were not measured"
		}
		appendModeRecs()
		return v
	}

	if res.DirectEgress.TimedOut {
		v.Code, v.Severity = "probe_timeout", "warn"
		v.Summary = "direct egress probe timed out before completion"
		appendModeRecs()
		return v
	}
	if !res.DirectEgress.OK {
		v.Code, v.Severity = "direct_egress_failed", "bad"
		v.Summary = "direct egress probe failed from local probe vantage"
		if res.DirectEgress.Error != "" {
			v.Warnings = append(v.Warnings, res.DirectEgress.Error)
		}
		appendModeRecs()
		return v
	}

	if res.HasISP && res.ISPEgress != nil {
		isp := res.ISPEgress
		dir := res.DirectEgress
		bothWarmReused := dir.WarmOK && dir.ReusedConn && isp.WarmOK && isp.ReusedConn
		switch {
		case isp.RateLimited:
			v.Code, v.Severity = "shared_ip_rate_limited", "warn"
			v.Summary = "upstream returned HTTP 429 during ISP probe"
			v.Warnings = append(v.Warnings, "Single HTTP 429 confirms rate limiting on this request; it cannot alone isolate CDN vs shared IP policy.")
		case isp.TimedOut:
			v.Code, v.Severity = "probe_timeout", "warn"
			v.Summary = "ISP egress probe timed out before completion"
			if isp.Error != "" {
				v.Warnings = append(v.Warnings, isp.Error)
			}
		case !isp.OK && isp.FailureStage == "download":
			v.Code, v.Severity = "isp_download_failed", "warn"
			v.Summary = "ISP trace succeeded, but download probe failed or was incomplete"
			if isp.Error != "" {
				v.Warnings = append(v.Warnings, isp.Error)
			}
		case !isp.OK:
			v.Code, v.Severity = "isp_unreachable", "bad"
			v.Summary = "residential ISP proxy leg failed during probe"
			if isp.Error != "" {
				v.Warnings = append(v.Warnings, isp.Error)
			}
		case bothWarmReused && dir.Colo != "" && isp.Colo != "" && dir.Colo != isp.Colo && (isp.WarmRTTMs-dir.WarmRTTMs) >= 50:
			v.Code, v.Severity = "triangle_routing", "warn"
			v.Summary = fmt.Sprintf("observed PoP and latency divergence (%s -> %s, +%.0f ms reused TTFB)", dir.Colo, isp.Colo, isp.WarmRTTMs-dir.WarmRTTMs)
			v.Warnings = append(v.Warnings, "ISP leg exited at a different CDN PoP with higher reused-connection TTFB than direct egress.")
		case dir.SteadyMbps > 0 && isp.SteadyMbps > 0 && isp.SteadyMbps < dir.SteadyMbps*0.5:
			v.Code, v.Severity = "isp_proxy_bottleneck", "warn"
			v.Summary = fmt.Sprintf("ISP post-TTFB avg (%.1f Mbps) is under half of direct (%.1f Mbps)", isp.SteadyMbps, dir.SteadyMbps)
			v.Warnings = append(v.Warnings, "Observed throughput difference lies on the ISP leg relative to direct egress from the same host.")
		case bothWarmReused && (isp.WarmRTTMs-dir.WarmRTTMs) >= 80:
			v.Code, v.Severity = "isp_high_latency", "warn"
			v.Summary = fmt.Sprintf("ISP leg adds +%.0f ms reused TTFB over direct egress", isp.WarmRTTMs-dir.WarmRTTMs)
			v.Warnings = append(v.Warnings, "Higher RTT on the ISP path increases cold handshake and single-flow ramp-up time.")
		}
		appendModeRecs()
	}

	if v.Code == "healthy" && isHY2 && !res.NodeTCP.OK {
		v.Code, v.Severity = "hy2_udp_not_probed", "warn"
		v.Summary = "Hysteria 2 uses UDP/QUIC; outbound probes succeeded"
	}
	if res.KernelTuning != nil && res.KernelTuning.CongestionControl != "" && !res.KernelTuning.BBRActive {
		v.Recommendations = append(v.Recommendations, fmt.Sprintf("Local default congestion control is %s; enable BBR + fq for high-RTT links.", res.KernelTuning.CongestionControl))
	}
	return v
}

func (s *Server) acquireDiagSlot(hostKey string) (release func(), status int, retryAfterMs int64, msg string) {
	s.diagMu.Lock()
	if s.diagInFlight == nil {
		s.diagInFlight = make(map[string]bool)
	}
	if s.diagLastRun == nil {
		s.diagLastRun = make(map[string]time.Time)
	}
	if s.diagInFlight[hostKey] {
		s.diagMu.Unlock()
		return nil, http.StatusTooManyRequests, 1000, "diagnostic already running for this host"
	}
	if diagHostCooldown > 0 {
		if last, ok := s.diagLastRun[hostKey]; ok {
			elapsed := time.Since(last)
			if elapsed < diagHostCooldown {
				rem := (diagHostCooldown - elapsed).Milliseconds()
				if rem < 100 {
					rem = 100
				}
				s.diagMu.Unlock()
				return nil, http.StatusTooManyRequests, rem, "diagnostic cooldown active for this host; retry shortly"
			}
		}
	}
	if s.diagSem != nil {
		select {
		case s.diagSem <- struct{}{}:
		default:
			s.diagMu.Unlock()
			return nil, http.StatusTooManyRequests, 1000, "diagnostic capacity reached; retry shortly"
		}
	}
	s.diagInFlight[hostKey] = true
	s.diagMu.Unlock()

	return func() {
		s.diagMu.Lock()
		delete(s.diagInFlight, hostKey)
		if diagHostCooldown > 0 {
			s.diagLastRun[hostKey] = time.Now()
		}
		s.diagMu.Unlock()
		if s.diagSem != nil {
			<-s.diagSem
		}
	}, 0, 0, ""
}

func (s *Server) clearDiagCooldown(host string) {
	key := remoteHostKey(host)
	s.diagMu.Lock()
	delete(s.diagLastRun, key)
	s.diagMu.Unlock()
}

func (s *Server) handlePostNodeDiagnose(w http.ResponseWriter, r *http.Request, body map[string]any) {
	ctx, cancel := context.WithTimeout(r.Context(), 38*time.Second)
	defer cancel()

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

	release, rlStatus, retryAfterMs, rlMsg := s.acquireDiagSlot(remoteHostKey(n.Host))
	if rlStatus != 0 {
		writeJSON(w, rlStatus, map[string]any{"ok": false, "error": rlMsg, "retry_after_ms": retryAfterMs})
		return
	}
	defer release()

	dlMB, ok := intFromAny(body["download_mb"], 4)
	if !ok || dlMB < 1 {
		dlMB = 1
	} else if dlMB > 10 {
		dlMB = 10
	}
	dlBytes := int64(dlMB) * 1_000_000

	vantage := "master"
	remoteNode := true
	scopeNote := "All probes execute on the master host; direct egress, ISP reachability, and kernel defaults reflect the master, not the remote VPS or client network."
	if n.Local {
		vantage = "local"
		remoteNode = false
		scopeNote = "Direct/ISP probes and kernel defaults execute on this node; client-to-VPS transit and loss are not measured."
	}

	var pendingApply bool
	if remoteNode && n.Source != "external" {
		if st, serr := s.loadRemoteApplyState(); serr == nil {
			if rec, exists := st[remoteHostKey(n.Host)]; exists {
				pendingApply = rec.PendingApply
			}
		}
	}

	var kt *KernelTuningInfo
	if raw := diagReadKernelTuningFn(); raw != nil {
		ktCopy := *raw
		ktCopy.HostScope = vantage
		ktCopy.IsSystemDefault = true
		kt = &ktCopy
	}

	tcpCtx, tcpCancel := context.WithTimeout(ctx, 6*time.Second)
	tcpLeg := probeTCPReachability(tcpCtx, n.Host, n.Type, n.Port, 3)
	tcpCancel()

	dirCtx, dirCancel := context.WithTimeout(ctx, 14*time.Second)
	dirLeg := probeEgressLeg(dirCtx, vantage, nil, dlBytes)
	dirCancel()

	res := NetworkDiagResult{
		OK:           true,
		Node:         n.Name,
		NodeType:     n.Type,
		Host:         n.Host,
		ProbeVantage: vantage,
		RemoteNode:   remoteNode,
		PendingApply: pendingApply,
		ScopeNote:    scopeNote,
		HasISP:       n.ISP != nil && strings.TrimSpace(n.ISP.Server) != "",
		KernelTuning: kt,
		NodeTCP:      tcpLeg,
		DirectEgress: dirLeg,
	}
	if res.HasISP {
		res.ISPAIOnly = n.ISP.AIOnly
		res.ISPUDP = n.ISP.UDP
		ispCtx, ispCancel := context.WithTimeout(ctx, 16*time.Second)
		ispLeg := probeEgressLeg(ispCtx, vantage, n.ISP, dlBytes)
		ispCancel()
		res.ISPEgress = &ispLeg
	}
	res.Verdict = classifyNetworkDiagnosis(&res)

	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "network_diag", n.Host,
		fmt.Sprintf("node=%s vantage=%s remote=%t verdict=%s direct_colo=%s direct_mbps=%.1f isp=%t ai_only=%t",
			n.Name, res.ProbeVantage, res.RemoteNode, res.Verdict.Code, res.DirectEgress.Colo, res.DirectEgress.SteadyMbps, res.HasISP, res.ISPAIOnly))
	writeJSON(w, http.StatusOK, res)
}
