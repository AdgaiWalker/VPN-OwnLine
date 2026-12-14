package httpapi

import (
	"crypto/subtle"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var (
	clashUARe = regexp.MustCompile(`(?i)(clash|mihomo|stash|flclash|verge)`)
	caddySubRe = regexp.MustCompile(`/s/([0-9a-fA-F]{8,64})`)
)

type rateLimiter struct {
	mu      sync.Mutex
	maxReq  int
	window  time.Duration
	buckets map[string][]time.Time
}

func newRateLimiter(maxReq int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		maxReq:  maxReq,
		window:  window,
		buckets: make(map[string][]time.Time),
	}
}

func (rl *rateLimiter) Allow(key string) bool {
	if key == "" {
		key = "local"
	}
	now := time.Now()
	cutoff := now.Add(-rl.window)
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if len(rl.buckets) > 1024 {
		for k, ts := range rl.buckets {
			if len(ts) == 0 || ts[len(ts)-1].Before(cutoff) {
				delete(rl.buckets, k)
			}
		}
	}
	cur := rl.buckets[key]
	kept := cur[:0]
	for _, t := range cur {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= rl.maxReq {
		rl.buckets[key] = kept
		return false
	}
	rl.buckets[key] = append(kept, now)
	return true
}

func extractClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		if p := strings.TrimSpace(parts[0]); p != "" {
			return p
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (s *Server) getSubToken() string {
	settings := s.loadSettings()
	if tok, ok := settings["sub_token"].(string); ok && strings.TrimSpace(tok) != "" {
		return strings.TrimSpace(tok)
	}
	raw, err := os.ReadFile(s.caddyfilePath())
	if err != nil {
		return ""
	}
	if m := caddySubRe.FindSubmatch(raw); len(m) == 2 {
		return string(m[1])
	}
	return ""
}

func (s *Server) buildSubURL(hostHeader string) (domain, token, subURL string) {
	settings := s.loadSettings()
	token = s.getSubToken()
	domain, _ = settings["domain"].(string)
	domain = strings.TrimSpace(domain)
	if domain == "" {
		domain = strings.Split(strings.TrimSpace(hostHeader), ":")[0]
	}
	if domain == "" {
		domain = "localhost"
	}
	portSuffix := ""
	if rawPort, ok := settings["sub_port"]; ok && rawPort != nil {
		if f, ok := rawPort.(float64); ok && f > 0 && f != 80 && f != 443 {
			portSuffix = fmt.Sprintf(":%d", int(f))
		}
	} else if strings.Contains(hostHeader, ":8443") || (domain != "localhost" && !strings.HasSuffix(hostHeader, ":443") && strings.Contains(domain, ".")) {
		portSuffix = ":8443"
	}
	subURL = fmt.Sprintf("https://%s%s/s/%s", domain, portSuffix, token)
	return domain, token, subURL
}

func (s *Server) computeUserInfoHeader(nodes []core.Node, usage map[string]any) string {
	if len(usage) == 0 {
		return ""
	}
	var usedBytes, totalBytes int64
	seen := map[string]bool{}
	for _, n := range nodes {
		if n.Role == "relay" || n.Role == "standalone" || strings.EqualFold(n.ExitCountry, "CN") {
			continue
		}
		if n.Host == "" || seen[n.Host] {
			continue
		}
		seen[n.Host] = true
		rawU, ok := usage[n.Host].(map[string]any)
		if !ok {
			continue
		}
		uVal, uOK := rawU["used"].(float64)
		tVal, tOK := rawU["total"].(float64)
		if uOK && tOK && !math.IsNaN(uVal) && !math.IsNaN(tVal) && tVal > 0 && uVal >= 0 {
			usedBytes += int64(uVal * 1073741824)
			totalBytes += int64(tVal * 1073741824)
		}
	}
	if totalBytes <= 0 {
		return ""
	}
	return fmt.Sprintf("upload=0; download=%d; total=%d", usedBytes, totalBytes)
}

func (s *Server) subCacheKey(format, profile string) string {
	statSig := func(p string) string {
		st, err := os.Stat(p)
		if err != nil {
			return "0:0"
		}
		return fmt.Sprintf("%d:%d", st.ModTime().UnixNano(), st.Size())
	}
	return strings.Join([]string{
		format,
		profile,
		statSig(s.nodes.NodesPath()),
		statSig(filepath.Join(s.dataDir, "usage.json")),
		statSig(s.settings.SettingsPath()),
	}, "|")
}

func (s *Server) invalidateSubCache() {
	s.subCacheMu.Lock()
	s.subCache = make(map[string][]byte)
	s.subCacheMu.Unlock()
}

func (s *Server) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "rate limit exceeded"})
		return
	}
	tok := s.getSubToken()
	cleanPath := strings.TrimRight(r.URL.Path, "/")
	parts := strings.Split(cleanPath, "/")
	reqTok := ""
	if strings.HasPrefix(cleanPath, "/s/") && len(parts) > 2 {
		reqTok = parts[2]
	}
	if tok == "" || reqTok == "" || subtle.ConstantTimeCompare([]byte(reqTok), []byte(tok)) != 1 {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "invalid subscription token"})
		return
	}

	target := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("target")))
	ua := r.Header.Get("User-Agent")
	format := "v2ray"
	switch {
	case strings.HasSuffix(cleanPath, "/clash") || target == "clash":
		format = "clash"
	case strings.HasSuffix(cleanPath, "/shadowrocket") || strings.HasSuffix(cleanPath, "/sr") || strings.HasSuffix(cleanPath, "/sr.conf") || target == "shadowrocket" || target == "sr":
		format = "shadowrocket"
	case strings.HasSuffix(cleanPath, "/v2ray") || target == "v2ray":
		format = "v2ray"
	case clashUARe.MatchString(ua):
		format = "clash"
	case strings.Contains(strings.ToLower(ua), "shadowrocket"):
		format = "shadowrocket"
	}

	profile := strings.TrimSpace(r.URL.Query().Get("profile"))
	cacheKey := s.subCacheKey(format, profile)

	s.subCacheMu.RLock()
	cached, hit := s.subCache[cacheKey]
	s.subCacheMu.RUnlock()

	nodes, _ := s.nodes.List()
	usage, _ := store.LoadJSON(filepath.Join(s.dataDir, "usage.json"), map[string]any{})

	var body []byte
	var contentType string
	var filename string
	switch format {
	case "clash":
		contentType = "text/yaml; charset=utf-8"
		filename = "ownline.yaml"
		if hit {
			body = cached
		} else {
			var err error
			body, err = render.RenderClashYAML(nodes)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
	case "shadowrocket":
		contentType = "text/plain; charset=utf-8"
		filename = "ownline.conf"
		if hit {
			body = cached
		} else {
			var err error
			body, err = render.RenderShadowrocketConf(nodes)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
	default:
		contentType = "text/plain; charset=utf-8"
		filename = "ownline.txt"
		if hit {
			body = cached
		} else {
			body = []byte(render.RenderV2RayBase64(nodes))
		}
	}

	if !hit {
		s.subCacheMu.Lock()
		if len(s.subCache) >= 128 {
			s.subCache = make(map[string][]byte)
		}
		s.subCache[cacheKey] = body
		s.subCacheMu.Unlock()
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Profile-Update-Interval", "12")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ui := s.computeUserInfoHeader(nodes, usage); ui != "" {
		w.Header().Set("Subscription-Userinfo", ui)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
