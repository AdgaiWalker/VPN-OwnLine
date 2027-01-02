package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ops"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const MaxBodyBytes = 1_000_000

var CurrentVersion = contracts.Version

func initUXSchemaSets() (map[string]bool, map[string]bool, map[string]bool, map[string]bool, map[string]bool, []string) {
	schema, err := contracts.LoadUXSchema()
	if err != nil {
		panic(fmt.Sprintf("load embedded ux-schema.json: %v", err))
	}
	toSet := func(items []string) map[string]bool {
		m := make(map[string]bool, len(items))
		for _, item := range items {
			m[item] = true
		}
		return m
	}
	return toSet(schema.Episodes), toSet(schema.Surfaces), toSet(schema.Platforms), toSet(schema.Outcomes), toSet(schema.Triggers), schema.FrictionKeys
}

var uxEpisodeTypes, uxSurfaces, uxPlatforms, uxOutcomes, uxTriggers, uxFrictionKeys = initUXSchemaSets()

// stateVersionStamp captures the shared file-epoch and StatMeta snapshot
// embedded across bootstrap, subscription, and device-route cache keys.
type stateVersionStamp struct {
	minuteBucket       int64
	nodesEpoch         uint64
	quotaSettingsEpoch uint64
	fleetStateEpoch    uint64
	agentTokensEpoch   uint64
	remoteApplyEpoch   uint64
	statusEpoch        uint64
	nodesMeta          store.FileMeta
	quotaSettingsMeta  store.FileMeta
	quotaPausedMeta    store.FileMeta
	fleetStateMeta     store.FileMeta
	agentTokensMeta    store.FileMeta
	remoteApplyMeta    store.FileMeta
	statusMeta         store.FileMeta
}

