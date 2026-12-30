package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var (
	clashUARe  = regexp.MustCompile(`(?i)(clash|mihomo|stash|flclash|verge)`)
	caddySubRe = regexp.MustCompile(`/s/([0-9a-fA-F]{8,64})`)
)

type rateLimiter struct {
	mu        sync.Mutex
	maxReq    int
	window    time.Duration
	buckets   map[string][]time.Time
	lastSweep time.Time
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
		sweepEvery := rl.window / 2
		if sweepEvery < 5*time.Second {
			sweepEvery = 5 * time.Second
		}
		if now.Sub(rl.lastSweep) >= sweepEvery {
			rl.lastSweep = now
			for k, ts := range rl.buckets {
				if len(ts) == 0 || ts[len(ts)-1].Before(cutoff) {
					delete(rl.buckets, k)
				}
			}
		}
		// Hard memory cap: evict a bounded batch if active keys still exceed 4096.
		if len(rl.buckets) > 4096 {
			evicted := 0
			for k := range rl.buckets {
				delete(rl.buckets, k)
				evicted++
				if evicted >= 256 {
					break
				}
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
	peer := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(peer); err == nil && host != "" {
		peer = host
	}
	// Only trust X-Forwarded-For when the immediate peer is a trusted loopback reverse proxy (Caddy).
	if ip := net.ParseIP(peer); ip != nil && ip.IsLoopback() {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if p := strings.TrimSpace(parts[0]); p != "" {
				return p
			}
		}
	}
	return peer
}

func (s *Server) getSubToken() string {
	caddyPath := s.caddyfilePath()
	settingsEpoch := store.PathEpoch(s.settingsPath)
	caddyEpoch := store.PathEpoch(caddyPath)
	settingsMeta := store.StatMeta(s.settingsPath)
	caddyMeta := store.StatMeta(caddyPath)
	s.subCacheMu.RLock()
	cached := s.subTokenCache
	s.subCacheMu.RUnlock()
	if cached.token != "" &&
		cached.settingsEpoch == settingsEpoch &&
		cached.caddyEpoch == caddyEpoch &&
		cached.settingsMeta == settingsMeta &&
		cached.caddyMeta == caddyMeta {
		return cached.token
	}
	tok := ""
	settings := s.loadSettings()
	if v, ok := settings["sub_token"].(string); ok && strings.TrimSpace(v) != "" {
		tok = strings.TrimSpace(v)
	} else if raw, err := os.ReadFile(caddyPath); err == nil {
		if m := caddySubRe.FindSubmatch(raw); len(m) == 2 {
			tok = string(m[1])
		}
	}
	s.subCacheMu.Lock()
	s.subTokenCache = subTokenCacheEntry{
		settingsEpoch: settingsEpoch,
		caddyEpoch:    caddyEpoch,
		settingsMeta:  settingsMeta,
		caddyMeta:     caddyMeta,
		token:         tok,
	}
	s.subCacheMu.Unlock()
	return tok
}

func (s *Server) buildSubURL(hostHeader string) (domain, token, subURL string) {
	settings := s.loadSettings()
	token = s.getSubToken()
	domain, _ = settings["domain"].(string)
	domain = strings.TrimSpace(domain)
	if domain == "" {
		rawHost := strings.TrimSpace(hostHeader)
		if h, _, ok := parseDomainOrIP(rawHost); ok {
			domain = h
		} else if h, _, err := net.SplitHostPort(rawHost); err == nil && strings.TrimSpace(h) != "" {
			domain = strings.TrimSpace(h)
		} else {
			domain = rawHost
		}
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
	subURL = fmt.Sprintf("https://%s%s/s/%s", formatCaddySiteHost(domain), portSuffix, token)
	return domain, token, subURL
}

func computeUserInfoHeaderFromFleet(nodes []core.Node, fleet core.FleetMeterSnapshot) string {
	var uploadBytes, downloadBytes, totalBytes int64
	seen := map[string]bool{}
	for _, n := range nodes {
		if n.Role == "relay" || n.Role == "standalone" || strings.EqualFold(n.ExitCountry, "CN") {
			continue
		}
		hk := strings.ToLower(strings.TrimSpace(n.Host))
		if hk == "" || seen[hk] {
			continue
		}
		seen[hk] = true

		h, ok := fleet.Hosts[hk]
		if !ok {
			continue
		}
		switch h.MeterKind {
		case core.MeterKindNIC:
			switch h.Status.Mode {
			case core.BillingModePackage:
				if h.Rule.PackageLimitGB > 0 {
					limitBytes := int64(math.Round(h.Rule.PackageLimitGB * float64(core.BytesPerGiB)))
					uploadBytes = core.SaturatingAdd(uploadBytes, h.Status.EffectiveTxBytes)
					downloadBytes = core.SaturatingAdd(downloadBytes, h.Status.EffectiveRxBytes)
					totalBytes = core.SaturatingAdd(totalBytes, limitBytes)
				}
			case core.BillingModePrepaid:
				if h.Status.RemainingAllowanceBytes >= 0 {
					capBytes := core.SaturatingAdd(h.Status.BilledBytes, h.Status.RemainingAllowanceBytes)
					if capBytes > 0 {
						uploadBytes = core.SaturatingAdd(uploadBytes, h.Status.EffectiveTxBytes)
						downloadBytes = core.SaturatingAdd(downloadBytes, h.Status.EffectiveRxBytes)
						totalBytes = core.SaturatingAdd(totalBytes, capBytes)
					}
				}
			}
		case core.MeterKindProvider:
			if h.Status.LimitGB > 0 {
				limitBytes := int64(math.Round(h.Status.LimitGB * float64(core.BytesPerGiB)))
				downloadBytes = core.SaturatingAdd(downloadBytes, h.Status.BilledBytes)
				totalBytes = core.SaturatingAdd(totalBytes, limitBytes)
			}
		}
	}
	if totalBytes <= 0 {
		return ""
	}
	return fmt.Sprintf("upload=%d; download=%d; total=%d", uploadBytes, downloadBytes, totalBytes)
}

func (s *Server) computeUserInfoHeader(nodes []core.Node, usage map[string]any) string {
	fleetDoc, _ := s.fleetState.LoadAll()
	billingDoc, telDoc, qState, fleetUsage := splitFleetStateDoc(fleetDoc)
	if usage == nil {
		usage = fleetUsage
	}
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	fleet := core.BuildFleetMeterSnapshot(core.FleetMeterInput{
		Now:            time.Now().UTC(),
		Nodes:          nodes,
		BillingDoc:     billingDoc,
		TelDoc:         telDoc,
		Usage:          usage,
		QuotaState:     qState,
		AgentTokensDoc: agentTokensDoc,
		Threshold:      s.quotaThreshold(),
		HostPaused:     guard.IsQuotaPaused(),
	})
	return computeUserInfoHeaderFromFleet(nodes, fleet)
}

func (s *Server) subscriptionNodesFrom(snap *requestSnapshot) ([]core.Node, error) {
	if snap.qStateErr != nil {
		return nil, snap.qStateErr
	}
	fleet := snap.fleetMeter()
	blocked, failed := map[string]bool{}, map[string]bool{}
	checkStatus := core.UsageFresh(snap.status, "", snap.now)
	for _, n := range snap.nodes {
		hk := strings.ToLower(strings.TrimSpace(n.Host))
		if h, ok := fleet.Hosts[hk]; ok {
			if h.Paused || (n.QuotaManaged() && h.MeterKind == core.MeterKindProvider && h.MeterOnline && h.Status.ShouldPause) {
				blocked[n.Host] = true
			}
		}
		if checkStatus {
			st, _ := snap.status[n.Name].(map[string]any)
			if ok, known := st["ok"].(bool); known && !ok {
				failed[n.Name] = true
			}
		}
	}
	return core.SubscriptionNodes(snap.nodes, blocked, failed), nil
}

func (s *Server) subscriptionNodes(nodes []core.Node, usage, status map[string]any) ([]core.Node, error) {
	fleetDoc, fleetErr := s.fleetState.LoadAll()
	billingDoc, telDoc, qState, fleetUsage := splitFleetStateDoc(fleetDoc)
	if usage == nil {
		usage = fleetUsage
	}
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	snap := requestSnapshot{
		now:            time.Now().UTC(),
		nodes:          nodes,
		usage:          usage,
		usageErr:       fleetErr,
		status:         status,
		qState:         qState,
		qStateErr:      fleetErr,
		billingDoc:     billingDoc,
		billingErr:     fleetErr,
		telDoc:         telDoc,
		telErr:         fleetErr,
		agentTokensDoc: agentTokensDoc,
		threshold:      s.quotaThreshold(),
		hostPaused:     guard.IsQuotaPaused(),
	}
	return s.subscriptionNodesFrom(&snap)
}

func (s *Server) buildSubFastCacheKey(format, profile string) subFastCacheKey {
	return subFastCacheKey{
		format:             format,
		profile:            profile,
		minuteBucket:       time.Now().Unix() / 60,
		nodesEpoch:         store.PathEpoch(s.nodesPath),
		quotaSettingsEpoch: store.PathEpoch(s.quotaSettingsPath),
		fleetStateEpoch:    store.PathEpoch(s.fleetState.Path()),
		agentTokensEpoch:   store.PathEpoch(s.agentTokens.Path()),
		remoteApplyEpoch:   store.PathEpoch(s.remoteApplyStatePath()),
		statusEpoch:        store.PathEpoch(s.statusPath),
		nodesMeta:          store.StatMeta(s.nodesPath),
		quotaSettingsMeta:  store.StatMeta(s.quotaSettingsPath),
		quotaPausedMeta:    store.StatMeta(guard.QuotaPausedPath),
		fleetStateMeta:     store.StatMeta(s.fleetState.Path()),
		agentTokensMeta:    store.StatMeta(s.agentTokens.Path()),
		remoteApplyMeta:    store.StatMeta(s.remoteApplyStatePath()),
		statusMeta:         store.StatMeta(s.statusPath),
	}
}

func (s *Server) invalidateSubCache() {
	s.subCacheMu.Lock()
	s.subCache = make(map[string][]byte)
	s.subFastCache = make(map[subFastCacheKey]subFastCacheEntry)
	s.subTokenCache = subTokenCacheEntry{}
	s.deviceRoutesCache = deviceRoutesCacheEntry{}
	s.subCacheMu.Unlock()
	s.bootstrapCacheMu.Lock()
	s.bootstrapCache = make(map[bootstrapCacheKey][]byte)
	s.bootstrapCacheMu.Unlock()
}

func subscriptionRenderCacheKey(format, profile string, fastKey subFastCacheKey, nodes []core.Node) (string, error) {
	if store.RawCacheSupported() {
		var sb strings.Builder
		sb.Grow(128 + len(nodes)*48)
		fmt.Fprintf(&sb, "%s|%s|%d|%t|%d|%d|%d|%d|%d|%t|%d|%d|",
			format, profile, fastKey.nodesEpoch,
			fastKey.nodesMeta.Exists, fastKey.nodesMeta.Dev, fastKey.nodesMeta.Ino,
			fastKey.nodesMeta.MtimeNS, fastKey.nodesMeta.Size,
			fastKey.remoteApplyEpoch, fastKey.remoteApplyMeta.Exists,
			fastKey.remoteApplyMeta.MtimeNS, fastKey.remoteApplyMeta.Size)
		for _, n := range nodes {
			fmt.Fprintf(&sb, "%s\x00%s\x00%d\x00%s\x00%s\x00%t\x01",
				n.Name, n.Host, n.Port, n.Type, n.Role, n.Enabled)
		}
		return sb.String(), nil
	}
	raw, err := json.Marshal(nodes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s|%s|%x", format, profile, sha256.Sum256(raw)), nil
}

func (s *Server) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "rate limit exceeded")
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
		writeErr(w, http.StatusNotFound, "invalid subscription token")
		return
	}

	target := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("target")))
	ua := r.Header.Get("User-Agent")
	format := "v2ray"
	switch {
	case strings.HasSuffix(cleanPath, "/clash") || target == "clash":
		format = "clash"
	case strings.HasSuffix(cleanPath, "/shadowrocket") || strings.HasSuffix(cleanPath, "/sr") || strings.HasSuffix(cleanPath, "/sr.conf") || target == "shadowrocket" || target == "sr":
		// Shadowrocket accepts the standard base64 VLESS/Hysteria2 URI list.
		// The .conf formatter is rule-only and has no [Proxy] section, so serving
		// it to Shadowrocket produces "cannot get subscription nodes". Keep the
		// legacy URLs working by returning the URI list they can actually parse.
		format = "v2ray"
	case strings.HasSuffix(cleanPath, "/v2ray") || target == "v2ray":
		format = "v2ray"
	case clashUARe.MatchString(ua):
		format = "clash"
	case strings.Contains(strings.ToLower(ua), "shadowrocket"):
		format = "v2ray"
	}

	profile := strings.TrimSpace(r.URL.Query().Get("profile"))
	fastKey := s.buildSubFastCacheKey(format, profile)
	s.subCacheMu.RLock()
	fastHit, okFast := s.subFastCache[fastKey]
	s.subCacheMu.RUnlock()
	if okFast {
		w.Header().Set("Content-Type", fastHit.contentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fastHit.filename))
		w.Header().Set("Profile-Update-Interval", "12")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if fastHit.userInfo != "" {
			w.Header().Set("Subscription-Userinfo", fastHit.userInfo)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fastHit.body)
		return
	}

	all, err := s.nodes.List()
	if err != nil {
		writeErr(w, 503, "node state unavailable")
		return
	}
	fleetDoc, fleetErr := s.fleetState.LoadAll()
	status, _ := store.LoadJSON(s.statusPath, map[string]any{})
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	billingDoc, telDoc, qState, usage := splitFleetStateDoc(fleetDoc)
	snap := requestSnapshot{
		now:            time.Now().UTC(),
		nodes:          all,
		usage:          usage,
		usageErr:       fleetErr,
		status:         status,
		qState:         qState,
		qStateErr:      fleetErr,
		billingDoc:     billingDoc,
		billingErr:     fleetErr,
		telDoc:         telDoc,
		telErr:         fleetErr,
		agentTokensDoc: agentTokensDoc,
		threshold:      s.quotaThreshold(),
		hostPaused:     guard.IsQuotaPaused(),
	}
	nodes, err := s.subscriptionNodesFrom(&snap)
	if err != nil || fleetErr != nil || len(nodes) == 0 {
		writeErr(w, 503, "no available subscription nodes")
		return
	}
	// The eligible set can change without nodes.json changing, including on TTL expiry.
	cacheKey, err := subscriptionRenderCacheKey(format, profile, fastKey, nodes)
	if err != nil {
		writeErr(w, 500, "invalid subscription data")
		return
	}

	s.subCacheMu.RLock()
	cached, hit := s.subCache[cacheKey]
	s.subCacheMu.RUnlock()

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
			clashNodes := applyPendingRemoteModeForSub(nodes, s.loadRemoteApplyStateIgnoreErr())
			var err error
			body, err = render.RenderClashYAML(clashNodes)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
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

	ui := computeUserInfoHeaderFromFleet(nodes, snap.fleetMeter())
	s.subCacheMu.Lock()
	if !hit {
		if len(s.subCache) >= 128 {
			s.subCache = make(map[string][]byte)
		}
		s.subCache[cacheKey] = body
	}
	if len(s.subFastCache) >= 128 {
		clear(s.subFastCache)
	}
	s.subFastCache[fastKey] = subFastCacheEntry{
		body:        body,
		contentType: contentType,
		filename:    filename,
		userInfo:    ui,
	}
	s.subCacheMu.Unlock()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Profile-Update-Interval", "12")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ui != "" {
		w.Header().Set("Subscription-Userinfo", ui)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
