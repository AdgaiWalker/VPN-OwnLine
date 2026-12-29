package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const (
	pairLifetime     = 5 * time.Minute
	proofLifetime    = 90 * time.Second
	evidenceLifetime = 5 * time.Minute
	maxDevices       = 128
)

var (
	jobPattern       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)
	deviceIDPattern  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	errDeviceMissing = errors.New("device not available")
	errDeviceFull    = errors.New("device limit reached")
	errJobMismatch   = errors.New("pairing scope differs")
)

// Only hashes of grants and origin evidence are retained. The caller must
// present the original grant. An administrative status response never serializes
// this record. Changes to nodes and settings remain outside this store.
type deviceRecord struct {
	ID              string `json:"device_id"`
	Job             string `json:"job_id"`
	Route           string `json:"route_digest"`
	Created         int64  `json:"created_at"`
	Expires         int64  `json:"expires_at"`
	PairDigest      string `json:"pair_digest,omitempty"`
	BrowserDigest   string `json:"browser_digest,omitempty"`
	FeedDigest      string `json:"feed_digest,omitempty"`
	BaselineDigest  string `json:"baseline_digest,omitempty"`
	Paired          int64  `json:"paired_at,omitempty"`
	Fetched         int64  `json:"fetched_at,omitempty"`
	Imported        int64  `json:"import_confirmed_at,omitempty"`
	Authorized      int64  `json:"permission_confirmed_at,omitempty"`
	Acknowledged    int64  `json:"tunnel_confirmed_at,omitempty"`
	ChallengeDigest string `json:"challenge_digest,omitempty"`
	ChallengeExpiry int64  `json:"challenge_expiry,omitempty"`
	Verified        int64  `json:"verified_at,omitempty"`
	VerifiedRoute   string `json:"verified_route,omitempty"`
	Revoked         int64  `json:"revoked_at,omitempty"`
}

type deviceRecords map[string]deviceRecord

func (s *Server) devicePath() string { return filepath.Join(s.dataDir, "device_tokens.json") }

