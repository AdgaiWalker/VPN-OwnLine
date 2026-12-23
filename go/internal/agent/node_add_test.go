package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testPanelReqID  = "vr_11111111111111111111111111111111"
	testSSHReqID    = "vr_22222222222222222222222222222222"
	testPanelHandle = "vh_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testSSHHandle   = "vh_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	testFPApproval  = "ap_fp_0123456789abcdef01234567"
	testAddApproval = "ap_add_0123456789abcdef0123456"
	testPinnedFP    = "SHA256:ed25519testfingerprint1234567890"
	testChangedFP   = "SHA256:ed25519TAMPEREDfingerprint999999"
)

type fakeNodeAddControl struct {
	mu sync.Mutex

	panelSubmitted bool
	sshSubmitted   bool
	fpApproved     bool
	addApproved    bool
	addDenied      bool
	fpDenied       bool

	masterRes    MasterCheckResult
	masterErr    error
	tokenOut     NodeJoinTokenOutput
	tokenErr     error
	lastSpec     NodeJoinTokenSpec
	preflightRes NodeSSHPreflightResult
	preflightErr error
	preflightFn  func(ctx context.Context, sshHandle, pinnedFP string) (NodeSSHPreflightResult, error)
	joinRes      NodeSSHJoinResult
	joinErr      error
	joinFn       func(ctx context.Context, panelHandle, sshHandle, pinnedFP string, req NodeJoinTokenSpec) (NodeSSHJoinResult, error)
	pairErr      error
	verifyRes    NodeVerifyResult
	verifyErr    error

	reqSeq            int
	joinCalls         atomic.Int32
	pairCalls         atomic.Int32
	pollCalls         atomic.Int32
	clearedHandles    []string
	approvalPayloads  []Fields
	seenApprovalPairs []string
}

func newFakeNodeAddControl() *fakeNodeAddControl {
	return &fakeNodeAddControl{
		masterRes: MasterCheckResult{
			MasterOrigin:   "https://master.ownline.invalid:8443",
			Version:        "1.3.14",
			Compatible:     true,
			NameConflict:   false,
			NodeCount:      1,
			SubTokenDigest: digest("sub-tok-initial"),
		},
		tokenOut: NodeJoinTokenOutput{
			Token:        "jt_secret_canary_token_98765",
			Command:      "curl -fsSL https://master.ownline.invalid:8443/join/jt_secret_canary_token_98765 | sudo sh",
			ExpiresIn:    900,
			ExpiresAt:    time.Now().Add(15 * time.Minute).Unix(),
			MasterOrigin: "https://master.ownline.invalid:8443",
		},
		preflightRes: NodeSSHPreflightResult{
			TargetHost:  "203.0.113.20",
			Port:        22,
			Username:    "root",
			Fingerprint: testPinnedFP,
			HostKeyType: "ssh-ed25519",
			Ready:       true,
		},
		joinRes: NodeSSHJoinResult{
			Joined:             true,
			NodeName:           "node-2",
			NodeRole:           "exit",
			PanelInstalled:     false,
			ProvenanceVerified: true,
		},
		verifyRes: NodeVerifyResult{
			Joined:            true,
			Verified:          true,
			NodeName:          "node-2",
			NodeRole:          "exit",
			NodeCount:         2,
			SubTokenUnchanged: true,
			Health:            map[string]any{"sing_box": "active", "tls": "ok"},
		},
	}
}

func (f *fakeNodeAddControl) Request(_ context.Context, path string, body map[string]any) (int, map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch path {
	case "/api/vault/request":
		slot, _ := body["slot"].(string)
		f.reqSeq++
		if slot == "ssh" {
			return 201, map[string]any{"request_id": testSSHReqID, "slot": "ssh", "state": "pending"}
		}
		return 201, map[string]any{"request_id": testPanelReqID, "slot": "panel_auth", "state": "pending"}
	case "/api/vault/status?id=" + testPanelReqID:
		if f.panelSubmitted {
			return 200, map[string]any{"request_id": testPanelReqID, "slot": "panel_auth", "state": "submitted", "handle": testPanelHandle}
		}
		return 200, map[string]any{"request_id": testPanelReqID, "slot": "panel_auth", "state": "pending"}
	case "/api/vault/status?id=" + testSSHReqID:
		if f.sshSubmitted {
			return 200, map[string]any{"request_id": testSSHReqID, "slot": "ssh", "state": "submitted", "handle": testSSHHandle}
		}
		return 200, map[string]any{"request_id": testSSHReqID, "slot": "ssh", "state": "pending"}
	case "/api/vault/clear":
		if h, _ := body["handle"].(string); h != "" {
			f.clearedHandles = append(f.clearedHandles, h)
		}
		return 200, map[string]any{"ok": true}
	case "/api/approval/request":
		cp := Fields{}
		for k, v := range body {
			cp[k] = v
		}
		f.approvalPayloads = append(f.approvalPayloads, cp)
		action, _ := body["action"].(string)
		f.seenApprovalPairs = append(f.seenApprovalPairs, action)
		switch action {
		case "trust_fingerprint":
			if f.fpDenied {
				return 403, map[string]any{"code": "APPROVAL_DENIED"}
			}
			if f.fpApproved {
				return 200, map[string]any{"approved": true, "code": "APPROVED"}
			}
			return 202, map[string]any{"approval_id": testFPApproval}
		case "node_add":
			if f.addDenied {
				return 403, map[string]any{"code": "APPROVAL_DENIED"}
			}
			if f.addApproved {
				return 200, map[string]any{"approved": true, "code": "APPROVED"}
			}
			return 202, map[string]any{"approval_id": testAddApproval}
		}
		return 400, map[string]any{"code": "APPROVAL_INVALID"}
	default:
		return 404, map[string]any{"code": "NOT_FOUND"}
	}
}

