package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var verifyWARPFn = verifyWARP

// Check the actual loopback proxy, not the controller's default route.
func verifyWARP(ctx context.Context, port int) error {
	proxy := &url.URL{Scheme: "socks5", Host: fmt.Sprintf("127.0.0.1:%d", port)}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	client := &http.Client{Transport: transport, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.cloudflare.com/cdn-cgi/trace", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		b, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if resp.StatusCode == 200 && readErr == nil && warpConnected(string(b)) {
			return nil
		}
	}
	return fmt.Errorf("无法确认本机 WARP 代理已连接，请检查 127.0.0.1:%d 的 SOCKS5 服务", port)
}

func warpConnected(trace string) bool {
	for _, line := range strings.Split(trace, "\n") {
		switch strings.TrimSpace(line) {
		case "warp=on", "warp=plus":
			return true
		}
	}
	return false
}
