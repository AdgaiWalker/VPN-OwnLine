package localsetup

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
	"golang.org/x/crypto/ssh"
)

func hasEmoji(s string) bool {
	for _, r := range s {
		if (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || unicode.Is(unicode.So, r) {
			return true
		}
	}
	return false
}

func startLocalFakeSSH(t *testing.T, wantPass string, handler func(cmd string, stdin []byte) (int, string, string)) (int, string) {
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
			go serveLocalSSHConn(conn, cfg, handler)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ssh.FingerprintSHA256(signer.PublicKey())
}

func serveLocalSSHConn(c net.Conn, cfg *ssh.ServerConfig, handler func(string, []byte) (int, string, string)) {
	defer c.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	defer sconn.Close()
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
					go func() {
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
					time.Sleep(15 * time.Millisecond)
					code, stdout, stderr := handler(cmd, buf.Bytes())
					_, _ = channel.Write([]byte(stdout))
					_, _ = channel.Stderr().Write([]byte(stderr))
					_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
					return
				}
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
			}
		}()
	}
}

func TestNodeAddApprovalAndVaultClear(t *testing.T) {
	f := newLocalFixture(t, NewSession(nil, nil), nil)

	// 1. Approval page copy map must contain both trust_fingerprint and node_add without emojis.
	for _, key := range []string{"trust_fingerprint:", "node_add:"} {
		if !strings.Contains(approvalPage, key) {
			t.Fatalf("approvalPage copy map missing %s", key)
		}
	}
	if hasEmoji(approvalPage) {
		t.Fatal("approvalPage contains emoji")
	}

	// 2. Reject secret-bearing fields on POST /api/approval/request.
	base := testObj{
		"job_id":        testJob,
		"plan_digest":   testPlan,
		"action":        "node_add",
		"master_origin": "https://master.ownline.invalid:8443",
		"target_host":   "198.51.100.22",
		"node_name":     "sg-exit-2",
		"node_role":     "exit",
		"node_port":     443,
		"auto_pair":     false,
		"fingerprint":   fpFixture,
		"host_key_type": "ED25519",
	}
	bad := testObj{}
	for k, v := range base {
		bad[k] = v
	}
	bad["join_token"] = "CANARY_TOKEN_SECRET"
	f.request("/api/approval/request", bad, 400)

	// 3. Pending 202 returns approval_id and approval_url (no #proof fragment leak).
	pending := f.request("/api/approval/request", base, 202)
	approvalURL, _ := pending["approval_url"].(string)
	if !strings.HasSuffix(approvalURL, "/approval") || strings.Contains(approvalURL, "#") {
		t.Fatalf("unexpected approval_url: %q", approvalURL)
	}
	card := f.card()
	if pending["approval_id"] != card["id"] {
		t.Fatalf("approval_id mismatch: %v vs %v", pending["approval_id"], card["id"])
	}
	view := f.request("/api/approval/view", card, 200)
	subj, _ := view["subject"].(string)
	for _, want := range []string{"https://master.ownline.invalid:8443", "198.51.100.22", "sg-exit-2", "exit"} {
		if !strings.Contains(subj, want) {
			t.Fatalf("node_add approval subject %q missing %q", subj, want)
		}
	}
	if hasEmoji(subj) || strings.Contains(subj, hiddenMarker) || strings.Contains(subj, "token") {
		t.Fatalf("unsafe node_add approval subject: %q", subj)
	}

	// 4. Approve returns 200 {"approved": true}; mismatch returns 409; deny returns 403.
	f.decide(card, "approve", 200)
	mismatched := testObj{}
	for k, v := range base {
		mismatched[k] = v
	}
	mismatched["approval_id"] = card["id"]
	mismatched["node_role"] = "relay"
	f.request("/api/approval/request", mismatched, 409)

	base["approval_id"] = card["id"]
	approved := f.request("/api/approval/request", base, 200)
	if approved["approved"] != true {
		t.Fatalf("expected approved=true, got %+v", approved)
	}

	// trust_fingerprint deny path -> 403 APPROVAL_DENIED.
	fpReq := testObj{
		"job_id":        testJob,
		"plan_digest":   testPlan,
		"action":        "trust_fingerprint",
		"master_origin": "https://master.ownline.invalid:8443",
		"target_host":   "198.51.100.22",
		"node_name":     "cn-relay-1",
		"node_role":     "relay",
		"fingerprint":   fpFixture,
		"host_key_type": "ED25519",
	}
	fpPending := f.request("/api/approval/request", fpReq, 202)
	fpCard := f.card()
	fpView := f.request("/api/approval/view", fpCard, 200)
	fpSubj, _ := fpView["subject"].(string)
	if !strings.Contains(fpSubj, "198.51.100.22") || fpView["fingerprint"] != fpFixture || hasEmoji(fpSubj) {
		t.Fatalf("bad trust_fingerprint view: %+v", fpView)
	}
	f.decide(fpCard, "deny", 200)
	fpReq["approval_id"] = fpPending["approval_id"]
	denied := f.request("/api/approval/request", fpReq, 403)
	if denied["code"] != "APPROVAL_DENIED" {
		t.Fatalf("expected APPROVAL_DENIED, got %+v", denied)
	}

	// 5. Vault.Delete and POST /api/vault/clear zeroize and invalidate Borrow.
	h1, err := f.Vault.CreateHandle(vault.SlotSSH, map[string]string{"host": "198.51.100.22", "username": "root", "password": hiddenMarker})
	if err != nil {
		t.Fatal(err)
	}
	if !f.Vault.Delete(h1.Handle) {
		t.Fatal("Vault.Delete returned false for live handle")
	}
	if _, err := f.Vault.Borrow(h1.Handle, vault.SlotSSH); err == nil {
		t.Fatal("Vault.Borrow succeeded after Vault.Delete")
	}
	h2, err := f.Vault.CreateHandle(vault.SlotSSH, map[string]string{"host": "198.51.100.22", "username": "root", "password": hiddenMarker})
	if err != nil {
		t.Fatal(err)
	}
	clr := f.request("/api/vault/clear", testObj{"handle": h2.Handle}, 200)
	if clr["cleared"] != float64(1) {
		t.Fatalf("expected cleared=1, got %+v", clr)
	}
	if _, err := f.Vault.Borrow(h2.Handle, vault.SlotSSH); err == nil {
		t.Fatal("Vault.Borrow succeeded after POST /api/vault/clear")
	}
}

