package main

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

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ownlinecli"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
	"golang.org/x/crypto/ssh"
)

type nodeE2EFixture struct {
	t          *testing.T
	dir        string
	statePath  string
	diagPath   string
	masterDir  string
	master     *httptest.Server
	setup      *localsetup.Server
	state      localsetup.StateInfo
	pages      chan string
	sshPort    int
	sshFP      string
	joinedPort int
	panelUser  string
	panelPass  string
	sshPass    string
	subToken   string
	joinExecs  atomic.Int32
	blockJoin  chan struct{}
	expireJoin atomic.Bool
	mu         sync.Mutex
	sshArgvs   []string
	masterReqs []string
}

func startE2EListener(t *testing.T) int {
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

func startE2ESSH(t *testing.T, wantPass string, onExec func(cmd string, stdin []byte) (int, string, string)) (int, string) {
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

func newNodeE2EFixture(t *testing.T, nodeName, role string) *nodeE2EFixture {
	t.Helper()
	dir := t.TempDir()
	masterDir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	diagPath := filepath.Join(dir, "diag.jsonl")
	t.Setenv("OWNLINE_LOCAL_STATE", statePath)
	t.Setenv("OWNLINE_DIAG_LOG", diagPath)

	fx := &nodeE2EFixture{
		t:          t,
		dir:        dir,
		statePath:  statePath,
		diagPath:   diagPath,
		masterDir:  masterDir,
		pages:      make(chan string, 16),
		joinedPort: startE2EListener(t),
		panelUser:  "admin",
		panelPass:  "E2E_PANEL_PASS_9988",
		sshPass:    "E2E_SSH_PASS_7766",
		subToken:   "feedface1234567890abcdef",
	}

	if err := store.DumpJSON(filepath.Join(masterDir, "settings.json"), map[string]any{
		"sub_token": fx.subToken,
		"domain":    "127.0.0.1",
	}); err != nil {
		t.Fatal(err)
	}
	nm := core.NewNodeManager(masterDir)
	if err := nm.Add(core.Node{
		Name: "us-master-1", Host: "127.0.0.1", Port: startE2EListener(t), Role: "exit", Type: "vless",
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

	fx.sshPort, fx.sshFP = startE2ESSH(t, fx.sshPass, func(cmd string, stdin []byte) (int, string, string) {
		fx.mu.Lock()
		fx.sshArgvs = append(fx.sshArgvs, cmd)
		fx.mu.Unlock()
		if strings.Contains(cmd, "OS_ID=") {
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		}
		fx.joinExecs.Add(1)
		if fx.blockJoin != nil {
			<-fx.blockJoin
		}
		if fx.expireJoin.Load() {
			return 8, "", "JOIN_TOKEN_EXPIRED: join token is invalid or expired\n"
		}
		s := string(stdin)
		if idx := strings.Index(s, "JOIN_TOKEN='"); idx >= 0 {
			rest := s[idx+len("JOIN_TOKEN='"):]
			if end := strings.IndexByte(rest, '\''); end >= 0 {
				tok := rest[:end]
				payload, _ := json.Marshal(map[string]any{
					"token": tok, "name": nodeName, "role": role, "host": "127.0.0.1", "port": fx.joinedPort,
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
		NodeWorkflow:   ownlinecli.CLINodeWorkflow(Version, statePath),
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

func (fx *nodeE2EFixture) cli(args ...string) (int, string, map[string]any) {
	fx.t.Helper()
	rc, out := execCLI(args, "")
	var m map[string]any
	_ = json.Unmarshal([]byte(out), &m)
	return rc, out, m
}

func (fx *nodeE2EFixture) page(wantPath string) *url.URL {
	fx.t.Helper()
	select {
	case loc := <-fx.pages:
		u, err := url.Parse(loc)
		if err != nil || u.Path != wantPath {
			fx.t.Fatalf("unexpected page %q, want %s", loc, wantPath)
		}
		return u
	case <-time.After(2 * time.Second):
		fx.t.Fatalf("missing %s page", wantPath)
		return nil
	}
}

func (fx *nodeE2EFixture) decide(wantAction, decision string) {
	fx.t.Helper()
	id, proof, ok := strings.Cut(fx.page("/approval").Fragment, ".")
	if !ok {
		fx.t.Fatal("missing browser proof")
	}
	card := map[string]any{"id": id, "proof": proof}
	code, view := agent.LocalRequest(fx.t.Context(), &fx.state, "/api/approval/view", card)
	if code != 200 || view["action"] != wantAction {
		fx.t.Fatalf("unexpected approval view: code=%d %+v", code, view)
	}
	card["decision"] = decision
	if code, _ := agent.LocalRequest(fx.t.Context(), &fx.state, "/api/approval/decide", card); code != 200 {
		fx.t.Fatalf("decide failed: %d", code)
	}
}

func (fx *nodeE2EFixture) prepareDual(nodeName, role string) (string, string) {
	fx.t.Helper()
	rc, out, m := fx.cli("node", "add", "--mode", "ssh", "--role", role, "--name", nodeName, "--step", "prepare")
	if rc != 2 {
		fx.t.Fatalf("prepare expected 2, got %d: %s", rc, out)
	}
	jobID, _ := m["job_id"].(string)
	if _, err := fx.setup.Vault.SubmitRequest(fx.page("/vault").Query().Get("req"), map[string]string{
		"dashboard_url": fx.master.URL, "username": fx.panelUser, "password": fx.panelPass,
	}); err != nil {
		fx.t.Fatal(err)
	}
	rc, out, m = fx.cli("node", "add", "--mode", "ssh", "--step", "prepare", "--job-id", jobID)
	if rc != 2 || m["slot"] != "ssh" {
		fx.t.Fatalf("ssh prepare expected 2, got %d: %s", rc, out)
	}
	sub, err := fx.setup.Vault.SubmitRequest(fx.page("/vault").Query().Get("req"), map[string]string{
		"host": "127.0.0.1", "ssh_port": fmt.Sprintf("%d", fx.sshPort), "username": "root", "password": fx.sshPass,
	})
	if err != nil {
		fx.t.Fatal(err)
	}
	return jobID, sub["handle"].(string)
}

func TestNodeAddReverse(t *testing.T) {
	fx := newNodeE2EFixture(t, "sg-rev-2", "exit")
	rc, out, m := fx.cli("node", "add", "--mode", "reverse", "--role", "exit", "--name", "sg-rev-2")
	if rc != 2 || m["action_required"] != true {
		t.Fatalf("reverse step 1 expected exit 2, got %d: %s", rc, out)
	}
	jobID, _ := m["job_id"].(string)
	if _, err := fx.setup.Vault.SubmitRequest(fx.page("/vault").Query().Get("req"), map[string]string{
		"dashboard_url": fx.master.URL, "username": fx.panelUser, "password": fx.panelPass,
	}); err != nil {
		t.Fatal(err)
	}
	rc, out, m = fx.cli("node", "add", "--mode", "reverse", "--role", "exit", "--name", "sg-rev-2", "--job-id", jobID)
	cmd, _ := m["command"].(string)
	if rc != 0 || m["code"] != "NODE_JOIN_TOKEN_ISSUED" || !strings.Contains(cmd, "/join/") || m["expires_in"] != float64(900) || m["next_step"] != "node_status" {
		t.Fatalf("reverse step 2 unexpected: rc=%d %s", rc, out)
	}
	ckpt, err := os.ReadFile(filepath.Join(fx.dir, "jobs", jobID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ckpt), "/join/") || strings.Contains(string(ckpt), fx.panelPass) {
		t.Fatalf("checkpoint leaked reverse join command or secret: %s", ckpt)
	}
}

func TestNodeAddStatusPolling(t *testing.T) {
	fx := newNodeE2EFixture(t, "sg-poll-2", "exit")
	rc, _, m := fx.cli("node", "add", "--mode", "reverse", "--role", "exit", "--name", "sg-poll-2")
	jobID, _ := m["job_id"].(string)
	if rc != 2 || jobID == "" {
		t.Fatalf("expected jobID and exit 2")
	}
	_, _ = fx.setup.Vault.SubmitRequest(fx.page("/vault").Query().Get("req"), map[string]string{
		"dashboard_url": fx.master.URL, "username": fx.panelUser, "password": fx.panelPass,
	})
	rc, out, m := fx.cli("node", "add", "--mode", "reverse", "--role", "exit", "--name", "sg-poll-2", "--job-id", jobID)
	if rc != 0 {
		t.Fatalf("issue failed: %s", out)
	}
	cmd, _ := m["command"].(string)
	tok := strings.TrimSuffix(cmd[strings.Index(cmd, "/join/")+len("/join/"):], " | bash")

	// Before join -> awaiting_node_join.
	rc, out, m = fx.cli("node", "status", "--job-id", jobID)
	if rc != 0 || m["phase"] != "awaiting_node_join" || m["joined"] != false {
		t.Fatalf("before join expected awaiting_node_join, got rc=%d %s", rc, out)
	}

	// Simulate target node calling POST /api/node/join.
	payload, _ := json.Marshal(map[string]any{
		"token": tok, "name": "sg-poll-2", "role": "exit", "host": "127.0.0.1", "port": fx.joinedPort,
		"uuid": "33333333-3333-4333-8333-333333333333", "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid": "55667788", "sni": "www.apple.com",
	})
	resp, err := fx.master.Client().Post(fx.master.URL+"/api/node/join", "application/json", bytes.NewReader(payload))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("simulated join failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	// After join -> node_verified with health evidence.
	rc, out, m = fx.cli("node", "status", "--job-id", jobID)
	if rc != 0 || m["phase"] != "node_verified" || m["joined"] != true || m["verified"] != true || m["sub_token_unchanged"] != true {
		t.Fatalf("after join expected node_verified, got rc=%d %s", rc, out)
	}
}

func TestNodeAddSSHFullFlow(t *testing.T) {
	fx := newNodeE2EFixture(t, "jp-ssh-2", "exit")
	jobID, sshHandle := fx.prepareDual("jp-ssh-2", "exit")

	rc1, out1, _ := fx.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc1 != 2 {
		t.Fatalf("check 1 expected 2, got %d: %s", rc1, out1)
	}
	fx.decide("trust_fingerprint", "approve")

	rc2, out2, _ := fx.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc2 != 2 {
		t.Fatalf("check 2 expected 2, got %d: %s", rc2, out2)
	}
	fx.decide("node_add", "approve")

	rc3, out3, m := fx.cli("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jobID)
	if rc3 != 0 || m["code"] != "NODE_VERIFIED" || m["node_verified"] != true || m["sub_token_unchanged"] != true {
		t.Fatalf("start expected exit 0 NODE_VERIFIED, got %d: %s", rc3, out3)
	}
	if _, err := fx.setup.Vault.Borrow(sshHandle, "ssh"); err == nil {
		t.Fatal("ssh vault handle still borrowable after completion")
	}
	nodes, _ := core.NewNodeManager(fx.masterDir).List()
	if len(nodes) != 2 || fx.joinExecs.Load() != 1 {
		t.Fatalf("expected 2 nodes and 1 join exec, got nodes=%d execs=%d", len(nodes), fx.joinExecs.Load())
	}
}

func TestNodeAddApprovalAndVaultClear(t *testing.T) {
	fx := newNodeE2EFixture(t, "jp-gate-2", "exit")
	jobID, sshHandle := fx.prepareDual("jp-gate-2", "exit")

	rc, out, _ := fx.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc != 2 {
		t.Fatalf("expected exit 2 for fingerprint approval, got %d: %s", rc, out)
	}
	fx.decide("trust_fingerprint", "approve")

	rc, out, _ = fx.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc != 2 {
		t.Fatalf("expected exit 2 for node_add approval, got %d: %s", rc, out)
	}
	// Unapproved start must exit 2 with 0 SSH join executions.
	rc, out, _ = fx.cli("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jobID)
	if rc != 2 || fx.joinExecs.Load() != 0 {
		t.Fatalf("unapproved start must return exit 2 with 0 join execs, got rc=%d execs=%d out=%s", rc, fx.joinExecs.Load(), out)
	}
	// Deny node_add -> SSH vault handle must be cleared immediately.
	fx.decide("node_add", "deny")
	rc, out, m := fx.cli("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jobID)
	if rc != 1 || m["code"] != "APPROVAL_DENIED" || fx.joinExecs.Load() != 0 {
		t.Fatalf("denied start unexpected: rc=%d execs=%d %s", rc, fx.joinExecs.Load(), out)
	}
	if _, err := fx.setup.Vault.Borrow(sshHandle, "ssh"); err == nil {
		t.Fatal("ssh handle must be invalidated after denial")
	}
}

func TestNodeAddIdempotency(t *testing.T) {
	// 1. In-flight duplicate start returns NODE_ADD_RUNNING with 1 join exec.
	fx := newNodeE2EFixture(t, "jp-idem-2", "exit")
	fx.blockJoin = make(chan struct{})
	jobID, _ := fx.prepareDual("jp-idem-2", "exit")
	_, _, _ = fx.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	fx.decide("trust_fingerprint", "approve")
	_, _, _ = fx.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	fx.decide("node_add", "approve")

	done := make(chan int, 1)
	go func() {
		rc, _, _ := fx.cli("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jobID)
		done <- rc
	}()
	deadline := time.Now().Add(2 * time.Second)
	for fx.joinExecs.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	rcDup, outDup, mDup := fx.cli("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jobID)
	close(fx.blockJoin)
	firstRC := <-done
	if firstRC != 0 || rcDup != 1 || mDup["code"] != "NODE_ADD_RUNNING" || fx.joinExecs.Load() != 1 {
		t.Fatalf("idempotency mismatch: firstRC=%d dupRC=%d execs=%d dup=%s", firstRC, rcDup, fx.joinExecs.Load(), outDup)
	}

	// 2. Expired join token (404) returns JOIN_TOKEN_EXPIRED retryable=true and clears ssh handle.
	fx2 := newNodeE2EFixture(t, "jp-exp-2", "exit")
	fx2.expireJoin.Store(true)
	jobID2, sshHandle2 := fx2.prepareDual("jp-exp-2", "exit")
	_, _, _ = fx2.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID2)
	fx2.decide("trust_fingerprint", "approve")
	_, _, _ = fx2.cli("node", "add", "--mode", "ssh", "--step", "check", "--job-id", jobID2)
	fx2.decide("node_add", "approve")
	rcExp, outExp, mExp := fx2.cli("node", "add", "--mode", "ssh", "--step", "start", "--job-id", jobID2)
	if rcExp != 1 || mExp["code"] != "JOIN_TOKEN_EXPIRED" || mExp["retryable"] != true {
		t.Fatalf("expected retryable JOIN_TOKEN_EXPIRED, got rc=%d %s", rcExp, outExp)
	}
	if _, err := fx2.setup.Vault.Borrow(sshHandle2, "ssh"); err == nil {
		t.Fatal("ssh handle must be cleared after expired token failure")
	}
}
