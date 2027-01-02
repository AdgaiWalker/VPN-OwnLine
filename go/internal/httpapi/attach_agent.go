package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

const attachTokenTTLSec = 900

type attachTokenRecord struct {
	Token         string
	DataDir       string
	NodeName      string
	Host          string
	CreatedAt     int64
	ExpiresAt     int64
	ScriptFetched bool
	BinaryFetched bool
}

type attachTokenStore struct {
	mu     sync.Mutex
	tokens map[string]attachTokenRecord
}

func newAttachTokenStore() *attachTokenStore {
	return &attachTokenStore{tokens: make(map[string]attachTokenRecord)}
}

func (a *attachTokenStore) cleanLocked(now int64) {
	for k, v := range a.tokens {
		if v.ExpiresAt <= now {
			delete(a.tokens, k)
		}
	}
}

func (a *attachTokenStore) evictOldestLocked() {
	for len(a.tokens) >= maxPendingTokens {
		var oldestKey string
		var oldestAt int64
		first := true
		for k, v := range a.tokens {
			if first || v.CreatedAt < oldestAt || (v.CreatedAt == oldestAt && k < oldestKey) {
				oldestKey = k
				oldestAt = v.CreatedAt
				first = false
			}
		}
		if first {
			break
		}
		delete(a.tokens, oldestKey)
	}
}

func (a *attachTokenStore) Create(dataDir, nodeName, host string, ttlSec int64) attachTokenRecord {
	if ttlSec < 60 {
		ttlSec = attachTokenTTLSec
	}
	now := time.Now().Unix()
	tok := randomHexID(32)
	rec := attachTokenRecord{
		Token:     tok,
		DataDir:   dataDir,
		NodeName:  strings.TrimSpace(nodeName),
		Host:      strings.TrimSpace(host),
		CreatedAt: now,
		ExpiresAt: now + ttlSec,
	}
	a.mu.Lock()
	a.cleanLocked(now)
	a.evictOldestLocked()
	a.tokens[tok] = rec
	a.mu.Unlock()
	return rec
}

func (a *attachTokenStore) ConsumeScript(dataDir, tok string) (attachTokenRecord, bool) {
	if !joinTokenHexRe.MatchString(tok) {
		return attachTokenRecord{}, false
	}
	now := time.Now().Unix()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleanLocked(now)
	rec, ok := a.tokens[tok]
	if !ok || rec.DataDir != dataDir || rec.ExpiresAt <= now || rec.ScriptFetched {
		return attachTokenRecord{}, false
	}
	rec.ScriptFetched = true
	if rec.BinaryFetched {
		delete(a.tokens, tok)
	} else {
		a.tokens[tok] = rec
	}
	return rec, true
}

func (a *attachTokenStore) RestoreScript(rec attachTokenRecord) {
	now := time.Now().Unix()
	if rec.Token == "" || rec.ExpiresAt <= now {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleanLocked(now)
	if cur, ok := a.tokens[rec.Token]; ok {
		cur.ScriptFetched = false
		a.tokens[rec.Token] = cur
		return
	}
	a.evictOldestLocked()
	rec.ScriptFetched = false
	a.tokens[rec.Token] = rec
}

func (a *attachTokenStore) LookupBinary(dataDir, tok string) (attachTokenRecord, bool) {
	if !joinTokenHexRe.MatchString(tok) {
		return attachTokenRecord{}, false
	}
	now := time.Now().Unix()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleanLocked(now)
	rec, ok := a.tokens[tok]
	if !ok || rec.DataDir != dataDir || rec.ExpiresAt <= now || rec.BinaryFetched {
		return attachTokenRecord{}, false
	}
	return rec, true
}

func (a *attachTokenStore) ConsumeBinary(dataDir, tok string) (attachTokenRecord, bool) {
	if !joinTokenHexRe.MatchString(tok) {
		return attachTokenRecord{}, false
	}
	now := time.Now().Unix()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleanLocked(now)
	rec, ok := a.tokens[tok]
	if !ok || rec.DataDir != dataDir || rec.ExpiresAt <= now || rec.BinaryFetched {
		return attachTokenRecord{}, false
	}
	rec.BinaryFetched = true
	if rec.ScriptFetched {
		delete(a.tokens, tok)
	} else {
		a.tokens[tok] = rec
	}
	return rec, true
}

func (a *attachTokenStore) Revoke(tok string) {
	if tok == "" {
		return
	}
	a.mu.Lock()
	delete(a.tokens, tok)
	a.mu.Unlock()
}

func isLoopbackHost(hostPort string) bool {
	h := strings.TrimSpace(hostPort)
	if h == "" {
		return false
	}
	if parsed, _, err := net.SplitHostPort(h); err == nil {
		h = parsed
	}
	h = strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(h), "]"), "[")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// resolveMasterBaseURL returns a non-loopback HTTPS base URL suitable for remote
