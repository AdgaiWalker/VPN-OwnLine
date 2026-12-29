package httpapi

import (
	_ "embed"
	"encoding/base64"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// The unauthenticated handoff must not load panel scripts, credentials,
// analytics or any third-party resource. Serve the page from the VPS binary.
//
//go:embed device_join.html
var devicePage string

func browserOrigin(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	// Product deployments have one trusted hop: Caddy on loopback. Reject
	// ambiguous proxy chains and ignore forwarded headers on direct traffic.
	if ip.IsLoopback() {
		xff := r.Header.Values("X-Forwarded-For")
		if len(xff) != 1 || r.Header.Get("X-Forwarded-Proto") != "https" {
			return ""
		}
		return publicAddress(xff[0])
	}
	return publicAddress(host)
}

func deviceCookie(id string) string { return "__Host-ownline-device-" + id }

func devicePublicOrigin(r *http.Request) string {
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if strings.ContainsAny(host, "\r\n/") || host == "" {
		return ""
	}
	if strings.EqualFold(host, "localhost") || strings.HasPrefix(host, "127.") || strings.HasPrefix(host, "[::1]") {
		return ""
	}
	proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")))
	if proto == "" {
		proto = "https"
	}
	if proto != "https" {
		return ""
	}
	return "https://" + host
}

func (s *Server) publicDeviceOrigin(r *http.Request) string {
	settings := s.loadSettings()
	if domain, ok := settings["domain"].(string); ok {
		if origin := normalizeDeviceOrigin(domain); origin != "" {
			return origin
		}
	}
	return normalizeDeviceOrigin(devicePublicOrigin(r))
}

func normalizeDeviceOrigin(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || net.ParseIP(host).IsLoopback() {
		return ""
	}
	return "https://" + host
}

func (s *Server) handleDeviceBrowser(w http.ResponseWriter, r *http.Request, path string) {
	setSecurityHeaders(w)
	origin := browserOrigin(r)
	if !s.publicRL.Allow(origin) {
		deviceError(w, 429, "DEVICE_THROTTLED", "请求过于频繁，请稍后重试。")
		return
	}
	if s.initialPasswordRequired() {
		deviceStoreError(w, errDeviceMissing)
		return
	}
	if r.Method == http.MethodGet {
		switch {
		case path == "/s/device/join":
			nonce := deviceSecret(16)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+"'")
			_, _ = w.Write([]byte(strings.ReplaceAll(devicePage, "__NONCE__", nonce)))
			return
		case strings.HasPrefix(path, "/s/device/feed/"):
			s.handleDeviceFeed(w, strings.TrimPrefix(path, "/s/device/feed/"))
			return
		}
	}
	if r.Method != http.MethodPost || !validateOrigin(r) || r.Header.Get("Origin") != "https://"+r.Host ||
		!strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]), "application/json") {
		deviceError(w, 403, "DEVICE_ORIGIN_REQUIRED", "请在原配对浏览器中继续。")
		return
	}
	body, ok := parseJSONObject(w, r)
	if !ok {
		return
	}
	id := stringField(body, "device_id")
	if !deviceIDPattern.MatchString(id) {
		deviceStoreError(w, errDeviceMissing)
		return
	}
	var browser string
	if c, err := r.Cookie(deviceCookie(id)); err == nil {
		browser = c.Value
	}
	routes, err := s.deviceRoutes()
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	var challenge string
	now := time.Now().Unix()
	matched := false
	db, err := store.UpdateJSON(s.devicePath(), deviceRecords{}, func(all deviceRecords) (deviceRecords, error) {
		d, exists := all[id]
		if !exists || d.Revoked != 0 {
			return nil, errDeviceMissing
		}
		n, enabled := routes.byID[d.Route]
		if path != "/s/device/claim" && !matchesGrant(d.BrowserDigest, browser) {
			return nil, errDeviceMissing
		}
		switch path {
		case "/s/device/claim":
			if !enabled || d.Paired != 0 || now >= d.Expires || origin == "" || !matchesGrant(d.PairDigest, stringField(body, "grant")) {
				return nil, errDeviceMissing
			}
			browser = deviceSecret(32)
			d.Paired = now
			d.Expires = 0
			d.PairDigest = ""
			d.BrowserDigest = deviceDigest(browser)
			d.BaselineDigest = deviceDigest(browser, origin)
			d.FeedDigest = deviceDigest(deviceDigest("subscription", id, browser))
		case "/s/device/resume":
			if !enabled {
				return nil, errDeviceMissing
			}
			return all, store.ErrNoChange
		case "/s/device/acknowledge":
			// These attest only to manual confirmations, never observed OS state.
			if !enabled || d.Fetched == 0 || body["confirm"] != true {
				return nil, errDeviceMissing
			}
			changed := false
			switch stringField(body, "step") {
			case "import":
				if d.Imported == 0 {
					d.Imported = now
					changed = true
				}
			case "permission":
				if d.Imported == 0 {
					return nil, errDeviceMissing
				}
				if d.Authorized == 0 {
					d.Authorized = now
					changed = true
				}
			case "tunnel":
				if d.Authorized == 0 {
					return nil, errDeviceMissing
				}
				if d.Acknowledged == 0 {
					d.Acknowledged = now
					changed = true
				}
			default:
				return nil, errDeviceMissing
			}
			if !changed {
				return all, store.ErrNoChange
			}
		case "/s/device/challenge":
			// Subscription fetch plus a fresh browser exit match proves the setup
			// end-to-end without blocking behind redundant manual checkboxes.
			if !enabled || d.Fetched == 0 || body["confirm"] != true {
				return nil, errDeviceMissing
			}
			challenge = deviceSecret(32)
			d.ChallengeDigest = deviceDigest(challenge)
			d.ChallengeExpiry = now + int64(proofLifetime.Seconds())
			d.Verified, d.VerifiedRoute = 0, ""
		case "/s/device/prove":
			if now >= d.ChallengeExpiry || !matchesGrant(d.ChallengeDigest, stringField(body, "challenge")) {
				return nil, errDeviceMissing
			}
			// Even a failed network comparison consumes this challenge.
			d.ChallengeDigest, d.ChallengeExpiry = "", 0
			if enabled && origin != "" && d.BaselineDigest != "" && d.BaselineDigest != deviceDigest(browser, origin) && origin == deviceExit(n) {
				matched = true
				d.Verified = now
				d.VerifiedRoute = deviceDigest(d.Route, origin)
			}
		default:
			return nil, errDeviceMissing
		}
		all[id] = d
		return all, nil
	})
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	d := db[id]
	view := d.view(now, routes)
	switch path {
	case "/s/device/claim", "/s/device/resume":
		if path == "/s/device/claim" {
			http.SetCookie(w, &http.Cookie{Name: deviceCookie(id), Value: browser, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 86400 * 30})
		}
		origin := s.publicDeviceOrigin(r)
		if origin == "" {
			deviceError(w, 409, "PUBLIC_ORIGIN_REQUIRED", "面板公开域名未配置，无法生成设备订阅。")
			return
		}
		feedURL := origin + "/s/device/feed/" + id + "/" + deviceDigest("subscription", id, browser)
		view["import_url"] = "shadowrocket://add/sub://" + base64.StdEncoding.EncodeToString([]byte(feedURL)) + "?remark=OwnLine"
	case "/s/device/challenge":
		view["challenge"] = challenge
	case "/s/device/prove":
		if !matched {
			deviceError(w, 409, "DEVICE_EXIT_UNCONFIRMED", "未观察到新的预期出口。请检查所选线路及面板域名的分流规则。")
			return
		}
	}
	writeJSON(w, 200, view)
}