func (f *fakeNodeAddControl) CheckMasterForNodeAdd(_ context.Context, _, _ string) (MasterCheckResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.masterRes, f.masterErr
}

func (f *fakeNodeAddControl) IssueNodeJoinToken(_ context.Context, _ string, req NodeJoinTokenSpec) (NodeJoinTokenOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSpec = req
	return f.tokenOut, f.tokenErr
}

func (f *fakeNodeAddControl) PreflightNodeSSH(ctx context.Context, sshHandle, pinnedFP string) (NodeSSHPreflightResult, error) {
	f.mu.Lock()
	fn := f.preflightFn
	res := f.preflightRes
	err := f.preflightErr
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, sshHandle, pinnedFP)
	}
	return res, err
}

func (f *fakeNodeAddControl) ExecuteNodeSSHJoin(ctx context.Context, panelHandle, sshHandle, pinnedFP string, req NodeJoinTokenSpec) (NodeSSHJoinResult, error) {
	f.joinCalls.Add(1)
	f.mu.Lock()
	f.lastSpec = req
	fn := f.joinFn
	res := f.joinRes
	err := f.joinErr
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, panelHandle, sshHandle, pinnedFP, req)
	}
	return res, err
}

func (f *fakeNodeAddControl) PairRelayNode(_ context.Context, _, _, _ string) error {
	f.pairCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pairErr
}

func (f *fakeNodeAddControl) PollAndVerifyNode(_ context.Context, _, _ string) (NodeVerifyResult, error) {
	f.pollCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.verifyRes, f.verifyErr
}

func (f *fakeNodeAddControl) ClearVaultHandle(handle string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearedHandles = append(f.clearedHandles, handle)
}

func (f *fakeNodeAddControl) cleared(handle string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range f.clearedHandles {
		if h == handle {
			return true
		}
	}
	return false
}

func newTestNodeAddService(t *testing.T, ctl Control) *Service {
	t.Helper()
	s := NewService("1.3.14", ctl)
	s.Jobs.Dir = filepath.Join(t.TempDir(), "jobs")
	return s
}

func prepareReadySSH(t *testing.T, s *Service, params NodeAddParams) NodeAddResult {
	t.Helper()
	params.Mode = "ssh"
	params.Step = "prepare"
	r := s.NodeAdd(context.Background(), params)
	for i := 0; i < 3 && r.ActionRequired && r.Code == "CREDENTIAL_PENDING"; i++ {
		r = s.NodeAdd(context.Background(), NodeAddParams{JobID: r.JobID, Mode: "ssh", Step: "prepare"})
	}
	if !r.OK || r.Code != "NODE_ADD_READY" {
		t.Fatalf("prepareReadySSH failed: %+v", r)
	}
	return r
}

func issueReverseReady(t *testing.T, s *Service, params NodeAddParams) NodeAddResult {
	t.Helper()
	params.Mode = "reverse"
	r := s.NodeAdd(context.Background(), params)
	if r.ActionRequired && r.Code == "CREDENTIAL_PENDING" {
		r = s.NodeAdd(context.Background(), NodeAddParams{JobID: r.JobID})
	}
	return r
}

func TestNodeAdd(t *testing.T) {
	// Parameter validation + unsupported plain Control fallback + second panel guard.
	plain := &fakeControl{}
	svcPlain := newTestNodeAddService(t, plain)
	res := svcPlain.NodeAdd(context.Background(), NodeAddParams{Role: "exit", Name: "node-2"})
	if res.OK || res.Code != "LOCAL_SERVICE_UNAVAILABLE" {
		t.Fatalf("expected LOCAL_SERVICE_UNAVAILABLE for plain Control, got %+v", res)
	}

	fc := newFakeNodeAddControl()
	s := newTestNodeAddService(t, fc)
	badCases := []NodeAddParams{
		{Mode: "invalid", Role: "exit", Name: "n2"},
		{Mode: "reverse", Role: "standalone", Name: "n2"},
		{Mode: "reverse", Role: "exit", Name: "bad name!"},
		{Mode: "reverse", Role: "exit", Name: "n2", Port: 70000},
		{Mode: "reverse", Role: "exit", Name: "n2", LandingHost: "https://evil.invalid/x"},
		{Mode: "reverse", Role: "exit", Name: "n2", Step: "start"},
	}
	for _, tc := range badCases {
		if got := s.NodeAdd(context.Background(), tc); got.OK || got.Code != "CLI_INVALID_ARGS" {
			t.Fatalf("expected CLI_INVALID_ARGS for %+v, got %+v", tc, got)
		}
	}

	// Second panel installed must fail hard.
	fc.panelSubmitted, fc.sshSubmitted, fc.fpApproved, fc.addApproved = true, true, true, true
	fc.joinRes.PanelInstalled = true
	prep := prepareReadySSH(t, s, NodeAddParams{Role: "exit", Name: "node-2"})
	chk := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if !chk.OK || chk.Code != "NODE_ADD_CHECK_READY" {
		t.Fatalf("check failed: %+v", chk)
	}
	start := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "start"})
	if start.OK || start.Code != "SECOND_PANEL_FORBIDDEN" {
		t.Fatalf("expected SECOND_PANEL_FORBIDDEN, got %+v", start)
	}

	// Changed sub_token must fail verification.
	fc2 := newFakeNodeAddControl()
	fc2.panelSubmitted, fc2.sshSubmitted, fc2.fpApproved, fc2.addApproved = true, true, true, true
	fc2.verifyRes.SubTokenUnchanged = false
	s2 := newTestNodeAddService(t, fc2)
	p2 := prepareReadySSH(t, s2, NodeAddParams{Role: "exit", Name: "node-2"})
	s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "check"})
	st2 := s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "start"})
	if st2.OK || st2.Code != "SUB_TOKEN_CHANGED" {
		t.Fatalf("expected SUB_TOKEN_CHANGED, got %+v", st2)
	}
}

