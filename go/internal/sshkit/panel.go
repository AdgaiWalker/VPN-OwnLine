package sshkit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func classifyPanelRequestError(err error) string {
	if err == nil {
		return "network"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "eof"
	}
	var unk x509.UnknownAuthorityError
	var hne x509.HostnameError
	var cinv x509.CertificateInvalidError
	if errors.As(err, &unk) || errors.As(err, &hne) || errors.As(err, &cinv) {
		return "tls"
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "tls:") || strings.Contains(low, "x509:") {
		return "tls"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return "connect"
	}
	return "network"
}

func panelErrTag(err error) string {
	if err != nil {
		msg := err.Error()
		for _, tag := range []string{"timeout", "canceled", "tls", "connect", "eof", "network"} {
			if msg == "panel request failed ("+tag+")" {
				return tag
			}
		}
	}
	return classifyPanelRequestError(err)
}

// PanelOrigin never accepts a subscription link or a URL containing credentials.
func PanelOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return "", errors.New("invalid HTTPS panel origin")
	}
	if rawPort := u.Port(); rawPort != "" {
		n, err := strconv.Atoi(rawPort)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("invalid panel port")
		}
	}
	return "https://" + strings.ToLower(u.Host), nil
}

// PanelClient only speaks to the origin chosen on the user's credential card.
// It does not follow redirects, forward auth to subscription routes or inherit a proxy.
type PanelClient struct {
	Origin             string
	username, password string
	client             http.Client
}

func NewPanelClient(auth map[string]string, transport http.RoundTripper) (*PanelClient, error) {
	origin, err := PanelOrigin(auth["dashboard_url"])
	if err != nil || auth["password"] == "" || auth["username"] == "" || strings.ContainsAny(auth["username"], ":\r\n") {
		return nil, errors.New("invalid panel credentials")
	}
	if transport == nil {
		transport = &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second}
	}
	return &PanelClient{Origin: origin, username: auth["username"], password: auth["password"], client: http.Client{
		Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (p *PanelClient) request(ctx context.Context, method, path string, payload any, authenticated bool) ([]byte, int, error) {
	bad := errors.New("panel request failed")
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\r\n#") {
		return nil, 0, bad
	}
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, bad
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.Origin+path, body)
	if err != nil {
		return nil, 0, bad
	}
	if authenticated {
		req.SetBasicAuth(p.username, p.password)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", p.Origin)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("panel request failed (%s)", classifyPanelRequestError(err))
	}
	defer resp.Body.Close()
	const maxBody = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		return nil, resp.StatusCode, bad
	}
	return raw, resp.StatusCode, nil
}

func (p *PanelClient) JSON(ctx context.Context, method, path string, payload any) (map[string]any, int, error) {
	if !strings.HasPrefix(path, "/api/") {
		return nil, 0, errors.New("invalid panel API path")
	}
	raw, status, err := p.request(ctx, method, path, payload, true)
	if err != nil {
		return nil, status, err
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return nil, status, errors.New("invalid panel response")
	}
	return out, status, nil
}

type SafeNodeView struct {
	ID       string `json:"id"`
	Protocol string `json:"protocol"`
	Enabled  bool   `json:"enabled"`
	Role     string `json:"role"`
}

type PanelEvidence struct {
	HTTPS, Login, Subscription, RequiresChange bool
	Nodes                                      []SafeNodeView
}

func (e PanelEvidence) Verified() bool { return e.HTTPS && e.Login && e.Subscription }

var (
	validSubToken   = regexp.MustCompile(`^[a-fA-F0-9]{8,64}$`)
	validJoinPathRe = regexp.MustCompile(`^/join/[A-Za-z0-9_-]{16,128}$`)
)

// JoinTokenRequest configures POST /api/node/join-token on the master panel.
type JoinTokenRequest struct {
	Name        string `json:"name,omitempty"`
	Role        string `json:"role,omitempty"`
	Port        int    `json:"port,omitempty"`
	AutoPair    bool   `json:"auto_pair,omitempty"`
	LandingHost string `json:"landing_host,omitempty"`
	LandingName string `json:"landing_name,omitempty"`
}

