package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
)

var (
	joinTokenHexRe  = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	joinHostRe      = regexp.MustCompile(`^(?:[A-Za-z0-9.-]+|\[[0-9a-fA-F:]+\])(?::[0-9]{1,5})?$`)
	joinHostnameRe  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	joinUUIDRe      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	joinPBKRe       = regexp.MustCompile(`^[A-Za-z0-9_-]{32,64}$`)
	joinSIDRe       = regexp.MustCompile(`^[0-9a-fA-F]{2,16}$`)
	joinSHA256HexRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	joinNameCleanRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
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

const maxPendingTokens = 256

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

func (j *joinTokenStore) evictOldestLocked() {
	for len(j.tokens) >= maxPendingTokens {
		var oldestKey string
		var oldestAt int64
		first := true
		for k, v := range j.tokens {
			if first || v.CreatedAt < oldestAt || (v.CreatedAt == oldestAt && k < oldestKey) {
				oldestKey = k
				oldestAt = v.CreatedAt
				first = false
			}
		}
		if first {
			break
		}
		delete(j.tokens, oldestKey)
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
	j.evictOldestLocked()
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

func (j *joinTokenStore) Restore(rec joinTokenRecord) {
	now := time.Now().Unix()
	if rec.Token == "" || rec.ExpiresAt <= now {
		return
	}
	j.mu.Lock()
	j.cleanLocked(now)
	if _, exists := j.tokens[rec.Token]; !exists {
		j.evictOldestLocked()
	}
	j.tokens[rec.Token] = rec
	j.mu.Unlock()
}

func joinBaseURL(hostHeader string) string {
	h := strings.TrimSpace(hostHeader)
	if h == "" || !joinHostRe.MatchString(h) {
		return ""
	}
	return "https://" + h
}

func joinShellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func isValidJoinHost(host string) bool {
	h := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(host), "]"), "[")
	if h == "" || len(h) > 253 || hasControlChars(host) {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return true
	}
	return joinHostnameRe.MatchString(h)
}

func resolveLandingTarget(nodes []core.Node, selector string) *core.LandingTarget {
	var picked *core.Node
	for i := range nodes {
		n := nodes[i]
		if n.Role == "relay" || n.Type == "hysteria2" || strings.EqualFold(n.ExitCountry, "CN") {
			continue
		}
		if selector != "" {
			if n.Host == selector || n.Name == selector {
				cp := n
				picked = &cp
				break
			}
			continue
		}
		if picked == nil {
			cp := n
			picked = &cp
		}
	}
	if picked == nil || picked.UUID == "" || picked.PublicKey == "" || picked.ShortID == "" {
		return nil
	}
	lp := picked.Port
	if lp <= 0 {
		lp = 443
	}
	sni := picked.SNI
	if sni == "" {
		sni = "www.apple.com"
	}
	return &core.LandingTarget{
		Name: picked.Name, Host: picked.Host, Port: lp,
		UUID: picked.UUID, PBK: picked.PublicKey, SID: picked.ShortID, SNI: sni,
	}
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
		writeErr(w, http.StatusBadRequest, "invalid port")
		return
	}
	name := stringField(body, "name")
	if name != "" && (len(name) > 128 || hasControlChars(name)) {
		writeErr(w, http.StatusBadRequest, "invalid node name")
		return
	}
	nodes, _ := s.nodes.List()
	if name != "" {
		for _, n := range nodes {
			if strings.EqualFold(n.Name, name) {
				writeCodeErr(w, http.StatusConflict, "NODE_EXISTS", "node name already exists")
				return
			}
		}
	}
	autoPair, _ := body["auto_pair"].(bool)
	lh := stringField(body, "landing_host")
	if lh == "" {
		lh = stringField(body, "landing_name")
	}
	var landing *core.LandingTarget
	if (rawRole == "relay" || rawRole == "auto") && (autoPair || lh != "") {
		landing = resolveLandingTarget(nodes, lh)
	}
	if rawRole == "auto" {
		rawRole = "exit"
	}
	base := s.resolveMasterBaseURL(r.Host)
	if base == "" {
		base = joinBaseURL(r.Host)
	}
	if base == "" {
		base = "https://127.0.0.1"
	}
	rec := s.joinTokens.Create(name, rawRole, port, landing, 900)
	joinPath := "/join/" + rec.Token
	s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "join_token_issued", "",
		fmt.Sprintf("name=%s role=%s port=%d", rec.Name, rec.Role, rec.Port))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"token":      rec.Token,
		"join_path":  joinPath,
		"role":       rec.Role,
		"name":       rec.Name,
		"port":       rec.Port,
		"landing":    rec.Landing,
		"expires_at": rec.ExpiresAt,
		"expires_in": rec.ExpiresAt - rec.CreatedAt,
		"command":    fmt.Sprintf("curl -fsSL --proto '=https' --proto-redir '=https' %s%s | bash", base, joinPath),
	})
}