func TestNodeAddSecretIsolation(t *testing.T) {
	fc := newFakeNodeAddControl()
	fc.panelSubmitted, fc.sshSubmitted = true, true
	s := newTestNodeAddService(t, fc)

	// Reverse mode writes job checkpoint without token/command/handles.
	rev := issueReverseReady(t, s, NodeAddParams{Role: "exit", Name: "node-rev"})
	if !rev.OK || rev.Code != "NODE_JOIN_TOKEN_ISSUED" {
		t.Fatalf("reverse failed: %+v", rev)
	}
	revBytes, err := os.ReadFile(filepath.Join(s.Jobs.Dir, rev.JobID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range []string{
		fc.tokenOut.Token,
		fc.tokenOut.Command,
		testPanelHandle,
		testSSHHandle,
		testPanelReqID,
		testSSHReqID,
		testFPApproval,
		testAddApproval,
		"sub_url",
		"vault_handle",
		"join_token",
		"join_command",
		"check_token",
		"approval_id",
	} {
		if bytes.Contains(revBytes, []byte(canary)) {
			t.Fatalf("reverse checkpoint leaked forbidden marker %q: %s", canary, revBytes)
		}
	}

	// SSH mode writes job checkpoint and approval summaries without secrets or emojis.
	fcSSH := newFakeNodeAddControl()
	fcSSH.panelSubmitted, fcSSH.sshSubmitted = true, true
	sSSH := newTestNodeAddService(t, fcSSH)
	prep := prepareReadySSH(t, sSSH, NodeAddParams{Role: "relay", Name: "node-ssh", AutoPair: true})
	_ = sSSH.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	fcSSH.fpApproved = true
	_ = sSSH.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})

	sshBytes, err := os.ReadFile(filepath.Join(sSSH.Jobs.Dir, prep.JobID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range []string{
		testPanelHandle, testSSHHandle, testFPApproval, testAddApproval,
		"chk_", "vault_handle", "join_token", "join_command", "sub_url", "check_token", "approval_id", "password", "private_key",
	} {
		if bytes.Contains(sshBytes, []byte(canary)) {
			t.Fatalf("ssh checkpoint leaked forbidden marker %q: %s", canary, sshBytes)
		}
	}
	rawApprovals, _ := json.Marshal(fcSSH.approvalPayloads)
	for _, canary := range []string{testPanelHandle, testSSHHandle, fcSSH.tokenOut.Token, "password", "private_key", "sub_url"} {
		if bytes.Contains(rawApprovals, []byte(canary)) {
			t.Fatalf("approval payload leaked secret %q: %s", canary, rawApprovals)
		}
	}
	// Verify dual-target summary fields are present in node_add approval.
	last := fcSSH.approvalPayloads[len(fcSSH.approvalPayloads)-1]
	if last["action"] != "node_add" || last["master_origin"] != fcSSH.masterRes.MasterOrigin || last["target_host"] != fcSSH.preflightRes.TargetHost || last["node_role"] != "relay" {
		t.Fatalf("unexpected node_add approval summary: %+v", last)
	}
}

func TestNodeAddTOFU(t *testing.T) {
	fc := newFakeNodeAddControl()
	fc.panelSubmitted, fc.sshSubmitted = true, true
	s := newTestNodeAddService(t, fc)

	prep := prepareReadySSH(t, s, NodeAddParams{Role: "exit", Name: "node-tofu"})

	// Untrusted host key -> ActionRequired (exit-2) before any join call.
	chk1 := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if !chk1.OK || !chk1.ActionRequired || chk1.Code != "FINGERPRINT_CONFIRMATION_REQUIRED" || chk1.Phase != "awaiting_fingerprint_approval" {
		t.Fatalf("expected fingerprint approval gate, got %+v", chk1)
	}
	if fc.joinCalls.Load() != 0 {
		t.Fatalf("join called before fingerprint approval: %d", fc.joinCalls.Load())
	}

	// Approve fingerprint -> advances to node_add approval.
	fc.fpApproved = true
	chk2 := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if !chk2.OK || !chk2.ActionRequired || chk2.Code != "NODE_ADD_CONFIRMATION_REQUIRED" {
		t.Fatalf("expected node_add approval gate, got %+v", chk2)
	}

	// Approve node_add, then tamper remote fingerprint before start.
	fc.addApproved = true
	fc.preflightFn = func(_ context.Context, _, _ string) (NodeSSHPreflightResult, error) {
		r := fc.preflightRes
		r.Fingerprint = testChangedFP
		return r, nil
	}
	st := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "start"})
	if st.OK || st.Code != "TARGET_CHANGED" {
		t.Fatalf("expected TARGET_CHANGED on tampered fingerprint, got %+v", st)
	}
	if fc.joinCalls.Load() != 0 {
		t.Fatalf("join executed despite fingerprint mismatch: %d", fc.joinCalls.Load())
	}
	if !fc.cleared(testSSHHandle) {
		t.Fatal("expected ssh handle to be cleared after TARGET_CHANGED")
	}
}

