package sshkit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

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
		return nil, 0, bad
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

var validSubToken = regexp.MustCompile(`^[a-fA-F0-9]{8,64}$`)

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