// The separate URL only grants subsequent refreshes for one eligible route.
// Revocation cannot retract credentials already imported by a third-party app.
func (s *Server) handleDeviceFeed(w http.ResponseWriter, path string) {
	id, token, ok := strings.Cut(path, "/")
	if !ok || !deviceIDPattern.MatchString(id) || len(token) != 64 {
		deviceStoreError(w, errDeviceMissing)
		return
	}
	db, err := store.LoadJSON(s.devicePath(), deviceRecords{})
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	d := db[id]
	if d.Revoked != 0 || !matchesGrant(d.FeedDigest, token) {
		deviceStoreError(w, errDeviceMissing)
		return
	}
	routes, err := s.deviceRoutes()
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	n, ok := routes.byID[d.Route]
	if !ok {
		deviceStoreError(w, errDeviceMissing)
		return
	}
	payload := render.RenderV2RayBase64([]core.Node{n})
	if payload == "" {
		deviceStoreError(w, errDeviceMissing)
		return
	}
	if d.Fetched == 0 {
		_, err = store.UpdateJSON(s.devicePath(), deviceRecords{}, func(all deviceRecords) (deviceRecords, error) {
			rec := all[id]
			if rec.Revoked != 0 || !matchesGrant(rec.FeedDigest, token) {
				return nil, errDeviceMissing
			}
			if rec.Fetched == 0 {
				rec.Fetched = time.Now().Unix()
			}
			all[id] = rec
			return all, nil
		})
		if err != nil {
			deviceStoreError(w, err)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Profile-Update-Interval", "12")
	_, _ = w.Write([]byte(payload))
}
