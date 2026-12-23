package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

// Only the CLI composition root may spawn its own local setup service.
type LocalControl struct {
	Ensure func() (*localsetup.StateInfo, error)
}

type Control interface {
	Request(ctx context.Context, path string, body map[string]any) (int, map[string]any)
}

func (c LocalControl) Request(ctx context.Context, path string, body map[string]any) (int, map[string]any) {
	var st *localsetup.StateInfo
	if path == "/api/vault/request" && c.Ensure != nil {
		st, _ = c.Ensure()
	} else {
		st = localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	}
	if st == nil {
		return 0, nil
	}
	return (LoopbackControl{State: *st, OpenBrowser: localsetup.OpenBrowser}).Request(ctx, path, body)
}

func (c LocalControl) OpenVault(requestID string) bool {
	if !validRequest.MatchString(requestID) || !localsetup.IsGUIAvailable() {
		return false
	}
	st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	if st == nil {
		return false
	}
	return (LoopbackControl{State: *st, OpenBrowser: localsetup.OpenBrowser}).OpenVault(requestID)
}

// LoopbackControl binds a daemon-owned workflow to its own local server.
type LoopbackControl struct {
	State       localsetup.StateInfo
	OpenBrowser func(string)
}

func (c LoopbackControl) OpenVault(requestID string) bool {
	if c.OpenBrowser == nil || !validRequest.MatchString(requestID) {
		return false
	}
	c.OpenBrowser(c.State.Origin + "/vault?req=" + url.QueryEscape(requestID))
	return true
}

func (c LoopbackControl) Request(ctx context.Context, path string, body map[string]any) (int, map[string]any) {
	status, data := LocalRequest(ctx, &c.State, path, body)
	if path == "/api/vault/request" && status == 201 {
		if id, _ := data["request_id"].(string); validRequest.MatchString(id) {
			c.OpenVault(id)
		}
	}
	return status, data
}

func LocalRequest(ctx context.Context, st *localsetup.StateInfo, path string, body map[string]any) (int, map[string]any) {
	return LocalRequestWithTimeout(ctx, st, path, body, 45*time.Second)
}

// LocalRequestWithTimeout invokes a loopback daemon API with an explicit HTTP client timeout.
func LocalRequestWithTimeout(ctx context.Context, st *localsetup.StateInfo, path string, body map[string]any, timeout time.Duration) (int, map[string]any) {
	if st == nil || st.Token == "" || !strings.HasPrefix(path, "/api/") {
		return 0, nil
	}
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	u, err := url.Parse(st.Origin)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return 0, nil
	}
	method := http.MethodGet
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil
		}
		method = http.MethodPost
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, st.Origin+path, reader)
	if err != nil {
		return 0, nil
	}
	req.Header.Set("Cookie", "ownline_setup="+st.Token)
	if body != nil {
		req.Header.Set("Origin", st.Origin)
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	var data map[string]any
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data) != nil || data == nil {
		return 0, nil
	}
	return resp.StatusCode, data
}