func deviceSecret(size int) string {
	b := make([]byte, size)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func deviceDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func matchesGrant(stored, grant string) bool {
	return len(grant) == 64 && subtle.ConstantTimeCompare([]byte(stored), []byte(deviceDigest(grant))) == 1
}

// Bind the subscription to this route and to the panel's current subscription
// generation. Rotating the legacy token invalidates device subscriptions too.
func deviceRoute(n core.Node, generation string) string {
	return deviceDigest(generation, n.Name, n.Host, n.Type)
}

type deviceRouteSet struct {
	byID      map[string]core.Node
	preferred string
}

func (s *Server) deviceRoutes() (deviceRouteSet, error) {
	generation := s.getSubToken()
	if generation == "" {
		return deviceRouteSet{}, errDeviceMissing
	}
	key := deviceRoutesCacheKey{
		generation:         generation,
		minuteBucket:       time.Now().Unix() / 60,
		nodesEpoch:         store.PathEpoch(s.nodesPath),
		quotaSettingsEpoch: store.PathEpoch(s.quotaSettingsPath),
		fleetStateEpoch:    store.PathEpoch(s.fleetState.Path()),
		agentTokensEpoch:   store.PathEpoch(s.agentTokens.Path()),
		statusEpoch:        store.PathEpoch(s.statusPath),
		nodesMeta:          store.StatMeta(s.nodesPath),
		quotaSettingsMeta:  store.StatMeta(s.quotaSettingsPath),
		quotaPausedMeta:    store.StatMeta(guard.QuotaPausedPath),
		fleetStateMeta:     store.StatMeta(s.fleetState.Path()),
		agentTokensMeta:    store.StatMeta(s.agentTokens.Path()),
		statusMeta:         store.StatMeta(s.statusPath),
	}
	s.subCacheMu.RLock()
	cached := s.deviceRoutesCache
	s.subCacheMu.RUnlock()
	if cached.valid && cached.key == key {
		return cached.routes, nil
	}

	var routes deviceRouteSet
	nodes, err := s.nodes.List()
	if err != nil {
		return routes, err
	}
	fleetDoc, err := s.fleetState.LoadAll()
	if err != nil {
		return routes, err
	}
	status, err := store.LoadJSON(s.statusPath, map[string]any{})
	if err != nil {
		return routes, err
	}
	agentTokensDoc, _ := s.agentTokens.LoadAll()
	billingDoc, telDoc, qState, usage := splitFleetStateDoc(fleetDoc)
	snap := requestSnapshot{
		now:            time.Now().UTC(),
		nodes:          nodes,
		usage:          usage,
		status:         status,
		qState:         qState,
		billingDoc:     billingDoc,
		telDoc:         telDoc,
		agentTokensDoc: agentTokensDoc,
		threshold:      s.quotaThreshold(),
		hostPaused:     guard.IsQuotaPaused(),
	}
	nodes, err = s.subscriptionNodesFrom(&snap)
	if err != nil {
		return routes, err
	}
	routes.byID = make(map[string]core.Node)
	for _, n := range nodes {
		if n.Role == "relay" || n.Landing != nil || render.NodeURI(n) == "" {
			continue
		}
		if (n.Type == "hysteria2" && n.Password == "") || (n.Type != "hysteria2" && n.UUID == "") {
			continue
		}
		id := deviceRoute(n, generation)
		routes.byID[id] = n
		if routes.preferred == "" || (n.Local && !routes.byID[routes.preferred].Local) {
			routes.preferred = id
		}
	}
	s.subCacheMu.Lock()
	s.deviceRoutesCache = deviceRoutesCacheEntry{
		valid:  true,
		key:    key,
		routes: routes,
	}
	s.subCacheMu.Unlock()
	return routes, nil
}

// A browser challenge is positive only if the authenticated browser changed
// source since pairing and now originates at the selected public egress.
// Configuration, device identity, and IP are never accepted from the request.
func deviceExit(n core.Node) string {
	if n.WARPEnabled || n.Landing != nil || (n.ISP != nil && n.ISP.AIOnly) {
		return ""
	}
	exit := n.ExitIP
	if exit == "" && n.ISP == nil {
		exit = n.Host
	}
	return publicAddress(exit)
}

func publicAddress(raw string) string {
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || ip.Zone() != "" {
		return ""
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return ""
	}
	return ip.String()
}

func (d deviceRecord) view(now int64, routes deviceRouteSet) map[string]any {
	n, available := routes.byID[d.Route]
	phase := "pairing_created"
	switch {
	case d.Revoked != 0:
		phase = "revoked"
	case d.Paired == 0 && now >= d.Expires:
		phase = "expired"
	case d.Paired == 0:
	case available && d.Verified > 0 && d.Verified <= now && now < d.Verified+int64(evidenceLifetime.Seconds()) && d.VerifiedRoute == deviceDigest(d.Route, deviceExit(n)):
		phase = "egress_verified"
	case d.ChallengeDigest != "" && now < d.ChallengeExpiry:
		phase = "challenge_pending"
	case d.Fetched > 0:
		phase = "subscription_fetched"
	default:
		phase = "paired"
	}
	view := map[string]any{
		"ok": true, "device_id": d.ID, "job_id": d.Job, "phase": phase,
		"created_at": d.Created, "expires_at": d.Expires, "subscription_fetched": d.Fetched != 0,
		"egress_verified": phase == "egress_verified", "route_available": available,
		"client_confirmed": d.Acknowledged != 0,
	}
	if d.Paired > 0 {
		view["paired_at"] = d.Paired
	}
	if d.Fetched > 0 {
		view["fetched_at"] = d.Fetched
	}
	if d.Imported > 0 {
		view["import_confirmed_at"] = d.Imported
	}
	if d.Authorized > 0 {
		view["permission_confirmed_at"] = d.Authorized
	}
	if d.Acknowledged > 0 {
		view["tunnel_confirmed_at"] = d.Acknowledged
		view["client_confirmed_at"] = d.Acknowledged
	}
	if phase == "egress_verified" {
		view["verified_at"] = d.Verified
		view["verified_until"] = d.Verified + int64(evidenceLifetime.Seconds())
		view["evidence"] = "paired_browser_exit_match"
	}
	return view
}

func deviceError(w http.ResponseWriter, status int, code, msg string) {
	writeCodeErr(w, status, code, msg)
}

func deviceStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errDeviceMissing):
		deviceError(w, 404, "DEVICE_UNAVAILABLE", "配对已失效，请在面板重新创建。")
	case errors.Is(err, errDeviceFull):
		deviceError(w, 409, "DEVICE_LIMIT", "设备数量已达上限，请先撤销未使用的订阅。")
	case errors.Is(err, errJobMismatch):
		deviceError(w, 409, "PAIRING_SCOPE_CHANGED", "原任务已绑定其他线路，请重新确认。")
	default:
		deviceError(w, 503, "DEVICE_STATE_UNAVAILABLE", "无法读取设备状态，请稍后再试。")
	}
}

func (s *Server) handleGetDevices(w http.ResponseWriter, r *http.Request, single bool) {
	all, err := store.LoadJSON(s.devicePath(), deviceRecords{})
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	routes, err := s.deviceRoutes()
	if err != nil && !errors.Is(err, errDeviceMissing) {
		deviceStoreError(w, err)
		return
	}
	now := time.Now().Unix()
	if single {
		d, ok := all[r.URL.Query().Get("id")]
		if !ok {
			deviceStoreError(w, errDeviceMissing)
			return
		}
		writeJSON(w, 200, d.view(now, routes))
		return
	}
	devices := make([]map[string]any, 0, len(all))
	for _, d := range all {
		if d.Revoked > 0 || (d.Paired == 0 && d.Expires <= now) {
			continue
		}
		v := d.view(now, routes)
		if n, ok := routes.byID[d.Route]; ok {
			v["node"] = n.Name
		}
		devices = append(devices, v)
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i]["created_at"].(int64) > devices[j]["created_at"].(int64) })
	writeJSON(w, 200, map[string]any{"ok": true, "devices": devices})
}

