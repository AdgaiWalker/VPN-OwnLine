package ownlinecli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"golang.org/x/crypto/ssh"
)

type cliNodeFixture struct {
	t           *testing.T
	dir         string
	statePath   string
	diagPath    string
	master      *httptest.Server
	masterDir   string
	setup       *localsetup.Server
	state       localsetup.StateInfo
	pages       chan string
	sshPort     int
	sshFP       string
	mu          sync.Mutex
	masterReqs  []string
	sshArgvs    []string
	autoPairs   atomic.Int32
	panelUser   string
	panelPass   string
	sshPass     string
	subToken    string
	lastJoinTok string
}

func startCLIFakeSSH(t *testing.T, wantPass string, onExec func(cmd string, stdin []byte) (int, string, string)) (int, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == wantPass {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("bad password")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					if ch.ChannelType() != "session" {
						_ = ch.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					channel, requests, err := ch.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer channel.Close()
						for req := range requests {
							if req.Type == "exec" && len(req.Payload) >= 4 {
								l := binary.BigEndian.Uint32(req.Payload[:4])
								cmd := string(req.Payload[4 : 4+l])
								_ = req.Reply(true, nil)
								var buf bytes.Buffer
								done := make(chan struct{})
								go func() {
									defer close(done)
									b := make([]byte, 4096)
									for {
										n, rerr := channel.Read(b)
										if n > 0 {
											buf.Write(b[:n])
										}
										if rerr != nil {
											return
										}
									}
								}()
								select {
								case <-done:
								case <-time.After(100 * time.Millisecond):
								}
								code, outStr, errStr := onExec(cmd, buf.Bytes())
								_, _ = channel.Write([]byte(outStr))
								_, _ = channel.Stderr().Write([]byte(errStr))
								_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
								return
							}
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ssh.FingerprintSHA256(signer.PublicKey())
}

func startEchoTCP(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func newCLINodeFixture(t *testing.T, nodeName, role string) *cliNodeFixture {
	t.Helper()
	dir := t.TempDir()
	masterDir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	diagPath := filepath.Join(dir, "local_diag.jsonl")
	t.Setenv("OWNLINE_LOCAL_STATE", statePath)
	t.Setenv("OWNLINE_DIAG_LOG", diagPath)

	fx := &cliNodeFixture{
		t:         t,
		dir:       dir,
		statePath: statePath,
		diagPath:  diagPath,
		masterDir: masterDir,
		pages:     make(chan string, 16),
		panelUser: "admin",
		panelPass: "CANARY_PANEL_PW_112233",
		sshPass:   "CANARY_SSH_PW_445566",
		subToken:  "deadbeefcafebabe01234567",
	}

	if err := store.DumpJSON(filepath.Join(masterDir, "settings.json"), map[string]any{
		"sub_token": fx.subToken,
		"domain":    "127.0.0.1",
	}); err != nil {
		t.Fatal(err)
	}
	nodePort := startEchoTCP(t)
	nm := core.NewNodeManager(masterDir)
	if err := nm.Add(core.Node{
		Name: "us-exit-1", Host: "localhost", Port: nodePort, Role: "exit", Type: "vless",
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		ShortID: "a1b2c3d4", SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	apiSrv := httpapi.NewServer(masterDir)
	fx.master = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		fx.mu.Lock()
		fx.masterReqs = append(fx.masterReqs, r.URL.Path+" "+string(body))
		fx.mu.Unlock()
		if r.URL.Path == "/api/relay/auto-pair" || r.URL.Path == "/relay/auto-pair" {
			fx.autoPairs.Add(1)
		}
		if !strings.HasPrefix(r.URL.Path, "/join/") && r.URL.Path != "/api/node/join" {
			u, pw, ok := r.BasicAuth()
			if !ok || u != fx.panelUser || pw != fx.panelPass {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		apiSrv.ServeHTTP(w, r)
	}))
	t.Cleanup(fx.master.Close)

	joinedPort := startEchoTCP(t)
	fx.sshPort, fx.sshFP = startCLIFakeSSH(t, fx.sshPass, func(cmd string, stdin []byte) (int, string, string) {
		fx.mu.Lock()
		fx.sshArgvs = append(fx.sshArgvs, cmd)
		fx.mu.Unlock()
		if strings.Contains(cmd, "OS_ID=") {
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		}
		s := string(stdin)
		if idx := strings.Index(s, "JOIN_TOKEN='"); idx >= 0 {
			rest := s[idx+len("JOIN_TOKEN='"):]
			if end := strings.IndexByte(rest, '\''); end >= 0 {
				tok := rest[:end]
				fx.mu.Lock()
				fx.lastJoinTok = tok
				fx.mu.Unlock()
				payload, _ := json.Marshal(map[string]any{
					"token": tok, "name": nodeName, "role": role, "host": "127.0.0.1", "port": joinedPort,
					"uuid": "22222222-2222-4222-8222-222222222222", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
					"sid": "11223344", "sni": "www.apple.com",
				})
				resp, err := fx.master.Client().Post(fx.master.URL+"/api/node/join", "application/json", bytes.NewReader(payload))
				if err != nil {
					return 8, "", err.Error()
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return 8, "", "JOIN_TOKEN_EXPIRED"
				}
			}
		}
		return 0, "[INFO] Node joined\n", ""
	})

	setup, err := localsetup.NewServer(localsetup.ServerOptions{
		DiagLogPath:    diagPath,
		PanelTransport: fx.master.Client().Transport,
		NodeWorkflow:   CLINodeWorkflow("v1.3.14", statePath),
		OpenLocal:      func(dest string) { fx.pages <- dest },
	})
	if err != nil {
		t.Fatal(err)
	}
	go setup.Serve()
	t.Cleanup(func() { _ = setup.Close() })
	if err := localsetup.WriteStateFile(statePath, setup); err != nil {
		t.Fatal(err)
	}
	fx.setup = setup
	fx.state = localsetup.StateInfo{Origin: setup.Guard.Origin, Port: setup.Port(), Token: setup.Guard.Token}
	return fx
}

func (fx *cliNodeFixture) run(args ...string) (int, string, map[string]any) {
	fx.t.Helper()
	var buf bytes.Buffer
	rc := Run(args, RunConfig{ProgramName: "ownline", Version: "v1.3.14", Stdin: strings.NewReader(""), Stdout: &buf, Stderr: &buf})
	var m map[string]any
	_ = json.Unmarshal(buf.Bytes(), &m)
	return rc, buf.String(), m
}

func (fx *cliNodeFixture) nextPage(wantPath string) *url.URL {
	fx.t.Helper()
	select {
	case loc := <-fx.pages:
		u, err := url.Parse(loc)
		if err != nil || u.Path != wantPath {
			fx.t.Fatalf("unexpected page %q, want %s", loc, wantPath)
		}
		return u
	case <-time.After(2 * time.Second):
		fx.t.Fatalf("timed out waiting for %s", wantPath)
		return nil
	}
}

func (fx *cliNodeFixture) approve(wantAction string) {
	fx.t.Helper()
	id, proof, ok := strings.Cut(fx.nextPage("/approval").Fragment, ".")
	if !ok {
		fx.t.Fatal("missing browser approval proof")
	}
	card := map[string]any{"id": id, "proof": proof}
	code, view := daemonPost(&fx.state, "/api/approval/view", card)
	if code != 200 || view["action"] != wantAction {
		fx.t.Fatalf("unexpected approval view: code=%d %+v", code, view)
	}
	card["decision"] = "approve"
	if code, _ := daemonPost(&fx.state, "/api/approval/decide", card); code != 200 {
		fx.t.Fatalf("approval decide failed: %d", code)
	}
}

func (fx *cliNodeFixture) runSSHAddToCompletion(nodeName, role string, autoPair bool) (string, string) {
	fx.t.Helper()
	args := []string{"node", "add", "--mode", "ssh", "--role", role, "--name", nodeName, "--step", "prepare"}
	if autoPair {
		args = append(args, "--auto-pair")
	}
	rc, out, m := fx.run(args...)
	if rc != 2 {
		fx.t.Fatalf("prepare expected exit 2, got %d: %s", rc, out)
	}
	jobID := stringField(m, "job_id")
	if _, err := fx.setup.Vault.SubmitRequest(fx.nextPage("/vault").Query().Get("req"), map[string]string{
		"dashboard_url": fx.master.URL, "username": fx.panelUser, "password": fx.panelPass,
	}); err != nil {
		fx.t.Fatal(err)
	}
	rc, out, m = fx.run("node", "add", "--mode", "ssh", "--step", "prepare", "--job-id", jobID)
	if rc != 2 || m["slot"] != "ssh" {
		fx.t.Fatalf("ssh prepare expected exit 2, got %d: %s", rc, out)
	}
	if _, err := fx.setup.Vault.SubmitRequest(fx.nextPage("/vault").Query().Get("req"), map[string]string{
		"host": "127.0.0.1", "ssh_port": fmt.Sprintf("%d", fx.sshPort), "username": "root", "password": fx.sshPass,
	}); err != nil {
		fx.t.Fatal(err)
	}
	rc, out, _ = fx.run("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc != 2 {
		fx.t.Fatalf("check 1 expected exit 2, got %d: %s", rc, out)
	}
	fx.approve("trust_fingerprint")
	rc, out, _ = fx.run("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc != 2 {
		fx.t.Fatalf("check 2 expected exit 2, got %d: %s", rc, out)
	}
	fx.approve("node_add")
	rc, out, m = fx.run("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jobID)
	if rc != 0 || m["code"] != "NODE_VERIFIED" {
		fx.t.Fatalf("start expected exit 0 NODE_VERIFIED, got %d: %s", rc, out)
	}
	return jobID, out
}

func TestNodeAdd(t *testing.T) {
	fx := newCLINodeFixture(t, "sg-exit-2", "exit")
	rc, helpOut, _ := fx.run("node", "--help")
	if rc != 0 || !strings.Contains(helpOut, "add") || !strings.Contains(helpOut, "status") || strings.Contains(strings.ToLower(helpOut), "mcp") {
		t.Fatalf("unexpected node --help: rc=%d %q", rc, helpOut)
	}
	_, _ = fx.runSSHAddToCompletion("sg-exit-2", "exit", false)
	nodes, err := core.NewNodeManager(fx.masterDir).List()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("expected 2 nodes on master, got %d (err=%v)", len(nodes), err)
	}
	settings, _ := store.LoadJSON(filepath.Join(fx.masterDir, "settings.json"), map[string]any{})
	if settings["sub_token"] != fx.subToken {
		t.Fatalf("master sub_token changed: %v", settings["sub_token"])
	}
}

func TestNodeAddSecretIsolation(t *testing.T) {
	fx := newCLINodeFixture(t, "sg-secret-2", "exit")
	jobID, startOut := fx.runSSHAddToCompletion("sg-secret-2", "exit", false)

	fx.mu.Lock()
	joinTok := fx.lastJoinTok
	masterBlob := strings.Join(fx.masterReqs, "\n")
	argvBlob := strings.Join(fx.sshArgvs, "\n")
	fx.mu.Unlock()
	if joinTok == "" {
		t.Fatal("expected fake SSH stdin to capture join token")
	}
	ckptBytes, err := os.ReadFile(filepath.Join(fx.dir, "jobs", jobID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	diagBytes, _ := os.ReadFile(fx.diagPath)

	for _, needle := range []string{fx.sshPass, fx.panelPass, joinTok, fx.subToken} {
		if strings.Contains(startOut, needle) {
			t.Fatalf("--mode ssh stdout leaked %q", needle)
		}
		if strings.Contains(string(ckptBytes), needle) {
			t.Fatalf("jobs/<id>.json leaked %q", needle)
		}
		if strings.Contains(string(diagBytes), needle) {
			t.Fatalf("local_diag.jsonl leaked %q", needle)
		}
		if strings.Contains(argvBlob, needle) {
			t.Fatalf("SSH remote argv leaked %q: %s", needle, argvBlob)
		}
	}
	for _, ev := range []string{"node_add_master_checked", "node_add_ssh_joined", "node_add_verified"} {
		if !strings.Contains(string(diagBytes), ev) {
			t.Fatalf("local_diag.jsonl missing lifecycle event %q", ev)
		}
	}
	if strings.Contains(masterBlob, fx.sshPass) {
		t.Fatalf("master panel request body received Node-2 SSH password")
	}
}

func TestNodeAddRelayAutoPair(t *testing.T) {
	// Case 1: with --auto-pair -> exactly 1 /api/relay/auto-pair call.
	fx1 := newCLINodeFixture(t, "cn-relay-auto", "relay")
	_, _ = fx1.runSSHAddToCompletion("cn-relay-auto", "relay", true)
	if got := fx1.autoPairs.Load(); got != 1 {
		t.Fatalf("with --auto-pair expected 1 auto-pair call, got %d", got)
	}

	// Case 2: without --auto-pair -> 0 /api/relay/auto-pair calls.
	fx2 := newCLINodeFixture(t, "cn-relay-noauto", "relay")
	_, _ = fx2.runSSHAddToCompletion("cn-relay-noauto", "relay", false)
	if got := fx2.autoPairs.Load(); got != 0 {
		t.Fatalf("without --auto-pair expected 0 auto-pair calls, got %d", got)
	}

	// Case 3: multi-relay --auto-pair pairs the newly added 2nd relay, leaving relay-1 untouched.
	fx3 := newCLINodeFixture(t, "cn-relay-2", "relay")
	nm := core.NewNodeManager(fx3.masterDir)
	if err := nm.Add(core.Node{
		Name: "cn-relay-1", Host: "198.51.100.88", Port: 8443, Role: "relay", Type: "vless",
		UUID: "77777777-7777-4777-8777-777777777777", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		ShortID: "abcd1234", SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = fx3.runSSHAddToCompletion("cn-relay-2", "relay", true)
	r1, _, _ := nm.Get("cn-relay-1")
	r2, _, _ := nm.Get("cn-relay-2")
	if r1.Landing != nil {
		t.Fatalf("pre-existing cn-relay-1 must not be mutated, got %+v", r1.Landing)
	}
	if r2.Landing == nil || r2.Landing.Name != "us-exit-1" {
		t.Fatalf("newly added cn-relay-2 expected landing us-exit-1, got %+v", r2.Landing)
	}

	// Case 4: single-node verify calls POST /api/verify only once even with 3 nodes on master.
	fx3.mu.Lock()
	verifyCount := 0
	for _, reqLine := range fx3.masterReqs {
		if strings.HasPrefix(reqLine, "/api/verify ") {
			verifyCount++
		}
	}
	fx3.mu.Unlock()
	if verifyCount != 1 {
		t.Fatalf("expected single-node POST /api/verify count 1, got %d", verifyCount)
	}

	// Case 5: auto-pair with zero exit nodes fails with RELAY_AUTO_PAIR_UNAVAILABLE instead of false paired=true.
	fx4 := newCLINodeFixture(t, "cn-relay-orphan", "relay")
	if err := core.NewNodeManager(fx4.masterDir).SaveAll([]core.Node{}); err != nil {
		t.Fatal(err)
	}
	rc, out, m := fx4.run("node", "add", "--mode", "ssh", "--role", "relay", "--name", "cn-relay-orphan", "--auto-pair", "--step", "prepare")
	if rc != 2 {
		t.Fatalf("prepare expected exit 2, got %d: %s", rc, out)
	}
	jid := stringField(m, "job_id")
	_, _ = fx4.setup.Vault.SubmitRequest(fx4.nextPage("/vault").Query().Get("req"), map[string]string{
		"dashboard_url": fx4.master.URL, "username": fx4.panelUser, "password": fx4.panelPass,
	})
	_, _, _ = fx4.run("node", "add", "--mode", "ssh", "--step", "prepare", "--job-id", jid)
	_, _ = fx4.setup.Vault.SubmitRequest(fx4.nextPage("/vault").Query().Get("req"), map[string]string{
		"host": "127.0.0.1", "ssh_port": fmt.Sprintf("%d", fx4.sshPort), "username": "root", "password": fx4.sshPass,
	})
	_, _, _ = fx4.run("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jid)
	fx4.approve("trust_fingerprint")
	_, _, _ = fx4.run("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jid)
	fx4.approve("node_add")
	rc, out, m = fx4.run("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jid)
	if rc != 1 || m["code"] != "RELAY_AUTO_PAIR_UNAVAILABLE" || m["relay_paired"] == true {
		t.Fatalf("expected RELAY_AUTO_PAIR_UNAVAILABLE (rc=1), got rc=%d %s", rc, out)
	}
}

func TestNodeStatusHeadlessNoBrowser(t *testing.T) {
	t.Setenv("OWNLINE_HEADLESS", "1")
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	t.Setenv("OWNLINE_LOCAL_STATE", statePath)
	setup, err := localsetup.NewServer(localsetup.ServerOptions{
		DiagLogPath:  filepath.Join(dir, "diag.jsonl"),
		NodeWorkflow: CLINodeWorkflow("v1.3.14", statePath),
		OpenLocal:    nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	go setup.Serve()
	t.Cleanup(func() { _ = setup.Close() })
	if err := localsetup.WriteStateFile(statePath, setup); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	rc := Run([]string{"node", "status", "--job-id", "job_0123456789abcdef0123456789abcdef"}, RunConfig{
		ProgramName: "ownline", Version: "v1.3.14", Stdin: strings.NewReader(""), Stdout: &buf, Stderr: &buf,
	})
	var m map[string]any
	_ = json.Unmarshal(buf.Bytes(), &m)
	// Headless node status must NOT be blocked upfront with APPROVAL_UI_UNAVAILABLE; it reaches NodeStatus -> JOB_NOT_FOUND.
	if rc != 1 || m["code"] != "JOB_NOT_FOUND" {
		t.Fatalf("expected headless node status to reach JOB_NOT_FOUND, got rc=%d out=%s", rc, buf.String())
	}
}
