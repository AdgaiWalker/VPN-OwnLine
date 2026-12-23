package sshkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNodeAddConflict(t *testing.T) {
	if !strings.Contains(PosixPreflightScript, "/etc/sing-box") ||
		!strings.Contains(PosixPreflightScript, "/etc/sing-box/.evergreen-provenance.json") {
		t.Fatal("PosixPreflightScript must inspect /etc/sing-box and .evergreen-provenance.json")
	}

	baseLines := "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\n"
	cases := []struct {
		name string
		tail string
		want bool
	}{
		{"clean", "EXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", false},
		{"etc_singbox", "EXIST_SB=1\nEXIST_SB_ETC=1\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", true},
		{"provenance_file", "EXIST_SB=1\nEXIST_SB_ETC=1\nEXIST_SB_PROV=1\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", true},
		{"singbox_active", "EXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=active\nCD_SVC=inactive\nAD_SVC=inactive\n", true},
		{"admin_service", "EXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=1\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=active\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pf, err := ParsePosixPreflight(baseLines + tc.tail)
			if err != nil {
				t.Fatalf("ParsePosixPreflight failed: %v", err)
			}
			err = CheckNodeAddConflict(&pf)
			if tc.want {
				var p *Problem
				if !errors.As(err, &p) || p.Code != "NODE_CONFLICT" || p.Status != 409 {
					t.Fatalf("expected NODE_CONFLICT, got %+v (%v)", p, err)
				}
				if pf.ConflictReason == "" {
					t.Fatal("expected non-empty ConflictReason")
				}
			} else if err != nil {
				t.Fatalf("expected nil error on clean host, got %v", err)
			}
		})
	}

	// ExecuteJoinScriptViaSSH must abort with NODE_CONFLICT before executing bash -s.
	var execJoinCalls atomic.Int32
	srv := startFakeSSHServer(t, "test-pass", func(cmd string, _ []byte) (int, string, string) {
		if strings.Contains(cmd, "OS_ID=") {
			return 0, baseLines + "EXIST_SB=1\nEXIST_SB_ETC=1\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		}
		execJoinCalls.Add(1)
		return 0, "", ""
	})
	addr := srv.ln.Addr().(*net.TCPAddr)
	err := ExecuteJoinScriptViaSSH(context.Background(), Target{
		Host:              addr.IP.String(),
		Address:           addr.IP.String(),
		Port:              addr.Port,
		Username:          "root",
		PinnedFingerprint: srv.fingerprint,
	}, Credentials{Password: "test-pass"}, "echo should-not-run\n")
	var p *Problem
	if !errors.As(err, &p) || p.Code != "NODE_CONFLICT" {
		t.Fatalf("expected NODE_CONFLICT, got %+v (%v)", p, err)
	}
	if execJoinCalls.Load() != 0 {
		t.Fatalf("expected 0 join exec calls on conflict, got %d", execJoinCalls.Load())
	}
}

