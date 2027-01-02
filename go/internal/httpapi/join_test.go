package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/nodeagent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func seedExitNodeForJoin(t *testing.T, s *Server, name, host string) {
	t.Helper()
	err := s.nodes.Add(core.Node{
		Name:      name,
		Host:      host,
		Port:      443,
		Role:      "exit",
		Type:      "vless",
		UUID:      "11111111-1111-4111-8111-111111111111",
		PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		ShortID:   "a1b2c3d4",
		SNI:       "www.apple.com",
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("seed node failed: %v", err)
	}
}

func postJSONRequest(s *Server, path string, payload any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	req.Host = "panel.example.invalid:8443"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestJoinTokenAutoPairGatingAndConflict(t *testing.T) {
	s := NewServer(t.TempDir())
	seedExitNodeForJoin(t, s, "us-exit-1", "203.0.113.10")
	seedExitNodeForJoin(t, s, "jp-exit-2", "203.0.113.20")

	// Relay without auto_pair and without landing selector must NOT auto-bind landing.
	rec := postJSONRequest(s, "/api/node/join-token", map[string]any{
		"name": "cn-relay-1",
		"role": "relay",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	tok, _ := resp["token"].(string)
	if len(tok) != 64 {
		t.Fatalf("expected 64-hex token, got %q", tok)
	}
	if resp["join_path"] != "/join/"+tok {
		t.Fatalf("expected join_path=/join/%s, got %v", tok, resp["join_path"])
	}
	if resp["landing"] != nil {
		t.Fatalf("expected nil landing when auto_pair omitted, got %#v", resp["landing"])
	}
	cmd, _ := resp["command"].(string)
	if !strings.Contains(cmd, "https://panel.example.invalid:8443/join/"+tok) {
		t.Fatalf("unexpected command: %q", cmd)
	}

	// Relay with auto_pair=true resolves first eligible exit node.
	rec = postJSONRequest(s, "/api/node/join-token", map[string]any{
		"name":      "cn-relay-auto",
		"role":      "relay",
		"auto_pair": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("auto_pair expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	landing, _ := resp["landing"].(map[string]any)
	if landing == nil || landing["name"] != "us-exit-1" {
		t.Fatalf("expected landing us-exit-1, got %#v", resp["landing"])
	}

	// Relay with explicit landing_name selects that exact exit.
	rec = postJSONRequest(s, "/api/node/join-token", map[string]any{
		"name":         "cn-relay-jp",
		"role":         "relay",
		"landing_name": "jp-exit-2",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit landing expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	landing, _ = resp["landing"].(map[string]any)
	if landing == nil || landing["name"] != "jp-exit-2" {
		t.Fatalf("expected landing jp-exit-2, got %#v", resp["landing"])
	}

	// Duplicate node name returns 409 Conflict early (case-insensitive).
	for _, dup := range []string{"us-exit-1", "US-EXIT-1"} {
		rec = postJSONRequest(s, "/api/node/join-token", map[string]any{
			"name": dup,
			"role": "exit",
		})
		if rec.Code != http.StatusConflict {
			t.Fatalf("duplicate name %q expected 409, got %d: %s", dup, rec.Code, rec.Body.String())
		}
	}
}

func TestGetJoinScriptHardenedAndValidBash(t *testing.T) {
	s := NewServer(t.TempDir())
	seedExitNodeForJoin(t, s, "us-exit-1", "203.0.113.10")

	// Exit node token on port 443.
	rec := postJSONRequest(s, "/api/node/join-token", map[string]any{
		"name": "sg-exit-2",
		"role": "exit",
		"port": 443,
	})
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	joinPath := resp["join_path"].(string)

	getReq := httptest.NewRequest(http.MethodGet, joinPath, nil)
	getReq.Host = "panel.example.invalid:8443"
	getRec := httptest.NewRecorder()
	s.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET %s expected 200, got %d: %s", joinPath, getRec.Code, getRec.Body.String())
	}
	script := getRec.Body.String()
	for _, forbidden := range []string{"admin.service", "caddy", "/api/node/join"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("join script must not contain %q", forbidden)
		}
	}
	if !strings.Contains(script, "LISTEN_PORT=443\n") {
		t.Fatalf("expected exit join script to bind LISTEN_PORT=443")
	}
	for _, ln := range strings.Split(script, "\n") {
		if strings.HasPrefix(ln, "SERVER_URL=") ||
			strings.HasPrefix(ln, "JOIN_TOKEN=") ||
			strings.HasPrefix(ln, "SHA256_AMD64=") ||
			strings.HasPrefix(ln, "SHA256_ARM64=") ||
			strings.HasPrefix(ln, "MASTER_CA_CERT_B64=") {
			continue
		}
		if strings.Contains(ln, "8443") {
			t.Fatalf("join script must not bind or reference port 8443 outside SERVER_URL: %s", ln)
		}
	}
	for _, required := range []string{
		"NODE_CONFLICT",
		"/etc/sing-box",
		"sha256sum",
		"generate reality-keypair",
		"/opt/sing-box/config.json",
		"config_sha256",
		"--data-binary @-",
		"${SERVER_URL}/join/register",
		"JOIN_TOKEN_EXPIRED",
		"-w '%{http_code}'",
		"/etc/sing-box/.evergreen-provenance.json",
		"chmod 600 /etc/sing-box/.evergreen-provenance.json",
		"/opt/sing-box/sing-box check -c /opt/sing-box/config.json",
		"ExecStart=/opt/sing-box/sing-box run -c /opt/sing-box/config.json",
		"ConditionPathExists=!/var/lib/ownline/quota-paused",
		"AmbientCapabilities=CAP_NET_BIND_SERVICE",
		"CapabilityBoundingSet=CAP_NET_BIND_SERVICE",
		"systemctl enable --now sing-box",
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("join script missing required snippet %q", required)
		}
	}
	if strings.Contains(script, "cat > /etc/sing-box/config.json") {
		t.Fatal("join script must write canonical config to /opt/sing-box/config.json, not /etc/sing-box/config.json")
	}
	// Verify curl invocation does not pass token in argv.
	for _, ln := range strings.Split(script, "\n") {
		if strings.Contains(ln, "curl ") && (strings.Contains(ln, "JOIN_TOKEN") || strings.Contains(ln, "REG_PAYLOAD")) {
			// Allow printf piping REG_PAYLOAD on stdin; ensure curl args after "curl" do not include token vars.
			afterCurl := ln[strings.Index(ln, "curl "):]
			if strings.Contains(afterCurl, "JOIN_TOKEN") || strings.Contains(afterCurl, "REG_PAYLOAD") {
				t.Fatalf("curl argv must not contain token or payload variable: %s", ln)
			}
		}
	}
	if bashBin, err := exec.LookPath("bash"); err == nil {
		cmd := exec.Command(bashBin, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bash -n failed on join script: %v\n%s", err, string(out))
		}
	}

	// Relay node with auto_pair includes landing-out outbound.
	relayTokRec := postJSONRequest(s, "/api/node/join-token", map[string]any{
		"name":      "cn-relay-1",
		"role":      "relay",
		"auto_pair": true,
	})
	var relayResp map[string]any
	_ = json.Unmarshal(relayTokRec.Body.Bytes(), &relayResp)
	rGet := httptest.NewRequest(http.MethodGet, relayResp["join_path"].(string), nil)
	rGet.Host = "panel.example.invalid:8443"
	rRec := httptest.NewRecorder()
	s.ServeHTTP(rRec, rGet)
	if rRec.Code != http.StatusOK {
		t.Fatalf("relay script expected 200, got %d", rRec.Code)
	}
	if !strings.Contains(rRec.Body.String(), `"tag":"landing-out"`) || !strings.Contains(rRec.Body.String(), `"final": "landing-out"`) {
		t.Fatalf("relay join script missing landing-out outbound")
	}

	// Invalid token returns 404.
	badRec := httptest.NewRecorder()
	s.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/join/"+strings.Repeat("0", 64), nil))
	if badRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown token, got %d", badRec.Code)
	}
}

func TestPostNodeJoinValidationBeforeConsumeAndProvenance(t *testing.T) {
	dir := t.TempDir()
	const origSubToken = "deadbeefcafebabe0123456789abcdef"
	if err := store.DumpJSON(filepath.Join(dir, "settings.json"), map[string]any{
		"domain":    "panel.example.invalid",
		"sub_token": origSubToken,
	}); err != nil {
		t.Fatal(err)
	}
	s := NewServer(dir)
	seedExitNodeForJoin(t, s, "existing-exit", "203.0.113.1")

	// Also confirm /join/register works when initial-password marker is present.
	if err := os.WriteFile(filepath.Join(dir, ".initial-password-required"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	tokRec := s.joinTokens.Create("sg-exit-2", "exit", 443, nil, 900)

	// Invalid host must fail 400 WITHOUT consuming the token.
	badPayloads := []map[string]any{
		{"token": tokRec.Token, "host": "bad host\n", "port": 443, "uuid": "22222222-2222-4222-8222-222222222222", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", "sid": "1234abcd"},
		{"token": tokRec.Token, "host": "203.0.113.20", "port": 443, "uuid": "not-a-uuid", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", "sid": "1234abcd"},
		{"token": tokRec.Token, "host": "203.0.113.20", "port": 443, "uuid": "22222222-2222-4222-8222-222222222222", "pbk": "bad", "sid": "1234abcd"},
		{"token": tokRec.Token, "host": "203.0.113.20", "port": 443, "uuid": "22222222-2222-4222-8222-222222222222", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", "sid": "abc"},
		{"token": tokRec.Token, "host": "203.0.113.20", "port": 443, "uuid": "22222222-2222-4222-8222-222222222222", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", "sid": "1234abcd", "config_sha256": "xyz"},
	}
	for i, bp := range badPayloads {
		rec := postJSONRequest(s, "/join/register", bp)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("case %d expected 400, got %d: %s", i, rec.Code, rec.Body.String())
		}
	}

	// Duplicate name check must fail 409 WITHOUT consuming the token.
	dupTok := s.joinTokens.Create("existing-exit", "exit", 443, nil, 900)
	dupRec := postJSONRequest(s, "/join/register", map[string]any{
		"token": dupTok.Token,
		"host":  "203.0.113.20",
		"port":  443,
		"uuid":  "22222222-2222-4222-8222-222222222222",
		"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid":   "1234abcd",
	})
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate name expected 409, got %d: %s", dupRec.Code, dupRec.Body.String())
	}
	if _, stillAlive := s.joinTokens.Lookup(dupTok.Token, false); !stillAlive {
		t.Fatal("duplicate name failure must not consume join token")
	}

	// Valid registration with original tokRec (proving earlier 400s did not consume it).
	cfgSHA := strings.Repeat("a", 64)
	okRec := postJSONRequest(s, "/join/register", map[string]any{
		"token":         tokRec.Token,
		"host":          "203.0.113.20",
		"port":          443,
		"uuid":          "22222222-2222-4222-8222-222222222222",
		"pbk":           "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid":           "1234abcd",
		"config_sha256": cfgSHA,
	})
	if okRec.Code != http.StatusOK {
		t.Fatalf("valid join expected 200, got %d: %s", okRec.Code, okRec.Body.String())
	}
	var out struct {
		OK            bool                `json:"ok"`
		Node          core.Node           `json:"node"`
		Provenance    provenance.Manifest `json:"provenance"`
		ProvenanceB64 string              `json:"provenance_b64"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Node.Name != "sg-exit-2" || out.Node.Source != "reverse_join" {
		t.Fatalf("unexpected join response: %+v", out)
	}
	if out.ProvenanceB64 == "" {
		t.Fatal("expected provenance_b64 in join response")
	}
	decodedProv, err := base64.StdEncoding.DecodeString(out.ProvenanceB64)
	if err != nil {
		t.Fatalf("invalid provenance_b64: %v", err)
	}
	var manifestFromB64 provenance.Manifest
	if err := json.Unmarshal(decodedProv, &manifestFromB64); err != nil || manifestFromB64.Signature != out.Provenance.Signature {
		t.Fatalf("decoded provenance_b64 mismatch: %+v err=%v", manifestFromB64, err)
	}
	secret, err := provenance.LoadMasterSecret(dir, false)
	if err != nil {
		t.Fatalf("load master secret failed: %v", err)
	}
	if ok, reason := provenance.VerifyProvenance(out.Provenance, secret); !ok {
		t.Fatalf("provenance verification failed: %s", reason)
	}
	if out.Provenance.ConfigSHA256 != cfgSHA || out.Provenance.NodeID != "203.0.113.20" {
		t.Fatalf("unexpected provenance manifest: %+v", out.Provenance)
	}

	// Sub token unchanged and node count incremented via NodeManager.
	settings, err := s.settings.LoadSettings()
	if err != nil || settings["sub_token"] != origSubToken {
		t.Fatalf("sub_token mutated: got %v err=%v", settings["sub_token"], err)
	}
	nodes, err := s.nodes.List()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d (err=%v)", len(nodes), err)
	}

	// Reused token returns 404 JOIN_TOKEN_EXPIRED.
	reuseRec := postJSONRequest(s, "/join/register", map[string]any{
		"token": tokRec.Token,
		"host":  "203.0.113.21",
		"port":  443,
		"uuid":  "33333333-3333-4333-8333-333333333333",
		"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid":   "1234abcd",
	})
	if reuseRec.Code != http.StatusNotFound || !strings.Contains(reuseRec.Body.String(), "JOIN_TOKEN_EXPIRED") {
		t.Fatalf("reused token expected 404 JOIN_TOKEN_EXPIRED, got %d: %s", reuseRec.Code, reuseRec.Body.String())
	}

	// Expired token returns 404 JOIN_TOKEN_EXPIRED.
	expTok := s.joinTokens.Create("expired-node", "exit", 443, nil, 60)
	s.joinTokens.mu.Lock()
	r := s.joinTokens.tokens[expTok.Token]
	r.ExpiresAt = time.Now().Unix() - 1
	s.joinTokens.tokens[expTok.Token] = r
	s.joinTokens.mu.Unlock()
	expRec := postJSONRequest(s, "/join/register", map[string]any{
		"token": expTok.Token,
		"host":  "203.0.113.22",
		"port":  443,
		"uuid":  "44444444-4444-4444-8444-444444444444",
		"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid":   "1234abcd",
	})
	if expRec.Code != http.StatusNotFound || !strings.Contains(expRec.Body.String(), "JOIN_TOKEN_EXPIRED") {
		t.Fatalf("expired token expected 404 JOIN_TOKEN_EXPIRED, got %d: %s", expRec.Code, expRec.Body.String())
	}
}

func TestJoinHardeningEmptyHostFallbackOrderAndMultiRelayAutoPair(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	seedExitNodeForJoin(t, s, "us-exit-1", "203.0.113.10")

	// 1. Join script must not fall back to private LAN hostname -I, must write systemd unit + ufw allow BEFORE /join/register.
	tokRec := s.joinTokens.Create("cn-relay-2", "relay", 8443, nil, 900)
	req := httptest.NewRequest(http.MethodGet, "/join/"+tokRec.Token, nil)
	req.Host = "panel.example.invalid:8443"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET join script expected 200, got %d", rec.Code)
	}
	script := rec.Body.String()
	if strings.Contains(script, "hostname -I") {
		t.Fatal("join script must not fall back to private LAN IP via hostname -I")
	}
	unitIdx := strings.Index(script, "/etc/systemd/system/sing-box.service")
	ufwIdx := strings.Index(script, "ufw allow")
	regIdx := strings.Index(script, "${SERVER_URL}/join/register")
	if unitIdx < 0 || ufwIdx < 0 || regIdx < 0 || unitIdx > regIdx || ufwIdx > regIdx {
		t.Fatalf("expected systemd unit (%d) and ufw allow (%d) before /join/register (%d)", unitIdx, ufwIdx, regIdx)
	}

	// 2. Empty host in /join/register falls back to caller's public RemoteAddr.
	b, _ := json.Marshal(map[string]any{
		"token": tokRec.Token,
		"host":  "",
		"port":  8443,
		"uuid":  "55555555-5555-4555-8555-555555555555",
		"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid":   "1234abcd",
	})
	jreq := httptest.NewRequest(http.MethodPost, "/join/register", bytes.NewReader(b))
	jreq.Host = "panel.example.invalid:8443"
	jreq.RemoteAddr = "198.51.100.77:54321"
	jreq.Header.Set("Content-Type", "application/json")
	jrec := httptest.NewRecorder()
	s.ServeHTTP(jrec, jreq)
	if jrec.Code != http.StatusOK {
		t.Fatalf("empty host fallback expected 200, got %d: %s", jrec.Code, jrec.Body.String())
	}
	n2, found, err := s.nodes.Get("cn-relay-2")
	if err != nil || !found || n2.Host != "198.51.100.77" {
		t.Fatalf("expected caller RemoteAddr 198.51.100.77, got %+v (found=%v err=%v)", n2, found, err)
	}

	// 3. Multi-relay AutoPairRelayFor targets the explicitly named relay instead of the first relay.
	if err := s.nodes.Add(core.Node{
		Name: "cn-relay-1", Host: "198.51.100.66", Port: 8443, Role: "relay", Type: "vless",
		UUID: "66666666-6666-4666-8666-666666666666", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		ShortID: "abcd1234", SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	// Ensure cn-relay-1 is first and cn-relay-2 is second, then auto-pair specifically cn-relay-2.
	nodes, _ := s.nodes.List()
	reordered := []core.Node{}
	for _, want := range []string{"us-exit-1", "cn-relay-1", "cn-relay-2"} {
		for _, n := range nodes {
			if n.Name == want {
				reordered = append(reordered, n)
			}
		}
	}
	if err := s.nodes.SaveAll(reordered); err != nil {
		t.Fatal(err)
	}
	pairRec := postJSONRequest(s, "/api/relay/auto-pair", map[string]any{"name": "cn-relay-2"})
	if pairRec.Code != http.StatusOK {
		t.Fatalf("auto-pair expected 200, got %d: %s", pairRec.Code, pairRec.Body.String())
	}
	var pairResp map[string]any
	_ = json.Unmarshal(pairRec.Body.Bytes(), &pairResp)
	if pairResp["paired"] != true || pairResp["node"] != "cn-relay-2" {
		t.Fatalf("expected cn-relay-2 paired, got %+v", pairResp)
	}
	r1, _, _ := s.nodes.Get("cn-relay-1")
	r2, _, _ := s.nodes.Get("cn-relay-2")
	if r1.Landing != nil {
		t.Fatalf("cn-relay-1 must remain untouched, got landing=%+v", r1.Landing)
	}
	if r2.Landing == nil || r2.Landing.Host != "203.0.113.10" {
		t.Fatalf("cn-relay-2 expected landing 203.0.113.10, got %+v", r2.Landing)
	}
}

func TestJoinAgentBinaryInstallUnitAndTokenIssuance(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	tokRec := s.joinTokens.Create("sg-agent-1", "exit", 443, nil, 900)

	// 1. Join script installs ownlined + ownline-agent.service with SHA256 verification and release fallback.
	getReq := httptest.NewRequest(http.MethodGet, "/join/"+tokRec.Token, nil)
	getReq.Host = "panel.example.invalid:8443"
	getRec := httptest.NewRecorder()
	s.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET join script expected 200, got %d: %s", getRec.Code, getRec.Body.String())
	}
	script := getRec.Body.String()
	for _, required := range []string{
		"OWNLINE_VERSION='" + CurrentVersion + "'",
		"/join/agent/binary?token=%s&arch=%s",
		"x-ownline-sha256:",
		"https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/${OWNLINE_VERSION}",
		"SHA256SUMS.txt",
		"ownlined-linux-${ARCH}",
		"/opt/ownline/ownlined",
		"chmod 755 /opt/ownline/ownlined.new",
		"/etc/ownline/agent.json",
		"chown root:root /etc/ownline/agent.json",
		"chmod 600 /etc/ownline/agent.json",
		"unset AGENT_TOKEN",
		"unset JOIN_TOKEN",
		"/etc/systemd/system/ownline-agent.service",
		"ExecStart=/opt/ownline/ownlined agent --config /etc/ownline/agent.json",
		"Restart=always",
		"RestartSec=10",
		"After=network-online.target sing-box.service",
		"systemctl enable ownline-agent",
		"systemctl restart ownline-agent",
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("join script missing required agent snippet %q", required)
		}
	}
	for _, forbidden := range []string{"caddy.service", "admin.service", "InsecureSkipVerify", "/etc/timezone", "/etc/localtime", "--insecure"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("join script must not contain %q", forbidden)
		}
	}
	dlIdx := strings.Index(script, "/join/agent/binary")
	regIdx := strings.Index(script, "${SERVER_URL}/join/register")
	cfgIdx := strings.Index(script, "cat > /etc/ownline/agent.json")
	if dlIdx < 0 || regIdx < 0 || cfgIdx < 0 || dlIdx > regIdx || cfgIdx < regIdx {
		t.Fatalf("expected binary download (%d) before /join/register (%d) and agent.json (%d) after /join/register", dlIdx, regIdx, cfgIdx)
	}
	if bashBin, err := exec.LookPath("bash"); err == nil {
		cmd := exec.Command(bashBin, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bash -n failed on join script: %v\n%s", err, string(out))
		}
	}

	// 2. Binary download endpoint checks arch and serves X-OwnLine-SHA256 without consuming join token.
	wrongArch := "arm64"
	if runtime.GOARCH == "arm64" {
		wrongArch = "amd64"
	}
	missReq := httptest.NewRequest(http.MethodGet, "/join/agent/binary?token="+tokRec.Token+"&arch="+wrongArch, nil)
	missRec := httptest.NewRecorder()
	s.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound || !strings.Contains(missRec.Body.String(), "ARCH_MISMATCH") {
		t.Fatalf("expected 404 ARCH_MISMATCH for cross-arch binary, got %d: %s", missRec.Code, missRec.Body.String())
	}

	binReq := httptest.NewRequest(http.MethodGet, "/join/agent/binary?token="+tokRec.Token+"&arch="+runtime.GOARCH, nil)
	binRec := httptest.NewRecorder()
	s.ServeHTTP(binRec, binReq)
	if binRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for same-arch binary, got %d: %s", binRec.Code, binRec.Body.String())
	}
	sum := sha256.Sum256(binRec.Body.Bytes())
	if got, want := strings.ToLower(binRec.Header().Get("X-OwnLine-SHA256")), hex.EncodeToString(sum[:]); got == "" || got != want {
		t.Fatalf("X-OwnLine-SHA256 mismatch: got=%q want=%q", got, want)
	}

	// 3. /join/register succeeds, returns agent_token once, never writes it into nodes.json, and heartbeat works.
	regRec := postJSONRequest(s, "/join/register", map[string]any{
		"token": tokRec.Token,
		"host":  "198.51.100.88",
		"port":  443,
		"uuid":  "77777777-7777-4777-8777-777777777777",
		"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid":   "1234abcd",
	})
	if regRec.Code != http.StatusOK {
		t.Fatalf("register expected 200, got %d: %s", regRec.Code, regRec.Body.String())
	}
	var regResp struct {
		OK         bool      `json:"ok"`
		Node       core.Node `json:"node"`
		AgentHost  string    `json:"agent_host"`
		AgentToken string    `json:"agent_token"`
	}
	if err := json.Unmarshal(regRec.Body.Bytes(), &regResp); err != nil {
		t.Fatal(err)
	}
	if !regResp.OK || len(regResp.AgentToken) != 64 || regResp.AgentHost != "198.51.100.88" {
		t.Fatalf("expected 64-hex agent_token and agent_host, got ok=%v len=%d host=%q", regResp.OK, len(regResp.AgentToken), regResp.AgentHost)
	}
	nodesRaw, err := os.ReadFile(filepath.Join(dir, "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(nodesRaw), regResp.AgentToken) {
		t.Fatal("SECURITY VIOLATION: plaintext agent_token persisted in nodes.json")
	}
	if ok, err := s.agentTokens.Verify("198.51.100.88", regResp.AgentToken); err != nil || !ok {
		t.Fatalf("issued agent_token failed verification: ok=%v err=%v", ok, err)
	}

	hbBody, _ := json.Marshal(nodeagent.HeartbeatRequest{Host: "198.51.100.88", Seq: 1, TxDeltaBytes: 1024, SingBoxActive: true})
	hbReq := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/agent/heartbeat", bytes.NewReader(hbBody))
	hbReq.Header.Set("Content-Type", "application/json")
	hbReq.Header.Set("Authorization", "Bearer "+regResp.AgentToken)
	hbReq.Header.Set("X-OwnLine-Host", "198.51.100.88")
	hbRec := httptest.NewRecorder()
	s.ServeHTTP(hbRec, hbReq)
	if hbRec.Code != http.StatusOK {
		t.Fatalf("heartbeat with joined agent_token expected 200, got %d: %s", hbRec.Code, hbRec.Body.String())
	}
}

func TestNodeAttachAgentScriptAndSingleUse(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	other := NewServer(t.TempDir())
	if err := s.nodes.AddBatch([]core.Node{
		{
			Name: "master-local", Host: "203.0.113.1", Port: 443, Role: "exit", Type: "vless",
			UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
			ShortID: "a1b2c3d4", SNI: "www.apple.com", Enabled: true, Local: true,
		},
		{
			Name: "legacy-remote", Host: "198.51.100.55", Port: 443, Role: "exit", Type: "vless",
			UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
			ShortID: "b1c2d3e4", SNI: "www.apple.com", Enabled: true, Source: "reverse_join",
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Reject local node.
	localRec := postJSONRequest(s, "/api/node/attach-agent", map[string]any{"name": "master-local"})
	if localRec.Code != http.StatusBadRequest {
		t.Fatalf("local node attach expected 400, got %d: %s", localRec.Code, localRec.Body.String())
	}
	// Unknown node returns 404.
	missingRec := postJSONRequest(s, "/api/node/attach-agent", map[string]any{"name": "does-not-exist"})
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("missing node attach expected 404, got %d: %s", missingRec.Code, missingRec.Body.String())
	}

	// Issue one-time attach command without exposing agent_token in JSON.
	rec := postJSONRequest(s, "/api/node/attach-agent", map[string]any{"name": "legacy-remote"})
	if rec.Code != http.StatusOK {
		t.Fatalf("attach-agent expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["ok"] != true || resp["node"] != "legacy-remote" || resp["host"] != "198.51.100.55" || resp["master_url"] != "https://panel.example.invalid:8443" {
		t.Fatalf("unexpected attach-agent metadata: %+v", resp)
	}
	if resp["agent_registered"] != false {
		t.Fatalf("expected agent_registered=false before fetch, got %v", resp["agent_registered"])
	}
	if _, leaked := resp["agent_token"]; leaked {
		t.Fatal("attach-agent must not return agent_token unless issue_token=true")
	}
	tok, _ := resp["token"].(string)
	attachPath, _ := resp["attach_path"].(string)
	cmd, _ := resp["command"].(string)
	wantCmd := "curl -fsSL --proto '=https' --proto-redir '=https' https://panel.example.invalid:8443" + attachPath + " | bash"
	if len(tok) != 64 || attachPath != "/join/attach/"+tok || cmd != wantCmd {
		t.Fatalf("unexpected attach command/path: tok=%q path=%q cmd=%q", tok, attachPath, cmd)
	}

	// Cross-server isolation: another Server instance must reject this attach token.
	crossReq := httptest.NewRequest(http.MethodGet, attachPath, nil)
	crossReq.Host = "panel.example.invalid:8443"
	crossRec := httptest.NewRecorder()
	other.ServeHTTP(crossRec, crossReq)
	if crossRec.Code != http.StatusNotFound {
		t.Fatalf("cross-server attach fetch expected 404, got %d", crossRec.Code)
	}

	// HEAD must not consume the attach script token.
	headReq := httptest.NewRequest(http.MethodHead, attachPath, nil)
	headReq.Host = "panel.example.invalid:8443"
	headRec := httptest.NewRecorder()
	s.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD attach script expected 405, got %d", headRec.Code)
	}

	// First GET returns hardened bash script that never touches sing-box config/UUID/service.
	sReq := httptest.NewRequest(http.MethodGet, attachPath, nil)
	sReq.Host = "panel.example.invalid:8443"
	sRec := httptest.NewRecorder()
	s.ServeHTTP(sRec, sReq)
	if sRec.Code != http.StatusOK {
		t.Fatalf("GET %s expected 200, got %d: %s", attachPath, sRec.Code, sRec.Body.String())
	}
	script := sRec.Body.String()
	for _, required := range []string{
		"/join/attach-binary/%s?arch=%s",
		"x-ownline-sha256:",
		"SHA256SUMS.txt",
		"/opt/ownline/ownlined",
		"/etc/ownline/agent.json",
		"chown root:root /etc/ownline/agent.json",
		"chmod 600 /etc/ownline/agent.json",
		"unset AGENT_TOKEN",
		"unset ATTACH_TOKEN",
		"/etc/systemd/system/ownline-agent.service",
		"systemctl enable ownline-agent",
		"systemctl restart ownline-agent",
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("attach script missing required snippet %q", required)
		}
	}
	for _, forbidden := range []string{
		"/opt/sing-box/config.json",
		"generate uuid",
		"reality-keypair",
		"systemctl enable --now sing-box",
		"systemctl restart sing-box",
		"systemctl stop sing-box",
		"systemctl start sing-box",
		"caddy",
		"admin.service",
		"InsecureSkipVerify",
		"/etc/timezone",
		"/etc/localtime",
		"--insecure",
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("attach script must not contain %q", forbidden)
		}
	}
	for _, ln := range strings.Split(script, "\n") {
		if strings.HasPrefix(ln, "SERVER_URL=") ||
			strings.HasPrefix(ln, "ATTACH_TOKEN=") ||
			strings.HasPrefix(ln, "AGENT_TOKEN=") ||
			strings.HasPrefix(ln, "MASTER_CA_CERT_B64=") {
			continue
		}
		if strings.Contains(ln, "8443") {
			t.Fatalf("attach script must not reference port 8443 outside SERVER_URL: %s", ln)
		}
	}
	if bashBin, err := exec.LookPath("bash"); err == nil {
		bcmd := exec.Command(bashBin, "-n")
		bcmd.Stdin = strings.NewReader(script)
		if out, err := bcmd.CombinedOutput(); err != nil {
			t.Fatalf("bash -n failed on attach script: %v\n%s", err, string(out))
		}
	}

	// Second GET returns 404 (single-use).
	sReq2 := httptest.NewRequest(http.MethodGet, attachPath, nil)
	sReq2.Host = "panel.example.invalid:8443"
	sRec2 := httptest.NewRecorder()
	s.ServeHTTP(sRec2, sReq2)
	if sRec2.Code != http.StatusNotFound {
		t.Fatalf("second GET attach script expected 404, got %d", sRec2.Code)
	}

	// Attach binary download: cross-arch 404 without consuming, same-arch 200 with SHA256, second GET 404.
	wrongArch := "arm64"
	if runtime.GOARCH == "arm64" {
		wrongArch = "amd64"
	}
	bMiss := httptest.NewRecorder()
	s.ServeHTTP(bMiss, httptest.NewRequest(http.MethodGet, "/join/attach-binary/"+tok+"?arch="+wrongArch, nil))
	if bMiss.Code != http.StatusNotFound || !strings.Contains(bMiss.Body.String(), "ARCH_MISMATCH") {
		t.Fatalf("cross-arch attach binary expected 404 ARCH_MISMATCH, got %d: %s", bMiss.Code, bMiss.Body.String())
	}
	bHit := httptest.NewRecorder()
	s.ServeHTTP(bHit, httptest.NewRequest(http.MethodGet, "/join/attach-binary/"+tok+"?arch="+runtime.GOARCH, nil))
	if bHit.Code != http.StatusOK {
		t.Fatalf("same-arch attach binary expected 200, got %d: %s", bHit.Code, bHit.Body.String())
	}
	sum := sha256.Sum256(bHit.Body.Bytes())
	if got, want := strings.ToLower(bHit.Header().Get("X-OwnLine-SHA256")), hex.EncodeToString(sum[:]); got == "" || got != want {
		t.Fatalf("attach binary X-OwnLine-SHA256 mismatch: got=%q want=%q", got, want)
	}
	bReuse := httptest.NewRecorder()
	s.ServeHTTP(bReuse, httptest.NewRequest(http.MethodGet, "/join/attach-binary/"+tok+"?arch="+runtime.GOARCH, nil))
	if bReuse.Code != http.StatusNotFound {
		t.Fatalf("second GET attach binary expected 404, got %d", bReuse.Code)
	}

	// Verify agent_token from script works on heartbeat and never leaks into nodes.json.
	var issuedTok string
	for _, ln := range strings.Split(script, "\n") {
		if strings.HasPrefix(ln, "AGENT_TOKEN='") && strings.HasSuffix(ln, "'") {
			issuedTok = strings.TrimSuffix(strings.TrimPrefix(ln, "AGENT_TOKEN='"), "'")
			break
		}
	}
	if len(issuedTok) != 64 {
		t.Fatalf("expected 64-hex AGENT_TOKEN in attach script, got len=%d", len(issuedTok))
	}
	nodesRaw, _ := os.ReadFile(filepath.Join(dir, "nodes.json"))
	if strings.Contains(string(nodesRaw), issuedTok) {
		t.Fatal("SECURITY VIOLATION: plaintext agent_token persisted in nodes.json")
	}
	hbBody, _ := json.Marshal(nodeagent.HeartbeatRequest{Host: "198.51.100.55", Seq: 1, RxDeltaBytes: 512, SingBoxActive: true})
	hbReq := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/agent/heartbeat", bytes.NewReader(hbBody))
	hbReq.Header.Set("Content-Type", "application/json")
	hbReq.Header.Set("Authorization", "Bearer "+issuedTok)
	hbReq.Header.Set("X-OwnLine-Host", "198.51.100.55")
	hbRec := httptest.NewRecorder()
	s.ServeHTTP(hbRec, hbReq)
	if hbRec.Code != http.StatusOK {
		t.Fatalf("heartbeat with attached agent_token expected 200, got %d: %s", hbRec.Code, hbRec.Body.String())
	}

	// Backward compat: issue_token=true still returns agent_token and marks agent_registered=true.
	compatRec := postJSONRequest(s, "/api/node/attach-agent", map[string]any{"name": "legacy-remote", "issue_token": true})
	if compatRec.Code != http.StatusOK {
		t.Fatalf("attach-agent issue_token expected 200, got %d: %s", compatRec.Code, compatRec.Body.String())
	}
	var compatResp map[string]any
	_ = json.Unmarshal(compatRec.Body.Bytes(), &compatResp)
	if tokCompat, _ := compatResp["agent_token"].(string); len(tokCompat) != 64 || compatResp["agent_registered"] != true {
		t.Fatalf("expected backward-compat agent_token and agent_registered=true, got %+v", compatResp)
	}

	// Expired attach token returns 404.
	expRec := s.attachTokens.Create(dir, "legacy-remote", "198.51.100.55", 60)
	s.attachTokens.mu.Lock()
	r := s.attachTokens.tokens[expRec.Token]
	r.ExpiresAt = time.Now().Unix() - 1
	s.attachTokens.tokens[expRec.Token] = r
	s.attachTokens.mu.Unlock()
	expGet := httptest.NewRecorder()
	expReq := httptest.NewRequest(http.MethodGet, "/join/attach/"+expRec.Token, nil)
	expReq.Host = "panel.example.invalid:8443"
	s.ServeHTTP(expGet, expReq)
	if expGet.Code != http.StatusNotFound {
		t.Fatalf("expired attach token expected 404, got %d", expGet.Code)
	}
}

func TestOwnlinedDownloadHardeningAndLoopbackMasterURLResolution(t *testing.T) {
	dir := t.TempDir()
	s := NewServer(dir)
	if _, err := s.settings.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
		cur["domain"] = "vpn.example.com"
		return cur, nil
	}); err != nil {
		t.Fatal(err)
	}
	seedExitNodeForJoin(t, s, "remote-loopback-test", "198.51.100.77")

	// 1. Both renderAttachAgentScript and renderJoinScript include CA pinning via curl -K - stdin
	//    and China mirror fallback with strict SHA256 verification.
	fakeCA := base64.StdEncoding.EncodeToString([]byte("-----BEGIN CERTIFICATE-----\nFAKECA\n-----END CERTIFICATE-----\n"))
	attachScript := renderAttachAgentScript(
		"https://vpn.example.com:8443",
		attachTokenRecord{Token: strings.Repeat("a", 64), Host: "198.51.100.77"},
		strings.Repeat("b", 64),
		fakeCA,
	)
	joinRec := s.joinTokens.Create("mirror-join-test", "exit", 443, nil, 900)
	deps, err := contracts.LoadDependencies()
	if err != nil {
		t.Fatal(err)
	}
	joinScript := renderJoinScript("https://vpn.example.com:8443", joinRec, deps.Components["sing-box"], fakeCA)

	for label, script := range map[string]string{
		"attach": attachScript,
		"join":   joinScript,
	} {
		for _, required := range []string{
			"MASTER_CA_CERT_B64=",
			`cacert = \"$TMP/master-ca-bundle.crt\"`,
			"/etc/ssl/certs/ca-certificates.crt",
			"for PFX in '' 'https://ghproxy.net/' 'https://ghfast.top/'; do",
			"${PFX}${OWNLINE_REL_BASE}/SHA256SUMS.txt",
			"${PFX}${OWNLINE_REL_BASE}/${OWNLINE_ASSET}",
			`gsub(/^\.\//, "", $2)`,
			`rm -f "$TMP/ownlined"`,
		} {
			if !strings.Contains(script, required) {
				t.Fatalf("%s script missing required hardening snippet %q", label, required)
			}
		}
		for _, forbidden := range []string{"--insecure", "InsecureSkipVerify"} {
			if strings.Contains(script, forbidden) {
				t.Fatalf("%s script must not contain %q", label, forbidden)
			}
		}
		if bashBin, err := exec.LookPath("bash"); err == nil {
			cmd := exec.Command(bashBin, "-n")
			cmd.Stdin = strings.NewReader(script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s script bash -n failed: %v\n%s", label, err, string(out))
			}
		}
	}

	// 2. POST /api/node/join-token and POST /api/node/attach-agent resolve settings.domain
	//    when accessed via loopback Host (e.g. 127.0.0.1:8099 behind a tunnel/proxy).
	for _, tc := range []struct {
		path string
		body map[string]any
		want string
	}{
		{
			path: "/api/node/join-token",
			body: map[string]any{"name": "lb-join-1", "role": "exit"},
			want: "https://vpn.example.com:8443/join/",
		},
		{
			path: "/api/node/attach-agent",
			body: map[string]any{"name": "remote-loopback-test"},
			want: "https://vpn.example.com:8443/join/attach/",
		},
	} {
		rawBody, _ := json.Marshal(tc.body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8099"+tc.path, bytes.NewReader(rawBody))
		req.Host = "127.0.0.1:8099"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:8099")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s via loopback failed: %d %s", tc.path, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		cmdStr, _ := out["command"].(string)
		if !strings.Contains(cmdStr, tc.want) {
			t.Fatalf("POST %s via loopback expected command containing %q, got %q", tc.path, tc.want, cmdStr)
		}
	}
}
