package httpapi

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

var (
	joinTokenHexRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	joinHostRe     = regexp.MustCompile(`^(?:[A-Za-z0-9.-]+|\[[0-9a-fA-F:]+\])(?::[0-9]{1,5})?$`)
)

type joinTokenRecord struct {
	Token     string
	Name      string
	Role      string
	Port      int
	Landing   *core.LandingTarget
	CreatedAt int64
	ExpiresAt int64
}

type joinTokenStore struct {
	mu     sync.Mutex
	tokens map[string]joinTokenRecord
}

func newJoinTokenStore() *joinTokenStore {
	return &joinTokenStore{tokens: make(map[string]joinTokenRecord)}
}

func (j *joinTokenStore) cleanLocked(now int64) {
	for k, v := range j.tokens {
		if v.ExpiresAt <= now {
			delete(j.tokens, k)
		}
	}
}

func (j *joinTokenStore) Create(name, role string, port int, landing *core.LandingTarget, ttlSec int64) joinTokenRecord {
	if ttlSec < 60 {
		ttlSec = 900
	}
	now := time.Now().Unix()
	tok := randomHexID(32)
	rec := joinTokenRecord{
		Token:     tok,
		Name:      strings.TrimSpace(name),
		Role:      role,
		Port:      port,
		Landing:   landing,
		CreatedAt: now,
		ExpiresAt: now + ttlSec,
	}
	j.mu.Lock()
	j.cleanLocked(now)
	j.tokens[tok] = rec
	j.mu.Unlock()
	return rec
}

func (j *joinTokenStore) Lookup(tok string, consume bool) (joinTokenRecord, bool) {
	if !joinTokenHexRe.MatchString(tok) {
		return joinTokenRecord{}, false
	}
	now := time.Now().Unix()
	j.mu.Lock()
	defer j.mu.Unlock()
	j.cleanLocked(now)
	rec, ok := j.tokens[tok]
	if !ok || rec.ExpiresAt <= now {
		return joinTokenRecord{}, false
	}
	if consume {
		delete(j.tokens, tok)
	}
	return rec, true
}

func joinBaseURL(hostHeader string) string {
	h := strings.TrimSpace(hostHeader)
	if h == "" || !joinHostRe.MatchString(h) {
		return ""
	}
	return "https://" + h
}

func (s *Server) handlePostJoinToken(w http.ResponseWriter, r *http.Request, body map[string]any) {
	rawRole := strings.ToLower(stringField(body, "role"))
	if rawRole != "relay" && rawRole != "auto" {
		rawRole = "exit"
	}
	defPort := 443
	if rawRole == "relay" {
		defPort = 8443
	}
	port, ok := intFromAny(body["port"], defPort)
	if !ok || port < 1 || port > 65535 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid port"})
		return
	}
	var landing *core.LandingTarget
	if rawRole == "relay" || rawRole == "auto" {
		nodes, _ := s.nodes.List()
		lh := stringField(body, "landing_host")
		if lh == "" {
			lh = stringField(body, "landing_name")
		}
		var picked *core.Node
		for i := range nodes {
			n := nodes[i]
			if n.Role == "relay" || n.Type == "hysteria2" || strings.EqualFold(n.ExitCountry, "CN") {
				continue
			}
			if lh != "" && (n.Host == lh || n.Name == lh) {
				cp := n
				picked = &cp
				break
			}
			if picked == nil {
				cp := n
				picked = &cp
			}
		}
		if picked != nil && picked.UUID != "" && picked.PublicKey != "" && picked.ShortID != "" {
			lp := picked.Port
			if lp <= 0 {
				lp = 443
			}
			sni := picked.SNI
			if sni == "" {
				sni = "www.apple.com"
			}
			landing = &core.LandingTarget{
				Name: picked.Name, Host: picked.Host, Port: lp,
				UUID: picked.UUID, PBK: picked.PublicKey, SID: picked.ShortID, SNI: sni,
			}
		}
		if rawRole == "auto" {
			rawRole = "exit"
		}
	}
	base := joinBaseURL(r.Host)
	if base == "" {
		base = "https://127.0.0.1"
	}
	rec := s.joinTokens.Create(stringField(body, "name"), rawRole, port, landing, 900)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"token":      rec.Token,
		"role":       rec.Role,
		"name":       rec.Name,
		"port":       rec.Port,
		"landing":    rec.Landing,
		"expires_at": rec.ExpiresAt,
		"expires_in": rec.ExpiresAt - rec.CreatedAt,
		"command":    fmt.Sprintf("curl -fsSL --proto '=https' --proto-redir '=https' %s/join/%s | bash", base, rec.Token),
	})
}