func (s *Server) handlePostPair(w http.ResponseWriter, body map[string]any) {
	if body["confirm"] != true {
		deviceError(w, 409, "CONFIRMATION_REQUIRED", "请先确认配对新设备。")
		return
	}
	job := stringField(body, "job_id")
	if job == "" {
		job = deviceSecret(16)
	}
	if !jobPattern.MatchString(job) {
		deviceError(w, 400, "INVALID_JOB_ID", "任务号无效。")
		return
	}
	routes, err := s.deviceRoutes()
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	route := routes.preferred
	name := stringField(body, "node")
	if name != "" {
		route = ""
		for k, n := range routes.byID {
			if n.Name == name {
				route = k
				break
			}
		}
	}
	if route == "" {
		deviceError(w, 409, "NO_ELIGIBLE_NODE", "没有可配对的可用出口，请检查节点和配额。")
		return
	}
	now := time.Now().Unix()
	d := deviceRecord{ID: deviceSecret(16), Job: job, Route: route, Created: now, Expires: now + int64(pairLifetime.Seconds())}
	_, err = store.UpdateJSON(s.devicePath(), deviceRecords{}, func(all deviceRecords) (deviceRecords, error) {
		for _, prev := range all {
			if prev.Job == job {
				if name != "" && prev.Route != route {
					return nil, errJobMismatch
				}
				d = prev
				return all, store.ErrNoChange
			}
		}
		for id, prev := range all {
			if (prev.Revoked > 0 && now-prev.Revoked > 86400) || (prev.Paired == 0 && now-prev.Expires > 86400) {
				delete(all, id)
			}
		}
		live := 0
		for _, v := range all {
			if v.Revoked == 0 && (v.Paired != 0 || v.Expires > now) {
				live++
			}
		}
		if live >= maxDevices || len(all) >= maxDevices*4 {
			return nil, errDeviceFull
		}
		all[d.ID] = d
		return all, nil
	})
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	writeJSON(w, 200, d.view(now, routes))
}

// The QR is visible only in an authenticated management session. Its single-use
// grant is carried in a URL fragment and never sent in a GET or agent response.
func (s *Server) handlePostDeviceCode(w http.ResponseWriter, r *http.Request, body map[string]any) {
	id := stringField(body, "device_id")
	if !deviceIDPattern.MatchString(id) {
		deviceStoreError(w, errDeviceMissing)
		return
	}
	// Validate the public origin before changing device state. If the panel is
	// reached through an internal or otherwise untrusted authority, a failed QR
	// request must not leave an unusable grant attached to the pending device.
	origin := s.publicDeviceOrigin(r)
	if origin == "" {
		deviceError(w, 409, "PUBLIC_ORIGIN_REQUIRED", "请从 HTTPS 面板入口创建配对码。")
		return
	}
	grant := deviceSecret(32)
	now := time.Now().Unix()
	image, err := renderQRPNG(origin + "/s/device/join#" + id + "." + grant)
	if err != nil {
		deviceError(w, 500, "QR_RENDER_FAILED", "二维码生成失败。")
		return
	}
	db, err := store.UpdateJSON(s.devicePath(), deviceRecords{}, func(all deviceRecords) (deviceRecords, error) {
		d, ok := all[id]
		if !ok || d.Paired != 0 || d.Revoked != 0 || d.Expires <= now {
			return nil, errDeviceMissing
		}
		d.PairDigest = deviceDigest(grant)
		all[id] = d
		return all, nil
	})
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "expires_at": db[id].Expires, "image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(image)})
}

func (s *Server) handlePostDeviceRevoke(w http.ResponseWriter, body map[string]any) {
	if body["confirm"] != true {
		deviceError(w, 409, "CONFIRMATION_REQUIRED", "请先确认撤销设备订阅。")
		return
	}
	id := stringField(body, "device_id")
	_, err := store.UpdateJSON(s.devicePath(), deviceRecords{}, func(all deviceRecords) (deviceRecords, error) {
		d, ok := all[id]
		if !ok {
			return nil, errDeviceMissing
		}
		if d.Revoked != 0 {
			return all, store.ErrNoChange
		}
		all[id] = deviceRecord{ID: id, Job: d.Job, Created: d.Created, Route: d.Route, Revoked: time.Now().Unix()}
		return all, nil
	})
	if err != nil {
		deviceStoreError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "device_id": id, "phase": "revoked", "egress_verified": false})
}
