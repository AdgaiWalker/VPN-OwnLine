package ops

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

// ExitProbeEndpoints return the caller's public egress IP in plain text.
var ExitProbeEndpoints = []string{
	"https://api.ipify.org",
	"https://ipv4.icanhazip.com",
	"https://ifconfig.me/ip",
	"http://api.ipify.org",
}

// AllowPrivateDialForTest relaxes RFC1918/loopback dial policy inside tests.
var AllowPrivateDialForTest = false

// ProbeISPExitIP asks an IP echo service through the configured residential ISP
// proxy (SOCKS5 or HTTP) and returns the verified egress IP. It never logs or
// persists proxy credentials and returns "" on any failure.
func ProbeISPExitIP(ctx context.Context, isp *core.ISPConfig) string {
	ip, _ := ProbeISPExitIPDetailed(ctx, isp)
	return ip
}

// ProbeISPExitIPDetailed is ProbeISPExitIP with redacted per-endpoint diagnostics
// so support can explain failures without exposing proxy credentials.
func ProbeISPExitIPDetailed(ctx context.Context, isp *core.ISPConfig) (string, []string) {
	if isp == nil || strings.TrimSpace(isp.Server) == "" || isp.ServerPort <= 0 {
		return "", []string{"no residential ISP configured"}
	}
	ctx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()
	attempts := make([]string, 0, len(ExitProbeEndpoints))
	for _, ep := range ExitProbeEndpoints {
		ip, err := probeISPExitIPOnce(ctx, isp, ep)
		if err != nil {
			errMsg := err.Error()
			if strings.EqualFold(strings.TrimSpace(isp.Type), "http") {
				errMsg = RedactDiagErr(err, isp)
			} else {
				errMsg = RedactProbeDiag(errMsg, isp)
			}
			attempts = append(attempts, truncateProbeDiag(ep+": "+errMsg, 160))
			continue
		}
		attempts = append(attempts, ep+": ok "+ip)
		return ip, attempts
	}
	return "", attempts
}

func RedactProbeDiag(s string, isp *core.ISPConfig) string {
	if isp == nil {
		return s
	}
	candidates := []string{isp.Password, isp.Username}
	if isp.Password != "" {
		candidates = append(candidates, url.QueryEscape(isp.Password), url.PathEscape(isp.Password))
	}
	if isp.Username != "" {
		candidates = append(candidates, url.QueryEscape(isp.Username), url.PathEscape(isp.Username))
	}
	if isp.Username != "" || isp.Password != "" {
		candidates = append(candidates, base64.StdEncoding.EncodeToString([]byte(isp.Username+":"+isp.Password)))
	}
	sort.Slice(candidates, func(i, j int) bool { return len(candidates[i]) > len(candidates[j]) })
	for _, secret := range candidates {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "***")
		}
	}
	return s
}

func truncateProbeDiag(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

var specialReservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // RFC 6598 CGNAT / shared address space
	netip.MustParsePrefix("198.18.0.0/15"), // RFC 2544 benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // RFC 1112 reserved
	netip.MustParsePrefix("100::/64"),      // RFC 6666 discard-only
}

func addrAllowedByPolicy(addr netip.Addr, allowPrivate bool) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return false
	}
	if !allowPrivate {
		if addr.IsLoopback() || addr.IsPrivate() {
			return false
		}
		for _, pfx := range specialReservedPrefixes {
			if pfx.Contains(addr) {
				return false
			}
		}
	}
	return true
}

