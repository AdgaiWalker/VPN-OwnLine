package httpapi

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

// exitProbeEndpoints return the caller's public egress IP in plain text.
var exitProbeEndpoints = []string{
	"https://api.ipify.org",
	"https://ifconfig.me/ip",
}

// exitProbeFn is replaceable in tests to avoid real network calls.
var exitProbeFn = probeISPExitIP

// probeISPExitIP asks an IP echo service through the configured residential ISP
// proxy (SOCKS5 or HTTP) and returns the verified egress IP. It never logs or
// persists proxy credentials and returns "" on any failure.
func probeISPExitIP(ctx context.Context, isp *core.ISPConfig) string {
	if isp == nil || strings.TrimSpace(isp.Server) == "" || isp.ServerPort <= 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()
	for _, ep := range exitProbeEndpoints {
		if ip := probeISPExitIPOnce(ctx, isp, ep); ip != "" {
			return ip
		}
	}
	return ""
}

func probeISPExitIPOnce(ctx context.Context, isp *core.ISPConfig, target string) string {
	proxyAddr := net.JoinHostPort(strings.TrimSpace(isp.Server), strconv.Itoa(isp.ServerPort))
	dialer := &net.Dialer{}
	var tr *http.Transport
	if strings.EqualFold(strings.TrimSpace(isp.Type), "http") {
		pu := &url.URL{Scheme: "http", Host: proxyAddr}
		if isp.Username != "" || isp.Password != "" {
			pu.User = url.UserPassword(isp.Username, isp.Password)
		}
		tr = &http.Transport{
			Proxy:             http.ProxyURL(pu),
			DialContext:       dialer.DialContext,
			DisableKeepAlives: true,
		}
	} else {
		tr = &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return socks5DialContext(ctx, proxyAddr, isp.Username, isp.Password, addr)
			},
			DisableKeepAlives: true,
		}
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 3200 * time.Millisecond}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "ownlined-exit-probe")
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 96))
	if err != nil {
		return ""
	}
	ip := strings.TrimSpace(string(raw))
	if ip == "" || net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

// socks5DialContext performs a minimal RFC 1928 CONNECT handshake (optional RFC 1929 user/pass auth).
func socks5DialContext(ctx context.Context, proxyAddr, user, pass, target string) (net.Conn, error) {
	d := &net.Dialer{}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	failed := func(err error) (net.Conn, error) {
		_ = conn.Close()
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
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}