func TestNodeAddTOFU(t *testing.T) {
	var execCalls atomic.Int32
	port, fp := startLocalFakeSSH(t, hiddenMarker, func(cmd string, _ []byte) (int, string, string) {
		execCalls.Add(1)
		return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_SB_ETC=0\nEXIST_SB_PROV=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
	})
	f := newLocalFixture(t, NewSession(nil, nil), nil)
	h, err := f.Vault.CreateHandle(vault.SlotSSH, map[string]string{
		"host": "127.0.0.1", "ssh_port": fmt.Sprintf("%d", port), "username": "root", "password": hiddenMarker,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Unpinned preflight discovers ED25519 fingerprint without running remote commands.
	res := f.request("/api/agent/node/ssh-preflight", testObj{"ssh_handle": h.Handle}, 200)
	if res["fingerprint"] != fp || execCalls.Load() != 0 {
		t.Fatalf("expected fp=%q with 0 remote execs, got %+v exec=%d", fp, res, execCalls.Load())
	}

	// Mismatched pinned fingerprint aborts with 409 TARGET_CHANGED and 0 remote execs.
	bad := f.request("/api/agent/node/ssh-preflight", testObj{
		"ssh_handle": h.Handle, "pinned_fingerprint": "SHA256:tampered-host-key",
	}, 409)
	if bad["code"] != "TARGET_CHANGED" || execCalls.Load() != 0 {
		t.Fatalf("expected TARGET_CHANGED with 0 execs, got %+v exec=%d", bad, execCalls.Load())
	}

	// Matching pinned fingerprint executes preflight cleanly.
	okRes := f.request("/api/agent/node/ssh-preflight", testObj{
		"ssh_handle": h.Handle, "pinned_fingerprint": fp,
	}, 200)
	if okRes["ready"] != true || okRes["existing_conflict"] != false || execCalls.Load() != 1 {
		t.Fatalf("unexpected pinned preflight: %+v exec=%d", okRes, execCalls.Load())
	}
}

func TestNodeAddDiagRedactionAndDualTargetCopy(t *testing.T) {
	diagPath := filepath.Join(t.TempDir(), "local_diag.jsonl")
	d := NewDiagLogger(diagPath)
	const (
		joinTok = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
		subTok  = "SUB_CANARY_9876543210"
		sshPass = "SSH_CANARY_11223344"
		panPass = "PANEL_CANARY_55667788"
	)
	d.Emit("node_add_test", map[string]any{
		"join_token": joinTok,
		"join-token": joinTok,
		"command":    "curl -fsSL https://panel.invalid/join/" + joinTok + " | bash",
		"sub_token":  subTok,
		"sub_url":    "https://panel.invalid/s/" + subTok,
		"password":   sshPass,
		"note":       "see https://panel.invalid/join/" + joinTok + " and /s/" + subTok + " password=" + panPass,
	})
	raw, err := os.ReadFile(diagPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	for _, needle := range []string{joinTok, subTok, sshPass, panPass, "curl -fsSL"} {
		if strings.Contains(content, needle) {
			t.Fatalf("local_diag.jsonl leaked %q: %s", needle, content)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(raw), &parsed); err != nil {
		t.Fatalf("invalid jsonl line: %v", err)
	}
}