func DialWithPolicy(ctx context.Context, dialer *net.Dialer, network, addr string, allowPrivate bool) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip, perr := netip.ParseAddr(host); perr == nil {
		if !addrAllowedByPolicy(ip, allowPrivate) {
			return nil, fmt.Errorf("address %s blocked by dial policy", ip.String())
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), portStr))
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no IP addresses resolved for %s", host)
	}
	var allowed []netip.Addr
	for _, ip := range ips {
		if addrAllowedByPolicy(ip, allowPrivate) {
			allowed = append(allowed, ip.Unmap())
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("resolved addresses for %s blocked by dial policy", host)
	}
	var lastErr error
	for _, ip := range allowed {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), portStr))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func probeISPExitIPOnce(ctx context.Context, isp *core.ISPConfig, target string) (string, error) {
	proxyAddr := net.JoinHostPort(strings.TrimSpace(isp.Server), strconv.Itoa(isp.ServerPort))
	dialer := &net.Dialer{Timeout: 6 * time.Second}
	allowPriv := AllowPrivateDialForTest
	var tr *http.Transport
	if strings.EqualFold(strings.TrimSpace(isp.Type), "http") {
		pu := &url.URL{Scheme: "http", Host: proxyAddr}
		if isp.Username != "" || isp.Password != "" {
			pu.User = url.UserPassword(isp.Username, isp.Password)
		}
		tr = &http.Transport{
			Proxy: http.ProxyURL(pu),
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return DialWithPolicy(ctx, dialer, network, addr, allowPriv)
			},
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 64 << 10,
		}
	} else {
		tr = &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return SOCKS5DialWithDialer(ctx, func(dctx context.Context, netw, paddr string) (net.Conn, error) {
					return DialWithPolicy(dctx, dialer, netw, paddr, allowPriv)
				}, proxyAddr, isp.Username, isp.Password, addr)
			},
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 64 << 10,
		}
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   3200 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", "ownlined-exit-probe")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("http status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 96))
	if err != nil {
		return "", err
	}
	ip := strings.TrimSpace(string(raw))
	if ip == "" || net.ParseIP(ip) == nil {
		return "", fmt.Errorf("invalid IP payload")
	}
	return ip, nil
}

// SOCKS5DialContext performs a minimal RFC 1928 CONNECT handshake (optional RFC 1929 user/pass auth)
// with an unconditional handshake deadline and cancellation hook so silent proxies cannot leak sockets.
func SOCKS5DialContext(ctx context.Context, proxyAddr, user, pass, target string) (net.Conn, error) {
	return SOCKS5DialWithDialer(ctx, (&net.Dialer{Timeout: 6 * time.Second}).DialContext, proxyAddr, user, pass, target)
}

func SOCKS5DialWithDialer(ctx context.Context, dialFn func(context.Context, string, string) (net.Conn, error), proxyAddr, user, pass, target string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dl := time.Now().Add(8 * time.Second)
	if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(dl) {
		dl = ctxDL
	}
	conn, err := dialFn(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(dl)
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	failed := func(err error) (net.Conn, error) {
		stopCancel()
		_ = conn.Close()
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, err
	}

	useAuth := user != "" || pass != ""
	var greeting []byte
	if useAuth {
		greeting = []byte{0x05, 0x01, 0x02}
	} else {
		greeting = []byte{0x05, 0x01, 0x00}
	}
	if _, err := conn.Write(greeting); err != nil {
		return failed(err)
	}
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return failed(err)
	}
	if hdr[0] != 0x05 {
		return failed(errors.New("socks5: bad version"))
	}
	switch hdr[1] {
	case 0x00:
		// no authentication
	case 0x02:
		if len(user) > 255 || len(pass) > 255 {
			return failed(errors.New("socks5: credentials too long"))
		}
		buf := make([]byte, 0, 3+len(user)+len(pass))
		buf = append(buf, 0x01, byte(len(user)))
		buf = append(buf, user...)
		buf = append(buf, byte(len(pass)))
		buf = append(buf, pass...)
		if _, err := conn.Write(buf); err != nil {
			return failed(err)
		}
		ar := make([]byte, 2)
		if _, err := io.ReadFull(conn, ar); err != nil {
			return failed(err)
		}
		if ar[1] != 0x00 {
			return failed(errors.New("socks5: authentication failed"))
		}
	default:
		return failed(errors.New("socks5: no acceptable auth method"))
	}

	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return failed(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return failed(errors.New("socks5: invalid target port"))
	}
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) == 0 || len(host) > 255 {
			return failed(errors.New("socks5: invalid target host"))
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(port))
	req = append(req, portBuf[:]...)
	if _, err := conn.Write(req); err != nil {
		return failed(err)
	}

	reply := make([]byte, 4)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return failed(err)
	}
	if reply[0] != 0x05 || reply[1] != 0x00 {
		return failed(fmt.Errorf("socks5: connect rejected (code %d)", reply[1]))
	}
	var skip int
	switch reply[3] {
	case 0x01:
		skip = 4
	case 0x04:
		skip = 16
	case 0x03:
		lb := make([]byte, 1)
		if _, err := io.ReadFull(conn, lb); err != nil {
			return failed(err)
		}
		skip = int(lb[0])
	default:
		return failed(errors.New("socks5: bad bound address type"))
	}
	// bound address + 2-byte bound port
	if _, err := io.ReadFull(conn, make([]byte, skip+2)); err != nil {
		return failed(err)
	}
	if !stopCancel() {
		_ = conn.Close()
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, context.Canceled
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}
