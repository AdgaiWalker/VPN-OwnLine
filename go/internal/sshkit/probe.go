package sshkit

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
)

const ProbeCaveat = "本机探测仅反映当前本地网络到目标端口的连通性，受本地运营商、代理或跨境线路影响可能存在误报，最终请以云控制台防火墙或安全组规则为准。"

type PortSpec struct {
	Port  int    `json:"port"`
	Proto string `json:"proto"` // tcp | udp
}

type PortProbeResult struct {
	Port           int    `json:"port"`
	Proto          string `json:"proto"`
	Status         string `json:"status"` // open | closed | blocked_or_filtered | uncertain
	Reachable      bool   `json:"reachable"`
	FirewallOpen   *bool  `json:"firewall_open"`
	Uncertain      bool   `json:"uncertain"`
	DisplayLabel   string `json:"display_label"`
	LatencyMS      int64  `json:"latency_ms"`
	ErrorCode      string `json:"error_code,omitempty"`
	ErrorTitle     string `json:"error_title,omitempty"`
	ErrorUncertain bool   `json:"error_uncertain,omitempty"`
}

type PortProbeReport struct {
	Host        string            `json:"host"`
	ProbeSource string            `json:"probe_source"`
	Uncertain   bool              `json:"uncertain"`
	Caveat      string            `json:"caveat"`
	AllOpen     bool              `json:"all_open"`
	Results     []PortProbeResult `json:"results"`
}

func DefaultRequiredPorts() []PortSpec {
	return []PortSpec{
		{Port: 22, Proto: "tcp"},
		{Port: 80, Proto: "tcp"},
		{Port: 8443, Proto: "tcp"},
		{Port: 443, Proto: "tcp"},
		{Port: 443, Proto: "udp"},
	}
}

func errorCodeForPort(port int, proto string) string {
	switch {
	case port == 22 && proto == "tcp":
		return "ERR_PORT_22_BLOCKED"
	case port == 80 && proto == "tcp":
		return "ERR_PORT_80_BLOCKED"
	case port == 8443 && proto == "tcp":
		return "ERR_PORT_8443_BLOCKED"
	case port == 443 && proto == "tcp":
		return "ERR_PORT_443_TCP_BLOCKED"
	case port == 443 && proto == "udp":
		return "ERR_PORT_443_UDP_BLOCKED"
	default:
		return "ERR_SSH_TIMEOUT"
	}
}

func boolPtr(v bool) *bool { return &v }

func isConnRefused(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused")
}

func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

func probeSinglePort(ctx context.Context, host string, sp PortSpec, timeout time.Duration, errCat map[string]contracts.ErrorSpec) PortProbeResult {
	proto := strings.ToLower(strings.TrimSpace(sp.Proto))
	if proto == "" {
		proto = "tcp"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(sp.Port))
	start := time.Now()
	res := PortProbeResult{
		Port:         sp.Port,
		Proto:        proto,
		Status:       "blocked_or_filtered",
		FirewallOpen: boolPtr(false),
		Uncertain:    true,
		DisplayLabel: "疑似拦截",
	}

	if proto == "udp" {
		d := net.Dialer{Timeout: timeout}
		conn, err := d.DialContext(ctx, "udp", addr)
		if err == nil {
			_ = conn.SetDeadline(time.Now().Add(timeout))
			_, werr := conn.Write([]byte("ownline-probe"))
			buf := make([]byte, 64)
			n, rerr := conn.Read(buf)
			_ = conn.Close()
			if werr == nil && rerr == nil && n > 0 {
				res.Status = "open"
				res.Reachable = true
				res.FirewallOpen = boolPtr(true)
				res.Uncertain = false
				res.DisplayLabel = "已连通"
			} else if isConnRefused(rerr) || isConnRefused(werr) {
				res.Status = "closed"
				res.Reachable = false
				res.FirewallOpen = boolPtr(true)
				res.Uncertain = false
				res.DisplayLabel = "防火墙已放行(未监听)"
			} else if isTimeoutErr(rerr) || isTimeoutErr(werr) {
				res.Status = "uncertain"
				res.Reachable = false
				res.FirewallOpen = nil
				res.Uncertain = true
				res.DisplayLabel = "待确认(空白机未监听UDP属正常)"
			}
		}
	} else {
		d := net.Dialer{Timeout: timeout}
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			res.Status = "open"
			res.Reachable = true
			res.FirewallOpen = boolPtr(true)
			res.Uncertain = false
			res.DisplayLabel = "已连通"
		} else if isConnRefused(err) {
			res.Status = "closed"
			res.Reachable = false
			res.FirewallOpen = boolPtr(true)
			res.Uncertain = false
			res.DisplayLabel = "防火墙已放行(未监听)"
		}
	}

	res.LatencyMS = time.Since(start).Milliseconds()
	fwOpen := res.FirewallOpen != nil && *res.FirewallOpen
	if !res.Reachable && !fwOpen {
		code := errorCodeForPort(sp.Port, proto)
		res.ErrorCode = code
		if spec, ok := errCat[code]; ok {
			res.ErrorTitle = spec.Title
			res.ErrorUncertain = spec.Uncertain
		}
	}
	return res
}

// ProbePorts probes target ports concurrently from the local client machine.
func ProbePorts(ctx context.Context, host string, specs []PortSpec, timeout time.Duration) []PortProbeResult {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	if len(specs) == 0 {
		specs = DefaultRequiredPorts()
	}
	var errCat map[string]contracts.ErrorSpec
	if cat, err := contracts.LoadErrors(); err == nil {
		errCat = cat.Errors
	}
	results := make([]PortProbeResult, len(specs))
	var wg sync.WaitGroup
	for i, sp := range specs {
		wg.Add(1)
		go func(idx int, spec PortSpec) {
			defer wg.Done()
			results[idx] = probeSinglePort(ctx, host, spec, timeout, errCat)
		}(i, sp)
	}
	wg.Wait()
	return results
}

func ProbePortsReport(ctx context.Context, host string, specs []PortSpec, timeout time.Duration) PortProbeReport {
	results := ProbePorts(ctx, host, specs, timeout)
	allOpen := len(results) > 0
	for _, r := range results {
		if !r.Reachable {
			allOpen = false
			break
		}
	}
	return PortProbeReport{
		Host:        host,
		ProbeSource: "local_host",
		Uncertain:   true,
		Caveat:      ProbeCaveat,
		AllOpen:     allOpen,
		Results:     results,
	}
}