func renderJoinOutboundsJSON(landing *core.LandingTarget) (string, string) {
	outbounds := []any{map[string]any{"type": "direct", "tag": "direct"}}
	routeFinal := "direct"
	if landing != nil && landing.Host != "" && landing.UUID != "" && landing.PBK != "" && landing.SID != "" {
		lp := landing.Port
		if lp <= 0 {
			lp = 443
		}
		lsni := landing.SNI
		if lsni == "" {
			lsni = "www.apple.com"
		}
		outbounds = []any{
			map[string]any{
				"type":        "vless",
				"tag":         "landing-out",
				"server":      landing.Host,
				"server_port": lp,
				"uuid":        landing.UUID,
				"flow":        "xtls-rprx-vision",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": lsni,
					"utls":        map[string]any{"enabled": true, "fingerprint": "chrome"},
					"reality": map[string]any{
						"enabled":    true,
						"public_key": landing.PBK,
						"short_id":   landing.SID,
					},
				},
			},
			map[string]any{"type": "direct", "tag": "direct"},
		}
		routeFinal = "landing-out"
	}
	raw, err := json.Marshal(outbounds)
	if err != nil {
		return `[{"type":"direct","tag":"direct"}]`, "direct"
	}
	escaped := strings.NewReplacer(`\`, `\\`, `$`, `\$`, "`", "\\`").Replace(string(raw))
	return escaped, routeFinal
}

const reverseJoinScriptTemplate = `#!/usr/bin/env bash
# Evergreen OwnLine Reverse Join Script
set -euo pipefail
umask 077
[ "$(id -u)" = "0" ] || { echo "[ERROR] root required" >&2; exit 1; }
command -v systemctl >/dev/null 2>&1 || { echo "[ERROR] systemctl required" >&2; exit 1; }

for p in /etc/sing-box /etc/sing-box/config.json /etc/sing-box/.evergreen-provenance.json /opt/sing-box /etc/systemd/system/sing-box.service /lib/systemd/system/sing-box.service /usr/lib/systemd/system/sing-box.service; do
  if [ -e "$p" ] || [ -L "$p" ]; then
    echo "NODE_CONFLICT: existing path $p" >&2
    exit 3
  fi
done
if systemctl is-active --quiet sing-box 2>/dev/null; then
  echo "NODE_CONFLICT: sing-box.service is active" >&2
  exit 3
fi

SINGBOX_VERSION=__SINGBOX_VERSION__
OWNLINE_VERSION=__OWNLINE_VERSION__
SHA256_AMD64=__SHA256_AMD64__
SHA256_ARM64=__SHA256_ARM64__
SERVER_URL=__SERVER_URL__
JOIN_TOKEN=__JOIN_TOKEN__
NODE_NAME_JSON=__NODE_NAME_JSON__
LISTEN_PORT=__LISTEN_PORT__
ROLE=__ROLE__
MASTER_CA_CERT_B64=__MASTER_CA_CERT_B64__
NODE_SNI='www.apple.com'

case "$(uname -m)" in
  x86_64) ARCH=amd64; EXPECTED_SHA="$SHA256_AMD64" ;;
  aarch64|arm64) ARCH=arm64; EXPECTED_SHA="$SHA256_ARM64" ;;
  *) echo "[ERROR] unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

DL_URL="https://github.com/SagerNet/sing-box/releases/download/v${SINGBOX_VERSION}/sing-box-${SINGBOX_VERSION}-linux-${ARCH}.tar.gz"
curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 180 -o "$TMP/sb.tar.gz" "$DL_URL"
ACTUAL_SHA="$(sha256sum "$TMP/sb.tar.gz" | awk '{print $1}')"
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  echo "[ERROR] sing-box sha256 mismatch" >&2
  exit 4
fi