// ownline-agent callbacks, falling back to settings.domain when r.Host is loopback.
func (s *Server) resolveMasterBaseURL(hostHeader string) string {
	if base := joinBaseURL(hostHeader); base != "" && !isLoopbackHost(hostHeader) {
		return base
	}
	settings := s.loadSettings()
	domain, _ := settings["domain"].(string)
	domain = strings.TrimSpace(domain)
	if domain == "" || isLoopbackHost(domain) {
		return ""
	}
	portSuffix := ""
	if rawPort, ok := settings["sub_port"]; ok && rawPort != nil {
		if f, ok := rawPort.(float64); ok && f > 0 && f != 80 && f != 443 {
			portSuffix = fmt.Sprintf(":%d", int(f))
		}
	} else if strings.Contains(domain, ".") && !strings.Contains(domain, ":") {
		portSuffix = ":8443"
	}
	return joinBaseURL(domain + portSuffix)
}

// renderOwnlinedDownloadSnippet renders POSIX-awk compatible bash steps that fetch
// ownlined from master first (via curl -K - stdin so tokens stay out of argv, pinning
// MASTER_CA_CERT_B64 via cacert when present) and fall back to the matching GitHub
// Release (with China mirrors) verified against SHA256SUMS.txt.
func renderOwnlinedDownloadSnippet(binaryURLFormat, tokenVarRef string) string {
	return fmt.Sprintf(`BIN_HEADERS="$TMP/ownlined.headers"
CURL_CA_LINE=""
if [ -n "${MASTER_CA_CERT_B64:-}" ]; then
  if printf '%%s' "$MASTER_CA_CERT_B64" | base64 -d > "$TMP/master-ca.crt" 2>/dev/null && grep -q 'BEGIN CERTIFICATE' "$TMP/master-ca.crt" 2>/dev/null; then
    : > "$TMP/master-ca-bundle.crt"
    for SYS_CA in /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt /etc/ssl/cert.pem; do
      if [ -r "$SYS_CA" ]; then
        cat "$SYS_CA" > "$TMP/master-ca-bundle.crt"
        printf '\n' >> "$TMP/master-ca-bundle.crt"
        break
      fi
    done
    cat "$TMP/master-ca.crt" >> "$TMP/master-ca-bundle.crt"
    CURL_CA_LINE="cacert = \"$TMP/master-ca-bundle.crt\""
  fi
fi
{
  if [ -n "$CURL_CA_LINE" ]; then
    printf '%%s\n' "$CURL_CA_LINE"
  fi
  printf 'url = "%s"\n' "$SERVER_URL" %s "$ARCH"
} | curl -sSL --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 180 -K - -D "$BIN_HEADERS" -o "$TMP/ownlined" -w '%%{http_code}' > "$TMP/bin_code" || true
BIN_HTTP_CODE="$(tr -d '[:space:]' < "$TMP/bin_code" 2>/dev/null || true)"
if [ "$BIN_HTTP_CODE" = "200" ]; then
  AGENT_EXPECTED_SHA="$(awk '{sub(/\r$/, ""); if (tolower($1) == "x-ownline-sha256:") val = tolower($2)} END{print val}' "$BIN_HEADERS")"
  AGENT_ACTUAL_SHA="$(sha256sum "$TMP/ownlined" | awk '{print tolower($1)}')"
  if ! printf '%%s' "$AGENT_EXPECTED_SHA" | grep -Eq '^[0-9a-f]{64}$' || [ "$AGENT_ACTUAL_SHA" != "$AGENT_EXPECTED_SHA" ]; then
    echo "[ERROR] ownlined sha256 mismatch (master download)" >&2
    exit 4
  fi
else
  rm -f "$TMP/ownlined"
  OWNLINE_ASSET="ownlined-linux-${ARCH}"
  OWNLINE_REL_BASE="https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/${OWNLINE_VERSION}"
  GOT_SUMS=0
  for PFX in '' 'https://ghproxy.net/' 'https://ghfast.top/'; do
    if curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 60 -o "$TMP/SHA256SUMS.txt" "${PFX}${OWNLINE_REL_BASE}/SHA256SUMS.txt"; then
      GOT_SUMS=1
      break
    fi
    rm -f "$TMP/SHA256SUMS.txt"
  done
  if [ "$GOT_SUMS" != "1" ]; then
    echo "[ERROR] unable to fetch SHA256SUMS.txt from release or mirrors" >&2
    exit 4
  fi
  AGENT_EXPECTED_SHA="$(awk -v f="$OWNLINE_ASSET" '{gsub(/^\*/, "", $2); gsub(/^\.\//, "", $2); if ($2 == f) {print tolower($1); exit}}' "$TMP/SHA256SUMS.txt")"
  if ! printf '%%s' "$AGENT_EXPECTED_SHA" | grep -Eq '^[0-9a-f]{64}$'; then
    echo "[ERROR] missing checksum for ${OWNLINE_ASSET} in SHA256SUMS.txt" >&2
    exit 4
  fi
  GOT_BIN=0
  for PFX in '' 'https://ghproxy.net/' 'https://ghfast.top/'; do
    if curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 180 -o "$TMP/ownlined" "${PFX}${OWNLINE_REL_BASE}/${OWNLINE_ASSET}"; then
      AGENT_ACTUAL_SHA="$(sha256sum "$TMP/ownlined" | awk '{print tolower($1)}')"
      if [ "$AGENT_ACTUAL_SHA" = "$AGENT_EXPECTED_SHA" ]; then
        GOT_BIN=1
        break
      fi
    fi
    rm -f "$TMP/ownlined"
  done
  if [ "$GOT_BIN" != "1" ]; then
    echo "[ERROR] ownlined download or sha256 verification failed (release download)" >&2
    exit 4
  fi
fi

mkdir -p /opt/ownline /etc/ownline /var/lib/ownline
chmod 755 /opt/ownline
chmod 700 /etc/ownline /var/lib/ownline
cp "$TMP/ownlined" /opt/ownline/ownlined.new
chown root:root /opt/ownline/ownlined.new
chmod 755 /opt/ownline/ownlined.new
mv -f /opt/ownline/ownlined.new /opt/ownline/ownlined`, binaryURLFormat, tokenVarRef)
}