// JoinTokenResult holds the issued one-time join metadata returned by the master panel.
type JoinTokenResult struct {
	OK        bool   `json:"ok"`
	Token     string `json:"token,omitempty"`
	JoinPath  string `json:"join_path,omitempty"`
	Role      string `json:"role,omitempty"`
	Name      string `json:"name,omitempty"`
	Port      int    `json:"port,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	ExpiresIn int64  `json:"expires_in,omitempty"`
	Command   string `json:"command,omitempty"`
}

// PanelNode represents a node record returned by GET /api/nodes.
type PanelNode struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Role    string `json:"role"`
	Type    string `json:"type"`
	Source  string `json:"source,omitempty"`
	Health  string `json:"health,omitempty"`
	Enabled bool   `json:"enabled"`
}

// RelayPairResult holds the response of POST /api/relay/auto-pair.
type RelayPairResult struct {
	OK           bool   `json:"ok"`
	Paired       bool   `json:"paired"`
	Node         string `json:"node,omitempty"`
	ActiveTarget string `json:"active_target,omitempty"`
	Message      string `json:"message,omitempty"`
}

// PanelVerifyItem records the health verification result for one node.
type PanelVerifyItem struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Health string `json:"health,omitempty"`
	Detail string `json:"detail,omitempty"`
	MS     int64  `json:"ms,omitempty"`
}

// PanelVerifyResult aggregates node verification results from POST /api/verify.
type PanelVerifyResult struct {
	OK      bool              `json:"ok"`
	Results []PanelVerifyItem `json:"results,omitempty"`
}

func (p *PanelClient) IssueJoinToken(ctx context.Context, req JoinTokenRequest) (*JoinTokenResult, error) {
	raw, status, err := p.request(ctx, http.MethodPost, "/api/node/join-token", req, true)
	if err != nil {
		return nil, &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("failed to issue join token (%s)", panelErrTag(err)), Status: 502}
	}
	if status == http.StatusConflict {
		return nil, &Problem{Code: "NODE_EXISTS", Message: "node name already exists on master panel", Status: 409}
	}
	if status != http.StatusOK {
		return nil, &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("join token request returned HTTP %d", status), Status: status}
	}
	var out JoinTokenResult
	if err := json.Unmarshal(raw, &out); err != nil || !out.OK {
		return nil, &Problem{Code: "PANEL_RESPONSE_INVALID", Message: "invalid join token response", Status: 502}
	}
	if out.JoinPath == "" && out.Token != "" {
		out.JoinPath = "/join/" + out.Token
	}
	if !validJoinPathRe.MatchString(out.JoinPath) {
		return nil, &Problem{Code: "PANEL_RESPONSE_INVALID", Message: "invalid join path in master response", Status: 502}
	}
	return &out, nil
}

func (p *PanelClient) FetchJoinScript(ctx context.Context, joinPath string) (string, error) {
	if !validJoinPathRe.MatchString(joinPath) {
		return "", &Problem{Code: "INVALID_JOIN_PATH", Message: "invalid join script path", Status: 400}
	}
	raw, status, err := p.request(ctx, http.MethodGet, joinPath, nil, false)
	if err != nil {
		return "", &Problem{Code: "JOIN_SCRIPT_FETCH_FAILED", Message: "failed to fetch join script", Status: 502}
	}
	if status == http.StatusNotFound {
		return "", &Problem{Code: "JOIN_TOKEN_EXPIRED", Message: "join token is invalid or expired", Status: 404}
	}
	if status != http.StatusOK {
		return "", &Problem{Code: "JOIN_SCRIPT_FETCH_FAILED", Message: fmt.Sprintf("join script request returned HTTP %d", status), Status: status}
	}
	return string(raw), nil
}

func (p *PanelClient) ListNodes(ctx context.Context) ([]PanelNode, error) {
	raw, status, err := p.request(ctx, http.MethodGet, "/api/nodes", nil, true)
	if err != nil {
		return nil, &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("failed to list nodes (%s)", panelErrTag(err)), Status: 502}
	}
	if status != http.StatusOK {
		return nil, &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("list nodes returned HTTP %d", status), Status: status}
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("{")) {
		var wrap struct {
			Nodes []PanelNode `json:"nodes"`
		}
		if err := json.Unmarshal(trimmed, &wrap); err != nil {
			return nil, &Problem{Code: "PANEL_RESPONSE_INVALID", Message: "invalid node list response", Status: 502}
		}
		if wrap.Nodes == nil {
			return []PanelNode{}, nil
		}
		return wrap.Nodes, nil
	}
	var nodes []PanelNode
	if err := json.Unmarshal(trimmed, &nodes); err != nil {
		return nil, &Problem{Code: "PANEL_RESPONSE_INVALID", Message: "invalid node list response", Status: 502}
	}
	return nodes, nil
}

func (p *PanelClient) RelayAutoPair(ctx context.Context, nodeName ...string) (*RelayPairResult, error) {
	payload := map[string]any{}
	if len(nodeName) > 0 {
		if n := strings.TrimSpace(nodeName[0]); n != "" {
			if strings.ContainsAny(n, "\r\n\x00") {
				return nil, &Problem{Code: "INVALID_RELAY_PAIR", Message: "invalid relay node name", Status: 400}
			}
			payload["name"] = n
		}
	}
	raw, status, err := p.request(ctx, http.MethodPost, "/api/relay/auto-pair", payload, true)
	if err != nil {
		return nil, &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("failed to auto-pair relay (%s)", panelErrTag(err)), Status: 502}
	}
	if status != http.StatusOK {
		return nil, &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("relay auto-pair returned HTTP %d", status), Status: status}
	}
	var out RelayPairResult
	if err := json.Unmarshal(raw, &out); err != nil || !out.OK {
		return nil, &Problem{Code: "PANEL_RESPONSE_INVALID", Message: "invalid relay auto-pair response", Status: 502}
	}
	return &out, nil
}

func (p *PanelClient) RelayBind(ctx context.Context, relayName, landingName string) error {
	rn := strings.TrimSpace(relayName)
	ln := strings.TrimSpace(landingName)
	if rn == "" || ln == "" || strings.ContainsAny(rn+ln, "\r\n\x00") {
		return &Problem{Code: "INVALID_RELAY_BIND", Message: "relay name and landing name are required", Status: 400}
	}
	raw, status, err := p.request(ctx, http.MethodPost, "/api/relay/bind", map[string]any{"name": rn, "target": ln}, true)
	if err != nil {
		return &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("failed to bind relay (%s)", panelErrTag(err)), Status: 502}
	}
	if status != http.StatusOK {
		return &Problem{Code: "PANEL_REQUEST_FAILED", Message: fmt.Sprintf("relay bind returned HTTP %d", status), Status: status}
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || !out.OK {
		return &Problem{Code: "PANEL_RESPONSE_INVALID", Message: "invalid relay bind response", Status: 502}
	}
	return nil
}

// VerifyNode verifies a single named node via POST /api/verify.
func (p *PanelClient) VerifyNode(ctx context.Context, name string) (PanelVerifyItem, error) {
	n := strings.TrimSpace(name)
	if n == "" || strings.ContainsAny(n, "\r\n\x00") {
		return PanelVerifyItem{}, &Problem{Code: "INVALID_NODE_NAME", Message: "node name is required", Status: 400}
	}
	raw, status, rerr := p.request(ctx, http.MethodPost, "/api/verify", map[string]any{"name": n}, true)
	item := PanelVerifyItem{Name: n}
	if rerr != nil || status != http.StatusOK {
		item.OK = false
		item.Health = "error"
		item.Detail = fmt.Sprintf("verify HTTP %d", status)
		return item, nil
	}
	var payload struct {
		OK     bool `json:"ok"`
		Result struct {
			Health string `json:"health"`
			Detail string `json:"detail"`
			MS     int64  `json:"ms"`
		} `json:"result"`
	}
	if jerr := json.Unmarshal(raw, &payload); jerr != nil || !payload.OK {
		item.OK = false
		item.Health = "error"
		item.Detail = "invalid verify response"
		return item, nil
	}
	item.Health = payload.Result.Health
	item.Detail = payload.Result.Detail
	item.MS = payload.Result.MS
	item.OK = payload.Result.Health == "" || payload.Result.Health == "ok"
	return item, nil
}

func (p *PanelClient) VerifyNodes(ctx context.Context) (*PanelVerifyResult, error) {
	nodes, err := p.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	res := &PanelVerifyResult{OK: true, Results: make([]PanelVerifyItem, 0, len(nodes))}
	for _, n := range nodes {
		if !n.Enabled || n.Source == "external" || strings.TrimSpace(n.Name) == "" {
			continue
		}
		item, verr := p.VerifyNode(ctx, n.Name)
		if verr != nil {
			item = PanelVerifyItem{Name: n.Name, OK: false, Health: "error", Detail: "verify failed"}
		}
		if !item.OK {
			res.OK = false
		}
		res.Results = append(res.Results, item)
	}
	return res, nil
}

func (p *PanelClient) Verify(ctx context.Context, initialToken string) PanelEvidence {
	var ev PanelEvidence
	// Validate both TLS and the unauthenticated challenge before sending auth.
	_, code, err := p.request(ctx, http.MethodGet, "/api/password/state", nil, false)
	if err != nil {
		return ev
	}
	ev.HTTPS = true
	if code != http.StatusUnauthorized {
		return ev
	}
	info, code, err := p.JSON(ctx, http.MethodGet, "/api/password/state", nil)
	required, ok := info["required"].(bool)
	if err != nil || code != 200 || info["ok"] != true || !ok {
		return ev
	}
	page := "/"
	if required {
		page = "/change-password"
	}
	html, code, err := p.request(ctx, http.MethodGet, page, nil, true)
	if err != nil || code != 200 || !bytes.Contains(bytes.ToLower(html), []byte("<html")) && !bytes.Contains(bytes.ToLower(html), []byte("<!doctype html")) {
		return ev
	}
	ev.Login = true
	ev.RequiresChange = required
	token := initialToken
	if token == "" {
		if required {
			return ev
		}
		boot, code, err := p.JSON(ctx, http.MethodGet, "/api/bootstrap", nil)
		if err != nil || code != 200 || boot["ok"] != true {
			return ev
		}
		settings, _ := boot["settings"].(map[string]any)
		token, _ = settings["sub_token"].(string)
		nodes, _ := boot["nodes"].([]any)
		for _, item := range nodes {
			n, _ := item.(map[string]any)
			name, _ := n["name"].(string)
			if name == "" {
				continue
			}
			role, _ := n["role"].(string)
			switch role {
			case "exit", "relay", "standalone":
			default:
				role = "other"
			}
			protocol, _ := n["type"].(string)
			switch protocol {
			case "vless", "hysteria2":
			case "hy2":
				protocol = "hysteria2"
			default:
				protocol = "other"
			}
			hash := sha256.Sum256([]byte(p.Origin + "\x00" + name))
			ev.Nodes = append(ev.Nodes, SafeNodeView{ID: hex.EncodeToString(hash[:16]), Role: role, Protocol: protocol, Enabled: n["enabled"] == true})
		}
	}
	if initialToken == "" {
		enabled := false
		for _, n := range ev.Nodes {
			if n.Enabled {
				enabled = true
				break
			}
		}
		if !enabled {
			return ev
		}
	}
	if !validSubToken.MatchString(token) {
		return ev
	}
	raw, code, err := p.request(ctx, http.MethodGet, "/s/"+token+"/shadowrocket", nil, false)
	if err != nil || code != 200 {
		return ev
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return ev
	}
	for _, line := range strings.Fields(string(decoded)) {
		u, err := url.Parse(line)
		if err == nil && (u.Scheme == "vless" || u.Scheme == "hysteria2" || u.Scheme == "hy2") && u.Hostname() != "" && u.Port() != "" && u.User != nil && u.User.Username() != "" {
			ev.Subscription = true
			break
		}
	}
	return ev
}
