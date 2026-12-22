package vault

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	SlotSSH         = "ssh"
	SlotTencentAPI  = "tencent_api"
	SlotWebshareISP = "webshare_isp"
	SlotPanelAuth   = "panel_auth"
)

var (
	userRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]{0,31}$`)
	pemHead = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----`)
	pemFoot = regexp.MustCompile(`-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----`)
)

type VaultError struct {
	Code    string
	Message string
	Status  int
}

func (e *VaultError) Error() string { return e.Message }

type HandleSummary struct {
	Handle    string            `json:"handle"`
	Slot      string            `json:"slot"`
	Summary   map[string]any    `json:"summary"`
	ExpiresAt int64             `json:"expires_at"`
	Meta      map[string]string `json:"meta,omitempty"`
}

type handleEntry struct {
	slot      string
	secret    map[string][]byte
	summary   map[string]any
	expiresAt time.Time
}

func (h *handleEntry) zeroize() {
	for k, v := range h.secret {
		clear(v)
		delete(h.secret, k)
	}
}

type requestEntry struct {
	id         string
	slot       string
	label      string
	targetHint string
	state      string // pending | submitted | cancelled | expired
	handle     string
	summary    map[string]any
	expiresAt  time.Time
}

type BlindVault struct {
	mu          sync.Mutex
	defaultTTL  time.Duration
	maxHandles  int
	maxRequests int
	nowFn       func() time.Time
	handles     map[string]*handleEntry
	requests    map[string]*requestEntry
}

func New(opts ...func(*BlindVault)) *BlindVault {
	v := &BlindVault{
		defaultTTL:  10 * time.Minute,
		maxHandles:  32,
		maxRequests: 64,
		nowFn:       time.Now,
		handles:     make(map[string]*handleEntry),
		requests:    make(map[string]*requestEntry),
	}
	for _, opt := range opts {
		opt(v)
	}
	return v
}

func WithClock(fn func() time.Time) func(*BlindVault) {
	return func(v *BlindVault) { v.nowFn = fn }
}

func WithTTL(d time.Duration) func(*BlindVault) {
	return func(v *BlindVault) {
		if d > 0 {
			v.defaultTTL = d
		}
	}
}

func WithMaxHandles(n int) func(*BlindVault) {
	return func(v *BlindVault) {
		if n > 0 {
			v.maxHandles = n
		}
	}
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 32 || r == 127 {
			return true
		}
	}
	return false
}

func maskSecretID(s string) string {
	t := strings.TrimSpace(s)
	if len(t) >= 10 {
		return t[:4] + "****" + t[len(t)-4:]
	}
	return "****"
}