func TestNodeAddConflict(t *testing.T) {
	// Case 1: Remote existing service conflict.
	fc := newFakeNodeAddControl()
	fc.panelSubmitted, fc.sshSubmitted = true, true
	fc.preflightRes.ExistingConflict = true
	fc.preflightRes.ConflictReason = "existing /etc/sing-box"
	s := newTestNodeAddService(t, fc)
	prep := prepareReadySSH(t, s, NodeAddParams{Role: "exit", Name: "node-conflict"})
	chk := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if chk.OK || chk.Code != "NODE_CONFLICT" {
		t.Fatalf("expected NODE_CONFLICT on existing service, got %+v", chk)
	}
	if !fc.cleared(testSSHHandle) {
		t.Fatal("expected ssh handle cleared on conflict")
	}
	if fc.joinCalls.Load() != 0 {
		t.Fatal("join must not execute on conflict")
	}
	// panel_auth must remain intact for potential reuse.
	if fc.cleared(testPanelHandle) {
		t.Fatal("panel_auth handle must not be cleared on ssh conflict")
	}

	// Case 2: Master name conflict.
	fc2 := newFakeNodeAddControl()
	fc2.panelSubmitted, fc2.sshSubmitted = true, true
	fc2.masterRes.NameConflict = true
	s2 := newTestNodeAddService(t, fc2)
	prep2 := prepareReadySSH(t, s2, NodeAddParams{Role: "exit", Name: "dup-name"})
	chk2 := s2.NodeAdd(context.Background(), NodeAddParams{JobID: prep2.JobID, Mode: "ssh", Step: "check"})
	if chk2.OK || chk2.Code != "NODE_CONFLICT" || !fc2.cleared(testSSHHandle) {
		t.Fatalf("expected NODE_CONFLICT and ssh clear on master name conflict, got %+v", chk2)
	}
}

func TestNodeAddReverse(t *testing.T) {
	fc := newFakeNodeAddControl()
	s := newTestNodeAddService(t, fc)

	// Missing panel_auth -> ActionRequired (exit-2 contract).
	r1 := s.NodeAdd(context.Background(), NodeAddParams{
		Mode:        "reverse",
		Role:        "relay",
		Name:        "gz-relay",
		Port:        8444,
		LandingHost: "us-exit.ownline.invalid",
		AutoPair:    true,
	})
	if !r1.OK || !r1.ActionRequired || r1.Code != "CREDENTIAL_PENDING" || r1.Slot != "panel_auth" || r1.Phase != "awaiting_panel_auth" {
		t.Fatalf("expected panel_auth ActionRequired, got %+v", r1)
	}

	// Submit panel_auth and continue with job_id only.
	fc.panelSubmitted = true
	r2 := s.NodeAdd(context.Background(), NodeAddParams{JobID: r1.JobID})
	if !r2.OK || r2.ActionRequired || r2.Code != "NODE_JOIN_TOKEN_ISSUED" || r2.Phase != "awaiting_node_join" {
		t.Fatalf("expected NODE_JOIN_TOKEN_ISSUED, got %+v", r2)
	}
	if r2.Command != fc.tokenOut.Command || r2.ExpiresIn != 900 || r2.MasterOrigin != fc.masterRes.MasterOrigin || r2.NextStep != "node_status" {
		t.Fatalf("unexpected reverse output: %+v", r2)
	}
	if !fc.lastSpec.AutoPair || fc.lastSpec.LandingHost != "us-exit.ownline.invalid" || fc.lastSpec.Port != 8444 || fc.lastSpec.Role != "relay" {
		t.Fatalf("IssueNodeJoinToken did not receive explicit flags: %+v", fc.lastSpec)
	}
}