// loadMasterInternalCACertB64 returns the base64-encoded PEM of Caddy's local
// internal root CA when the master Caddyfile uses `tls internal`, so remote
// ownline-agent instances can pin the exact CA without InsecureSkipVerify.
func (s *Server) loadMasterInternalCACertB64() string {
	caddyRaw, err := os.ReadFile(s.caddyfilePath())
	if err != nil || !caddyTLSIntRe.MatchString(string(caddyRaw)) {
		return ""
	}
	candidates := []string{
		strings.TrimSpace(os.Getenv("OWNLINE_INTERNAL_CA_CERT")),
		"/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt",
		"/root/.local/share/caddy/pki/authorities/local/root.crt",
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil || len(raw) == 0 || len(raw) > 32768 {
			continue
		}
		if strings.Contains(string(raw), "BEGIN CERTIFICATE") {
			return base64.StdEncoding.EncodeToString(raw)
		}
	}
	return ""
}

const ownlinedAgentConfigAndUnitSnippet = `case "$AGENT_TOKEN" in
  ''|*[!0-9a-fA-F]*) echo "[ERROR] invalid agent_token format" >&2; unset AGENT_TOKEN; exit 8 ;;
esac
if [ "${#AGENT_TOKEN}" -lt 32 ]; then
  echo "[ERROR] invalid agent_token length" >&2
  unset AGENT_TOKEN
  exit 8
fi
case "$AGENT_HOST" in
  ''|*\"*|*\\*|*$'\n'*|*$'\r'*) echo "[ERROR] invalid agent host" >&2; unset AGENT_TOKEN; exit 8 ;;
esac

MASTER_CA_PEM=""
if [ -n "${MASTER_CA_CERT_B64:-}" ]; then
  MASTER_CA_PEM="$(printf '%s' "$MASTER_CA_CERT_B64" | base64 -d 2>/dev/null || true)"
fi

umask 077
if command -v jq >/dev/null 2>&1; then
  jq -n --arg url "$SERVER_URL" --arg host "$AGENT_HOST" --arg token "$AGENT_TOKEN" --arg ca "$MASTER_CA_PEM" \
    '({master_url: $url, host: $host, agent_token: $token, heartbeat_interval_sec: 60} + (if $ca != "" then {master_ca_cert_pem: $ca} else {} end))' > /etc/ownline/agent.json
else
  CA_JSON_LINE=""
  if [ -n "$MASTER_CA_PEM" ]; then
    CA_ESC="$(printf '%s' "$MASTER_CA_PEM" | awk '{gsub(/\\/, "\\\\"); gsub(/"/, "\\\""); printf "%s\\n", $0}')"
    CA_JSON_LINE="$(printf '  "master_ca_cert_pem": "%s",\n' "$CA_ESC")"
  fi
  cat > /etc/ownline/agent.json <<EOF_AGENT
{
  "master_url": "${SERVER_URL}",
  "host": "${AGENT_HOST}",
  "agent_token": "${AGENT_TOKEN}",
${CA_JSON_LINE}  "heartbeat_interval_sec": 60
}
EOF_AGENT
fi
chown root:root /etc/ownline/agent.json
chmod 600 /etc/ownline/agent.json
unset AGENT_TOKEN MASTER_CA_PEM MASTER_CA_CERT_B64

cat > /etc/systemd/system/ownline-agent.service <<'EOF_AGENT_UNIT'
[Unit]
Description=OwnLine lightweight host telemetry agent
After=network-online.target sing-box.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/opt/ownline/ownlined agent --config /etc/ownline/agent.json
Restart=always
RestartSec=10
NoNewPrivileges=yes
LimitNOFILE=16384

[Install]
WantedBy=multi-user.target
EOF_AGENT_UNIT
chmod 644 /etc/systemd/system/ownline-agent.service`