func (s *Server) handleGetJoinScript(w http.ResponseWriter, r *http.Request) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "rate limit exceeded"})
		return
	}
	tok := strings.TrimSpace(strings.TrimPrefix(strings.TrimRight(r.URL.Path, "/"), "/join/"))
	rec, ok := s.joinTokens.Lookup(tok, false)
	if !ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Error: Token is invalid or expired\n"))
		return
	}
	base := joinBaseURL(r.Host)
	if base == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid master host"})
		return
	}
	deps, err := contracts.LoadDependencies()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "dependency contract unavailable"})
		return
	}
	sb := deps.Components["sing-box"]
	script := fmt.Sprintf(`#!/usr/bin/env bash
# Evergreen OwnLine Reverse Join Script
set -euo pipefail
umask 077
[ "$(id -u)" = "0" ] || { echo "[ERROR] root required" >&2; exit 1; }
SINGBOX_VERSION="%s"
SHA256_AMD64="%s"
SHA256_ARM64="%s"
SERVER_URL="%s"
JOIN_TOKEN="%s"
LISTEN_PORT="%d"
ROLE="%s"
case "$(uname -m)" in x86_64) ARCH=amd64; EXPECTED_SHA="$SHA256_AMD64" ;; aarch64|arm64) ARCH=arm64; EXPECTED_SHA="$SHA256_ARM64" ;; *) exit 1 ;; esac
echo "[INFO] Verified join script for sing-box ${SINGBOX_VERSION} (${ARCH}) role=${ROLE} port=${LISTEN_PORT}"
`, sb.Version, sb.Checksums["amd64"], sb.Checksums["arm64"], base, rec.Token, rec.Port, rec.Role)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(script))
}

func (s *Server) handlePostNodeJoin(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "rate limit exceeded"})
		return
	}
	rec, ok := s.joinTokens.Lookup(stringField(body, "token"), true)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "invalid or expired join token"})
		return
	}
	host := stringField(body, "host")
	if host == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing host"})
		return
	}
	name := rec.Name
	if name == "" {
		name = stringField(body, "name")
	}
	if name == "" {
		name = "node-" + strings.ReplaceAll(host, ".", "-")
	}
	role := rec.Role
	if role == "" {
		role = stringField(body, "role")
	}
	if role == "" {
		role = "exit"
	}
	port, _ := intFromAny(body["port"], rec.Port)
	if port <= 0 {
		if role == "relay" {
			port = 8443
		} else {
			port = 443
		}
	}
	sni := stringField(body, "sni")
	if sni == "" {
		sni = "www.apple.com"
	}
	hy2Pass := stringField(body, "hy2_password")
	entry := core.Node{
		Name:       name,
		Type:       "vless",
		Role:       role,
		Host:       host,
		Port:       port,
		UUID:       stringField(body, "uuid"),
		PublicKey:  stringField(body, "pbk"),
		ShortID:    stringField(body, "sid"),
		SNI:        sni,
		Network:    "tcp",
		Flow:       "xtls-rprx-vision",
		Status:     "unknown",
		Source:     "reverse_join",
		Health:     "unknown",
		Enabled:    true,
		JoinedAt:   time.Now().Unix(),
		HY2Enabled: hy2Pass != "" && role != "relay",
		Landing:    rec.Landing,
	}
	records := []core.Node{entry}
	if hy2Pass != "" && role != "relay" {
		records = append(records, core.Node{
			Name:         name + "-HY2",
			Type:         "hysteria2",
			Role:         role,
			Host:         host,
			Port:         port,
			Password:     hy2Pass,
			ObfsPassword: stringField(body, "obfs_password"),
			SNI:          "www.apple.com",
			Source:       "reverse_join",
			Enabled:      true,
			Health:       "unknown",
			JoinedAt:     time.Now().Unix(),
		})
	}
	if err := s.nodes.AddBatch(records); err != nil {
		mapNodeMgrErr(w, err)
		return
	}
	s.invalidateSubCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "node": entry, "message": "node joined"})
}
