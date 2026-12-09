package sshkit

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"
)

type PortSpec struct {
	Port  int    `json:"port"`
	Proto string `json:"proto"` // tcp | udp
}

type PortProbeResult struct {
	Port      int    `json:"port"`
	Proto     string `json:"proto"`
	Status    string `json:"status"` // open | blocked | uncertain
	ErrorCode string `json:"error_code,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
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

// ProbePorts probes target ports from the local client machine (v2 section 4.4).
// For UDP ports, the remote side must run a temporary echo responder during preflight.
func ProbePorts(ctx context.Context, host string, specs []PortSpec, timeout time.Duration) []PortProbeResult {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	results := make([]PortProbeResult, 0, len(specs))
	for _, sp := range specs {
		proto := strings.ToLower(sp.Proto)
		if proto == "" {
			proto = "tcp"
		}
		addr := net.JoinHostPort(host, strconv.Itoa(sp.Port))
		start := time.Now()
		res := PortProbeResult{Port: sp.Port, Proto: proto}

		if proto == "udp" {
			d := net.Dialer{Timeout: timeout}
			conn, err := d.DialContext(ctx, "udp", addr)
			if err != nil {
				res.Status = "uncertain"
				res.ErrorCode = errorCodeForPort(sp.Port, proto)
			} else {
				_ = conn.SetDeadline(time.Now().Add(timeout))
				_, werr := conn.Write([]byte("OWNLINE-UDP-PROBE"))
				buf := make([]byte, 64)
				n, rerr := conn.Read(buf)
				_ = conn.Close()
				if werr == nil && rerr == nil && n > 0 {
					res.Status = "open"
				} else {
					res.Status = "uncertain"
					res.ErrorCode = errorCodeForPort(sp.Port, proto)
				}
			}
		} else {
			d := net.Dialer{Timeout: timeout}
			conn, err := d.DialContext(ctx, "tcp", addr)
			if err == nil {
				_ = conn.Close()
				res.Status = "open"
			} else {
				res.Status = "blocked"
				res.ErrorCode = errorCodeForPort(sp.Port, proto)
			}
		}
		res.LatencyMS = time.Since(start).Milliseconds()
		results = append(results, res)
	}
	return results
}