mkdir -p /opt/sing-box /etc/sing-box
tar -xzf "$TMP/sb.tar.gz" -C /opt/sing-box --strip-components=1 --no-same-owner
getent group sing-box >/dev/null 2>&1 || groupadd --system sing-box
getent passwd sing-box >/dev/null 2>&1 || useradd --system --gid sing-box --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin sing-box
chown root:sing-box /opt/sing-box/sing-box
chmod 755 /opt/sing-box /opt/sing-box/sing-box
if [ -f /opt/sing-box/libcronet.so ]; then
  chown root:sing-box /opt/sing-box/libcronet.so
  chmod 644 /opt/sing-box/libcronet.so
fi

KP="$("/opt/sing-box/sing-box" generate reality-keypair)"
PRIV_KEY="$(printf '%s\n' "$KP" | awk '/PrivateKey:/{print $2; exit}')"
PUB_KEY="$(printf '%s\n' "$KP" | awk '/PublicKey:/{print $2; exit}')"
NODE_UUID="$("/opt/sing-box/sing-box" generate uuid)"
NODE_SID="$("/opt/sing-box/sing-box" generate rand --hex 4)"
if [ -z "$PRIV_KEY" ] || [ -z "$PUB_KEY" ] || [ -z "$NODE_UUID" ] || [ -z "$NODE_SID" ]; then
  echo "[ERROR] failed to generate reality credentials" >&2
  exit 5
fi

NODE_HOST="${OWNLINE_NODE_HOST:-}"
if [ -z "$NODE_HOST" ]; then
  NODE_HOST="$(curl -fsSL --proto '=https' --connect-timeout 3 --max-time 5 https://api.ipify.org 2>/dev/null || true)"
fi
if [ -z "$NODE_HOST" ]; then
  NODE_HOST="$(curl -fsSL --proto '=https' --connect-timeout 3 --max-time 5 https://ifconfig.me/ip 2>/dev/null || true)"
fi
NODE_HOST="$(printf '%s' "$NODE_HOST" | tr -d '[:space:]')"
# Leave NODE_HOST empty rather than using a private LAN address;
# master /join/register resolves the real public source IP when host is empty.

cat > /opt/sing-box/config.json <<EOF_CFG
{
  "log": {"level": "warn", "timestamp": true},
  "inbounds": [
    {
      "type": "vless",
      "tag": "vless-in",
      "listen": "::",
      "listen_port": ${LISTEN_PORT},
      "users": [
        {"uuid": "${NODE_UUID}", "flow": "xtls-rprx-vision"}
      ],
      "tls": {
        "enabled": true,
        "server_name": "${NODE_SNI}",
        "reality": {
          "enabled": true,
          "handshake": {"server": "${NODE_SNI}", "server_port": 443},
          "private_key": "${PRIV_KEY}",
          "short_id": ["${NODE_SID}"]
        }
      }
    }
  ],
  "outbounds": __OUTBOUNDS_JSON__,
  "route": {"final": "__ROUTE_FINAL__"}
}
EOF_CFG
chown root:sing-box /opt/sing-box/config.json
chmod 640 /opt/sing-box/config.json
CONFIG_SHA256="$(sha256sum /opt/sing-box/config.json | awk '{print $1}')"

/opt/sing-box/sing-box check -c /opt/sing-box/config.json

cat > /etc/systemd/system/sing-box.service <<'EOF_UNIT'
[Unit]
Description=sing-box service (OwnLine managed node)
After=network-online.target
Wants=network-online.target
ConditionPathExists=!/var/lib/ownline/quota-paused

[Service]
Type=simple
User=sing-box
Group=sing-box
WorkingDirectory=/opt/sing-box
ExecStart=/opt/sing-box/sing-box run -c /opt/sing-box/config.json
Restart=on-failure
RestartSec=3
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF_UNIT
chmod 644 /etc/systemd/system/sing-box.service

if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -qi "Status: active"; then
  ufw allow "${LISTEN_PORT}/tcp" >/dev/null 2>&1 || true
fi

__OWNLINED_DOWNLOAD__

REG_PAYLOAD="$(printf '{"token":"%s","name":%s,"role":"%s","host":"%s","port":%d,"uuid":"%s","pbk":"%s","sid":"%s","sni":"%s","config_sha256":"%s"}' \
  "$JOIN_TOKEN" "$NODE_NAME_JSON" "$ROLE" "$NODE_HOST" "$LISTEN_PORT" "$NODE_UUID" "$PUB_KEY" "$NODE_SID" "$NODE_SNI" "$CONFIG_SHA256")"