func TestNodeAddStatusPolling(t *testing.T) {
	fc := newFakeNodeAddControl()
	fc.panelSubmitted = true
	fc.verifyRes = NodeVerifyResult{Joined: false}
	s := newTestNodeAddService(t, fc)

	issued := issueReverseReady(t, s, NodeAddParams{Role: "exit", Name: "jp-exit"})
	if !issued.OK {
		t.Fatalf("issue failed: %+v", issued)
	}

	// Not joined yet.
	st1 := s.NodeStatus(context.Background(), issued.JobID)
	if !st1.OK || st1.Joined || st1.Verified || st1.Phase != "awaiting_node_join" {
		t.Fatalf("expected awaiting_node_join, got %+v", st1)
	}

	// Joined and verified.
	fc.mu.Lock()
	fc.verifyRes = NodeVerifyResult{
		Joined:            true,
		Verified:          true,
		NodeName:          "jp-exit",
		NodeRole:          "exit",
		NodeCount:         2,
		SubTokenUnchanged: true,
		Health:            map[string]any{"status": "healthy"},
	}
	fc.mu.Unlock()
	st2 := s.NodeStatus(context.Background(), issued.JobID)
	if !st2.OK || !st2.Joined || !st2.Verified || st2.Phase != "node_verified" || !st2.SubTokenUnchanged || st2.Health["status"] != "healthy" {
		t.Fatalf("expected node_verified, got %+v", st2)
	}
	if fc.pairCalls.Load() != 0 {
		t.Fatalf("exit node must never trigger PairRelayNode, got %d", fc.pairCalls.Load())
	}
}

func TestNodeAddSSHFullFlow(t *testing.T) {
	fc := newFakeNodeAddControl()
	s := newTestNodeAddService(t, fc)

	// Step 1a: Collect panel_auth (exit-2).
	p1 := s.NodeAdd(context.Background(), NodeAddParams{Mode: "ssh", Step: "prepare", Role: "exit", Name: "sg-exit"})
	if !p1.OK || !p1.ActionRequired || p1.Slot != "panel_auth" || p1.Phase != "awaiting_panel_auth" {
		t.Fatalf("expected awaiting_panel_auth, got %+v", p1)
	}
	// Step 1b: panel_auth ready -> collect ssh (exit-2) WITHOUT clobbering panel_auth.
	fc.panelSubmitted = true
	p2 := s.NodeAdd(context.Background(), NodeAddParams{JobID: p1.JobID, Mode: "ssh", Step: "prepare"})
	if !p2.OK || !p2.ActionRequired || p2.Slot != "ssh" || p2.Phase != "awaiting_ssh_vault" {
		t.Fatalf("expected awaiting_ssh_vault, got %+v", p2)
	}
	m := s.memory(p1.JobID)
	if m.slotHandle("panel_auth") != testPanelHandle {
		t.Fatalf("dual-slot clobbered panel_auth handle: got %q", m.slotHandle("panel_auth"))
	}
	// Step 1c: both handles ready.
	fc.sshSubmitted = true
	p3 := s.NodeAdd(context.Background(), NodeAddParams{JobID: p1.JobID, Mode: "ssh", Step: "prepare"})
	if !p3.OK || p3.ActionRequired || p3.Code != "NODE_ADD_READY" || p3.NextStep != "check" {
		t.Fatalf("expected NODE_ADD_READY, got %+v", p3)
	}

	// Step 2a: check -> fingerprint approval (exit-2).
	c1 := s.NodeAdd(context.Background(), NodeAddParams{JobID: p1.JobID, Mode: "ssh", Step: "check"})
	if !c1.OK || !c1.ActionRequired || c1.Code != "FINGERPRINT_CONFIRMATION_REQUIRED" {
		t.Fatalf("expected fingerprint confirmation, got %+v", c1)
	}
	// Step 2b: fingerprint approved -> node_add approval (exit-2).
	fc.fpApproved = true
	c2 := s.NodeAdd(context.Background(), NodeAddParams{JobID: p1.JobID, Mode: "ssh", Step: "check"})
	if !c2.OK || !c2.ActionRequired || c2.Code != "NODE_ADD_CONFIRMATION_REQUIRED" {
		t.Fatalf("expected node_add confirmation, got %+v", c2)
	}

	// Step 3: node_add approved -> execute join, verify, clear ssh handle.
	fc.addApproved = true
	st := s.NodeAdd(context.Background(), NodeAddParams{JobID: p1.JobID, Mode: "ssh", Step: "start"})
	if !st.OK || st.ActionRequired || st.Code != "NODE_VERIFIED" || st.Phase != "node_verified" || !st.NodeVerified || !st.SubTokenUnchanged {
		t.Fatalf("expected NODE_VERIFIED, got %+v", st)
	}
	if fc.joinCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 join call, got %d", fc.joinCalls.Load())
	}
	if !fc.cleared(testSSHHandle) {
		t.Fatal("expected ssh handle cleared after success")
	}
	if fc.cleared(testPanelHandle) {
		t.Fatal("panel_auth handle must stay intact")
	}
}