const attachAgentScriptTemplate = `#!/usr/bin/env bash
# Evergreen OwnLine Agent Attach Script
set -euo pipefail
umask 077
[ "$(id -u)" = "0" ] || { echo "[ERROR] root required" >&2; exit 1; }
command -v systemctl >/dev/null 2>&1 || { echo "[ERROR] systemctl required" >&2; exit 1; }

OWNLINE_VERSION=__OWNLINE_VERSION__
SERVER_URL=__SERVER_URL__
ATTACH_TOKEN=__ATTACH_TOKEN__
AGENT_HOST=__AGENT_HOST__
AGENT_TOKEN=__AGENT_TOKEN__
MASTER_CA_CERT_B64=__MASTER_CA_CERT_B64__

case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "[ERROR] unsupported arch: $(uname -m)" >&2; unset AGENT_TOKEN ATTACH_TOKEN; exit 1 ;;
esac

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

__OWNLINED_DOWNLOAD__
unset ATTACH_TOKEN

__OWNLINED_CONFIG_AND_UNIT__

systemctl daemon-reload
systemctl enable ownline-agent
systemctl restart ownline-agent
systemctl is-active --quiet ownline-agent
echo "[INFO] ownline-agent attached for host=${AGENT_HOST}"
`

func renderAttachAgentScript(base string, rec attachTokenRecord, agentToken, caCertB64 string) string {
	dl := renderOwnlinedDownloadSnippet(`%s/join/attach-binary/%s?arch=%s`, `"$ATTACH_TOKEN"`)
	return strings.NewReplacer(
		"__OWNLINE_VERSION__", joinShellSingleQuote(CurrentVersion),
		"__SERVER_URL__", joinShellSingleQuote(base),
		"__ATTACH_TOKEN__", joinShellSingleQuote(rec.Token),
		"__AGENT_HOST__", joinShellSingleQuote(rec.Host),
		"__AGENT_TOKEN__", joinShellSingleQuote(agentToken),
		"__MASTER_CA_CERT_B64__", joinShellSingleQuote(caCertB64),
		"__OWNLINED_DOWNLOAD__", dl,
		"__OWNLINED_CONFIG_AND_UNIT__", ownlinedAgentConfigAndUnitSnippet,
	).Replace(attachAgentScriptTemplate)
}