func TestNodeAddSSHStdinZeroArgvLeak(t *testing.T) {
	const (
		sshPass    = "CANARY_SSH_PASS_9988"
		panelPass  = "CANARY_PANEL_PASS_7766"
		joinToken  = "CANARY_JOIN_TOKEN_5544332211"
		masterURL  = "https://panel.canary.invalid:8443"
		joinScript = "#!/usr/bin/env bash\nJOIN_TOKEN='" + joinToken + "'\nSERVER_URL='" + masterURL + "'\necho ok\n"
	)

	var execCount atomic.Int32
	var receivedArgv, receivedStdin string
	srv := startFakeSSHServer(t, sshPass, func(cmd string, stdin []byte) (int, string, string) {
		execCount.Add(1)
		if strings.Contains(cmd, "OS_ID=") {
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		}
		receivedArgv = cmd
		receivedStdin = string(stdin)
		return 0, "ok\n", ""
	})
	addr := srv.ln.Addr().(*net.TCPAddr)

	// 1. Missing pinned fingerprint -> HOST_KEY_CONFIRMATION, 0 exec calls.
	err := ExecuteJoinScriptViaSSH(context.Background(), Target{
		Host: addr.IP.String(), Port: addr.Port, Username: "root",
	}, Credentials{Password: sshPass}, joinScript)
	var p *Problem
	if !errors.As(err, &p) || p.Code != "HOST_KEY_CONFIRMATION" || execCount.Load() != 0 {
		t.Fatalf("expected HOST_KEY_CONFIRMATION with 0 execs, got %+v (%v) exec=%d", p, err, execCount.Load())
	}

	// 2. Mismatched pinned fingerprint -> TARGET_CHANGED, 0 exec calls.
	err = ExecuteJoinScriptViaSSH(context.Background(), Target{
		Host: addr.IP.String(), Port: addr.Port, Username: "root", PinnedFingerprint: "SHA256:tampered",
	}, Credentials{Password: sshPass}, joinScript)
	if !errors.As(err, &p) || p.Code != "TARGET_CHANGED" || execCount.Load() != 0 {
		t.Fatalf("expected TARGET_CHANGED with 0 execs, got %+v (%v) exec=%d", p, err, execCount.Load())
	}

	// 3. Valid pinned fingerprint pipes script strictly via stdin with zero argv leaks.
	err = ExecuteJoinScriptViaSSH(context.Background(), Target{
		Host: addr.IP.String(), Port: addr.Port, Username: "root", PinnedFingerprint: srv.fingerprint,
	}, Credentials{Password: sshPass}, joinScript)
	if err != nil {
		t.Fatalf("ExecuteJoinScriptViaSSH failed: %v", err)
	}
	if receivedArgv != "DEBIAN_FRONTEND=noninteractive bash -s" {
		t.Fatalf("unexpected remote argv: %q", receivedArgv)
	}
	for _, secret := range []string{sshPass, panelPass, joinToken, masterURL} {
		if strings.Contains(receivedArgv, secret) {
			t.Fatalf("remote argv leaked secret %q: %q", secret, receivedArgv)
		}
	}
	if receivedStdin != joinScript {
		t.Fatalf("remote stdin mismatch")
	}

	// 4. Remote failure echoing token/script must never leak secrets in returned error.
	failSrv := startFakeSSHServer(t, sshPass, func(cmd string, _ []byte) (int, string, string) {
		if strings.Contains(cmd, "OS_ID=") {
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		}
		return 1, "", "boom " + joinToken + " " + masterURL + " " + joinScript
	})
	fAddr := failSrv.ln.Addr().(*net.TCPAddr)
	ferr := ExecuteJoinScriptViaSSH(context.Background(), Target{
		Host: fAddr.IP.String(), Port: fAddr.Port, Username: "root", PinnedFingerprint: failSrv.fingerprint,
	}, Credentials{Password: sshPass}, joinScript)
	if ferr == nil {
		t.Fatal("expected error from failing script")
	}
	for _, secret := range []string{sshPass, panelPass, joinToken, masterURL, "JOIN_TOKEN="} {
		if strings.Contains(ferr.Error(), secret) {
			t.Fatalf("error leaked secret %q: %q", secret, ferr.Error())
		}
	}

	// 5. Remote JOIN_TOKEN_EXPIRED (exit 8) maps cleanly to Problem{Code: "JOIN_TOKEN_EXPIRED", Status: 404}.
	expSrv := startFakeSSHServer(t, sshPass, func(cmd string, _ []byte) (int, string, string) {
		if strings.Contains(cmd, "OS_ID=") {
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		}
		return 8, "", "JOIN_TOKEN_EXPIRED: join token is invalid or expired\n"
	})
	eAddr := expSrv.ln.Addr().(*net.TCPAddr)
	eErr := ExecuteJoinScriptViaSSH(context.Background(), Target{
		Host: eAddr.IP.String(), Port: eAddr.Port, Username: "root", PinnedFingerprint: expSrv.fingerprint,
	}, Credentials{Password: sshPass}, joinScript)
	if !errors.As(eErr, &p) || p.Code != "JOIN_TOKEN_EXPIRED" || p.Status != 404 {
		t.Fatalf("expected JOIN_TOKEN_EXPIRED (404), got %+v (%v)", p, eErr)
	}

	// 6. injectNodeHostStdin prepends OWNLINE_NODE_HOST for public hosts, skips loopback/private IPs.
	pub := injectNodeHostStdin("203.0.113.20", joinScript)
	if !strings.HasPrefix(pub, "export OWNLINE_NODE_HOST='203.0.113.20'\n") || !strings.HasSuffix(pub, joinScript) {
		t.Fatalf("expected public OWNLINE_NODE_HOST stdin prefix, got %q", pub)
	}
	if got := injectNodeHostStdin("10.0.0.5", joinScript); got != joinScript {
		t.Fatalf("private IP must not inject OWNLINE_NODE_HOST: %q", got)
	}
	if got := injectNodeHostStdin("127.0.0.1", joinScript); got != joinScript {
		t.Fatalf("loopback IP must not inject OWNLINE_NODE_HOST: %q", got)
	}
}