func TestNodeAddRelayAutoPair(t *testing.T) {
	// Subcase A: relay WITH --auto-pair -> pairs exactly once (SSH mode).
	fc1 := newFakeNodeAddControl()
	fc1.panelSubmitted, fc1.sshSubmitted, fc1.fpApproved, fc1.addApproved = true, true, true, true
	s1 := newTestNodeAddService(t, fc1)
	p1 := prepareReadySSH(t, s1, NodeAddParams{Role: "relay", Name: "sh-relay", AutoPair: true})
	s1.NodeAdd(context.Background(), NodeAddParams{JobID: p1.JobID, Mode: "ssh", Step: "check"})
	r1 := s1.NodeAdd(context.Background(), NodeAddParams{JobID: p1.JobID, Mode: "ssh", Step: "start"})
	if !r1.OK || !r1.RelayPaired || fc1.pairCalls.Load() != 1 {
		t.Fatalf("expected relay auto-pair once, got res=%+v pairCalls=%d", r1, fc1.pairCalls.Load())
	}

	// Subcase B: relay WITHOUT --auto-pair and WITHOUT LandingHost -> 0 PairRelayNode calls.
	fc2 := newFakeNodeAddControl()
	fc2.panelSubmitted, fc2.sshSubmitted, fc2.fpApproved, fc2.addApproved = true, true, true, true
	s2 := newTestNodeAddService(t, fc2)
	p2 := prepareReadySSH(t, s2, NodeAddParams{Role: "relay", Name: "bj-relay"})
	s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "check"})
	r2 := s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "start"})
	if !r2.OK || r2.RelayPaired || fc2.pairCalls.Load() != 0 {
		t.Fatalf("expected 0 pair calls when auto_pair=false, got res=%+v pairCalls=%d", r2, fc2.pairCalls.Load())
	}

	// Subcase C: reverse relay WITH LandingHost -> NodeStatus pairs exactly once across repeated polls.
	fc3 := newFakeNodeAddControl()
	fc3.panelSubmitted = true
	s3 := newTestNodeAddService(t, fc3)
	p3 := issueReverseReady(t, s3, NodeAddParams{Role: "relay", Name: "sz-relay", LandingHost: "tokyo.ownline.invalid"})
	st1 := s3.NodeStatus(context.Background(), p3.JobID)
	st2 := s3.NodeStatus(context.Background(), p3.JobID)
	if !st1.OK || !st1.RelayPaired || !st2.OK || !st2.RelayPaired || fc3.pairCalls.Load() != 1 {
		t.Fatalf("expected reverse status polling to pair once, got pairCalls=%d st1=%+v st2=%+v", fc3.pairCalls.Load(), st1, st2)
	}
}

func TestNodeAddIdempotency(t *testing.T) {
	fc := newFakeNodeAddControl()
	fc.panelSubmitted, fc.sshSubmitted, fc.fpApproved, fc.addApproved = true, true, true, true
	entered := make(chan struct{})
	release := make(chan struct{})
	fc.joinFn = func(_ context.Context, _, _, _ string, _ NodeJoinTokenSpec) (NodeSSHJoinResult, error) {
		close(entered)
		<-release
		return NodeSSHJoinResult{Joined: true, ProvenanceVerified: true}, nil
	}
	s := newTestNodeAddService(t, fc)
	prep := prepareReadySSH(t, s, NodeAddParams{Role: "exit", Name: "node-idem"})
	chk := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if !chk.OK || chk.Code != "NODE_ADD_CHECK_READY" {
		t.Fatalf("check failed: %+v", chk)
	}

	var wg sync.WaitGroup
	var firstRes, secondRes NodeAddResult
	wg.Add(1)
	go func() {
		defer wg.Done()
		firstRes = s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "start"})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first ExecuteNodeSSHJoin")
	}
	secondRes = s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "start"})
	close(release)
	wg.Wait()

	if !firstRes.OK || firstRes.Code != "NODE_VERIFIED" {
		t.Fatalf("first start failed: %+v", firstRes)
	}
	if secondRes.OK || secondRes.Code != "NODE_ADD_RUNNING" || !secondRes.Retryable {
		t.Fatalf("expected concurrent start to fail with NODE_ADD_RUNNING, got %+v", secondRes)
	}
	if fc.joinCalls.Load() != 1 {
		t.Fatalf("expected 1 ExecuteNodeSSHJoin call, got %d", fc.joinCalls.Load())
	}

	// Expired join token returns clear retryable error and clears ssh handle.
	fc2 := newFakeNodeAddControl()
	fc2.panelSubmitted, fc2.sshSubmitted, fc2.fpApproved, fc2.addApproved = true, true, true, true
	fc2.joinErr = ErrJoinTokenExpired
	s2 := newTestNodeAddService(t, fc2)
	p2 := prepareReadySSH(t, s2, NodeAddParams{Role: "exit", Name: "node-exp"})
	s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "check"})
	r2 := s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "start"})
	if r2.OK || r2.Code != "JOIN_TOKEN_EXPIRED" || !r2.Retryable || !strings.Contains(r2.Message, "重试") {
		t.Fatalf("expected retryable JOIN_TOKEN_EXPIRED, got %+v", r2)
	}
	if !fc2.cleared(testSSHHandle) {
		t.Fatal("expected ssh handle cleared after JOIN_TOKEN_EXPIRED")
	}
}

