package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var (
	basicAuthUserRe = regexp.MustCompile(`basic_auth\s*\{[^}]*?([A-Za-z0-9_.-]{1,64})\s+\$2[aby]?\$`)
	upgradeJobIDRe  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	allowedSyslog   = map[string]bool{"sing-box": true, "caddy": true, "admin": true}
)

func (s *Server) resolveRequestUsername(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Basic ") {
		if dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(auth[6:])); err == nil {
			if idx := strings.IndexByte(string(dec), ':'); idx > 0 {
				return string(dec[:idx])
			}
		}
	}
	caddyPath := s.caddyfilePath()
	caddyMeta := store.StatMeta(caddyPath)
	s.subCacheMu.RLock()
	cached := s.caddyUserCache
	s.subCacheMu.RUnlock()
	if cached.user != "" && cached.caddyMeta == caddyMeta {
		return cached.user
	}
	user := "admin"
	if caddyMeta.Exists {
		if raw, err := os.ReadFile(caddyPath); err == nil {
			if m := basicAuthUserRe.FindSubmatch(raw); len(m) == 2 {
				user = string(m[1])
			}
		}
	}
	s.subCacheMu.Lock()
	s.caddyUserCache = caddyUserCacheEntry{caddyMeta: caddyMeta, user: user}
	s.subCacheMu.Unlock()
	return user
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": s.resolveRequestUsername(r)})
}

