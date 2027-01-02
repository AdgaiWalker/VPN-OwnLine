package ownlinecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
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
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

type cliBillingFixture struct {
	t           *testing.T
	dir         string
	masterDir   string
	diagPath    string
	setup       *localsetup.Server
	state       localsetup.StateInfo
	master      *httptest.Server
	pages       chan string
	panelUser   string
	panelPass   string
	sshPass     string
	attachTok   string
	attachUsed  atomic.Bool
	sshPort     int
	sshFP       string
	mu          sync.Mutex
	masterReqs  []string
	sshArgvs    []string
	sshStdins   []string
	sshExecs    atomic.Int32
	sshConflict atomic.Bool
}

func newCLIBillingFixture(t *testing.T, legacyHost string) *cliBillingFixture {
	t.Helper()
	dir := t.TempDir()
	masterDir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	diagPath := filepath.Join(dir, "local_diag.jsonl")
	t.Setenv("OWNLINE_LOCAL_STATE", statePath)
	t.Setenv("OWNLINE_DIAG_LOG", diagPath)

	fx := &cliBillingFixture{
		t:         t,
		dir:       dir,
		masterDir: masterDir,
		diagPath:  diagPath,
		pages:     make(chan string, 16),
		panelUser: "admin",
		panelPass: "CANARY_BILLING_PANEL_PW_887766",
		sshPass:   "CANARY_BILLING_SSH_PW_554433",
		attachTok: "attachtok_0123456789abcdef0123456789",
	}

	if err := store.DumpJSON(filepath.Join(masterDir, "settings.json"), map[string]any{
		"sub_token": "abcdef0123456789abcdef01",
		"domain":    "127.0.0.1",
	}); err != nil {
		t.Fatal(err)
	}
	nm := core.NewNodeManager(masterDir)
	if err := nm.Add(core.Node{
		Name: "master-exit-1", Host: "198.51.100.1", Port: 443, Role: "exit", Type: "vless", Local: true,
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		ShortID: "a1b2c3d4", SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := nm.Add(core.Node{
		Name: "jp-legacy-1", Host: legacyHost, Port: 443, Role: "exit", Type: "vless", Local: false,
		UUID: "22222222-2222-4222-8222-222222222222", PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		ShortID: "11223344", SNI: "www.apple.com", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Seed telemetry for jp-legacy-1 (2 GiB RX, 4 GiB TX, online right now).
	fs := core.NewFleetStateStore(masterDir)
	if _, err := fs.ApplyHeartbeatTransaction(core.HeartbeatApplyInput{
		Host:          legacyHost,
		Source:        "agent",
		Seq:           1,
		RxDeltaBytes:  2 * core.BytesPerGiB,
		TxDeltaBytes:  4 * core.BytesPerGiB,
		SingBoxActive: true,
		BootID:        "boot-1",
	}, core.HeartbeatTransactionOptions{Now: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}

	apiSrv := httpapi.NewServer(masterDir)
	fx.master = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		fx.mu.Lock()
		fx.masterReqs = append(fx.masterReqs, r.Method+" "+r.URL.Path+" "+string(body))
		fx.mu.Unlock()

		if strings.HasPrefix(r.URL.Path, "/join/attach/") {
			if _, _, hasAuth := r.BasicAuth(); hasAuth {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.URL.Path != "/join/attach/"+fx.attachTok || fx.attachUsed.Swap(true) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/x-shellscript")
			_, _ = fmt.Fprintf(w, "#!/usr/bin/env bash\nATTACH_TOKEN='%s'\necho attached-agent-only\n", fx.attachTok)
			return
		}

		u, pw, ok := r.BasicAuth()
		if !ok || u != fx.panelUser || pw != fx.panelPass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/node/attach-agent" {
			var req map[string]any
			_ = json.Unmarshal(body, &req)
			name := stringField(req, "name")
			if strings.EqualFold(name, "master-exit-1") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"ok":false,"error":"local master host does not need a remote agent"}`)
				return
			}
			if !strings.EqualFold(name, "jp-legacy-1") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"ok":false,"code":"NODE_NOT_FOUND","error":"node not found"}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"ok":true,"node":"jp-legacy-1","host":%q,"master_url":%q,"agent_registered":false,"attach_path":"/join/attach/%s","command":"curl -fsSL --proto '=https' --proto-redir '=https' %s/join/attach/%s | bash","expires_in":900}`,
				legacyHost, fx.master.URL, fx.attachTok, fx.master.URL, fx.attachTok)
			return
		}
		apiSrv.ServeHTTP(w, r)
	}))
	t.Cleanup(fx.master.Close)

	fx.sshPort, fx.sshFP = startCLIFakeSSH(t, fx.sshPass, func(cmd string, stdin []byte) (int, string, string) {
		fx.sshExecs.Add(1)
		fx.mu.Lock()
		fx.sshArgvs = append(fx.sshArgvs, cmd)
		fx.sshStdins = append(fx.sshStdins, string(stdin))
		fx.mu.Unlock()
		if strings.Contains(cmd, "OS_ID=") {
			existCtl := "0"
			if fx.sshConflict.Load() {
				existCtl = "1"
			}
			// Legacy node intentionally already has sing-box installed and active.
			return 0, fmt.Sprintf("OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=1\nEXIST_SB_ETC=1\nEXIST_SB_PROV=1\nEXIST_CTL=%s\nSB_SVC=active\nCD_SVC=inactive\nAD_SVC=inactive\n", existCtl), ""
		}
		return 0, "attached-agent-only\n", ""
	})

	setup, err := localsetup.NewServer(localsetup.ServerOptions{
		DiagLogPath:    diagPath,
		PanelTransport: fx.master.Client().Transport,
		NodeWorkflow:   CLINodeWorkflow("v1.3.15", statePath),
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

func (fx *cliBillingFixture) run(args ...string) (int, string, map[string]any) {
	fx.t.Helper()
	var buf bytes.Buffer
	rc := Run(args, RunConfig{ProgramName: "ownline", Version: "v1.3.15", Stdin: strings.NewReader(""), Stdout: &buf, Stderr: &buf})
	var m map[string]any
	_ = json.Unmarshal(buf.Bytes(), &m)
	return rc, buf.String(), m
}

func (fx *cliBillingFixture) nextPage(wantPath string) *url.URL {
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

func (fx *cliBillingFixture) approve(wantAction string, wantSubjSubstr string, decision string) {
	fx.t.Helper()
	id, proof, ok := strings.Cut(fx.nextPage("/approval").Fragment, ".")
	if !ok {
		fx.t.Fatal("missing approval fragment proof")
	}
	card := map[string]any{"id": id, "proof": proof}
	code, view := daemonPost(&fx.state, "/api/approval/view", card)
	if code != 200 || view["action"] != wantAction {
		fx.t.Fatalf("unexpected approval view: code=%d %+v", code, view)
	}
	subj := stringField(view, "subject")
	if wantSubjSubstr != "" && !strings.Contains(subj, wantSubjSubstr) {
		fx.t.Fatalf("approval subject %q missing %q", subj, wantSubjSubstr)
	}
	card["decision"] = decision
	if code, _ := daemonPost(&fx.state, "/api/approval/decide", card); code != 200 {
		fx.t.Fatalf("approval decide failed: %d", code)
	}
}

func TestNodeBillingStatusSetTopupCalibrateResume(t *testing.T) {
	const legacyHost = "203.0.113.55"
	fx := newCLIBillingFixture(t, legacyHost)

	// Help surfaces stay clean and mcp-free.
	rc, helpOut, _ := fx.run("node", "--help")
	if rc != 0 || !strings.Contains(helpOut, "add") || !strings.Contains(helpOut, "status") ||
		!strings.Contains(helpOut, "billing") || !strings.Contains(helpOut, "attach-agent") ||
		strings.Contains(strings.ToLower(helpOut), "mcp") {
		t.Fatalf("unexpected node --help: rc=%d %q", rc, helpOut)
	}
	rc, bHelp, _ := fx.run("node", "billing", "--help")
	if rc != 0 || !strings.Contains(bHelp, "status") || !strings.Contains(bHelp, "set") ||
		!strings.Contains(bHelp, "topup") || !strings.Contains(bHelp, "calibrate") || !strings.Contains(bHelp, "resume") {
		t.Fatalf("unexpected node billing --help: rc=%d %q", rc, bHelp)
	}

	// Secret fields rejected on local daemon route.
	code, errResp := daemonPost(&fx.state, "/api/agent/node-billing", map[string]any{
		"action":   "status",
		"password": fx.panelPass,
	})
	if code != http.StatusBadRequest || errResp["ok"] != false {
		t.Fatalf("expected 400 rejecting raw password, got code=%d %+v", code, errResp)
	}

	// Missing panel_auth handle prompts browser /vault login cleanly (exit 2).
	rc, out, m := fx.run("node", "billing", "status")
	if rc != 2 || m["code"] != "CREDENTIAL_PENDING" || m["slot"] != vault.SlotPanelAuth {
		t.Fatalf("expected exit 2 CREDENTIAL_PENDING for panel_auth, got rc=%d out=%s", rc, out)
	}
	reqID := fx.nextPage("/vault").Query().Get("req")
	if _, err := fx.setup.Vault.SubmitRequest(reqID, map[string]string{
		"dashboard_url": fx.master.URL,
		"username":      fx.panelUser,
		"password":      fx.panelPass,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. status (JSON + text)
	rc, out, m = fx.run("node", "billing", "status")
	if rc != 0 || m["ok"] != true {
		t.Fatalf("billing status failed: rc=%d out=%s", rc, out)
	}
	fleet, _ := m["fleet_total"].(map[string]any)
	if intField(fleet, "host_count") != 2 || intField(fleet, "online_agents") != 1 {
		t.Fatalf("unexpected fleet_total: %+v", fleet)
	}
	hosts, _ := m["hosts"].(map[string]any)
	jp, _ := hosts[legacyHost].(map[string]any)
	if jp["agent_online"] != true {
		t.Fatalf("expected jp-legacy-1 agent_online=true, got %+v", jp)
	}
	rc, textOut, _ := fx.run("node", "billing", "status", "--json=false")
	if rc != 0 || !strings.Contains(textOut, "jp-legacy-1") || !strings.Contains(textOut, "online") {
		t.Fatalf("unexpected billing status text: rc=%d out=%q", rc, textOut)
	}

	// 1b. `ownline node status` without --job-id returns the same fleet RX/TX and billing summary.
	rcNS, outNS, mNS := fx.run("node", "status")
	if rcNS != 0 || mNS["ok"] != true {
		t.Fatalf("node status without --job-id failed: rc=%d out=%s", rcNS, outNS)
	}
	if _, ok := mNS["fleet_total"].(map[string]any); !ok {
		t.Fatalf("node status without --job-id missing fleet_total: %s", outNS)
	}
	rcNST, textNS, _ := fx.run("node", "status", "--json=false")
	if rcNST != 0 || !strings.Contains(textNS, "jp-legacy-1") {
		t.Fatalf("node status --json=false unexpected text: rc=%d out=%q", rcNST, textNS)
	}

	// 2. set (prepaid + fixed_days + rx_plus_tx)
	rc, out, m = fx.run(
		"node", "billing", "set",
		"--host", legacyHost,
		"--mode", "prepaid",
		"--direction", "rx_plus_tx",
		"--currency", "USD",
		"--cycle-mode", "fixed_days",
		"--interval-days", "30",
		"--balance", "10",
		"--free-tier-gb", "1",
		"--unit-price", "0.12",
		"--budget-cap", "20",
		"--min-balance", "1",
		"--auto-pause=true",
	)
	if rc != 0 || m["ok"] != true {
		t.Fatalf("billing set prepaid failed: rc=%d out=%s", rc, out)
	}
	st, _ := m["status"].(map[string]any)
	// billed = 2 + 4 = 6 GiB, free = 1 GiB -> billable = 5 GiB -> cost = 0.60 USD -> remaining = 9.40 USD.
	if math.Abs(floatVal(st, "billed_gb")-6.0) > 0.01 || math.Abs(floatVal(st, "cycle_cost")-0.60) > 0.01 || math.Abs(floatVal(st, "remaining_balance")-9.40) > 0.01 {
		t.Fatalf("unexpected prepaid status: %+v", st)
	}

	// 3. topup
	rc, out, m = fx.run("node", "billing", "topup", "--host", legacyHost, "--amount", "5", "--note", "card topup")
	if rc != 0 || m["ok"] != true {
		t.Fatalf("billing topup failed: rc=%d out=%s", rc, out)
	}
	st, _ = m["status"].(map[string]any)
	if math.Abs(floatVal(st, "remaining_balance")-14.40) > 0.01 {
		t.Fatalf("expected remaining_balance ~14.40 after +5 topup, got %+v", st)
	}

	// 4. calibrate traffic + balance (including explicit --actual-balance 0)
	rc, out, m = fx.run("node", "billing", "calibrate", "--host", legacyHost, "--target-tx-gb", "10", "--actual-balance", "6.25", "--note", "cloud bill")
	if rc != 0 || m["ok"] != true {
		t.Fatalf("billing calibrate failed: rc=%d out=%s", rc, out)
	}
	st, _ = m["status"].(map[string]any)
	if math.Abs(floatVal(st, "effective_tx_gb")-10.0) > 0.02 || math.Abs(floatVal(st, "remaining_balance")-6.25) > 0.01 {
		t.Fatalf("unexpected calibrated status: %+v", st)
	}
	rc, out, m = fx.run("node", "billing", "calibrate", "--host", legacyHost, "--actual-balance", "0")
	if rc != 0 || m["ok"] != true {
		t.Fatalf("billing calibrate actual-balance=0 failed: rc=%d out=%s", rc, out)
	}
	st, _ = m["status"].(map[string]any)
	if math.Abs(floatVal(st, "remaining_balance")) > 0.01 || st["should_pause"] != true {
		t.Fatalf("expected balance 0 and should_pause=true, got %+v", st)
	}

	// 5. set package + resume --pause / resume
	rc, out, m = fx.run("node", "billing", "set", "--host", legacyHost, "--mode", "package", "--direction", "tx_only", "--currency", "CNY", "--cycle-mode", "monthly", "--reset-day", "15", "--limit-gb", "500", "--monthly-fee", "30")
	if rc != 0 || m["ok"] != true {
		t.Fatalf("billing set package failed: rc=%d out=%s", rc, out)
	}
	rc, out, m = fx.run("node", "billing", "resume", "--host", legacyHost, "--pause")
	if rc != 0 || m["manual_paused"] != true {
		t.Fatalf("billing pause failed: rc=%d out=%s", rc, out)
	}
	st, _ = m["status"].(map[string]any)
	if st["should_pause"] != true || st["reason"] != "manual_pause" {
		t.Fatalf("expected manual_pause tripped status, got %+v", st)
	}
	rc, out, m = fx.run("node", "billing", "resume", "--host", legacyHost)
	if rc != 0 || m["manual_paused"] != false {
		t.Fatalf("billing resume failed: rc=%d out=%s", rc, out)
	}
	st, _ = m["status"].(map[string]any)
	if st["should_pause"] != false || st["state"] != "ok" {
		t.Fatalf("expected resumed ok status, got %+v", st)
	}

	// Invalid inputs fail cleanly with exit 1.
	if rc, _, _ := fx.run("node", "billing", "topup", "--host", legacyHost, "--amount", "-5"); rc != 1 {
		t.Fatalf("expected exit 1 for negative topup, got %d", rc)
	}
	if rc, _, _ := fx.run("node", "billing", "calibrate", "--host", legacyHost); rc != 1 {
		t.Fatalf("expected exit 1 for empty calibrate, got %d", rc)
	}
	if rc, _, _ := fx.run("node", "billing", "set", "--host", legacyHost, "--mode", "package", "--limit-gb", "-10"); rc != 1 {
		t.Fatalf("expected exit 1 for negative limit-gb, got %d", rc)
	}

	// Panel auth failure returns PANEL_AUTH_FAILED without leaking password.
	fx.setup.Vault.ClearAll()
	if _, err := fx.setup.Vault.CreateHandle(vault.SlotPanelAuth, map[string]string{
		"dashboard_url": fx.master.URL,
		"username":      fx.panelUser,
		"password":      "WRONG_CANARY_PW_999",
	}); err != nil {
		t.Fatal(err)
	}
	rc, out, m = fx.run("node", "billing", "status")
	if rc != 1 || m["code"] != "PANEL_AUTH_FAILED" || strings.Contains(out, "WRONG_CANARY_PW_999") {
		t.Fatalf("unexpected auth failure output: rc=%d out=%s", rc, out)
	}
}

func TestNodeAttachAgentCLI(t *testing.T) {
	const legacyHost = "203.0.113.55"
	fx := newCLIBillingFixture(t, legacyHost)

	// Pre-seed panel_auth handle (simulates user already logged into /vault).
	if _, err := fx.setup.Vault.CreateHandle(vault.SlotPanelAuth, map[string]string{
		"dashboard_url": fx.master.URL,
		"username":      fx.panelUser,
		"password":      fx.panelPass,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Reverse mode rejects local master node.
	rc, out, m := fx.run("node", "attach-agent", "--name", "master-exit-1")
	if rc != 1 || m["ok"] != false {
		t.Fatalf("expected reverse attach on local master to fail, got rc=%d out=%s", rc, out)
	}

	// 2. SSH mode end-to-end on legacy node with active sing-box.
	rc, out, m = fx.run("node", "attach-agent", "--name", "jp-legacy-1", "--mode", "ssh", "--step", "prepare")
	if rc != 2 || m["code"] != "CREDENTIAL_PENDING" || m["slot"] != vault.SlotSSH {
		t.Fatalf("expected ssh prepare exit 2 CREDENTIAL_PENDING, got rc=%d out=%s", rc, out)
	}
	jobID := stringField(m, "job_id")
	sshReqID := fx.nextPage("/vault").Query().Get("req")
	if _, err := fx.setup.Vault.SubmitRequest(sshReqID, map[string]string{
		"host":     "127.0.0.1",
		"ssh_port": fmt.Sprintf("%d", fx.sshPort),
		"username": "root",
		"password": fx.sshPass,
	}); err != nil {
		t.Fatal(err)
	}

	rc, out, m = fx.run("node", "attach-agent", "--mode", "ssh", "--step", "prepare", "--job-id", jobID)
	if rc != 0 || m["code"] != "ATTACH_AGENT_READY" {
		t.Fatalf("expected ATTACH_AGENT_READY, got rc=%d out=%s", rc, out)
	}

	// First check stops at TOFU fingerprint confirmation with ZERO remote execs.
	rc, out, m = fx.run("node", "attach-agent", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc != 2 || m["code"] != "TRUST_FINGERPRINT_CONFIRMATION_REQUIRED" || fx.sshExecs.Load() != 0 {
		t.Fatalf("expected TRUST_FINGERPRINT_CONFIRMATION_REQUIRED with 0 execs, got rc=%d execs=%d out=%s", rc, fx.sshExecs.Load(), out)
	}
	fx.approve("trust_fingerprint", "jp-legacy-1", "approve")

	// Second check runs pinned preflight (accepting EXIST_SB=1/SB_SVC=active) and asks node_add approval.
	rc, out, m = fx.run("node", "attach-agent", "--mode", "ssh", "--step", "check", "--job-id", jobID)
	if rc != 2 || m["code"] != "NODE_ADD_CONFIRMATION_REQUIRED" {
		t.Fatalf("expected NODE_ADD_CONFIRMATION_REQUIRED, got rc=%d out=%s", rc, out)
	}
	fx.approve("node_add", "不重装 sing-box", "approve")

	// Start executes one-time attach script via SSH stdin and clears SSH vault handle immediately.
	rc, startOut, m := fx.run("node", "attach-agent", "--mode", "ssh", "--step", "start", "--job-id", jobID)
	if rc != 0 || m["code"] != "ATTACH_AGENT_COMPLETED" || m["ssh_handle_cleared"] != true {
		t.Fatalf("expected ATTACH_AGENT_COMPLETED with ssh_handle_cleared=true, got rc=%d out=%s", rc, startOut)
	}

	// Verify SSH handle was purged from vault immediately after completion.
	for _, sm := range fx.setup.Vault.ListSummaries() {
		if sm.Slot == vault.SlotSSH {
			t.Fatalf("SSH vault handle leaked after attach-agent completed: %+v", sm)
		}
	}

	// Verify zero secret leakage across stdout, SSH argv, master requests, and diag log.
	fx.mu.Lock()
	argvBlob := strings.Join(fx.sshArgvs, "\n")
	stdinBlob := strings.Join(fx.sshStdins, "\n")
	masterBlob := strings.Join(fx.masterReqs, "\n")
	fx.mu.Unlock()
	if !strings.Contains(stdinBlob, "attached-agent-only") {
		t.Fatalf("expected attach script on SSH stdin, got %q", stdinBlob)
	}
	diagBytes, _ := os.ReadFile(fx.diagPath)
	for _, needle := range []string{fx.sshPass, fx.panelPass, fx.attachTok} {
		if strings.Contains(startOut, needle) {
			t.Fatalf("ssh attach stdout leaked %q", needle)
		}
		if strings.Contains(argvBlob, needle) {
			t.Fatalf("ssh attach remote argv leaked %q", needle)
		}
		if strings.Contains(string(diagBytes), needle) {
			t.Fatalf("local_diag.jsonl leaked %q", needle)
		}
	}
	if strings.Contains(startOut, "command") {
		t.Fatalf("ssh attach stdout must not include command: %s", startOut)
	}
	if strings.Contains(masterBlob, fx.sshPass) {
		t.Fatalf("master panel request received SSH password")
	}

	// 3. Reverse mode returns one-time command cleanly.
	fx.attachUsed.Store(false)
	rc, out, m = fx.run("node", "attach-agent", "--name", "jp-legacy-1")
	if rc != 0 || m["code"] != "ATTACH_AGENT_ISSUED" || !strings.Contains(stringField(m, "command"), "/join/attach/") {
		t.Fatalf("expected reverse ATTACH_AGENT_ISSUED with command, got rc=%d out=%s", rc, out)
	}

	// 4. SSH mode refuses host with existing controller (EXIST_CTL=1) and clears SSH handle.
	fx.sshConflict.Store(true)
	rc, out, m = fx.run("node", "attach-agent", "--name", "jp-legacy-1", "--mode", "ssh", "--step", "prepare")
	if rc != 2 {
		t.Fatalf("expected prepare exit 2, got %d: %s", rc, out)
	}
	job2 := stringField(m, "job_id")
	if _, err := fx.setup.Vault.SubmitRequest(fx.nextPage("/vault").Query().Get("req"), map[string]string{
		"host":     "127.0.0.1",
		"ssh_port": fmt.Sprintf("%d", fx.sshPort),
		"username": "root",
		"password": fx.sshPass,
	}); err != nil {
		t.Fatal(err)
	}
	rc, out, _ = fx.run("node", "attach-agent", "--mode", "ssh", "--step", "check", "--job-id", job2)
	if rc != 2 {
		t.Fatalf("expected check fingerprint prompt, got %d: %s", rc, out)
	}
	fx.approve("trust_fingerprint", "jp-legacy-1", "approve")
	rc, out, m = fx.run("node", "attach-agent", "--mode", "ssh", "--step", "check", "--job-id", job2)
	if rc != 1 || m["code"] != "NODE_CONFLICT" {
		t.Fatalf("expected NODE_CONFLICT on existing controller, got rc=%d out=%s", rc, out)
	}
	for _, sm := range fx.setup.Vault.ListSummaries() {
		if sm.Slot == vault.SlotSSH {
			t.Fatalf("SSH vault handle leaked after NODE_CONFLICT: %+v", sm)
		}
	}

	// 5. SSH mode clears SSH handle immediately on APPROVAL_DENIED.
	fx.sshConflict.Store(false)
	rc, out, m = fx.run("node", "attach-agent", "--name", "jp-legacy-1", "--mode", "ssh", "--step", "prepare")
	if rc != 2 {
		t.Fatalf("expected prepare exit 2, got %d: %s", rc, out)
	}
	job3 := stringField(m, "job_id")
	if _, err := fx.setup.Vault.SubmitRequest(fx.nextPage("/vault").Query().Get("req"), map[string]string{
		"host":     "127.0.0.1",
		"ssh_port": fmt.Sprintf("%d", fx.sshPort),
		"username": "root",
		"password": fx.sshPass,
	}); err != nil {
		t.Fatal(err)
	}
	rc, out, _ = fx.run("node", "attach-agent", "--mode", "ssh", "--step", "check", "--job-id", job3)
	if rc != 2 {
		t.Fatalf("expected check fingerprint prompt, got %d: %s", rc, out)
	}
	fx.approve("trust_fingerprint", "jp-legacy-1", "deny")
	rc, out, m = fx.run("node", "attach-agent", "--mode", "ssh", "--step", "check", "--job-id", job3)
	if rc != 1 || m["code"] != "APPROVAL_DENIED" {
		t.Fatalf("expected APPROVAL_DENIED on denied fingerprint, got rc=%d out=%s", rc, out)
	}
	for _, sm := range fx.setup.Vault.ListSummaries() {
		if sm.Slot == vault.SlotSSH {
			t.Fatalf("SSH vault handle leaked after APPROVAL_DENIED: %+v", sm)
		}
	}
}