func validateSlot(slot string, payload map[string]string) (map[string][]byte, map[string]any, error) {
	switch slot {
	case SlotSSH:
		host := strings.TrimSpace(payload["host"])
		if host == "" || len(host) > 253 || strings.ContainsAny(host, " \t\r\n") || hasControlChar(host) {
			return nil, nil, &VaultError{Code: "VAULT_SSH_HOST_REQUIRED", Message: "invalid server host", Status: 400}
		}
		rawUser := payload["username"]
		if hasControlChar(rawUser) {
			return nil, nil, &VaultError{Code: "VAULT_SSH_USER_INVALID", Message: "invalid ssh username", Status: 400}
		}
		user := strings.TrimSpace(rawUser)
		if user == "" {
			user = "root"
		}
		if !userRe.MatchString(user) {
			return nil, nil, &VaultError{Code: "VAULT_SSH_USER_INVALID", Message: "invalid ssh username format", Status: 400}
		}
		pw := payload["password"]
		key := strings.TrimSpace(payload["private_key"])
		pp := payload["passphrase"]
		if len(pw) > 4096 || len(key) > 65536 || len(pp) > 4096 {
			return nil, nil, &VaultError{Code: "VAULT_CREDENTIAL_TOO_LARGE", Message: "credential too large", Status: 400}
		}
		if (pw != "") == (key != "") {
			return nil, nil, &VaultError{Code: "VAULT_SSH_CREDENTIAL_REQUIRED", Message: "provide either password or private_key", Status: 400}
		}
		if pw != "" && pemHead.MatchString(pw) {
			return nil, nil, &VaultError{Code: "VAULT_SSH_KEY_INVALID", Message: "truncated private key in password field", Status: 400}
		}
		if key != "" && (!pemHead.MatchString(key) || !pemFoot.MatchString(key)) {
			return nil, nil, &VaultError{Code: "VAULT_SSH_KEY_INVALID", Message: "incomplete PEM private key", Status: 400}
		}
		port := 22
		if raw := strings.TrimSpace(payload["ssh_port"]); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 65535 {
				return nil, nil, &VaultError{Code: "VAULT_SSH_PORT_INVALID", Message: "invalid SSH port", Status: 400}
			}
			port = n
		}
		sec := map[string][]byte{"host": []byte(host), "username": []byte(user), "ssh_port": []byte(strconv.Itoa(port))}
		authType := "password"
		if key != "" {
			sec["private_key"] = []byte(key)
			if pp != "" {
				sec["passphrase"] = []byte(pp)
			}
			authType = "private_key"
		} else {
			sec["password"] = []byte(pw)
		}
		return sec, map[string]any{"host": host, "username": user, "auth_type": authType, "ssh_port": port}, nil

	case SlotTencentAPI:
		sid := strings.TrimSpace(payload["secret_id"])
		skey := strings.TrimSpace(payload["secret_key"])
		if sid == "" || skey == "" {
			return nil, nil, &VaultError{Code: "VAULT_TENCENT_REQUIRED", Message: "secret_id and secret_key required", Status: 400}
		}
		if len(sid) > 256 || len(skey) > 256 || hasControlChar(sid) || hasControlChar(skey) {
			return nil, nil, &VaultError{Code: "VAULT_CREDENTIAL_TOO_LARGE", Message: "invalid tencent api credential", Status: 400}
		}
		return map[string][]byte{"secret_id": []byte(sid), "secret_key": []byte(skey)},
			map[string]any{"secret_id_masked": maskSecretID(sid)}, nil

	case SlotWebshareISP:
		rawURL := strings.TrimSpace(payload["proxy_url"])
		if rawURL == "" || len(rawURL) > 2048 || hasControlChar(rawURL) {
			return nil, nil, &VaultError{Code: "VAULT_ISP_INVALID", Message: "valid proxy_url required", Status: 400}
		}
		return map[string][]byte{"proxy_url": []byte(rawURL)},
			map[string]any{"has_auth": strings.Contains(rawURL, "@") || strings.Count(rawURL, ":") >= 3}, nil

	case SlotPanelAuth:
		pw := payload["password"]
		if pw == "" {
			return nil, nil, &VaultError{Code: "VAULT_PANEL_PASSWORD_REQUIRED", Message: "panel password required", Status: 400}
		}
		if len(pw) > 4096 {
			return nil, nil, &VaultError{Code: "VAULT_CREDENTIAL_TOO_LARGE", Message: "panel password too large", Status: 400}
		}
		user := strings.TrimSpace(payload["username"])
		if user == "" {
			user = "admin"
		}
		if hasControlChar(user) {
			return nil, nil, &VaultError{Code: "VAULT_PANEL_USER_INVALID", Message: "invalid panel username", Status: 400}
		}
		dash := strings.TrimSpace(payload["dashboard_url"])
		if dash != "" {
			u, err := url.Parse(dash)
			if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
				return nil, nil, &VaultError{Code: "VAULT_DASHBOARD_URL_INVALID", Message: "dashboard_url must be https://", Status: 400}
			}
		}
		return map[string][]byte{"dashboard_url": []byte(dash), "username": []byte(user), "password": []byte(pw)},
			map[string]any{"dashboard_url": dash, "username": user}, nil

	default:
		return nil, nil, &VaultError{Code: "VAULT_SLOT_UNSUPPORTED", Message: fmt.Sprintf("unsupported slot: %s", slot), Status: 400}
	}
}