func (s *Server) currentStateVersionStamp() stateVersionStamp {
	return stateVersionStamp{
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

type bootstrapCacheKey struct {
	stateVersionStamp
	host          string
	user          string
	settingsEpoch uint64
	dataDirMeta   store.FileMeta
	settingsMeta  store.FileMeta
}

type subFastCacheKey struct {
	stateVersionStamp
	format  string
	profile string
}

type subFastCacheEntry struct {
	body        []byte
	contentType string
	filename    string
	userInfo    string
}

type subTokenCacheEntry struct {
	settingsEpoch uint64
	caddyEpoch    uint64
	settingsMeta  store.FileMeta
	caddyMeta     store.FileMeta
	token         string
}

type caddyUserCacheEntry struct {
	caddyMeta store.FileMeta
	user      string
}

type deviceRoutesCacheKey struct {
	stateVersionStamp
	generation string
}

type deviceRoutesCacheEntry struct {
	valid  bool
	key    deviceRoutesCacheKey
	routes deviceRouteSet
}

type Server struct {
	dataDir           string
	nodesPath         string
	settingsPath      string
	quotaSettingsPath string
	usagePath         string
	statusPath        string
	ipHealthPath      string
	nodes             *core.NodeManager
	settings          *core.SettingsStore
	fleetState        *core.FleetStateStore
	agentTokens       *core.AgentTokenStore
	events            *core.EventLogger
	publicRL          *rateLimiter
	agentRL           *rateLimiter
	passwordRL        *rateLimiter
	passwordMu        sync.Mutex
	subCacheMu        sync.RWMutex
	subCache          map[string][]byte
	subFastCache      map[subFastCacheKey]subFastCacheEntry
	subTokenCache     subTokenCacheEntry
	deviceRoutesCache deviceRoutesCacheEntry
	caddyUserCache    caddyUserCacheEntry
	bootstrapCacheMu  sync.RWMutex
	bootstrapCache    map[bootstrapCacheKey][]byte
	updateCacheMu     sync.Mutex
	updateCache       map[string]any
	updateCacheAt     time.Time
	updateInFlight    chan struct{}
	joinTokens        *joinTokenStore
	attachTokens      *attachTokenStore
	ticketsMu         sync.Mutex
	tickets           map[string]checkedTicket
	jobsMu            sync.Mutex
	jobs              map[string]*nodeJob
	remoteSSHMu       sync.Mutex
	remoteSSH         map[string]remoteSSHCred
	nodeWrite         *ops.NodeWriteGate
	diag              *ops.DiagGate
	agentBinaryMetaFn func() (string, string, error)
}

func NewServer(dataDir string) *Server {
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	return &Server{
		dataDir:           dataDir,
		nodesPath:         filepath.Join(dataDir, "nodes.json"),
		settingsPath:      filepath.Join(dataDir, "settings.json"),
		quotaSettingsPath: filepath.Join(dataDir, "quota_settings.json"),
		usagePath:         filepath.Join(dataDir, "usage.json"),
		statusPath:        filepath.Join(dataDir, "status.json"),
		ipHealthPath:      filepath.Join(dataDir, "iphealth.json"),
		nodes:             core.NewNodeManager(dataDir),
		settings:          core.NewSettingsStore(dataDir),
		fleetState:        core.NewFleetStateStore(dataDir),
		agentTokens:       core.NewAgentTokenStore(dataDir),
		events:            core.NewEventLogger(dataDir),
		publicRL:          newRateLimiter(60, 60*time.Second),
		agentRL:           newRateLimiter(30, 60*time.Second),
		passwordRL:        newRateLimiter(5, 300*time.Second),
		subCache:          make(map[string][]byte),
		subFastCache:      make(map[subFastCacheKey]subFastCacheEntry),
		bootstrapCache:    make(map[bootstrapCacheKey][]byte),
		joinTokens:        newJoinTokenStore(),
		attachTokens:      newAttachTokenStore(),
		tickets:           make(map[string]checkedTicket),
		jobs:              make(map[string]*nodeJob),
		nodeWrite:         ops.NewNodeWriteGate(),
		diag:              ops.NewDiagGate(2),
	}
}

func (s *Server) initialPasswordRequired() bool {
	_, err := os.Stat(filepath.Join(s.dataDir, ".initial-password-required"))
	return err == nil
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		body = []byte(`{"ok":false,"error":"serialization error"}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	setSecurityHeaders(w)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func writeCodeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "code": code, "error": msg})
}

func validateOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	src := r.Header.Get("Origin")
	if src == "" {
		src = r.Header.Get("Referer")
	}
	if src == "" {
		return true
	}
	u, err := url.Parse(src)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(r.Host))
	return host != "" && strings.ToLower(u.Host) == host
}

func parseJSONObject(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	if r.ContentLength > MaxBodyBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "request body too large")
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed reading request body")
		return nil, false
	}
	if len(raw) > MaxBodyBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "request body too large")
		return nil, false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return map[string]any{}, true
	}
	var anyVal any
	if err := json.Unmarshal([]byte(trimmed), &anyVal); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return nil, false
	}
	obj, ok := anyVal.(map[string]any)
	if !ok {
		writeErr(w, http.StatusBadRequest, "request body must be a JSON object")
		return nil, false
	}
	return obj, true
}

func randomHexID(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(buf)
}

func (s *Server) loadSettings() map[string]any {
	m, _ := s.settings.LoadSettings()
	return m
}

func (s *Server) quotaThreshold() int {
	return s.settings.LoadQuotaThreshold()
}

func (s *Server) buildSettingsPayloadFrom(r *http.Request, settings map[string]any, threshold int) map[string]any {
	domain, _ := settings["domain"].(string)
	if strings.TrimSpace(domain) == "" {
		domain = strings.TrimSpace(r.Host)
	}
	subTok, _ := settings["sub_token"].(string)
	subURL := ""
	if domain != "" && subTok != "" {
		subURL = fmt.Sprintf("https://%s/s/%s", domain, subTok)
	}
	_, tcErr := os.Stat(filepath.Join(s.dataDir, "tc.json"))
	return map[string]any{
		"ok":                       true,
		"version":                  CurrentVersion,
		"domain":                   domain,
		"sub_token":                subTok,
		"sub_url":                  subURL,
		"probe_vantage":            settings["probe_vantage"],
		"quota_threshold":          threshold,
		"tencent_discovery":        true,
		"tencent_configured":       tcErr == nil,
		"backup_restore_supported": true,
		"node_check_supported":     true,
	}
}

func (s *Server) buildSettingsPayload(r *http.Request) map[string]any {
	return s.buildSettingsPayloadFrom(r, s.loadSettings(), s.quotaThreshold())
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildSettingsPayload(r))
}

func (s *Server) handleGetRelayStatus(w http.ResponseWriter) {
	nodes, _ := s.nodes.List()
	statusMap, _ := store.LoadJSON(filepath.Join(s.dataDir, "status.json"), map[string]any{})

	var relay *core.Node
	exits := make([]core.Node, 0)
	for i := range nodes {
		n := nodes[i]
		if relay == nil && n.Role == "relay" {
			cp := n
			relay = &cp
		}
		if n.Type != "hysteria2" && n.Role != "relay" && n.Role != "standalone" && !strings.EqualFold(n.ExitCountry, "CN") {
			exits = append(exits, n)
		}
	}

	lp := map[string]any{}
	if relay != nil && relay.LandingPolicy != nil {
		for k, v := range relay.LandingPolicy {
			lp[k] = v
		}
	}

	mkTarget := func(name, host string, port int) map[string]any {
		if name == "" {
			name = host
		}
		if port <= 0 {
			port = 443
		}
		return map[string]any{"name": name, "host": host, "port": port}
	}

	var pri map[string]any
	if v, ok := lp["primary"].(map[string]any); ok && v != nil {
		pri = v
	} else if relay != nil && relay.Landing != nil && relay.Landing.Host != "" {
		pri = mkTarget(relay.Landing.Name, relay.Landing.Host, relay.Landing.Port)
	} else if len(exits) > 0 {
		pri = mkTarget(exits[0].Name, exits[0].Host, exits[0].Port)
	}

	var fb map[string]any
	if v, ok := lp["fallback"].(map[string]any); ok && v != nil {
		fb = v
	} else if len(exits) > 1 && pri != nil {
		priHost, _ := pri["host"].(string)
		if exits[1].Host != priHost {
			fb = mkTarget(exits[1].Name, exits[1].Host, exits[1].Port)
		}
	}

	viewTarget := func(c map[string]any) any {
		if c == nil {
			return nil
		}
		name, _ := c["name"].(string)
		host, _ := c["host"].(string)
		okVal := any(true)
		var msVal any
		if st, ok := statusMap[name].(map[string]any); ok && st != nil {
			if v, exists := st["ok"]; exists {
				okVal = v
			}
			msVal = st["ms"]
		}
		return map[string]any{
			"name": name,
			"host": host,
			"ok":   okVal,
			"ms":   msVal,
		}
	}

	var relayName any
	if relay != nil {
		relayName = relay.Name
	}
	var activeTarget any
	if v, ok := lp["active_target"]; ok && v != nil && v != "" {
		activeTarget = v
	} else if relay != nil && relay.Landing != nil && relay.Landing.Host != "" {
		activeTarget = relay.Landing.Host
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"configured":     relay != nil && relay.Landing != nil,
		"node":           relayName,
		"landing_policy": lp,
		"primary":        viewTarget(pri),
		"fallback":       viewTarget(fb),
		"active_target":  activeTarget,
		"auto_failover":  false,
	})
}

func hasAgentToken(doc core.AgentTokenDoc, host string) bool {
	key := strings.ToLower(strings.TrimSpace(host))
	if key == "" {
		return false
	}
	rec, ok := doc.Hosts[key]
	return ok && rec.TokenSHA256 != ""
}

func (s *Server) buildQuotaGuardPayloadFrom(snap requestSnapshot) map[string]any {
	fleet := snap.fleetMeter()
	hostOrder := make([]string, 0)
	seen := make(map[string]bool)
	for _, n := range snap.nodes {
		if n.Host == "" {
			continue
		}
		if !seen[n.Host] {
			seen[n.Host] = true
			hostOrder = append(hostOrder, n.Host)
		}
	}

	guards := make([]map[string]any, 0, len(hostOrder))
	for _, ip := range hostOrder {
		hostKey := strings.ToLower(strings.TrimSpace(ip))
		h, ok := fleet.Hosts[hostKey]
		if !ok {
			continue
		}

		var usedGB, totalGB, pct any
		src := h.DataSource
		if h.MeterKind == core.MeterKindProvider {
			usedGB = h.Status.BilledGB
			totalGB = h.Status.LimitGB
			pct = h.Status.Percent
			src = h.ProviderSource
		} else if h.MeterKind == core.MeterKindNIC {
			usedGB = h.Status.BilledGB
			if h.Status.LimitGB > 0 {
				totalGB = h.Status.LimitGB
			}
			if h.Status.Mode != core.BillingModeUnlimited {
				pct = h.Status.Percent
			}
		}

		entry := map[string]any{
			"ip":                ip,
			"name":              h.Name,
			"used_gb":           usedGB,
			"total_gb":          totalGB,
			"percent":           pct,
			"status":            h.GuardStatus,
			"stale":             h.Stale,
			"source":            src,
			"meter_kind":        h.MeterKind,
			"meter_online":      h.MeterOnline,
			"proxy_online":      h.ProxyOnline,
			"has_directional":   h.HasDirectional,
			"can_attach_agent":  h.CanAttachAgent,
			"control_supported": h.ControlSupported,
			"paused":            h.Paused,
			"pending":           h.Pending,
			"reset_day":         h.ResetDay,
		}
		if h.MeterKind == core.MeterKindNIC {
			entry["billing_mode"] = h.Status.Mode
			entry["direction"] = h.Status.Direction
			entry["rx_gb"] = h.Status.EffectiveRxGB
			entry["tx_gb"] = h.Status.EffectiveTxGB
			entry["billed_gb"] = h.Status.BilledGB
			if h.Status.Mode == core.BillingModePrepaid {
				entry["remaining_balance"] = h.Status.RemainingBalance
			} else {
				entry["remaining_balance"] = nil
			}
			entry["cycle_cost"] = h.Status.CycleCost
			entry["currency"] = h.Status.Currency
			entry["agent_online"] = h.AgentOnline
			entry["last_seen_at"] = h.LastSeenAt
			entry["breaker_reason"] = h.BreakerReason
			entry["auto_pause"] = h.Status.AutoPause
		}
		guards = append(guards, entry)
	}

	return map[string]any{
		"ok": true,
		"watermarks": map[string]any{
			"warning": int(fleet.WarnPct),
			"tripped": int(fleet.TripPct),
		},
		"usage_fresh": fleet.UsageFresh,
		"guards":      guards,
	}
}

func (s *Server) buildQuotaGuardPayload() map[string]any {
	return s.buildQuotaGuardPayloadFrom(s.loadRequestSnapshot(time.Now().UTC()))
}

func (s *Server) handleGetQuotaGuard(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, s.buildQuotaGuardPayload())
}

var (
	singBoxVerRe = regexp.MustCompile(`sing-box version ([\d.]+)`)
	caddyVerRe   = regexp.MustCompile(`v?(\d+\.\d+\.\d+)`)
)

func detectBinaryVersion(candidates []string, re *regexp.Regexp) string {
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		info, err := os.Stat(cand)
		if err != nil || info.IsDir() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, cand, "version").CombinedOutput()
		cancel()
		if err != nil {
			continue
		}
		if m := re.FindStringSubmatch(string(out)); len(m) == 2 {
			return m[1]
		}
	}
	return "unknown"
}

func detectSingBoxVersion() string {
	cands := []string{"/opt/sing-box/sing-box"}
	if p, err := exec.LookPath("sing-box"); err == nil && p != cands[0] {
		cands = append(cands, p)
	}
	return detectBinaryVersion(cands, singBoxVerRe)
}

func detectCaddyVersion() string {
	cands := []string{"/usr/local/bin/caddy"}
	if p, err := exec.LookPath("caddy"); err == nil && p != cands[0] {
		cands = append(cands, p)
	}
	return detectBinaryVersion(cands, caddyVerRe)
}

func (s *Server) handleGetSystemVersion(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"version":    CurrentVersion,
		"commit":     "release",
		"release_id": s.readReleaseID(),
		"app":        "Evergreen · OwnLine",
		"os":         runtime.GOOS,
		"arch":       runtime.GOARCH,
		"go":         runtime.Version(),
		"singbox":    detectSingBoxVersion(),
		"caddy":      detectCaddyVersion(),
	})
}

func (s *Server) handleGetSystemDependencies(w http.ResponseWriter) {
	deps, err := contracts.LoadDependencies()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	installed := map[string]string{
		"sing-box": detectSingBoxVersion(),
		"caddy":    detectCaddyVersion(),
	}
	components := make(map[string]any, len(deps.Components))
	for name, spec := range deps.Components {
		inst := installed[name]
		if inst == "" {
			inst = "unknown"
		}
		components[name] = map[string]any{
			"installed":      inst,
			"target":         spec.Version,
			"min_compatible": spec.MinCompatibleVersion,
			"binary_path":    spec.BinaryPath,
			"service_name":   spec.ServiceName,
			"needs_update":   inst != "unknown" && inst != spec.Version,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"updated_at": deps.UpdatedAt,
		"components": components,
	})
}

func (s *Server) handleGetProbeVantage(w http.ResponseWriter) {
	settings := s.loadSettings()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"vantage": settings["probe_vantage"],
	})
}

func (s *Server) handleGetUXSummary(w http.ResponseWriter) {
	episodes := readBoundedJSONL(filepath.Join(s.dataDir, "ux_episodes.jsonl"), 200)
	frictions := make(map[string]int, len(uxFrictionKeys))
	for _, k := range uxFrictionKeys {
		frictions[k] = 0
	}
	outcomeCounts := make(map[string]int)
	for _, ep := range episodes {
		if oc, ok := ep["outcome"].(string); ok && oc != "" {
			outcomeCounts[oc]++
		}
		if rawF, ok := ep["frictions"].([]any); ok {
			for _, item := range rawF {
				if fk, ok := item.(string); ok {
					if _, known := frictions[fk]; known {
						frictions[fk]++
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"episode_count":     len(episodes),
		"outcomes":          outcomeCounts,
		"default_decisions": []any{},
		"trigger_funnels":   []any{},
		"friction_signals":  frictions,
		"redline_gates":     []any{},
		"ai_collaboration": map[string]any{
			"copied":        0,
			"recovered":     outcomeCounts["recovered"],
			"ui_abandoned":  outcomeCounts["abandoned"],
			"recovery_rate": 1.0,
		},
		"prescriptions": []any{},
		"experience_scorecard": map[string]any{
			"headline":           fmt.Sprintf("recorded %d ux episodes", len(episodes)),
			"dimensions":         []any{},
			"ai_mutation_prompt": "",
		},
	})
}

func (s *Server) handleGetFeedback(w http.ResponseWriter) {
	items := readBoundedJSONL(filepath.Join(s.dataDir, "feedback.jsonl"), 50)
	// Return newest first.
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"feedback": items,
	})
}

func (s *Server) handlePostFeedback(w http.ResponseWriter, body map[string]any) {
	fbType, _ := body["type"].(string)
	fbType = strings.TrimSpace(fbType)
	if fbType == "" {
		fbType = "general"
	}
	if len(fbType) > 32 {
		fbType = fbType[:32]
	}
	fbType = RedactText(fbType)

	msg, _ := body["message"].(string)
	msg = strings.TrimSpace(msg)
	rawDiag, hasDiag := body["diagnostics"]
	if msg == "" {
		if !hasDiag || rawDiag == nil {
			writeErr(w, http.StatusBadRequest, "feedback message cannot be empty")
			return
		}
		msg = "one-click diagnostics report"
	}
	if len([]rune(msg)) > 4000 {
		writeErr(w, http.StatusBadRequest, "feedback message exceeds 4000 chars")
		return
	}

	contact, _ := body["contact"].(string)
	contact = strings.TrimSpace(contact)
	if len(contact) > 128 {
		contact = contact[:128]
	}

	entry := map[string]any{
		"id":          randomHexID(4),
		"ts":          time.Now().UTC().Format(time.RFC3339),
		"type":        fbType,
		"message":     RedactText(msg),
		"contact":     RedactText(contact),
		"diagnostics": sanitizeDiagnostics(rawDiag),
	}
	if err := appendBoundedJSONL(filepath.Join(s.dataDir, "feedback.jsonl"), entry, 500, 1024*1024); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to persist feedback")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"id":      entry["id"],
		"message": "feedback received",
	})
}

func (s *Server) handlePostUXEpisode(w http.ResponseWriter, body map[string]any) {
	ep, _ := body["episode"].(string)
	outcome, _ := body["outcome"].(string)
	if !uxEpisodeTypes[ep] || !uxOutcomes[outcome] {
		writeErr(w, http.StatusBadRequest, "invalid ux episode schema")
		return
	}
	surface, _ := body["surface"].(string)
	if surface == "" {
		surface = "dashboard"
	}
	if !uxSurfaces[surface] {
		writeErr(w, http.StatusBadRequest, "invalid ux episode surface")
		return
	}
	platform, _ := body["platform"].(string)
	if platform == "" {
		platform = "unknown"
	}
	if !uxPlatforms[platform] {
		writeErr(w, http.StatusBadRequest, "invalid ux episode platform")
		return
	}

	triggers := []string{}
	if rawTr, ok := body["triggers"].([]any); ok {
		for _, item := range rawTr {
			if s, ok := item.(string); ok && uxTriggers[s] {
				triggers = append(triggers, s)
			}
		}
	}

	record := map[string]any{
		"ts":       time.Now().UTC().Format(time.RFC3339),
		"episode":  ep,
		"surface":  surface,
		"platform": platform,
		"outcome":  outcome,
		"triggers": triggers,
	}
	if err := appendBoundedJSONL(filepath.Join(s.dataDir, "ux_episodes.jsonl"), record, 500, 512*1024); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to persist ux episode")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func intFromAny(v any, fallback int) (int, bool) {
	if v == nil {
		return fallback, true
	}
	if f, ok := v.(float64); ok && f == math.Trunc(f) {
		return int(f), true
	}
	return 0, false
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func (s *Server) handlePostAddNode(w http.ResponseWriter, r *http.Request, body map[string]any) {
	name := stringField(body, "name")
	host := stringField(body, "host")
	if host == "" {
		host = stringField(body, "ip")
	}
	if name == "" || host == "" || len(name) > 128 || hasControlChars(name) || hasControlChars(host) {
		writeCodeErr(w, http.StatusBadRequest, "INVALID_NODE", "valid name and host are required")
		return
	}
	port := 443
	if p, ok := intFromAny(body["port"], 443); ok && p >= 1 && p <= 65535 {
		port = p
	}
	role := strings.ToLower(stringField(body, "role"))
	if role == "" {
		role = "auto"
	}
	dryRun, _ := body["dry_run"].(bool)
	sshUser := stringField(body, "user")
	if sshUser == "" {
		sshUser = stringField(body, "ssh_user")
	}
	if sshUser == "" {
		sshUser = "root"
	}
	sshPort := 22
	if sp, ok := intFromAny(body["ssh_port"], 22); ok && sp >= 1 && sp <= 65535 {
		sshPort = sp
	}
	pass, _ := body["password"].(string)
	privKey, _ := body["private_key"].(string)
	passphrase, _ := body["passphrase"].(string)
	fp := stringField(body, "fingerprint")

	if dryRun && pass == "" && privKey == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"dry_run": true,
			"name":    name,
			"host":    host,
			"port":    port,
			"role":    role,
		})
		return
	}
	if pass == "" && privKey == "" {
		writeCodeErr(w, http.StatusBadRequest, "MISSING_SSH_CREDENTIALS", "remote node provisioning requires SSH password or key")
		return
	}
	for _, candidate := range []string{name, name + "-HY2"} {
		if _, exists, gerr := s.nodes.Get(candidate); gerr != nil {
			writeErr(w, http.StatusInternalServerError, "failed to inspect existing nodes")
			return
		} else if exists {
			writeCodeErr(w, http.StatusConflict, "NODE_EXISTS", "node name already exists: "+candidate)
			return
		}
	}
	secret, secretErr := provenance.LoadMasterSecret(s.dataDir, true)
	if secretErr != nil {
		writeErr(w, 500, "cannot load controller provenance key")
		return
	}
	var issuedAttachTok string
	var agentRollback func()
	var prepareAgentAttach func(host string) (string, func(), error)
	if !dryRun {
		prepareAgentAttach = func(targetHost string) (string, func(), error) {
			base := s.resolveMasterBaseURL(r.Host)
			if base == "" {
				return "", nil, errors.New("master public HTTPS URL unavailable")
			}
			rec := s.attachTokens.Create(s.dataDir, name, targetHost, attachTokenTTLSec)
			agentToken, ierr := s.agentTokens.Issue(targetHost, time.Now().UTC())
			if ierr != nil {
				s.attachTokens.Revoke(rec.Token)
				return "", nil, ierr
			}
			issuedAttachTok = rec.Token
			rb := func() {
				s.attachTokens.Revoke(rec.Token)
				_ = s.agentTokens.Revoke(targetHost)
			}
			agentRollback = rb
			script := renderAttachAgentScript(base, rec, agentToken, s.loadMasterInternalCACertB64())
			return script, rb, nil
		}
	}
	res, err := sshkit.ProvisionRemoteNode(r.Context(), sshkit.ProvisionNodeRequest{
		Target: sshkit.Target{
			Host:        host,
			Address:     host,
			Port:        sshPort,
			Username:    sshUser,
			Fingerprint: fp,
		},
		Creds: sshkit.Credentials{
			Password:   pass,
			PrivateKey: privKey,
			Passphrase: passphrase,
		},
		Name:               name,
		Port:               port,
		Role:               role,
		SNI:                stringField(body, "sni"),
		MasterSecret:       secret,
		DryRun:             dryRun,
		PrepareAgentAttach: prepareAgentAttach,
	})
	if issuedAttachTok != "" {
		s.attachTokens.Revoke(issuedAttachTok)
	}
	if err != nil {
		if agentRollback != nil {
			agentRollback()
		}
		status := http.StatusInternalServerError
		code := "PROVISION_FAILED"
		fp := ""
		var prob *sshkit.Problem
		if errors.As(err, &prob) {
			fp = prob.Fingerprint
			if prob.Status > 0 {
				status = prob.Status
			}
			if prob.Code != "" {
				code = prob.Code
			}
		}
		if !dryRun {
			s.events.Log(core.EventLevelError, core.EventSrcControl, "node_add_failed", host, fmt.Sprintf("name=%s code=%s err=%s", name, code, err.Error()))
		}
		writeJSON(w, status, map[string]any{"ok": false, "code": code, "error": err.Error(), "fingerprint": fp})
		return
	}
	if !dryRun {
		if err := s.nodes.AddBatch(res.Nodes); err != nil {
			if agentRollback != nil {
				agentRollback()
			}
			if errors.Is(err, core.ErrNodeExists) {
				writeCodeErr(w, 409, "NODE_EXISTS", "provisioned node name conflict")
				return
			}
			writeErr(w, 500, "failed to persist provisioned nodes")
			return
		}
		// Keep the SSH credential in memory only for this process. Remote
		// edits need it to re-apply a rendered config without asking the
		// operator to paste the key again. It is deliberately never written
		// to nodes.json, settings.json, logs, or API responses.
		s.rememberRemoteSSHCred(host, sshkit.Target{
			Host:        host,
			Address:     host,
			Port:        sshPort,
			Username:    sshUser,
			Fingerprint: fp,
		}, sshkit.Credentials{
			Password:   pass,
			PrivateKey: privKey,
			Passphrase: passphrase,
		})
		s.invalidateSubCache()
		s.events.Log(core.EventLevelInfo, core.EventSrcControl, "node_added", host, fmt.Sprintf("name=%s role=%s arch=%s agent_attached=%t", name, res.Role, res.Architecture, res.AgentAttached))
		if !res.AgentAttached && res.AgentAttachError != "" {
			s.events.Log(core.EventLevelWarn, core.EventSrcAgent, "agent_attach_degraded", host, fmt.Sprintf("name=%s reason=%s", name, res.AgentAttachError))
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func stringField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

type editMutationResult struct {
	ispProvided     bool
	runtimeAffected bool
	appliedISP      *core.ISPConfig
	appliedExitIP   string
}

func parseEditNodeISP(ctx context.Context, rawISP any) (*core.ISPConfig, string, error) {
	if rawISP == nil || rawISP == "" {
		return nil, "", nil
	}
	ispMap, ok := rawISP.(map[string]any)
	if !ok {
		return nil, "", core.ErrInvalidNode
	}
	ispType := strings.ToLower(strings.TrimSpace(stringField(ispMap, "type")))
	if ispType == "" {
		ispType = "socks"
	}
	if ispType != "socks" && ispType != "http" {
		return nil, "", core.ErrInvalidNode
	}
	srv := strings.TrimSpace(stringField(ispMap, "server"))
	if srv == "" || len(srv) > 253 || hasControlChars(srv) {
		return nil, "", core.ErrInvalidNode
	}
	sp, ok := intFromAny(ispMap["server_port"], 0)
	if !ok || sp < 1 || sp > 65535 {
		return nil, "", core.ErrInvalidNode
	}
	user := stringField(ispMap, "username")
	pass := stringField(ispMap, "password")
	if hasControlChars(user) || hasControlChars(pass) {
		return nil, "", core.ErrInvalidNode
	}
	udp, _ := ispMap["udp"].(bool)
	aiOnly, _ := ispMap["ai_only"].(bool)
	cfg := &core.ISPConfig{
		Type:       ispType,
		Server:     srv,
		ServerPort: sp,
		Username:   user,
		Password:   pass,
		UDP:        udp,
		AIOnly:     aiOnly,
	}
	// Prefer the verified egress IP observed through the residential proxy;
	// fall back to the ISP endpoint IP when probing is unavailable.
	exitIP := ""
	if net.ParseIP(srv) != nil {
		exitIP = srv
	}
	if probed, _ := exitProbeFn(ctx, cfg); probed != "" {
		exitIP = probed
	}
	return cfg, exitIP, nil
}

func applyNodeEditBasicFields(n *core.Node, body map[string]any) (bool, error) {
	changed := false
	if nn := stringField(body, "new_name"); nn != "" && nn != n.Name {
		if len(nn) > 128 || hasControlChars(nn) {
			return false, core.ErrInvalidNode
		}
		n.Name = nn
		changed = true
	}
	if h := stringField(body, "host"); h != "" && h != n.Host {
		if hasControlChars(h) {
			return false, core.ErrInvalidNode
		}
		n.Host = h
		changed = true
	}
	if rawPort, exists := body["port"]; exists {
		p, ok := intFromAny(rawPort, n.Port)
		if !ok || p < 1 || p > 65535 {
			return false, core.ErrInvalidNode
		}
		if n.Port != p {
			changed = true
		}
		n.Port = p
	}
	if role := stringField(body, "role"); role != "" {
		switch role {
		case "auto", "exit", "relay", "standalone":
			if n.Role != role {
				n.Role = role
				changed = true
			}
		default:
			return false, core.ErrInvalidNode
		}
	}
	if _, exists := body["country"]; exists {
		c := stringField(body, "country")
		if len(c) > 64 || hasControlChars(c) {
			return false, core.ErrInvalidNode
		}
		n.Country = c
	}
	if typ := stringField(body, "type"); typ != "" {
		if n.Type != typ {
			changed = true
		}
		n.Type = typ
	}
	if rawEn, exists := body["enabled"]; exists {
		b, ok := rawEn.(bool)
		if !ok {
			return false, core.ErrInvalidNode
		}
		if n.Enabled != b {
			changed = true
		}
		n.Enabled = b
	}
	if _, exists := body["display_name"]; exists {
		if dn := stringField(body, "display_name"); dn != n.DisplayName {
			n.DisplayName = dn
			changed = true
		}
	}
	if _, exists := body["sni"]; exists {
		if nextSNI := stringField(body, "sni"); n.SNI != nextSNI {
			n.SNI = nextSNI
			changed = true
		}
	}
	if _, exists := body["exit_country"]; exists {
		if ec := stringField(body, "exit_country"); ec != n.ExitCountry {
			n.ExitCountry = ec
			changed = true
		}
	}
	if _, exists := body["health"]; exists {
		n.Health = stringField(body, "health")
	}
	rawExp, hasExp := body["expire_at"]
	if !hasExp {
		if lcMap, ok := body["lifecycle"].(map[string]any); ok {
			rawExp, hasExp = lcMap["expire_at"]
		}
	}
	if hasExp {
		exp, ok := rawExp.(string)
		if !ok {
			return false, core.ErrInvalidNode
		}
		exp = strings.TrimSpace(exp)
		if exp != "" {
			if hasControlChars(exp) {
				return false, core.ErrInvalidNode
			}
			if _, err := time.Parse("2006-01-02", exp); err != nil {
				return false, core.ErrInvalidNode
			}
		}
		n.ExpireAt = exp
	}
	return changed, nil
}

func applyNodeEditFields(ctx context.Context, n *core.Node, body map[string]any, siblingISP *core.ISPConfig, siblingExitIP string) (editMutationResult, error) {
	var mut editMutationResult
	changed, err := applyNodeEditBasicFields(n, body)
	if err != nil {
		return mut, err
	}
	mut.runtimeAffected = changed

	if rawISP, exists := body["isp"]; exists {
		cfg, exitIP, err := parseEditNodeISP(ctx, rawISP)
		if err != nil {
			return mut, err
		}
		mut.ispProvided = true
		mut.runtimeAffected = true
		n.ISP = cfg
		n.ExitIP = exitIP
		if cfg != nil {
			cp := *cfg
			mut.appliedISP = &cp
		}
		mut.appliedExitIP = exitIP
		// ISP and WARP are mutually exclusive host egresses.
		if n.WARPEnabled || n.WARP != nil {
			n.WARPEnabled = false
			if n.WARP != nil {
				n.WARP["enabled"] = false
			}
		}
	}
	if rawAIOnly, exists := body["isp_ai_only"]; exists && !mut.ispProvided {
		aiOnly, ok := rawAIOnly.(bool)
		if !ok {
			return mut, core.ErrInvalidNode
		}
		if n.ISP == nil && siblingISP != nil {
			c := *siblingISP
			n.ISP = &c
			if n.ExitIP == "" {
				n.ExitIP = siblingExitIP
			}
		}
		if n.ISP == nil {
			return mut, core.ErrInvalidNode
		}
		if n.ISP.AIOnly != aiOnly {
			n.ISP.AIOnly = aiOnly
			mut.runtimeAffected = true
		}
		mut.ispProvided = true
		ispCopy := *n.ISP
		mut.appliedISP = &ispCopy
		mut.appliedExitIP = n.ExitIP
	}
	if rawNK, exists := body["newkey"]; exists {
		if nk, ok := rawNK.(bool); ok && nk {
			mut.runtimeAffected = true
			if err := rotateNodeKeyMaterial(n); err != nil {
				return mut, err
			}
		}
	}
	return mut, nil
}

func rotateNodeKeyMaterial(n *core.Node) error {
	if n.Type == "hysteria2" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		n.Password = hex.EncodeToString(b)
		return nil
	}
	u := make([]byte, 16)
	if _, err := rand.Read(u); err != nil {
		return err
	}
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	n.UUID = fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
	sid := make([]byte, 8)
	if _, err := rand.Read(sid); err != nil {
		return err
	}
	n.ShortID = hex.EncodeToString(sid)
	return nil
}

func applyEditNodeSlice(ctx context.Context, cur []core.Node, origName string, body map[string]any) ([]core.Node, core.Node, editMutationResult, int, error) {
	idx := -1
	for i := range cur {
		if strings.EqualFold(strings.TrimSpace(cur[i].Name), strings.TrimSpace(origName)) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cur, core.Node{}, editMutationResult{}, http.StatusNotFound, core.ErrNodeNotFound
	}
	var siblingISP *core.ISPConfig
	var siblingExitIP string
	if cur[idx].ISP == nil && cur[idx].Host != "" {
		for _, cand := range cur {
			if cand.Source != "external" && strings.EqualFold(strings.TrimSpace(cand.Host), strings.TrimSpace(cur[idx].Host)) && cand.ISP != nil && strings.TrimSpace(cand.ISP.Server) != "" {
				c := *cand.ISP
				siblingISP = &c
				siblingExitIP = cand.ExitIP
				break
			}
		}
	}
	next := append([]core.Node(nil), cur...)
	candidate := next[idx]
	mut, err := applyNodeEditFields(ctx, &candidate, body, siblingISP, siblingExitIP)
	if err != nil {
		return cur, core.Node{}, mut, http.StatusBadRequest, err
	}
	if strings.TrimSpace(candidate.Name) == "" || strings.TrimSpace(candidate.Host) == "" {
		return cur, core.Node{}, mut, http.StatusBadRequest, core.ErrInvalidNode
	}
	if err := candidate.ValidateExitMode(); err != nil {
		return cur, core.Node{}, mut, http.StatusBadRequest, err
	}
	for i := range next {
		if i != idx && strings.EqualFold(strings.TrimSpace(next[i].Name), strings.TrimSpace(candidate.Name)) {
			return cur, core.Node{}, mut, http.StatusConflict, core.ErrInvalidNode
		}
	}
	next[idx] = candidate

	if candidate.Name != cur[idx].Name {
		compOld := cur[idx].Name + "-HY2"
		compNew := candidate.Name + "-HY2"
		compIdx := -1
		for i := range next {
			if i != idx && strings.EqualFold(strings.TrimSpace(next[i].Name), strings.TrimSpace(compOld)) {
				compIdx = i
				break
			}
		}
		if compIdx >= 0 {
			for i := range next {
				if i != compIdx && strings.EqualFold(strings.TrimSpace(next[i].Name), strings.TrimSpace(compNew)) {
					return cur, core.Node{}, mut, http.StatusConflict, fmt.Errorf("companion HY2 node rename failed: %w", core.ErrNodeExists)
				}
			}
			next[compIdx].Name = compNew
			mut.runtimeAffected = true
		}
	}
	if mut.ispProvided && candidate.Host != "" {
		for i := range next {
			if i == idx || next[i].Source == "external" || !strings.EqualFold(strings.TrimSpace(next[i].Host), strings.TrimSpace(candidate.Host)) {
				continue
			}
			if next[i].WARPEnabled || next[i].WARP != nil {
				next[i].WARPEnabled = false
				if next[i].WARP != nil {
					next[i].WARP["enabled"] = false
				}
				mut.runtimeAffected = true
			}
			sameISP := (next[i].ISP == nil && mut.appliedISP == nil) ||
				(next[i].ISP != nil && mut.appliedISP != nil && *next[i].ISP == *mut.appliedISP)
			if !sameISP || next[i].ExitIP != mut.appliedExitIP {
				if mut.appliedISP != nil {
					ispCopy := *mut.appliedISP
					next[i].ISP = &ispCopy
				} else {
					next[i].ISP = nil
				}
				next[i].ExitIP = mut.appliedExitIP
				mut.runtimeAffected = true
			}
		}
	}
	return next, candidate, mut, 0, nil
}

func (s *Server) syncEditedNodeRuntime(w http.ResponseWriter, r *http.Request, tx *core.NodeManager, prevNodes []core.Node, updated core.Node, oneTimeCred *remoteSSHCred, resp map[string]any) (string, bool) {
	if updated.Local {
		if aerr := s.applyLocalSingBoxConfig(r.Context()); aerr != nil {
			rbErr := tx.SaveAll(prevNodes)
			if rbErr != nil || errors.Is(aerr, errStateReconcileRequired) {
				s.events.Log(core.EventLevelError, core.EventSrcControl, "node_edit_reconcile_required", updated.Host, fmt.Sprintf("name=%s err=%s rollback_err=%v", updated.Name, aerr.Error(), rbErr))
				writeCodeErr(w, http.StatusInternalServerError, "state_reconcile_required", "sing-box apply failed; manual reconciliation required: "+aerr.Error())
				return "", false
			}
			s.events.Log(core.EventLevelError, core.EventSrcControl, "node_edit_failed", updated.Host, fmt.Sprintf("name=%s rolled_back=true err=%s", updated.Name, aerr.Error()))
			writeErr(w, http.StatusInternalServerError, "sing-box apply failed (nodes.json rolled back): "+aerr.Error())
			return "", false
		}
		resp["config_sync"] = "applied_local"
		return "applied_local", true
	}
	if s.hostSupportsConfigPull(updated.Host) {
		rec, qerr := s.queueRemoteConfigPull(tx, updated.Host, remoteApplyModeForISP(updated.ISP))
		if qerr != nil {
			if rbErr := tx.SaveAll(prevNodes); rbErr != nil {
				writeCodeErr(w, http.StatusInternalServerError, "state_reconcile_required", "failed to queue config pull and rollback failed: "+qerr.Error())
				return "", false
			}
			writeErr(w, http.StatusInternalServerError, "failed to queue config pull (nodes.json rolled back): "+qerr.Error())
			return "", false
		}
		resp["config_sync"] = "queued_pull"
		resp["mode"] = "queued_pull"
		resp["revision"] = rec.Revision
		return "queued_pull", true
	}
	applied, aerr := s.applyRemoteHostConfig(r.Context(), tx, updated, oneTimeCred)
	if aerr != nil {
		var p *sshkit.Problem
		if errors.As(aerr, &p) && (p.Code == "HOST_KEY_CONFIRMATION" || p.Code == "HOST_KEY_CHANGED") {
			if rbErr := tx.SaveAll(prevNodes); rbErr != nil {
				writeCodeErr(w, http.StatusConflict, "state_reconcile_required", "SSH fingerprint confirmation required and rollback failed")
				return "", false
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"ok":            false,
				"code":          p.Code,
				"error":         p.Message,
				"fingerprint":   p.Fingerprint,
				"host_key_type": p.HostKeyType,
			})
			return "", false
		}
		rbErr := tx.SaveAll(prevNodes)
		if rbErr != nil || errors.Is(aerr, errStateReconcileRequired) {
			s.events.Log(core.EventLevelError, core.EventSrcControl, "node_edit_reconcile_required", updated.Host, fmt.Sprintf("name=%s err=%s rollback_err=%v", updated.Name, aerr.Error(), rbErr))
			writeCodeErr(w, http.StatusBadGateway, "state_reconcile_required", "remote sing-box apply outcome uncertain; manual reconciliation required: "+aerr.Error())
			return "", false
		}
		s.events.Log(core.EventLevelError, core.EventSrcControl, "node_edit_failed", updated.Host, fmt.Sprintf("name=%s rolled_back=true err=%s", updated.Name, aerr.Error()))
		writeErr(w, http.StatusBadGateway, "remote sing-box apply failed (nodes.json rolled back): "+aerr.Error())
		return "", false
	}
	if applied {
		resp["config_sync"] = "applied_remote"
		return "applied_remote", true
	}
	reason := "该远程节点的 SSH 凭据已不在当前进程内存中；请在下方提供一次性 SSH 凭据立即应用，或登录远端手动应用配置。建议升级远端 ownlined agent 以支持零 SSH 自动拉取。"
	if perr := s.recordRemotePending(updated.Host, remoteApplyModeForISP(updated.ISP), reason); perr != nil {
		s.events.Log(core.EventLevelError, core.EventSrcControl, "remote_pending_persist_failed", updated.Host, perr.Error())
		writeCodeErr(w, http.StatusInternalServerError, "state_reconcile_required", "failed to persist remote pending state: "+perr.Error())
		return "", false
	}
	resp["config_sync"] = "remote_manual_required"
	resp["config_sync_reason"] = reason
	resp["upgrade_agent_hint"] = "升级远端 ownlined agent 至支持 config_pull_v1 的版本后可免 SSH 自动生效"
	return "remote_manual_required", true
}

func (s *Server) handlePostEditNode(w http.ResponseWriter, r *http.Request, body map[string]any, tx *core.NodeManager) {
	name := stringField(body, "name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, "missing node name")
		return
	}
	prevNodes, readErr := tx.List()
	if readErr != nil {
		writeErr(w, 500, "cannot read nodes")
		return
	}
	retryApply, _ := body["retry_apply"].(bool)
	var (
		updated core.Node
		mut     editMutationResult
		errCode int
	)
	_, err := tx.Update(func(cur []core.Node) ([]core.Node, error) {
		var next []core.Node
		var e error
		next, updated, mut, errCode, e = applyEditNodeSlice(r.Context(), cur, name, body)
		return next, e
	})
	if err != nil {
		if errCode == 0 {
			errCode = http.StatusBadRequest
		}
		writeErr(w, errCode, err.Error())
		return
	}
	runtimeAffected := mut.runtimeAffected
	// Build a request-private one-time SSH credential (never written to s.remoteSSH,
	// never persisted, and never skips host-key fingerprint verification).
	oneTimeCred := parseOneTimeSSHCred(body, updated)
	if !runtimeAffected && (retryApply || (oneTimeCred != nil && !updated.Local && updated.Source != "external")) {
		runtimeAffected = true
	}
	if !runtimeAffected && mut.ispProvided && !updated.Local && updated.Source != "external" {
		if st, serr := s.loadRemoteApplyState(); serr == nil {
			if rec, ok := st[remoteHostKey(updated.Host)]; ok && rec.PendingApply {
				if _, hasCred := s.resolveRemoteCred(updated.Host, oneTimeCred); hasCred {
					runtimeAffected = true
				}
			}
		}
	}
	resp := map[string]any{"ok": true, "node": toPublicNodeView(updated)}
	syncState := "unchanged"
	if runtimeAffected {
		var ok bool
		syncState, ok = s.syncEditedNodeRuntime(w, r, tx, prevNodes, updated, oneTimeCred, resp)
		if !ok {
			return
		}
	} else {
		resp["config_sync"] = syncState
	}
	s.clearDiagCooldown(updated.Host)
	s.invalidateSubCache()
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "node_edited", updated.Host, fmt.Sprintf("name=%s enabled=%t isp=%t config_sync=%s", updated.Name, updated.Enabled, updated.ISP != nil, syncState))
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rawPath := strings.TrimRight(r.URL.Path, "/")
	norm := NormalizeAPIPath(r.URL.Path)

	// Only these isolated endpoints are reachable through Caddy's public
	// subscription route. Administrative device operations stay behind /api.
	if strings.HasPrefix(rawPath, "/s/device/") {
		s.handleDeviceBrowser(w, r, rawPath)
		return
	}

	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		switch norm {
		case "/ping":
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.WriteHeader(http.StatusNoContent)
			return
		case "/password/state":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "required": s.initialPasswordRequired()})
			return
		case "/password-gate":
			w.Header().Set("Cache-Control", "no-store")
			if s.initialPasswordRequired() {
				w.Header().Set("Location", "/change-password")
				w.WriteHeader(http.StatusSeeOther)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		case "/user":
			s.handleGetUser(w, r)
			return
		}
		if rawPath == "/join/agent/binary" {
			s.handleGetAgentBinary(w, r)
			return
		}
		if strings.HasPrefix(rawPath, "/join/") {
			s.handleGetJoinScript(w, r)
			return
		}
		if strings.HasPrefix(rawPath, "/s/") || rawPath == "/sub" {
			s.handleGetSubscription(w, r)
			return
		}

		if s.initialPasswordRequired() {
			writeErr(w, http.StatusForbidden, "initial password change required")
			return
		}

		switch norm {
		case "/devices", "/devices/status":
			s.handleGetDevices(w, r, norm == "/devices/status")
			return
		case "/status.json", "/servers.json", "/usage.json", "/quota.json", "/traffic_stats.json":
			s.handleGetSnapshotJSON(w, norm[1:])
			return
		case "/bootstrap":
			s.handleGetBootstrap(w, r)
			return
		case "/nodes", "":
			s.handleGetNodesEnriched(w)
			return
		case "/settings":
			s.handleGetSettings(w, r)
			return
		case "/relay/status":
			s.handleGetRelayStatus(w)
			return
		case "/quota/guard":
			s.handleGetQuotaGuard(w)
			return
		case "/system/version":
			s.handleGetSystemVersion(w)
			return
		case "/system/dependencies":
			s.handleGetSystemDependencies(w)
			return
		case "/system/upgrade-status":
			s.handleGetUpgradeStatus(w, r)
			return
		case "/system/check_update":
			s.handleGetCheckUpdate(w, r)
			return
		case "/probe/vantage":
			s.handleGetProbeVantage(w)
			return
		case "/ux/summary":
			s.handleGetUXSummary(w)
			return
		case "/feedback":
			s.handleGetFeedback(w)
			return
		case "/feedback/summary", "/feedback/analysis":
			s.handleGetFeedbackAnalysis(w)
			return
		case "/backup":
			s.handleGetBackupWithLinks(w)
			return
		case "/qr":
			s.handleGetQR(w, r)
			return
		case "/traffic/stats":
			s.handleGetTrafficStats(w)
			return
		case "/billing":
			s.handleGetBilling(w)
			return
		case "/logs":
			s.handleGetLogs(w, r)
			return
		case "/syslogs":
			s.handleGetSyslogs(w, r)
			return
		case "/reconcile/status":
			s.handleGetReconcileStatus(w, r)
			return
		case "/job":
			s.handleGetJob(w, r, false)
			return
		case "/node/job":
			s.handleGetJob(w, r, true)
			return
		case "/errors":
			cat, err := contracts.LoadErrors()
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "catalog": cat})
			return
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Connection", "keep-alive")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("event: ready\ndata: {\"ok\":true}\n\n"))
			flusher, hasFlusher := w.(http.Flusher)
			if hasFlusher {
				flusher.Flush()
			}
			if r.URL.Query().Get("once") == "1" {
				return
			}
			ticker := time.NewTicker(25 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-r.Context().Done():
					return
				case <-ticker.C:
					if _, err := w.Write([]byte(": keepalive\n\n")); err != nil {
						return
					}
					if hasFlusher {
						flusher.Flush()
					}
				}
			}
		default:
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
	}

	if r.Method == http.MethodPost {
		// Machine-to-machine agent heartbeat authenticates with per-host Bearer token
		// under Caddy's public /join/* route and must stay reachable even before UI login.
		if rawPath == "/join/agent/heartbeat" {
			s.handlePostAgentHeartbeat(w, r)
			return
		}
		if !validateOrigin(r) {
			writeErr(w, http.StatusForbidden, "cross-site request rejected")
			return
		}
		if s.initialPasswordRequired() && norm != "/password/change" && norm != "/credentials/change" && norm != "/node/join" && norm != "/join/register" {
			writeErr(w, http.StatusForbidden, "initial password change required")
			return
		}
		body, ok := parseJSONObject(w, r)
		if !ok {
			return
		}
		switch norm {
		case "/devices/pair":
			s.handlePostPair(w, body)
			return
		case "/devices/code":
			s.handlePostDeviceCode(w, r, body)
			return
		case "/devices/revoke":
			s.handlePostDeviceRevoke(w, body)
			return
		case "/password/change", "/credentials/change":
			s.handlePostPasswordChange(w, r, body)
			return
		case "/domain/change":
			s.handlePostDomainChange(w, r, body)
			return
		case "/rotate":
			s.handlePostRotate(w, r, body)
			return
		case "/quota/settings":
			s.handlePostQuotaSettings(w, body)
			return
		case "/quota/reconcile":
			s.handlePostQuotaReconcile(w, body)
			return
		case "/billing/rule":
			s.handlePostBillingRule(w, body)
			return
		case "/billing/calibrate":
			s.handlePostBillingCalibrate(w, body)
			return
		case "/billing/topup":
			s.handlePostBillingTopup(w, body)
			return
		case "/billing/resume":
			s.handlePostBillingResume(w, body)
			return
		case "/node/attach-agent":
			s.handlePostNodeAttachAgent(w, r, body)
			return
		case "/reconcile/apply":
			s.withNodeWriteCtx(w, r, func(*core.NodeManager) { s.handlePostReconcileApply(w, r, body) })
			return
		case "/restore":
			s.withNodeWriteCtx(w, r, func(tx *core.NodeManager) { s.handlePostRestore(w, r, body, tx) })
			return
		case "/render":
			s.invalidateSubCache()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		case "/verify":
			s.handlePostVerify(w, body)
			return
		case "/repair":
			s.handlePostRepair(w, r, body)
			return
		case "/ping":
			s.handlePostPing(w)
			return
		case "/probe/vantage":
			s.handlePostProbeVantage(w, body)
			return
		case "/node/check":
			s.handlePostNodeCheck(w, r, body)
			return
		case "/node/diagnose":
			s.handlePostNodeDiagnose(w, r, body)
			return
		case "/tencent/instances":
			s.handlePostTencentInstances(w, r, body)
			return
		case "/node/join-token":
			s.handlePostJoinToken(w, r, body)
			return
		case "/node/join", "/join/register":
			s.handlePostNodeJoin(w, r, body)
			return
		case "/relay/switch":
			name := stringField(body, "name")
			target := stringField(body, "target")
			s.mutateAndSyncSingBox(w, r, name, "", func(tx *core.NodeManager) (map[string]any, error) {
				return tx.SwitchRelay(name, target)
			})
			return
		case "/relay/bind":
			name := stringField(body, "name")
			target := stringField(body, "target")
			fallback := stringField(body, "fallback")
			s.mutateAndSyncSingBox(w, r, name, "", func(tx *core.NodeManager) (map[string]any, error) {
				return tx.BindRelay(name, target, fallback)
			})
			return
		case "/relay/unbind":
			name := stringField(body, "name")
			s.mutateAndSyncSingBox(w, r, name, "", func(tx *core.NodeManager) (map[string]any, error) {
				return tx.UnbindRelay(name)
			})
			return
		case "/relay/auto-pair", "/api/relay/auto-pair":
			name := stringField(body, "name")
			s.mutateAndSyncSingBox(w, r, name, "", func(tx *core.NodeManager) (map[string]any, error) {
				return tx.AutoPairRelayFor(name)
			})
			return
		case "/hy2/toggle":
			name := stringField(body, "name")
			host := stringField(body, "host")
			enabled, _ := body["enabled"].(bool)
			s.mutateAndSyncSingBox(w, r, name, host, func(tx *core.NodeManager) (map[string]any, error) {
				return tx.ToggleHY2(name, host, enabled)
			})
			return
		case "/warp/toggle", "/node/warp/toggle":
			name := stringField(body, "name")
			enabled, _ := body["enabled"].(bool)
			s.mutateAndSyncSingBox(w, r, name, "", func(tx *core.NodeManager) (map[string]any, error) {
				n, found, err := tx.Get(name)
				if err != nil {
					return nil, err
				}
				if !found {
					return nil, core.ErrNodeNotFound
				}
				if !n.Local {
					return nil, errors.New("远端 WARP 需要在目标主机配置并验证")
				}
				if enabled {
					if n.Landing != nil || n.ISP != nil || !n.Enabled {
						return nil, errors.New("请先启用节点并解绑其他出口")
					}
					port, err := n.WARPPort()
					if err != nil {
						return nil, err
					}
					if err := verifyWARPFn(r.Context(), port); err != nil {
						return nil, err
					}
				}
				return tx.ToggleWARP(name, enabled)
			})
			return
		case "/resetpw":
			dryRun, _ := body["dry_run"].(bool)
			confirm, _ := body["confirm"].(bool)
			if !dryRun && !confirm {
				writeCodeErr(w, http.StatusConflict, "CONFIRMATION_REQUIRED", "reset password requires explicit confirm=true")
				return
			}
			if dryRun {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dry_run": true, "would": "reset cloud instance password and reboot"})
				return
			}
			s.handlePostCloudResetPassword(w, r, body)
			return
		case "/removenode", "/delnode":
			if confirmed, _ := body["cleanup_confirmed"].(bool); !confirmed {
				writeCodeErr(w, http.StatusConflict, "CONFIRMATION_REQUIRED", "removing a node requires cleanup_confirmed=true")
				return
			}
			s.withNodeWriteCtx(w, r, func(tx *core.NodeManager) { s.handlePostRemoveNode(w, r, body, tx) })
			return
		case "/addnode":
			s.handlePostAddNode(w, r, body)
			return
		case "/editnode":
			s.withNodeWriteCtx(w, r, func(tx *core.NodeManager) { s.handlePostEditNode(w, r, body, tx) })
			return
		case "/feedback":
			s.handlePostFeedback(w, body)
			return
		case "/ux/episode":
			s.handlePostUXEpisode(w, body)
			return
		case "/system/upgrade":
			s.handlePostSystemUpgrade(w, r, body)
			return
		case "/system/upgrade-kernel":
			s.handlePostSystemUpgradeKernel(w, r, body)
			return
		default:
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
	}

	writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
}