func TestNodeAddApprovalAndVaultClear(t *testing.T) {
	fc := newFakeNodeAddControl()
	fc.panelSubmitted, fc.sshSubmitted, fc.fpApproved = true, true, true
	s := newTestNodeAddService(t, fc)

	prep := prepareReadySSH(t, s, NodeAddParams{Role: "exit", Name: "node-appr"})
	chk := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if !chk.OK || !chk.ActionRequired || chk.Code != "NODE_ADD_CONFIRMATION_REQUIRED" {
		t.Fatalf("expected node_add approval required, got %+v", chk)
	}

	// Calling start WITHOUT approval returns ActionRequired (exit-2) with 0 join calls and retains ssh handle.
	unapproved := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "start"})
	if !unapproved.OK || !unapproved.ActionRequired || unapproved.Code != "NODE_ADD_CONFIRMATION_REQUIRED" {
		t.Fatalf("expected unapproved start to return ActionRequired, got %+v", unapproved)
	}
	if fc.joinCalls.Load() != 0 {
		t.Fatalf("unapproved start executed SSH join: %d", fc.joinCalls.Load())
	}
	if fc.cleared(testSSHHandle) {
		t.Fatal("ssh handle must not be cleared while waiting for approval")
	}

	// Denied approval immediately clears ssh handle and never calls join.
	fc.addDenied = true
	denied := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "start"})
	if denied.OK || denied.Code != "APPROVAL_DENIED" || fc.joinCalls.Load() != 0 || !fc.cleared(testSSHHandle) {
		t.Fatalf("expected APPROVAL_DENIED with cleared ssh handle, got %+v", denied)
	}
	if fc.cleared(testPanelHandle) {
		t.Fatal("panel_auth handle must remain intact on ssh approval denial")
	}

	// Verify single-use node_add approval parity: check opens pending approval without
	// consuming it, and start sends identical payload fields (including host_key_type).
	fcSingle := newFakeNodeAddControl()
	fcSingle.panelSubmitted, fcSingle.sshSubmitted, fcSingle.fpApproved = true, true, true
	sSingle := newTestNodeAddService(t, fcSingle)
	pSingle := prepareReadySSH(t, sSingle, NodeAddParams{Role: "relay", Name: "node-parity"})
	if pSingle.NodePort != 8443 {
		t.Fatalf("expected relay default port 8443, got %d", pSingle.NodePort)
	}
	cOpen := sSingle.NodeAdd(context.Background(), NodeAddParams{JobID: pSingle.JobID, Step: "check", Name: "node-parity", Role: "relay"})
	if !cOpen.OK || !cOpen.ActionRequired || cOpen.Code != "NODE_ADD_CONFIRMATION_REQUIRED" || cOpen.NextStep != "start" {
		t.Fatalf("expected open pending node_add approval, got %+v", cOpen)
	}
	// Repeating check while approval is pending must NOT hit /api/approval/request with approval_id.
	beforeRepeat := len(fcSingle.approvalPayloads)
	cRepeat := sSingle.NodeAdd(context.Background(), NodeAddParams{JobID: pSingle.JobID, Step: "check"})
	if !cRepeat.OK || !cRepeat.ActionRequired || cRepeat.Code != "NODE_ADD_CONFIRMATION_REQUIRED" || len(fcSingle.approvalPayloads) != beforeRepeat {
		t.Fatalf("repeat check unexpectedly re-queried approval: %+v (payloads %d->%d)", cRepeat, beforeRepeat, len(fcSingle.approvalPayloads))
	}
	fcSingle.addApproved = true
	stParity := sSingle.NodeAdd(context.Background(), NodeAddParams{JobID: pSingle.JobID, Step: "start", Name: "node-parity", Role: "relay"})
	if !stParity.OK || stParity.Code != "NODE_VERIFIED" {
		t.Fatalf("start with identical approval payload failed: %+v", stParity)
	}
	openPayload := fcSingle.approvalPayloads[beforeRepeat-1]
	startPayload := fcSingle.approvalPayloads[len(fcSingle.approvalPayloads)-1]
	for _, k := range []string{"action", "master_origin", "target_host", "node_name", "node_role", "node_port", "auto_pair", "landing_host", "fingerprint", "host_key_type"} {
		if openPayload[k] != startPayload[k] {
			t.Fatalf("approval payload mismatch on %q: check=%v start=%v", k, openPayload[k], startPayload[k])
		}
	}

	// Verify NodeStatus rejects changed sub_token.
	fcSub := newFakeNodeAddControl()
	fcSub.panelSubmitted = true
	fcSub.verifyRes.SubTokenUnchanged = false
	sSub := newTestNodeAddService(t, fcSub)
	pSub := issueReverseReady(t, sSub, NodeAddParams{Role: "exit", Name: "sub-check"})
	stSub := sSub.NodeStatus(context.Background(), pSub.JobID)
	if stSub.OK || stSub.Code != "SUB_TOKEN_CHANGED" || stSub.Verified {
		t.Fatalf("expected SUB_TOKEN_CHANGED from NodeStatus, got %+v", stSub)
	}

	// Verify cancelled NodeAdd clears held ssh handle.
	fcCancel := newFakeNodeAddControl()
	fcCancel.panelSubmitted, fcCancel.sshSubmitted = true, true
	sCancel := newTestNodeAddService(t, fcCancel)
	pCancel := prepareReadySSH(t, sCancel, NodeAddParams{Role: "exit", Name: "node-cancel"})
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	resCancel := sCancel.NodeAdd(cctx, NodeAddParams{JobID: pCancel.JobID, Step: "start"})
	if resCancel.OK || resCancel.Code != "CANCELLED" || !fcCancel.cleared(testSSHHandle) {
		t.Fatalf("expected CANCELLED with cleared ssh handle, got %+v cleared=%v", resCancel, fcCancel.clearedHandles)
	}

	// Failure during join ALSO clears ssh handle via defer.
	fc2 := newFakeNodeAddControl()
	fc2.panelSubmitted, fc2.sshSubmitted, fc2.fpApproved, fc2.addApproved = true, true, true, true
	fc2.joinErr = context.Canceled
	s2 := newTestNodeAddService(t, fc2)
	p2 := prepareReadySSH(t, s2, NodeAddParams{Role: "exit", Name: "node-fail"})
	s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "check"})
	r2 := s2.NodeAdd(context.Background(), NodeAddParams{JobID: p2.JobID, Mode: "ssh", Step: "start"})
	if r2.OK || !fc2.cleared(testSSHHandle) {
		t.Fatalf("expected failure to clear ssh handle, got %+v cleared=%v", r2, fc2.clearedHandles)
	}
}