func (v *BlindVault) purgeLocked(now time.Time) {
	for id, h := range v.handles {
		if !now.Before(h.expiresAt) {
			h.zeroize()
			delete(v.handles, id)
		}
	}
	for id, req := range v.requests {
		if req.state == "pending" && !now.Before(req.expiresAt) {
			req.state = "expired"
		}
		if now.After(req.expiresAt.Add(5 * time.Minute)) {
			delete(v.requests, id)
		}
	}
}

func (v *BlindVault) CreateHandle(slot string, payload map[string]string) (HandleSummary, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.nowFn()
	v.purgeLocked(now)
	return v.createHandleLocked(slot, payload, now)
}

func (v *BlindVault) createHandleLocked(slot string, payload map[string]string, now time.Time) (HandleSummary, error) {
	sec, summary, err := validateSlot(slot, payload)
	if err != nil {
		return HandleSummary{}, err
	}
	if len(v.handles) >= v.maxHandles {
		for _, b := range sec {
			clear(b)
		}
		return HandleSummary{}, &VaultError{Code: "VAULT_CAPACITY_REACHED", Message: "vault handle capacity reached", Status: 429}
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return HandleSummary{}, err
	}
	id := "vh_" + hex.EncodeToString(buf)
	exp := now.Add(v.defaultTTL)
	v.handles[id] = &handleEntry{slot: slot, secret: sec, summary: summary, expiresAt: exp}
	return HandleSummary{Handle: id, Slot: slot, Summary: cloneSummary(summary), ExpiresAt: exp.Unix()}, nil
}

func (v *BlindVault) Consume(handle string) (string, map[string][]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.nowFn()
	v.purgeLocked(now)
	entry, ok := v.handles[handle]
	if !ok {
		return "", nil, &VaultError{Code: "VAULT_HANDLE_NOT_FOUND", Message: "vault handle not found or expired", Status: 404}
	}
	delete(v.handles, handle)
	out := make(map[string][]byte, len(entry.secret))
	for k, b := range entry.secret {
		cp := make([]byte, len(b))
		copy(cp, b)
		out[k] = cp
	}
	entry.zeroize()
	return entry.slot, out, nil
}

func (v *BlindVault) ListSummaries() []HandleSummary {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.purgeLocked(v.nowFn())
	out := make([]HandleSummary, 0, len(v.handles))
	for id, h := range v.handles {
		out = append(out, HandleSummary{Handle: id, Slot: h.slot, Summary: cloneSummary(h.summary), ExpiresAt: h.expiresAt.Unix()})
	}
	return out
}

func (v *BlindVault) Clear(handle string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if h, ok := v.handles[handle]; ok {
		h.zeroize()
		delete(v.handles, handle)
		return true
	}
	return false
}

// Delete overwrites/zeroizes all secret values for handle and removes it so
// subsequent Borrow calls return VAULT_HANDLE_NOT_FOUND.
func (v *BlindVault) Delete(handle string) bool {
	return v.Clear(strings.TrimSpace(handle))
}

func (v *BlindVault) ClearAll() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := len(v.handles)
	for id, h := range v.handles {
		h.zeroize()
		delete(v.handles, id)
	}
	return n
}

func (v *BlindVault) Borrow(handle, expectedSlot string) (map[string]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.nowFn()
	v.purgeLocked(now)
	entry, ok := v.handles[strings.TrimSpace(handle)]
	if !ok {
		return nil, &VaultError{Code: "VAULT_HANDLE_NOT_FOUND", Message: "凭据句柄不存在或已过期。", Status: 404}
	}
	if expectedSlot != "" && entry.slot != expectedSlot {
		return nil, &VaultError{Code: "VAULT_SLOT_MISMATCH", Message: "凭据句柄类型不匹配。", Status: 400}
	}
	out := make(map[string]string, len(entry.secret))
	for k, b := range entry.secret {
		out[k] = string(b)
	}
	return out, nil
}