func TestPanelClientNodeJoinMethods(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var verifyCalls atomic.Int32
	var lastAutoPairName string
	panel := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pw, hasAuth := r.BasicAuth()
		if strings.HasPrefix(r.URL.Path, "/join/") {
			if hasAuth {
				t.Error("FetchJoinScript must not send BasicAuth")
			}
			if r.URL.Path == "/join/"+tok {
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "#!/usr/bin/env bash\necho join\n")
				return
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !hasAuth || user != "admin" || pw != "secret-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/node/join-token":
			var req JoinTokenRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Name == "dup" {
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, `{"ok":false,"code":"NODE_EXISTS"}`)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"token":%q,"join_path":"/join/%s","role":%q,"name":%q,"port":443,"expires_in":900}`, tok, tok, req.Role, req.Name)
		case r.Method == http.MethodGet && r.URL.Path == "/api/nodes":
			_, _ = io.WriteString(w, `[{"name":"us-1","host":"203.0.113.10","port":443,"role":"exit","type":"vless","source":"builtin","enabled":true},{"name":"us-2","host":"203.0.113.11","port":443,"role":"exit","type":"vless","source":"builtin","enabled":true},{"name":"ext-1","host":"203.0.113.99","port":443,"role":"exit","type":"vless","source":"external","enabled":true}]`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/relay/auto-pair":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastAutoPairName = body["name"]
			nodeName := lastAutoPairName
			if nodeName == "" {
				nodeName = "cn-1"
			}
			fmt.Fprintf(w, `{"ok":true,"paired":true,"node":%q,"active_target":"203.0.113.10"}`, nodeName)
		case r.Method == http.MethodPost && r.URL.Path == "/api/relay/bind":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "cn-1" || body["target"] != "us-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/verify":
			verifyCalls.Add(1)
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "us-1" && body["name"] != "us-2" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"health":"ok","detail":"tcp reachable","ms":12}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	panel.Config.ErrorLog = log.New(io.Discard, "", 0)
	panel.StartTLS()
	defer panel.Close()

	cli, err := NewPanelClient(map[string]string{
		"dashboard_url": panel.URL,
		"username":      "admin",
		"password":      "secret-pass",
	}, panel.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	jRes, err := cli.IssueJoinToken(ctx, JoinTokenRequest{Name: "sg-2", Role: "exit", Port: 443})
	if err != nil || !jRes.OK || jRes.JoinPath != "/join/"+tok {
		t.Fatalf("IssueJoinToken failed: %+v %v", jRes, err)
	}
	if _, err := cli.IssueJoinToken(ctx, JoinTokenRequest{Name: "dup", Role: "exit"}); err == nil {
		t.Fatal("expected conflict error for duplicate node")
	}

	script, err := cli.FetchJoinScript(ctx, jRes.JoinPath)
	if err != nil || !strings.Contains(script, "echo join") {
		t.Fatalf("FetchJoinScript failed: %q %v", script, err)
	}
	if _, err := cli.FetchJoinScript(ctx, "/join/"+strings.Repeat("a", 64)); err == nil {
		t.Fatal("expected 404 expired error")
	}
	badPath := "/api/" + tok
	if _, err := cli.FetchJoinScript(ctx, badPath); err == nil || strings.Contains(err.Error(), tok) {
		t.Fatalf("expected invalid join path error without token leak, got %v", err)
	}

	nodes, err := cli.ListNodes(ctx)
	if err != nil || len(nodes) != 3 || nodes[0].Name != "us-1" {
		t.Fatalf("ListNodes failed: %+v %v", nodes, err)
	}

	pair, err := cli.RelayAutoPair(ctx, "cn-2")
	if err != nil || !pair.Paired || pair.Node != "cn-2" || lastAutoPairName != "cn-2" {
		t.Fatalf("RelayAutoPair failed: %+v last=%q err=%v", pair, lastAutoPairName, err)
	}
	if err := cli.RelayBind(ctx, "cn-1", "us-1"); err != nil {
		t.Fatalf("RelayBind failed: %v", err)
	}

	// Single-node VerifyNode issues only 1 POST /api/verify even with multiple nodes.
	single, err := cli.VerifyNode(ctx, "us-2")
	if err != nil || !single.OK || single.Name != "us-2" || verifyCalls.Load() != 1 {
		t.Fatalf("VerifyNode failed: %+v calls=%d err=%v", single, verifyCalls.Load(), err)
	}

	vr, err := cli.VerifyNodes(ctx)
	if err != nil || !vr.OK || len(vr.Results) != 2 || vr.Results[0].Name != "us-1" || vr.Results[0].Health != "ok" {
		t.Fatalf("VerifyNodes failed: %+v %v", vr, err)
	}
}