func (s *Server) handleGetSnapshotJSON(w http.ResponseWriter, filename string) {
	if filename == "usage.json" && s.fleetState.HasFleetStateFile() {
		doc, err := s.fleetState.LoadAll()
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "snapshot unavailable")
			return
		}
		if len(doc.CloudUsage) == 0 {
			writeErr(w, http.StatusNotFound, "status snapshot not generated yet")
			return
		}
		raw, err := json.Marshal(doc.CloudUsage)
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "snapshot invalid")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		setSecurityHeaders(w)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}
	snapPath := filepath.Join(s.dataDir, filename)
	if _, err := os.Stat(snapPath); os.IsNotExist(err) {
		writeErr(w, http.StatusNotFound, "status snapshot not generated yet")
		return
	}
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "snapshot unavailable")
		return
	}
	var check any
	if err := json.Unmarshal(raw, &check); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "snapshot invalid")
		return
	}
	if filename == "status.json" {
		if m, ok := check.(map[string]any); ok {
			if _, hasInternal := m["_cleared"]; hasInternal {
				delete(m, "_cleared")
				if scrubbed, merr := json.Marshal(m); merr == nil {
					raw = scrubbed
				}
			}
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	setSecurityHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

type requestSnapshot struct {
	now            time.Time
	nodes          []core.Node
	nodesErr       error
	usage          map[string]any
	usageErr       error
	status         map[string]any
	statusErr      error
	ipHealth       map[string]any
	qState         map[string]any
	qStateErr      error
	settings       map[string]any
	threshold      int
	billingDoc     core.BillingDoc
	billingErr     error
	telDoc         core.TelemetryDoc
	telErr         error
	trafficHistory core.TrafficHistoryDoc
	agentTokensDoc core.AgentTokenDoc
	remoteApply    map[string]remoteApplyRecord
	remoteApplyErr error
	hostPaused     bool
	fleetReady     bool
	fleet          core.FleetMeterSnapshot
}

func (snap *requestSnapshot) fleetMeter() core.FleetMeterSnapshot {
	if snap.fleetReady {
		return snap.fleet
	}
	now := snap.now
	if now.IsZero() {
		now = time.Now().UTC()
		snap.now = now
	}
	snap.fleet = core.BuildFleetMeterSnapshot(core.FleetMeterInput{
		Now:            now,
		Nodes:          snap.nodes,
		BillingDoc:     snap.billingDoc,
		TelDoc:         snap.telDoc,
		Usage:          snap.usage,
		Status:         snap.status,
		QuotaState:     snap.qState,
		AgentTokensDoc: snap.agentTokensDoc,
		Threshold:      snap.threshold,
		HostPaused:     snap.hostPaused,
	})
	snap.fleetReady = true
	return snap.fleet
}

func quotaStateToMap(qs core.FleetQuotaState) map[string]any {
	stopped := make([]any, 0, len(qs.Stopped))
	for _, ip := range qs.Stopped {
		stopped = append(stopped, ip)
	}
	out := map[string]any{
		"stopped_ips": stopped,
	}
	if qs.Pending != "" {
		out["pending"] = qs.Pending
	}
	if len(qs.Reasons) > 0 {
		reasons := make(map[string]any, len(qs.Reasons))
		for k, v := range qs.Reasons {
			reasons[k] = v
		}
		out["reasons"] = reasons
	}
	return out
}

func splitFleetStateDoc(doc core.FleetStateDoc) (core.BillingDoc, core.TelemetryDoc, map[string]any, map[string]any) {
	billingDoc := core.BillingDoc{Version: 1, Hosts: make(map[string]core.HostBillingRule, len(doc.Hosts))}
	telDoc := core.TelemetryDoc{Version: 1, Hosts: make(map[string]core.HostTelemetry, len(doc.Hosts))}
	for k, entry := range doc.Hosts {
		if entry.Billing != nil {
			billingDoc.Hosts[k] = *entry.Billing
		}
		if entry.Telemetry != nil {
			telDoc.Hosts[k] = *entry.Telemetry
		}
	}
	usage := doc.CloudUsage
	if usage == nil {
		usage = map[string]any{}
	}
	return billingDoc, telDoc, quotaStateToMap(doc.QuotaState), usage
}

func (s *Server) loadRequestSnapshot(now time.Time) requestSnapshot {
	nodes, nodesErr := s.nodes.List()
	fleetDoc, fleetErr := s.fleetState.LoadAll()
	billingDoc, telDoc, qState, usage := splitFleetStateDoc(fleetDoc)
	status, statusErr := store.LoadJSON(s.statusPath, map[string]any{})
	ipHealth, _ := store.LoadJSON(s.ipHealthPath, map[string]any{})
	settings, _ := s.settings.LoadSettings()
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	remoteApply, remoteApplyErr := s.loadRemoteApplyState()
	return requestSnapshot{
		now:            now,
		nodes:          nodes,
		nodesErr:       nodesErr,
		usage:          usage,
		usageErr:       fleetErr,
		status:         status,
		statusErr:      statusErr,
		ipHealth:       ipHealth,
		qState:         qState,
		qStateErr:      fleetErr,
		settings:       settings,
		threshold:      s.quotaThreshold(),
		billingDoc:     billingDoc,
		billingErr:     fleetErr,
		telDoc:         telDoc,
		telErr:         fleetErr,
		trafficHistory: fleetDoc.TrafficHistory,
		agentTokensDoc: agentTokensDoc,
		remoteApply:    remoteApply,
		remoteApplyErr: remoteApplyErr,
		hostPaused:     guard.IsQuotaPaused(),
	}
}

type nodeAdvice struct {
	Level   string `json:"level"`
	Actions []any  `json:"actions"`
}

type nodeLifecycle struct {
	State          string `json:"state"`
	InSubscription bool   `json:"in_subscription"`
	ExpireAt       string `json:"expire_at,omitempty"`
}

type nodeCapability struct {
	Managed      bool   `json:"managed"`
	Local        bool   `json:"local"`
	Controllable bool   `json:"controllable"`
	Mode         string `json:"mode,omitempty"`
}

type publicISPView struct {
	Type       string `json:"type,omitempty"`
	Server     string `json:"server,omitempty"`
	ServerPort int    `json:"server_port,omitempty"`
	UDP        bool   `json:"udp,omitempty"`
	AIOnly     bool   `json:"ai_only,omitempty"`
}

type publicLandingView struct {
	Name    string `json:"name,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	Country string `json:"country,omitempty"`
}

// publicNodeView is a strict allowlist projection for browser APIs.
// It excludes all secrets, protocol credentials (UUID, PublicKey, PrivateKey,
// ShortID, Password, ObfsPassword, ControlSecret), ISP usernames/passwords,
// landing credentials, and unknown legacy Node.Extra fields.
type publicNodeView struct {
	Name                string             `json:"name"`
	DisplayName         string             `json:"display_name,omitempty"`
	Host                string             `json:"host"`
	IP                  string             `json:"ip,omitempty"`
	ExitIP              string             `json:"exit_ip,omitempty"`
	Port                int                `json:"port"`
	Role                string             `json:"role"`
	Type                string             `json:"type,omitempty"`
	ExitCountry         string             `json:"exit_country,omitempty"`
	Country             string             `json:"country,omitempty"`
	RegionType          string             `json:"region_type,omitempty"`
	Health              string             `json:"health,omitempty"`
	HealthDetail        string             `json:"health_detail,omitempty"`
	Status              string             `json:"status,omitempty"`
	Enabled             bool               `json:"enabled"`
	CleanupPending      bool               `json:"cleanup_pending,omitempty"`
	GroupID             string             `json:"group_id,omitempty"`
	Local               bool               `json:"local,omitempty"`
	OS                  string             `json:"os,omitempty"`
	SSHUser             string             `json:"ssh_user,omitempty"`
	SSHPort             int                `json:"ssh_port,omitempty"`
	HY2Enabled          bool               `json:"hy2_enabled,omitempty"`
	WARPEnabled         bool               `json:"warp_enabled,omitempty"`
	ISP                 *publicISPView     `json:"isp,omitempty"`
	Landing             *publicLandingView `json:"landing,omitempty"`
	QuotaControlManaged bool               `json:"quota_control_managed,omitempty"`
	Source              string             `json:"source,omitempty"`
	JoinedAt            int64              `json:"joined_at,omitempty"`
	ResetDay            any                `json:"reset_day,omitempty"`
	ExpireAt            string             `json:"expire_at,omitempty"`
}

func toPublicNodeView(n core.Node) publicNodeView {
	v := publicNodeView{
		Name:                n.Name,
		DisplayName:         n.DisplayName,
		Host:                n.Host,
		IP:                  n.IP,
		ExitIP:              n.ExitIP,
		Port:                n.Port,
		Role:                n.Role,
		Type:                n.Type,
		ExitCountry:         n.ExitCountry,
		Country:             n.Country,
		RegionType:          n.RegionType,
		Health:              n.Health,
		HealthDetail:        n.HealthDetail,
		Status:              n.Status,
		Enabled:             n.Enabled,
		CleanupPending:      n.CleanupPending,
		GroupID:             n.GroupID,
		Local:               n.Local,
		OS:                  n.OS,
		SSHUser:             n.SSHUser,
		SSHPort:             n.SSHPort,
		HY2Enabled:          n.HY2Enabled,
		WARPEnabled:         n.WARPEnabled,
		QuotaControlManaged: n.QuotaControlManaged,
		Source:              n.Source,
		JoinedAt:            n.JoinedAt,
		ResetDay:            n.ResetDay,
		ExpireAt:            n.ExpireAt,
	}
	if n.ISP != nil {
		v.ISP = &publicISPView{
			Type:       n.ISP.Type,
			Server:     n.ISP.Server,
			ServerPort: n.ISP.ServerPort,
			UDP:        n.ISP.UDP,
			AIOnly:     n.ISP.AIOnly,
		}
	}
	if n.Landing != nil {
		v.Landing = &publicLandingView{
			Name:    n.Landing.Name,
			Host:    n.Landing.Host,
			Port:    n.Landing.Port,
			Country: n.Landing.Country,
		}
	}
	return v
}

type enrichedNode struct {
	node        core.Node
	ipHealth    map[string]any
	resetDay    any
	advice      nodeAdvice
	lifecycle   nodeLifecycle
	capability  nodeCapability
	remoteApply *remoteApplyRecord
}

// MarshalJSON emits the strict allowlist publicNodeView fields together with
// the derived enrichment fields without an intermediate map[string]any unmarshal.
func (e enrichedNode) MarshalJSON() ([]byte, error) {
	v := toPublicNodeView(e.node)
	if e.resetDay != nil {
		v.ResetDay = e.resetDay
	}
	base, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(base) < 2 || base[len(base)-1] != '}' {
		return base, nil
	}
	var buf bytes.Buffer
	buf.Grow(len(base) + 256)
	buf.Write(base[:len(base)-1])
	appendField := func(key string, val any) error {
		encoded, merr := json.Marshal(val)
		if merr != nil {
			return merr
		}
		if buf.Len() > 1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('"')
		buf.WriteString(key)
		buf.WriteString(`":`)
		buf.Write(encoded)
		return nil
	}
	if e.ipHealth != nil {
		if err := appendField("iphealth", e.ipHealth); err != nil {
			return nil, err
		}
	}
	if err := appendField("advice", e.advice); err != nil {
		return nil, err
	}
	if err := appendField("lifecycle", e.lifecycle); err != nil {
		return nil, err
	}
	if err := appendField("capability", e.capability); err != nil {
		return nil, err
	}
	if e.remoteApply != nil {
		if err := appendField("remote_apply", e.remoteApply); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func (s *Server) buildNodesEnrichedFrom(snap requestSnapshot) ([]enrichedNode, error) {
	if snap.nodesErr != nil {
		return nil, snap.nodesErr
	}
	nodes := snap.nodes
	statusMap := snap.status
	usageMap := snap.usage
	ipHealthMap := snap.ipHealth

	visible := map[string]bool{}
	eligible, err := s.subscriptionNodesFrom(&snap)
	if err != nil {
		return nil, err
	}
	for _, n := range eligible {
		visible[n.Name] = true
	}
	out := make([]enrichedNode, 0, len(nodes))
	for _, n := range nodes {
		var ipInfo map[string]any
		if info, ok := ipHealthMap[n.ExitIP].(map[string]any); ok && n.ExitIP != "" {
			ipInfo = info
		} else if info, ok := ipHealthMap[n.Host].(map[string]any); ok {
			ipInfo = info
		}
		resetDay := n.ResetDay
		if resetDay == nil {
			if u, ok := usageMap[n.Host].(map[string]any); ok && u["reset_day"] != nil {
				resetDay = u["reset_day"]
			}
		}
		st, _ := statusMap[n.Name].(map[string]any)
		stOK := true
		if st != nil {
			if v, exists := st["ok"].(bool); exists {
				stOK = v
			}
		}
		level := "ok"
		if !stOK || (n.Health != "" && n.Health != "ok" && n.Health != "unknown") {
			level = "warn"
		}
		lcState := "active"
		if n.CleanupPending {
			lcState = "cleanup_pending"
		} else if !n.Enabled {
			lcState = "disabled"
		}
		isReverseJoin := n.Source == "reverse_join"
		isWindowsFrozen := strings.EqualFold(n.OS, "windows") || n.SSHUser == "Administrator"
		controllable := n.Source != "external" && !isReverseJoin && !isWindowsFrozen && !n.CleanupPending
		capMode := ""
		if isReverseJoin {
			capMode = "reverse_join"
		} else if isWindowsFrozen {
			capMode = "windows_frozen"
		}
		var raPtr *remoteApplyRecord
		if !n.Local && n.Source != "external" && snap.remoteApply != nil {
			if rec, ok := snap.remoteApply[remoteHostKey(n.Host)]; ok {
				recCopy := rec
				raPtr = &recCopy
			}
		}
		out = append(out, enrichedNode{
			node:     n,
			ipHealth: ipInfo,
			resetDay: resetDay,
			advice:   nodeAdvice{Level: level, Actions: []any{}},
			lifecycle: nodeLifecycle{
				State:          lcState,
				InSubscription: visible[n.Name],
				ExpireAt:       n.ExpireAt,
			},
			capability: nodeCapability{
				Managed:      n.Source != "external",
				Local:        n.Local,
				Controllable: controllable,
				Mode:         capMode,
			},
			remoteApply: raPtr,
		})
	}
	return out, nil
}

func (s *Server) buildNodesEnriched() ([]enrichedNode, error) {
	return s.buildNodesEnrichedFrom(s.loadRequestSnapshot(time.Now().UTC()))
}

func (s *Server) handleGetNodesEnriched(w http.ResponseWriter) {
	out, err := s.buildNodesEnriched()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) bootstrapKey(r *http.Request, user string) bootstrapCacheKey {
	return bootstrapCacheKey{
		host:               strings.TrimSpace(r.Host),
		user:               user,
		minuteBucket:       time.Now().Unix() / 60,
		nodesEpoch:         store.PathEpoch(s.nodesPath),
		settingsEpoch:      store.PathEpoch(s.settingsPath),
		quotaSettingsEpoch: store.PathEpoch(s.quotaSettingsPath),
		fleetStateEpoch:    store.PathEpoch(s.fleetState.Path()),
		agentTokensEpoch:   store.PathEpoch(s.agentTokens.Path()),
		remoteApplyEpoch:   store.PathEpoch(s.remoteApplyStatePath()),
		statusEpoch:        store.PathEpoch(s.statusPath),
		dataDirMeta:        store.StatMeta(s.dataDir),
		nodesMeta:          store.StatMeta(s.nodesPath),
		settingsMeta:       store.StatMeta(s.settingsPath),
		quotaSettingsMeta:  store.StatMeta(s.quotaSettingsPath),
		quotaPausedMeta:    store.StatMeta(guard.QuotaPausedPath),
		fleetStateMeta:     store.StatMeta(s.fleetState.Path()),
		agentTokensMeta:    store.StatMeta(s.agentTokens.Path()),
		remoteApplyMeta:    store.StatMeta(s.remoteApplyStatePath()),
		statusMeta:         store.StatMeta(s.statusPath),
	}
}

func (s *Server) handleGetBootstrap(w http.ResponseWriter, r *http.Request) {
	user := s.resolveRequestUsername(r)
	key := s.bootstrapKey(r, user)
	s.bootstrapCacheMu.RLock()
	cached, hit := s.bootstrapCache[key]
	s.bootstrapCacheMu.RUnlock()
	if hit {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		setSecurityHeaders(w)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}
	snap := s.loadRequestSnapshot(time.Now().UTC())
	if snap.telErr == nil && s.replayPendingBillingSettlements(&snap) {
		if fleetDoc, ferr := s.fleetState.LoadAll(); ferr == nil {
			snap.billingDoc, snap.telDoc, snap.qState, snap.usage = splitFleetStateDoc(fleetDoc)
			snap.trafficHistory = fleetDoc.TrafficHistory
			snap.billingErr, snap.telErr, snap.qStateErr, snap.usageErr = nil, nil, nil, nil
		}
		snap.fleetReady = false
	}
	// Build the canonical fleet metering snapshot once per request so bootstrap,
	// billing, quota guard, and traffic stats share identical derived state.
	_ = snap.fleetMeter()
	nodes, err := s.buildNodesEnrichedFrom(snap)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	statusMap := snap.status
	if snap.statusErr != nil || statusMap == nil {
		statusMap = map[string]any{"_unavailable": true}
	} else if _, hasInternal := statusMap["_cleared"]; hasInternal {
		cleaned := make(map[string]any, len(statusMap))
		for k, v := range statusMap {
			if k == "_cleared" {
				continue
			}
			cleaned[k] = v
		}
		statusMap = cleaned
	}
	billingPayload, billingErr := s.buildBillingPayloadFrom(snap)
	if billingErr != nil || billingPayload == nil {
		billingPayload = map[string]any{
			"ok":      false,
			"partial": true,
			"fleet_total": map[string]any{
				"host_count":                 0,
				"online_agents":              0,
				"this_cycle_rx_gb":           0,
				"this_cycle_tx_gb":           0,
				"this_cycle_billed_gb":       0,
				"by_role_billed_gb":          map[string]float64{},
				"mixed_relay_and_exit":       false,
				"estimated_cost_by_currency": map[string]float64{},
			},
			"hosts": map[string]any{},
		}
	}
	payload := map[string]any{
		"ok":                true,
		"user":              map[string]any{"ok": true, "username": user},
		"password_required": s.initialPasswordRequired(),
		"settings":          s.buildSettingsPayloadFrom(r, snap.settings, snap.threshold),
		"nodes":             nodes,
		"quota":             s.buildQuotaGuardPayloadFrom(snap),
		"billing":           billingPayload,
		"status":            statusMap,
		"traffic":           s.computeTrafficStatsFrom(snap),
		"remote_apply":      s.loadRemoteApplyStateIgnoreErr(),
	}
	body, merr := json.Marshal(payload)
	if merr != nil {
		writeErr(w, http.StatusInternalServerError, "serialization error")
		return
	}
	s.bootstrapCacheMu.Lock()
	if len(s.bootstrapCache) >= 32 {
		clear(s.bootstrapCache)
	}
	s.bootstrapCache[key] = body
	s.bootstrapCacheMu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	setSecurityHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) computeTrafficStatsFrom(snap requestSnapshot) map[string]any {
	stats := core.TrafficStatsWithHistory(s.dataDir, snap.fleetMeter(), snap.usage, snap.trafficHistory, snap.threshold, snap.now)
	if snap.usageErr != nil || snap.nodesErr != nil {
		stats["ok"] = false
		stats["partial"] = true
	}
	return stats
}

func (s *Server) computeTrafficStats() map[string]any {
	return s.computeTrafficStatsFrom(s.loadRequestSnapshot(time.Now().UTC()))
}

func (s *Server) handleGetTrafficStats(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, s.computeTrafficStats())
}

func parseLogFilterSet(raw string) map[string]bool {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" || s == "ALL" {
		return nil
	}
	set := make(map[string]bool)
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if p == "ALL" {
			return nil
		}
		set[p] = true
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// readTailMatchingLogs scans path backwards from EOF in 16KB chunks so tailing large logs
// is O(limit) rather than O(file_size), returning entries in chronological order.
func readTailMatchingLogs(path string, limit int, levelFilter, srcFilter string) ([]map[string]any, error) {
	if limit <= 0 {
		return []map[string]any{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	if size == 0 {
		return []map[string]any{}, nil
	}

	levels := parseLogFilterSet(levelFilter)
	srcs := parseLogFilterSet(srcFilter)
	const chunkSize = 16 * 1024
	pos := size
	var carry []byte
	matched := make([]map[string]any, 0, limit)

	parseLine := func(rawLine []byte) {
		ln := strings.TrimSpace(string(rawLine))
		if ln == "" {
			return
		}
		entry := map[string]any{"raw": ln, "level": "INFO", "src": "SYSTEM", "msg": ln}
		if strings.HasPrefix(ln, "{") {
			var parsed map[string]any
			if json.Unmarshal([]byte(ln), &parsed) == nil {
				entry = parsed
			}
		}
		lvl := strings.ToUpper(stringField(entry, "level"))
		src := strings.ToUpper(stringField(entry, "src"))
		if levels != nil && !levels[lvl] {
			return
		}
		if srcs != nil && !srcs[src] {
			return
		}
		matched = append(matched, entry)
	}

	for pos > 0 && len(matched) < limit {
		readLen := int64(chunkSize)
		if pos < readLen {
			readLen = pos
		}
		pos -= readLen
		buf := make([]byte, readLen)
		if _, err := f.ReadAt(buf, pos); err != nil && err != io.EOF {
			return nil, err
		}
		if len(carry) > 0 {
			buf = append(buf, carry...)
			carry = nil
		}
		for len(matched) < limit {
			idx := bytes.LastIndexByte(buf, '\n')
			if idx < 0 {
				carry = buf
				break
			}
			parseLine(buf[idx+1:])
			buf = buf[:idx]
		}
	}
	if len(matched) < limit && len(carry) > 0 {
		parseLine(carry)
	}
	// Reverse to chronological order.
	for i, j := 0, len(matched)-1; i < j; i, j = i+1, j-1 {
		matched[i], matched[j] = matched[j], matched[i]
	}
	return matched, nil
}

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 1000 {
			limit = n
		}
	}
	levelFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))
	srcFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("src")))
	if levelFilter == "" {
		levelFilter = "ALL"
	}
	if srcFilter == "" {
		srcFilter = "ALL"
	}
	activePath := filepath.Join(s.dataDir, "events.log")
	var (
		logs []map[string]any
		err  error
	)
	_ = store.WithFileLock(activePath, func(abs string) error {
		logs, err = readTailMatchingLogs(abs, limit, levelFilter, srcFilter)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if logs == nil {
			logs = []map[string]any{}
		}
		if len(logs) < limit {
			if older, oerr := readTailMatchingLogs(abs+".1", limit-len(logs), levelFilter, srcFilter); oerr == nil && len(older) > 0 {
				logs = append(older, logs...)
			}
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logs": []any{}})
		return
	}
	if logs == nil {
		logs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logs": logs})
}

func (s *Server) handleGetSyslogs(w http.ResponseWriter, r *http.Request) {
	svc := strings.TrimSpace(r.URL.Query().Get("service"))
	if svc == "" {
		svc = "sing-box"
	}
	if !allowedSyslog[svc] {
		writeErr(w, http.StatusBadRequest, "unsupported service")
		return
	}
	lines := 50
	if raw := r.URL.Query().Get("lines"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			lines = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	out, err := exec.CommandContext(ctx, "journalctl", "-u", svc, "-n", strconv.Itoa(lines), "--no-pager").CombinedOutput()
	cancel()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": svc, "lines": []string{}, "detail": strings.TrimSpace(string(out))})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"service": svc,
		"lines":   strings.Split(strings.TrimRight(string(out), "\n"), "\n"),
	})
}

func (s *Server) handleGetFeedbackAnalysis(w http.ResponseWriter) {
	fb := readBoundedJSONL(filepath.Join(s.dataDir, "feedback.jsonl"), 200)
	eps := readBoundedJSONL(filepath.Join(s.dataDir, "ux_episodes.jsonl"), 200)
	nodes, _ := s.nodes.List()
	byType := map[string]int{}
	for _, item := range fb {
		t := stringField(item, "type")
		if t == "" {
			t = "general"
		}
		byType[t]++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"feedback_count": len(fb),
		"episode_count":  len(eps),
		"node_count":     len(nodes),
		"by_type":        byType,
		"prescriptions":  []any{},
	})
}