func (s *Server) handlePostNodeAttachAgent(w http.ResponseWriter, r *http.Request, body map[string]any) {
	name := strings.TrimSpace(stringField(body, "name"))
	host := strings.TrimSpace(stringField(body, "host"))
	nodes, err := s.nodes.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *core.Node
	for i := range nodes {
		n := nodes[i]
		if (name != "" && strings.EqualFold(n.Name, name)) || (name == "" && host != "" && strings.EqualFold(n.Host, host)) {
			cp := n
			target = &cp
			break
		}
	}
	if target == nil {
		writeCodeErr(w, http.StatusNotFound, "NODE_NOT_FOUND", "node not found")
		return
	}
	if target.Local {
		writeErr(w, http.StatusBadRequest, "local master host does not need a remote agent")
		return
	}
	base := s.resolveMasterBaseURL(r.Host)
	if base == "" {
		base = joinBaseURL(r.Host)
	}
	if base == "" {
		base = "https://127.0.0.1:8443"
	}
	rec := s.attachTokens.Create(s.dataDir, target.Name, target.Host, attachTokenTTLSec)
	attachPath := "/join/attach/" + rec.Token
	resp := map[string]any{
		"ok":               true,
		"node":             target.Name,
		"host":             target.Host,
		"master_url":       base,
		"agent_registered": s.agentTokens.HasToken(target.Host),
		"token":            rec.Token,
		"attach_path":      attachPath,
		"expires_at":       rec.ExpiresAt,
		"expires_in":       rec.ExpiresAt - rec.CreatedAt,
		"command":          fmt.Sprintf("curl -fsSL --proto '=https' --proto-redir '=https' %s%s | bash", base, attachPath),
	}
	directToken, _ := body["issue_token"].(bool)
	if directToken {
		plain, ierr := s.agentTokens.Issue(target.Host, time.Now().UTC())
		if ierr != nil {
			writeErr(w, http.StatusInternalServerError, "failed issuing agent token")
			return
		}
		resp["agent_token"] = plain
		resp["agent_registered"] = true
	}
	s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "agent_attach_issued", target.Host,
		fmt.Sprintf("node=%s issue_token=%t", target.Name, directToken))
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetAttachScript(w http.ResponseWriter, r *http.Request, tok string) {
	if r.Method == http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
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
	rec, ok := s.attachTokens.ConsumeScript(s.dataDir, strings.TrimSpace(tok))
	if !ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Error: Token is invalid or expired\n"))
		return
	}
	agentToken, err := s.agentTokens.Issue(rec.Host, time.Now().UTC())
	if err != nil {
		s.attachTokens.RestoreScript(rec)
		writeErr(w, http.StatusInternalServerError, "failed issuing agent token")
		return
	}
	script := renderAttachAgentScript(base, rec, agentToken, s.loadMasterInternalCACertB64())
	s.events.Log(core.EventLevelInfo, core.EventSrcAgent, "agent_attach_fetched", rec.Host,
		fmt.Sprintf("node=%s", rec.NodeName))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(script))
}

func (s *Server) handleGetAttachBinary(w http.ResponseWriter, r *http.Request, tok string) {
	tok = strings.TrimSpace(tok)
	if _, ok := s.attachTokens.LookupBinary(s.dataDir, tok); !ok {
		writeCodeErr(w, http.StatusNotFound, "ATTACH_TOKEN_EXPIRED", "invalid or expired attach token")
		return
	}
	reqArch := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("arch")))
	if reqArch != "" && reqArch != runtime.GOARCH {
		writeCodeErr(w, http.StatusNotFound, "ARCH_MISMATCH", "master binary architecture differs from node")
		return
	}
	if r.Method != http.MethodHead {
		if _, ok := s.attachTokens.ConsumeBinary(s.dataDir, tok); !ok {
			writeCodeErr(w, http.StatusNotFound, "ATTACH_TOKEN_EXPIRED", "invalid or expired attach token")
			return
		}
	}
	serveOwnlinedBinary(w, r)
}

type cachedExeSHA256 struct {
	mu      sync.Mutex
	path    string
	mtimeNS int64
	size    int64
	sha256  string
}

var ownlinedBinaryCache cachedExeSHA256

func resolveOwnlinedExecutableSHA256() (string, string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	resolved, err := filepath.EvalSymlinks(exePath)
	if err == nil && resolved != "" {
		exePath = resolved
	}
	f, err := os.Open(exePath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	mtimeNS := fi.ModTime().UnixNano()
	size := fi.Size()

	ownlinedBinaryCache.mu.Lock()
	sumHex := ""
	if ownlinedBinaryCache.path == exePath && ownlinedBinaryCache.mtimeNS == mtimeNS && ownlinedBinaryCache.size == size && ownlinedBinaryCache.sha256 != "" {
		sumHex = ownlinedBinaryCache.sha256
	}
	ownlinedBinaryCache.mu.Unlock()

	if sumHex == "" {
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return "", "", err
		}
		sumHex = hex.EncodeToString(h.Sum(nil))
		ownlinedBinaryCache.mu.Lock()
		ownlinedBinaryCache.path = exePath
		ownlinedBinaryCache.mtimeNS = mtimeNS
		ownlinedBinaryCache.size = size
		ownlinedBinaryCache.sha256 = sumHex
		ownlinedBinaryCache.mu.Unlock()
	}
	return exePath, sumHex, nil
}

func serveOwnlinedBinary(w http.ResponseWriter, r *http.Request) {
	exePath, sumHex, err := resolveOwnlinedExecutableSHA256()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "master executable unavailable")
		return
	}
	f, err := os.Open(exePath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "master executable unreadable")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-OwnLine-Version", CurrentVersion)
	w.Header().Set("X-OwnLine-Arch", runtime.GOARCH)
	w.Header().Set("X-OwnLine-SHA256", sumHex)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, f)
}
