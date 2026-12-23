package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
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
		if strings.HasPrefix(ln, "SERVER_URL=") {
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