func (s *Server) handleGetReconcileStatus(w http.ResponseWriter, r *http.Request) {
	targetName := strings.TrimSpace(r.URL.Query().Get("name"))
	nodes, _ := s.nodes.List()
	items := make([]map[string]any, 0, len(nodes))
	inSync, drifted, unmanaged := 0, 0, 0
	for _, n := range nodes {
		if targetName != "" && n.Name != targetName {
			continue
		}
		st := "in_sync"
		if n.Source == "external" {
			st = "unmanaged"
			unmanaged++
		} else if n.Health != "" && n.Health != "ok" && n.Health != "unknown" {
			st = "drifted"
			drifted++
		} else {
			inSync++
		}
		items = append(items, map[string]any{
			"name":   n.Name,
			"host":   n.Host,
			"role":   n.Role,
			"status": st,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"nodes": items,
		"summary": map[string]any{
			"total":     len(items),
			"in_sync":   inSync,
			"drifted":   drifted,
			"unmanaged": unmanaged,
		},
	})
}

func (s *Server) handleGetUpgradeStatus(w http.ResponseWriter, r *http.Request) {
	jid := strings.TrimSpace(r.URL.Query().Get("id"))
	if !upgradeJobIDRe.MatchString(jid) {
		writeErr(w, http.StatusNotFound, "upgrade job not found")
		return
	}
	p := filepath.Join(s.dataDir, ".upgrade-jobs", jid+".json")
	if _, err := os.Stat(p); err != nil {
		writeErr(w, http.StatusNotFound, "upgrade job not found")
		return
	}
	data, err := store.LoadJSON(p, map[string]any{})
	if err != nil {
		writeErr(w, http.StatusNotFound, "upgrade job unreadable")
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleGetCheckUpdate(w http.ResponseWriter, r *http.Request) {
	force := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("force")))
	isForce := force == "1" || force == "true" || force == "yes"

	for {
		s.updateCacheMu.Lock()
		if !isForce && s.updateCache != nil && time.Since(s.updateCacheAt) < 15*time.Minute {
			cached := s.updateCache
			s.updateCacheMu.Unlock()
			writeJSON(w, http.StatusOK, cached)
			return
		}
		if s.updateInFlight != nil {
			waitCh := s.updateInFlight
			s.updateCacheMu.Unlock()
			select {
			case <-waitCh:
				isForce = false
				continue
			case <-r.Context().Done():
				writeErr(w, http.StatusRequestTimeout, "request cancelled")
				return
			}
		}
		done := make(chan struct{})
		s.updateInFlight = done
		s.updateCacheMu.Unlock()
		defer func() {
			s.updateCacheMu.Lock()
			s.updateInFlight = nil
			s.updateCacheMu.Unlock()
			close(done)
		}()
		break
	}

	res := map[string]any{
		"ok":              true,
		"current_version": CurrentVersion,
		"latest_version":  CurrentVersion,
		"has_update":      false,
		"release_notes":   "",
	}
	client := &http.Client{Timeout: 6 * time.Second}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://api.github.com/repos/AdgaiWalker/VPN-OwnLine/releases/latest", nil)
	if err == nil {
		req.Header.Set("User-Agent", "OwnLine-Updater")
		req.Header.Set("Accept", "application/vnd.github+json")
		if resp, derr := client.Do(req); derr == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var rel struct {
					TagName string `json:"tag_name"`
					Body    string `json:"body"`
					HTMLURL string `json:"html_url"`
				}
				if json.NewDecoder(resp.Body).Decode(&rel) == nil && rel.TagName != "" {
					res["latest_version"] = rel.TagName
					res["has_update"] = rel.TagName != CurrentVersion
					res["release_notes"] = rel.Body
					res["release_url"] = rel.HTMLURL
				}
			}
		}
	}
	s.updateCacheMu.Lock()
	s.updateCache = res
	s.updateCacheAt = time.Now()
	s.updateCacheMu.Unlock()
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetBackupWithLinks(w http.ResponseWriter) {
	nodes, err := s.nodes.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	fleetDoc, fleetErr := s.fleetState.LoadAll()
	if fleetErr != nil {
		writeErr(w, http.StatusInternalServerError, fleetErr.Error())
		return
	}
	status, _ := store.LoadJSON(s.statusPath, map[string]any{})
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	billingDoc, telDoc, qState, usage := splitFleetStateDoc(fleetDoc)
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
	eligible, _ := s.subscriptionNodesFrom(&snap)
	links := make([]string, 0, len(eligible))
	for _, n := range eligible {
		if u := render.NodeURI(n); u != "" {
			links = append(links, u)
		}
	}
	payload := map[string]any{
		"ok":          true,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"node_count":  len(nodes),
		"nodes":       nodes,
		"sub_token":   s.getSubToken(),
		"links":       links,
		"fleet_state": core.FleetStateDoc{
			Version:        fleetDoc.Version,
			Hosts:          fleetDoc.Hosts,
			QuotaState:     fleetDoc.QuotaState,
			CloudUsage:     fleetDoc.CloudUsage,
			TrafficHistory: fleetDoc.TrafficHistory,
		},
	}
	w.Header().Set("Content-Disposition", `attachment; filename="ladder-nodes-backup.json"`)
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) readReleaseID() string {
	for _, dir := range []string{s.webDir(), "/opt/web"} {
		if dir == "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, ".release.json"))
		if err != nil {
			continue
		}
		var stamp map[string]any
		if json.Unmarshal(raw, &stamp) == nil {
			if rid, ok := stamp["release_id"].(string); ok && rid != "" {
				return rid
			}
		}
	}
	return ""
}

func (s *Server) webDir() string {
	if d := strings.TrimSpace(os.Getenv("OWNLINE_WEB_DIR")); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if _, err := os.Stat(filepath.Join(dir, ".release.json")); err == nil {
			return dir
		}
	}
	return "/opt/web"
}

func (s *Server) caddyfilePath() string {
	if p := strings.TrimSpace(os.Getenv("LADDER_CADDYFILE")); p != "" {
		return p
	}
	return "/etc/caddy/Caddyfile"
}

var _ = core.Node{}