REG_HTTP_CODE="$(printf '%s' "$REG_PAYLOAD" | curl -sS --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 30 -H 'Content-Type: application/json' --data-binary @- -o "$TMP/reg_resp" -w '%{http_code}' "${SERVER_URL}/join/register" || printf '000')"
unset JOIN_TOKEN REG_PAYLOAD PRIV_KEY

if [ "$REG_HTTP_CODE" = "404" ]; then
  echo "JOIN_TOKEN_EXPIRED: join token is invalid or expired" >&2
  exit 8
fi
case "$REG_HTTP_CODE" in
  2[0-9][0-9]) ;;
  *) echo "[ERROR] node register failed (HTTP ${REG_HTTP_CODE})" >&2; exit 8 ;;
esac

PROV_B64="$(sed -n 's/.*"provenance_b64":"\([A-Za-z0-9+/=]*\)".*/\1/p' "$TMP/reg_resp" | tr -d '[:space:]')"
if [ -n "$PROV_B64" ]; then
  printf '%s' "$PROV_B64" | base64 -d > /etc/sing-box/.evergreen-provenance.json
elif command -v jq >/dev/null 2>&1; then
  jq -c '.provenance' "$TMP/reg_resp" > /etc/sing-box/.evergreen-provenance.json
else
  sed -n 's/.*"provenance":\({[^}]*}\).*/\1/p' "$TMP/reg_resp" > /etc/sing-box/.evergreen-provenance.json
fi
chmod 600 /etc/sing-box/.evergreen-provenance.json
if [ ! -s /etc/sing-box/.evergreen-provenance.json ] || ! grep -q '"signature"' /etc/sing-box/.evergreen-provenance.json; then
  echo "[ERROR] missing signed provenance manifest" >&2
  exit 7
fi

if command -v jq >/dev/null 2>&1; then
  AGENT_TOKEN="$(jq -r '.agent_token // empty' "$TMP/reg_resp")"
  REGISTERED_HOST="$(jq -r '.agent_host // .node.host // empty' "$TMP/reg_resp")"