func TestNodeAddPinnedPreflightAfterFingerprintTrustAndExplicitTokens(t *testing.T) {
	// 1. After trust_fingerprint is approved, check MUST immediately run pinned PreflightNodeSSH
	// and abort on NODE_CONFLICT before ever opening node_add approval.
	fc := newFakeNodeAddControl()
	fc.panelSubmitted, fc.sshSubmitted = true, true
	var pinnedCalls atomic.Int32
	fc.preflightFn = func(_ context.Context, _ string, pinnedFP string) (NodeSSHPreflightResult, error) {
		if pinnedFP == "" {
			return NodeSSHPreflightResult{
				TargetHost:  "203.0.113.20",
				Port:        22,
				Username:    "root",
				Fingerprint: testPinnedFP,
				HostKeyType: "ED25519",
				Ready:       true,
			}, nil
		}
		pinnedCalls.Add(1)
		return NodeSSHPreflightResult{
			TargetHost:       "203.0.113.20",
			Port:             22,
			Username:         "root",
			Fingerprint:      pinnedFP,
			HostKeyType:      "ED25519",
			Ready:            false,
			ExistingConflict: true,
			ConflictReason:   "/etc/sing-box already exists",
		}, nil
	}
	s := newTestNodeAddService(t, fc)
	prep := prepareReadySSH(t, s, NodeAddParams{Role: "exit", Name: "node-postfp-conflict"})

	c1 := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if !c1.OK || !c1.ActionRequired || c1.Code != "FINGERPRINT_CONFIRMATION_REQUIRED" {
		t.Fatalf("expected FINGERPRINT_CONFIRMATION_REQUIRED, got %+v", c1)
	}
	fc.fpApproved = true
	c2 := s.NodeAdd(context.Background(), NodeAddParams{JobID: prep.JobID, Mode: "ssh", Step: "check"})
	if c2.OK || c2.Code != "NODE_CONFLICT" || pinnedCalls.Load() != 1 || !fc.cleared(testSSHHandle) {
		t.Fatalf("expected immediate pinned NODE_CONFLICT with ssh cleared, got %+v pinnedCalls=%d", c2, pinnedCalls.Load())
	}
	for _, act := range fc.seenApprovalPairs {
		if act == "node_add" {
			t.Fatal("node_add approval must not be opened when post-fingerprint preflight detects conflict")
		}
	}

	// 2. Explicit mismatched approval_id / check_token must be rejected instead of silently ignored.
	fcTok := newFakeNodeAddControl()
	fcTok.panelSubmitted, fcTok.sshSubmitted, fcTok.fpApproved = true, true, true
	sTok := newTestNodeAddService(t, fcTok)
	pTok := prepareReadySSH(t, sTok, NodeAddParams{Role: "exit", Name: "node-tokens"})
	cTok := sTok.NodeAdd(context.Background(), NodeAddParams{JobID: pTok.JobID, Mode: "ssh", Step: "check"})
	if !cTok.OK || !cTok.ActionRequired {
		t.Fatalf("expected pending node_add confirmation, got %+v", cTok)
	}
	badCheck := sTok.NodeAdd(context.Background(), NodeAddParams{
		JobID:      pTok.JobID,
		Mode:       "ssh",
		Step:       "start",
		CheckToken: "chk_00000000000000000000000000000000",
	})
	if badCheck.OK || badCheck.Code != "CHECK_TOKEN_MISMATCH" {
		t.Fatalf("expected CHECK_TOKEN_MISMATCH, got %+v", badCheck)
	}
	badAppr := sTok.NodeAdd(context.Background(), NodeAddParams{
		JobID:      pTok.JobID,
		Mode:       "ssh",
		Step:       "start",
		ApprovalID: "ap_wrong_0123456789abcdef0123",
	})
	if badAppr.OK || badAppr.Code != "APPROVAL_MISMATCH" {
		t.Fatalf("expected APPROVAL_MISMATCH, got %+v", badAppr)
	}
}