func (v *BlindVault) CreateRequest(slot, label, targetHint string, ttlSec int) (map[string]any, error) {
	slot = strings.TrimSpace(slot)
	switch slot {
	case SlotSSH, SlotTencentAPI, SlotWebshareISP, SlotPanelAuth:
	default:
		return nil, &VaultError{Code: "VAULT_SLOT_UNSUPPORTED", Message: fmt.Sprintf("不支持的凭据类型: %s", slot), Status: 400}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.nowFn()
	v.purgeLocked(now)
	if len(v.requests) >= v.maxRequests {
		return nil, &VaultError{Code: "VAULT_CAPACITY_REACHED", Message: "凭据请求队列已满。", Status: 429}
	}
	ttl := v.defaultTTL
	if ttlSec > 0 {
		if ttlSec < 5 {
			ttlSec = 5
		}
		if ttlSec > 1800 {
			ttlSec = 1800
		}
		ttl = time.Duration(ttlSec) * time.Second
	}
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	rid := "vr_" + hex.EncodeToString(buf)
	exp := now.Add(ttl)
	v.requests[rid] = &requestEntry{
		id:         rid,
		slot:       slot,
		label:      strings.TrimSpace(label),
		targetHint: strings.TrimSpace(targetHint),
		state:      "pending",
		expiresAt:  exp,
	}
	return map[string]any{
		"request_id":         rid,
		"slot":               slot,
		"label":              strings.TrimSpace(label),
		"target_hint":        strings.TrimSpace(targetHint),
		"state":              "pending",
		"expires_in_seconds": int(ttl.Seconds()),
	}, nil
}

func (v *BlindVault) RequestStatus(requestID string) (map[string]any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.purgeLocked(v.nowFn())
	req, ok := v.requests[strings.TrimSpace(requestID)]
	if !ok {
		return nil, &VaultError{Code: "VAULT_REQUEST_NOT_FOUND", Message: "凭据请求不存在或已过期。", Status: 404}
	}
	out := map[string]any{
		"request_id":  req.id,
		"slot":        req.slot,
		"label":       req.label,
		"target_hint": req.targetHint,
		"state":       req.state,
	}
	if req.handle != "" {
		out["handle"] = req.handle
		out["summary"] = cloneSummary(req.summary)
	}
	return out, nil
}

func (v *BlindVault) SubmitRequest(requestID string, payload map[string]string) (map[string]any, error) {
	v.mu.Lock()
	now := v.nowFn()
	v.purgeLocked(now)
	req, ok := v.requests[strings.TrimSpace(requestID)]
	if !ok {
		v.mu.Unlock()
		return nil, &VaultError{Code: "VAULT_REQUEST_NOT_FOUND", Message: "凭据请求不存在或已过期。", Status: 404}
	}
	if req.state != "pending" {
		st := req.state
		v.mu.Unlock()
		return nil, &VaultError{Code: "VAULT_REQUEST_NOT_PENDING", Message: fmt.Sprintf("凭据请求状态无效: %s", st), Status: 409}
	}
	defer v.mu.Unlock()
	h, err := v.createHandleLocked(req.slot, payload, now)
	if err != nil {
		return nil, err
	}
	req.state = "submitted"
	req.handle = h.Handle
	req.summary = cloneSummary(h.Summary)
	return map[string]any{
		"handle":             h.Handle,
		"slot":               h.Slot,
		"summary":            h.Summary,
		"expires_in_seconds": int(v.defaultTTL.Seconds()),
	}, nil
}

func (v *BlindVault) CancelRequest(requestID string) (map[string]any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.purgeLocked(v.nowFn())
	req, ok := v.requests[strings.TrimSpace(requestID)]
	if !ok {
		return nil, &VaultError{Code: "VAULT_REQUEST_NOT_FOUND", Message: "凭据请求不存在或已过期。", Status: 404}
	}
	if req.state == "pending" {
		req.state = "cancelled"
	}
	return map[string]any{"request_id": req.id, "state": req.state}, nil
}

func cloneSummary(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