else
  AGENT_TOKEN="$(sed -n 's/.*"agent_token":"\([^"]*\)".*/\1/p' "$TMP/reg_resp" | tr -d '[:space:]')"
  REGISTERED_HOST="$(sed -n 's/.*"agent_host":"\([^"]*\)".*/\1/p' "$TMP/reg_resp" | tr -d '[:space:]')"
  if [ -z "$REGISTERED_HOST" ]; then
    REGISTERED_HOST="$(sed -n 's/.*"node":{[^{}]*"host":"\([^"]*\)".*/\1/p' "$TMP/reg_resp" | tr -d '[:space:]')"
  fi
fi
rm -f "$TMP/reg_resp"
AGENT_HOST="${REGISTERED_HOST:-$NODE_HOST}"
if [ -z "$AGENT_TOKEN" ] || [ -z "$AGENT_HOST" ]; then
  echo "[ERROR] missing agent_token or registered host in register response" >&2
  unset AGENT_TOKEN
  exit 8
fi

__OWNLINED_CONFIG_AND_UNIT__

systemctl daemon-reload
systemctl enable --now sing-box
systemctl is-active --quiet sing-box
systemctl enable ownline-agent
systemctl restart ownline-agent
systemctl is-active --quiet ownline-agent
echo "[INFO] Node joined, sing-box and ownline-agent started role=${ROLE} port=${LISTEN_PORT}"
`

func renderJoinScript(base string, rec joinTokenRecord, sb contracts.DependencyComponent, caCertB64 ...string) string {
	nameJSONBytes, err := json.Marshal(rec.Name)
	if err != nil {
		nameJSONBytes = []byte(`""`)
	}
	caB64 := ""
	if len(caCertB64) > 0 {
		caB64 = caCertB64[0]
	}
	outboundsJSON, routeFinal := renderJoinOutboundsJSON(rec.Landing)
	ownlinedDL := renderOwnlinedDownloadSnippet(`%s/join/agent/binary?token=%s&arch=%s`, `"$JOIN_TOKEN"`)
	return strings.NewReplacer(
		"__SINGBOX_VERSION__", joinShellSingleQuote(sb.Version),
		"__OWNLINE_VERSION__", joinShellSingleQuote(CurrentVersion),
		"__SHA256_AMD64__", joinShellSingleQuote(sb.Checksums["amd64"]),
		"__SHA256_ARM64__", joinShellSingleQuote(sb.Checksums["arm64"]),
		"__SERVER_URL__", joinShellSingleQuote(base),
		"__JOIN_TOKEN__", joinShellSingleQuote(rec.Token),
		"__NODE_NAME_JSON__", joinShellSingleQuote(string(nameJSONBytes)),
		"__LISTEN_PORT__", strconv.Itoa(rec.Port),
		"__ROLE__", joinShellSingleQuote(rec.Role),
		"__MASTER_CA_CERT_B64__", joinShellSingleQuote(caB64),
		"__OUTBOUNDS_JSON__", outboundsJSON,
		"__ROUTE_FINAL__", routeFinal,
		"__OWNLINED_DOWNLOAD__", ownlinedDL,
		"__OWNLINED_CONFIG_AND_UNIT__", ownlinedAgentConfigAndUnitSnippet,
	).Replace(reverseJoinScriptTemplate)
}

func (s *Server) handleGetJoinScript(w http.ResponseWriter, r *http.Request) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	trimmed := strings.TrimPrefix(strings.TrimRight(r.URL.Path, "/"), "/join/")
	if strings.HasPrefix(trimmed, "attach-binary/") {
		s.handleGetAttachBinary(w, r, strings.TrimPrefix(trimmed, "attach-binary/"))
		return
	}
	if strings.HasPrefix(trimmed, "attach/") {
		s.handleGetAttachScript(w, r, strings.TrimPrefix(trimmed, "attach/"))
		return
	}
	tok := strings.TrimSpace(trimmed)
	rec, ok := s.joinTokens.Lookup(tok, false)
	if !ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Error: Token is invalid or expired\n"))
		return
	}
	base := s.resolveMasterBaseURL(r.Host)
	if base == "" {
		base = joinBaseURL(r.Host)
	}
	if base == "" {
		writeErr(w, http.StatusBadRequest, "invalid master host")
		return
	}
	deps, err := contracts.LoadDependencies()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "dependency contract unavailable")
		return
	}
	sb := deps.Components["sing-box"]
	script := renderJoinScript(base, rec, sb, s.loadMasterInternalCACertB64())
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(script))
}

func validateNodeJoinBody(rec joinTokenRecord, body map[string]any, clientIP string) (core.Node, []core.Node, string, string, error) {
	host := stringField(body, "host")
	if host == "" || strings.EqualFold(host, "auto") {
		host = strings.TrimSpace(clientIP)
	}
	if !isValidJoinHost(host) {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid host")
	}
	name := rec.Name
	if name == "" {
		name = stringField(body, "name")
	}
	if name == "" {
		cleaned := strings.Trim(joinNameCleanRe.ReplaceAllString(host, "-"), "-")
		if cleaned == "" {
			cleaned = "joined"
		}
		name = "node-" + cleaned
	}
	if len(name) > 128 || hasControlChars(name) {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid name")
	}
	role := rec.Role
	if role == "" {
		role = strings.ToLower(stringField(body, "role"))
	}
	if role == "" {
		role = "exit"
	}
	if role != "exit" && role != "relay" && role != "standalone" {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid role")
	}
	defPort := rec.Port
	if defPort <= 0 {
		if role == "relay" {
			defPort = 8443
		} else {
			defPort = 443
		}
	}
	port, ok := intFromAny(body["port"], defPort)
	if !ok || port < 1 || port > 65535 {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid port")
	}
	uuid := stringField(body, "uuid")
	pbk := stringField(body, "pbk")
	sid := stringField(body, "sid")
	if !joinUUIDRe.MatchString(uuid) || !joinPBKRe.MatchString(pbk) || !joinSIDRe.MatchString(sid) || len(sid)%2 != 0 {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid reality credentials")
	}
	sni := stringField(body, "sni")
	if sni == "" {
		sni = "www.apple.com"
	}
	if len(sni) > 253 || hasControlChars(sni) || !joinHostRe.MatchString(sni) {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid sni")
	}
	hy2Pass := stringField(body, "hy2_password")
	obfsPass := stringField(body, "obfs_password")
	if hasControlChars(hy2Pass) || hasControlChars(obfsPass) {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid hy2 parameters")
	}
	cfgSHA := strings.ToLower(stringField(body, "config_sha256"))
	if cfgSHA != "" && !joinSHA256HexRe.MatchString(cfgSHA) {
		return core.Node{}, nil, "", "", fmt.Errorf("invalid config_sha256")
	}
	if cfgSHA == "" {
		cfgSHA = provenance.ComputeConfigSHA256([]byte(host + ":" + strconv.Itoa(port) + ":" + uuid + ":" + pbk + ":" + sid))
	}
	now := time.Now().Unix()
	entry := core.Node{
		Name:         name,
		Type:         "vless",
		Role:         role,
		Host:         host,
		Port:         port,
		UUID:         uuid,
		PublicKey:    pbk,
		ShortID:      sid,
		SNI:          sni,
		Network:      "tcp",
		Flow:         "xtls-rprx-vision",
		Status:       "unknown",
		Source:       "reverse_join",
		Health:       "unknown",
		Enabled:      true,
		JoinedAt:     now,
		ProvenanceID: host,
		HY2Enabled:   hy2Pass != "" && role != "relay",
		Landing:      rec.Landing,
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
			ObfsPassword: obfsPass,
			SNI:          "www.apple.com",
			Source:       "reverse_join",
			Enabled:      true,
			Health:       "unknown",
			JoinedAt:     now,
		})
	}
	return entry, records, cfgSHA, name, nil
}

func (s *Server) handlePostNodeJoin(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if !s.publicRL.Allow(extractClientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	rawTok := stringField(body, "token")
	rec, ok := s.joinTokens.Lookup(rawTok, false)
	if !ok {
		writeCodeErr(w, http.StatusNotFound, "JOIN_TOKEN_EXPIRED", "invalid or expired join token")
		return
	}
	entry, records, cfgSHA, _, err := validateNodeJoinBody(rec, body, extractClientIP(r))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	secret, serr := provenance.LoadMasterSecret(s.dataDir, true)
	if serr != nil {
		writeErr(w, http.StatusInternalServerError, "provenance key unavailable")
		return
	}
	var (
		statusCode int
		errBody    map[string]any
		addErr     error
		issueErr   error
		agentToken string
	)
	lockErr := s.nodes.WithExclusive(func(tx *core.NodeManager) error {
		existing, listErr := tx.List()
		if listErr != nil {
			statusCode = http.StatusInternalServerError
			errBody = map[string]any{"ok": false, "error": "failed to read nodes"}
			return nil
		}
		existingNames := make(map[string]bool, len(existing))
		for _, n := range existing {
			existingNames[strings.ToLower(strings.TrimSpace(n.Name))] = true
		}
		for _, candidate := range records {
			if existingNames[strings.ToLower(strings.TrimSpace(candidate.Name))] {
				statusCode = http.StatusConflict
				errBody = map[string]any{
					"ok":    false,
					"code":  "NODE_EXISTS",
					"error": "node already exists",
				}
				return nil
			}
		}
		consumedRec, consumed := s.joinTokens.Lookup(rawTok, true)
		if !consumed {
			statusCode = http.StatusNotFound
			errBody = map[string]any{
				"ok":    false,
				"code":  "JOIN_TOKEN_EXPIRED",
				"error": "invalid or expired join token",
			}
			return nil
		}
		if err := tx.AddBatch(records); err != nil {
			s.joinTokens.Restore(consumedRec)
			addErr = err
			return nil
		}
		tok, ierr := s.agentTokens.Issue(entry.Host, time.Now().UTC())
		if ierr != nil {
			// Roll back persisted nodes and restore the one-time join token so the
			// remote host can cleanly retry instead of stranding an orphan node.
			_ = tx.SaveAll(existing)
			s.joinTokens.Restore(consumedRec)
			issueErr = ierr
			return nil
		}
		agentToken = tok
		return nil
	})
	if lockErr != nil {
		writeErr(w, http.StatusInternalServerError, "cannot lock node data")
		return
	}
	if errBody != nil {
		writeJSON(w, statusCode, errBody)
		return
	}
	if addErr != nil {
		mapNodeMgrErr(w, addErr)
		return
	}
	if issueErr != nil {
		writeErr(w, http.StatusInternalServerError, "failed issuing agent token")
		return
	}
	manifest := provenance.SignProvenance(entry.Host, cfgSHA, secret, time.Now().Unix(), "ownlined")
	provJSON, _ := json.Marshal(manifest)
	provB64 := base64.StdEncoding.EncodeToString(provJSON)
	s.invalidateSubCache()
	s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "node_joined", entry.Host,
		fmt.Sprintf("name=%s role=%s port=%d hy2=%t", entry.Name, entry.Role, entry.Port, entry.HY2Enabled))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"node":           entry,
		"agent_host":     entry.Host,
		"agent_token":    agentToken,
		"provenance":     manifest,
		"provenance_b64": provB64,
		"message":        "node joined",
	})
}
