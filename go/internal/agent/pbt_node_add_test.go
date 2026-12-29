package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type strictApproval struct {
	id          string
	action      string
	payloadHash [32]byte
	decision    string
	fingerprint string
}

type strictNodeAddControl struct {
	mu sync.Mutex

	panelReqID  string
	sshReqID    string
	panelHandle string
	sshHandle   string
	joinToken   string
	joinCmd     string

	panelSubmitted bool
	sshSubmitted   bool

	remoteFP            string
	driftWithoutErrOnce bool
	expireNextJoin      bool
	seq                 int

	pending                 map[string]*strictApproval
	consumedAddApprovals    map[string]int
	consumedApprovalHistory []string
	lastConsumedAddID       string
	activeAddApprovalID     string
	lastFPApprovalID        string

	joinCalls          int
	pairCalls          int
	joinWithoutConsume int
	clearedHandles     []string

	verifyJoined   bool
	verifyOK       bool
	verifySubClean bool
	masterOrigin   string
}

func newStrictNodeAddControl(trial int) *strictNodeAddControl {
	tok := fmt.Sprintf("jt_secret_canary_%03d_token", trial)
	origin := "https://master.ownline.invalid:8443"
	return &strictNodeAddControl{
		panelReqID:           testPanelReqID,
		sshReqID:             testSSHReqID,
		panelHandle:          testPanelHandle,
		sshHandle:            testSSHHandle,
		joinToken:            tok,
		joinCmd:              "curl -fsSL " + origin + "/join/" + tok + " | sudo sh",
		panelSubmitted:       true,
		sshSubmitted:         true,
		remoteFP:             fmt.Sprintf("SHA256:initial_fp_%03d", trial),
		pending:              make(map[string]*strictApproval),
		consumedAddApprovals: make(map[string]int),
		verifyJoined:         true,
		verifyOK:             true,
		verifySubClean:       true,
		masterOrigin:         origin,
	}
}

func hashApprovalRequest(action string, body map[string]any) [32]byte {
	payload := make(map[string]any, len(body))
	for k, v := range body {
		if k != "approval_id" {
			payload[k] = v
		}
	}
	b, _ := json.Marshal([]any{action, payload})
	return sha256.Sum256(b)
}

func (c *strictNodeAddControl) approvePending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for _, a := range c.pending {
		if a.decision == "" {
			a.decision = "approve"
			count++
		}
	}
	return count
}

func (c *strictNodeAddControl) denyPending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for _, a := range c.pending {
		if a.decision == "" {
			a.decision = "deny"
			count++
		}
	}
	return count
}

func (c *strictNodeAddControl) Request(_ context.Context, path string, body map[string]any) (int, map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch path {
	case "/api/vault/request":
		slot, _ := body["slot"].(string)
		if slot == "ssh" {
			return 201, map[string]any{"request_id": c.sshReqID, "slot": "ssh", "state": "pending"}
		}
		return 201, map[string]any{"request_id": c.panelReqID, "slot": "panel_auth", "state": "pending"}
	case "/api/vault/status?id=" + c.panelReqID:
		if c.panelSubmitted {
			return 200, map[string]any{"request_id": c.panelReqID, "slot": "panel_auth", "state": "submitted", "handle": c.panelHandle}
		}
		return 200, map[string]any{"request_id": c.panelReqID, "slot": "panel_auth", "state": "pending"}
	case "/api/vault/status?id=" + c.sshReqID:
		if c.sshSubmitted {
			return 200, map[string]any{"request_id": c.sshReqID, "slot": "ssh", "state": "submitted", "handle": c.sshHandle}
		}
		return 200, map[string]any{"request_id": c.sshReqID, "slot": "ssh", "state": "pending"}
	case "/api/vault/clear":
		if h, _ := body["handle"].(string); h != "" {
			c.clearedHandles = append(c.clearedHandles, h)
		}
		return 200, map[string]any{"ok": true}
	case "/api/approval/request":
		action, _ := body["action"].(string)
		if action != "trust_fingerprint" && action != "node_add" {
			return 400, map[string]any{"code": "APPROVAL_INVALID"}
		}
		fp, _ := body["fingerprint"].(string)
		h := hashApprovalRequest(action, body)
		id, _ := body["approval_id"].(string)
		if id == "" {
			for _, existing := range c.pending {
				if existing.payloadHash == h && existing.decision == "" && existing.fingerprint == fp {
					return 202, map[string]any{"approval_id": existing.id}
				}
			}
			c.seq++
			prefix := "ap_add_"
			if action == "trust_fingerprint" {
				prefix = "ap_fp_"
			}
			newID := fmt.Sprintf("%s%024x", prefix, c.seq)
			c.pending[newID] = &strictApproval{
				id:          newID,
				action:      action,
				payloadHash: h,
				fingerprint: fp,
			}
			if action == "trust_fingerprint" {
				c.lastFPApprovalID = newID
			}
			return 202, map[string]any{"approval_id": newID}
		}
		entry := c.pending[id]
		if entry == nil {
			// Already consumed (single-use) or never existed.
			return 409, map[string]any{"code": "APPROVAL_EXPIRED"}
		}
		if entry.payloadHash != h || (fp != "" && entry.fingerprint != fp) {
			return 409, map[string]any{"code": "APPROVAL_MISMATCH"}
		}
		if entry.decision == "" {
			return 202, map[string]any{"approval_id": entry.id}
		}
		// Single-use consumption: delete immediately upon decision delivery.
		delete(c.pending, id)
		if entry.decision != "approve" {
			return 403, map[string]any{"code": "APPROVAL_DENIED"}
		}
		c.consumedApprovalHistory = append(c.consumedApprovalHistory, id)
		if entry.action == "node_add" {
			c.consumedAddApprovals[id] = 0
			c.activeAddApprovalID = id
			c.lastConsumedAddID = id
		}
		return 200, map[string]any{"approved": true, "code": "APPROVED"}
	default:
		return 404, map[string]any{"code": "NOT_FOUND"}
	}
}

func (c *strictNodeAddControl) CheckMasterForNodeAdd(_ context.Context, _, _ string) (MasterCheckResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return MasterCheckResult{
		MasterOrigin:   c.masterOrigin,
		Version:        "1.4.1",
		Compatible:     true,
		NameConflict:   false,
		NodeCount:      1,
		SubTokenDigest: digest("sub-tok-initial"),
	}, nil
}

func (c *strictNodeAddControl) IssueNodeJoinToken(_ context.Context, _ string, _ NodeJoinTokenSpec) (NodeJoinTokenOutput, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return NodeJoinTokenOutput{
		Token:        c.joinToken,
		Command:      c.joinCmd,
		ExpiresIn:    900,
		ExpiresAt:    time.Now().Add(15 * time.Minute).Unix(),
		MasterOrigin: c.masterOrigin,
	}, nil
}

func (c *strictNodeAddControl) PreflightNodeSSH(_ context.Context, _, pinnedFP string) (NodeSSHPreflightResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pinnedFP != "" && c.remoteFP != pinnedFP {
		if c.driftWithoutErrOnce {
			c.driftWithoutErrOnce = false
			return NodeSSHPreflightResult{
				TargetHost:  "203.0.113.20",
				Port:        22,
				Username:    "root",
				Fingerprint: c.remoteFP,
				HostKeyType: "ED25519",
				Ready:       true,
			}, nil
		}
		return NodeSSHPreflightResult{}, ErrTargetChanged
	}
	return NodeSSHPreflightResult{
		TargetHost:  "203.0.113.20",
		Port:        22,
		Username:    "root",
		Fingerprint: c.remoteFP,
		HostKeyType: "ED25519",
		Ready:       true,
	}, nil
}

func (c *strictNodeAddControl) ExecuteNodeSSHJoin(_ context.Context, _, _, pinnedFP string, req NodeJoinTokenSpec) (NodeSSHJoinResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.joinCalls++
	if c.activeAddApprovalID == "" {
		c.joinWithoutConsume++
	} else {
		c.consumedAddApprovals[c.activeAddApprovalID]++
		c.activeAddApprovalID = ""
	}
	if pinnedFP == "" || c.remoteFP != pinnedFP {
		return NodeSSHJoinResult{}, ErrTargetChanged
	}
	if c.expireNextJoin {
		c.expireNextJoin = false
		return NodeSSHJoinResult{}, errors.New("JOIN_TOKEN_EXPIRED: " + c.joinToken + " password=SSH_CANARY_PW")
	}
	return NodeSSHJoinResult{
		Joined:             true,
		NodeName:           req.Name,
		NodeRole:           req.Role,
		PanelInstalled:     false,
		ProvenanceVerified: true,
	}, nil
}

func (c *strictNodeAddControl) PairRelayNode(_ context.Context, _, _, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pairCalls++
	return nil
}

func (c *strictNodeAddControl) PollAndVerifyNode(_ context.Context, _, name string) (NodeVerifyResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return NodeVerifyResult{
		Joined:            c.verifyJoined,
		Verified:          c.verifyOK,
		NodeName:          name,
		NodeRole:          "exit",
		NodeCount:         2,
		SubTokenUnchanged: c.verifySubClean,
		Health:            map[string]any{"status": "ok"},
	}, nil
}

func (c *strictNodeAddControl) ClearVaultHandle(handle string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearedHandles = append(c.clearedHandles, handle)
}

func assertCheckpointClean(t *testing.T, dir, jobID string, extraCanaries ...string) {
	t.Helper()
	if jobID == "" {
		return
	}
	p := filepath.Join(dir, jobID+".json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	banned := []string{
		testPanelHandle, testSSHHandle, testPanelReqID, testSSHReqID,
		"ap_fp_", "ap_add_", "chk_", "vh_", "vr_",
		"vault_handle", "join_token", "join_command", "sub_token", "sub_url",
		"check_token", "approval_id", "password", "private_key", "SSH_CANARY_PW",
	}
	banned = append(banned, extraCanaries...)
	for _, needle := range banned {
		if needle != "" && bytes.Contains(raw, []byte(needle)) {
			t.Fatalf("checkpoint %s leaked sensitive marker %q: %s", jobID, needle, raw)
		}
	}
}

func TestPBTNodeAddStateMachine(t *testing.T) {
	t.Parallel()
	const trials = 140
	rng := rand.New(rand.NewPCG(0x4E0DEADD, 0xA9E1706))

	type opKind int
	const (
		opCheck opKind = iota
		opApprove
		opStart
		opReplayApprove
		opMutateHostFP
		opExpireJoinToken
		opVerify
		opDeny
	)

	for trial := 0; trial < trials; trial++ {
		ctl := newStrictNodeAddControl(trial)
		svc := newTestNodeAddService(t, ctl)
		role := "exit"
		autoPair := false
		if rng.IntN(2) == 1 {
			role = "relay"
			autoPair = rng.IntN(2) == 1
		}
		name := fmt.Sprintf("pbt-node-%03d", trial)
		prep := svc.NodeAdd(context.Background(), NodeAddParams{
			Mode: "ssh", Step: "prepare", Role: role, Name: name, AutoPair: autoPair,
		})
		if !prep.ActionRequired || prep.Slot != "panel_auth" {
			t.Fatalf("trial %d: expected panel_auth prompt, got %+v", trial, prep)
		}
		jobID := prep.JobID
		// Complete dual-slot prepare so the state machine exercises check/approve/start/mutate/expire/verify.
		p2 := svc.NodeAdd(context.Background(), NodeAddParams{JobID: jobID, Mode: "ssh", Step: "prepare"})
		if !p2.ActionRequired || p2.Slot != "ssh" {
			t.Fatalf("trial %d: expected ssh prompt, got %+v", trial, p2)
		}
		p3 := svc.NodeAdd(context.Background(), NodeAddParams{JobID: jobID, Mode: "ssh", Step: "prepare"})
		if !p3.OK || p3.Code != "NODE_ADD_READY" {
			t.Fatalf("trial %d: expected NODE_ADD_READY, got %+v", trial, p3)
		}

		steps := 12 + rng.IntN(14)
		fpMutatedSincePin := false
		joinExpiredArmed := false
		verified := false
		mutationSeq := 0

		for step := 0; step < steps; step++ {
			var op opKind
			roll := rng.IntN(100)
			switch {
			case roll < 22:
				op = opCheck
			case roll < 42:
				op = opApprove
			case roll < 60:
				op = opStart
			case roll < 74:
				op = opReplayApprove
			case roll < 84:
				op = opMutateHostFP
			case roll < 91:
				op = opExpireJoinToken
			case roll < 97:
				op = opVerify
			default:
				op = opDeny
			}

			switch op {
			case opCheck:
				m := svc.memory(jobID)
				wasPinned := m.fpApproved && m.pinnedFP != "" && m.slotHandle("ssh") != ""
				pinnedBefore := m.pinnedFP
				res := svc.NodeAdd(context.Background(), NodeAddParams{JobID: jobID, Mode: "ssh", Step: "check"})
				if wasPinned && fpMutatedSincePin && !verified {
					if res.OK || res.Code != "TARGET_CHANGED" {
						t.Fatalf("trial %d step %d: check ignored fingerprint drift (pinned=%s remote=%s): %+v",
							trial, step, pinnedBefore, ctl.remoteFP, res)
					}
					fpMutatedSincePin = false
				}
				if res.Code == "NODE_ADD_CHECK_READY" {
					// If check itself consumed a pre-approved node_add approval, clear activeAddApprovalID tracking
					// only stays non-zero until start runs or next check; assert no join executed during check.
					ctl.mu.Lock()
					if ctl.joinWithoutConsume != 0 {
						t.Fatalf("trial %d step %d: check triggered join without consumed approval", trial, step)
					}
					ctl.mu.Unlock()
				}

			case opApprove:
				ctl.approvePending()

			case opDeny:
				ctl.denyPending()

			case opStart:
				m := svc.memory(jobID)
				hadPin := m.fpApproved && m.pinnedFP != ""
				hadCheck := m.nodeCheck != ""
				ctl.mu.Lock()
				joinsBefore := ctl.joinCalls
				ctl.mu.Unlock()
				// Exercise both error-based and err==nil fingerprint drift detection in start.
				if fpMutatedSincePin && rng.IntN(2) == 0 {
					ctl.mu.Lock()
					ctl.driftWithoutErrOnce = true
					ctl.mu.Unlock()
				}
				res := svc.NodeAdd(context.Background(), NodeAddParams{JobID: jobID, Mode: "ssh", Step: "start"})
				ctl.mu.Lock()
				joinsAfter := ctl.joinCalls
				// Clear any leftover active token if start failed before calling ExecuteNodeSSHJoin.
				if joinsAfter == joinsBefore {
					ctl.activeAddApprovalID = ""
				}
				ctl.mu.Unlock()

				if verified {
					if !res.OK || res.Code != "NODE_VERIFIED" || joinsAfter != joinsBefore {
						t.Fatalf("trial %d step %d: verified job did not short-circuit cleanly: %+v (joins %d->%d)",
							trial, step, res, joinsBefore, joinsAfter)
					}
					break
				}
				if hadPin && hadCheck && fpMutatedSincePin && joinsAfter > joinsBefore {
					t.Fatalf("trial %d step %d: start executed join despite fingerprint drift: %+v", trial, step, res)
				}
				if joinsAfter > joinsBefore && res.Code == "JOIN_TOKEN_EXPIRED" {
					joinExpiredArmed = false
					if res.OK || !res.Retryable {
						t.Fatalf("trial %d step %d: JOIN_TOKEN_EXPIRED must be retryable failure: %+v", trial, step, res)
					}
					if strings.Contains(res.Message, ctl.joinToken) || strings.Contains(res.Message, "SSH_CANARY_PW") {
						t.Fatalf("trial %d step %d: JOIN_TOKEN_EXPIRED leaked secret in message: %q", trial, step, res.Message)
					}
				}
				if res.Code == "TARGET_CHANGED" {
					fpMutatedSincePin = false
				}
				if res.Code == "NODE_VERIFIED" && res.OK {
					verified = true
				}

			case opReplayApprove:
				ctl.mu.Lock()
				var staleID string
				if len(ctl.consumedApprovalHistory) > 0 {
					staleID = ctl.consumedApprovalHistory[rng.IntN(len(ctl.consumedApprovalHistory))]
				}
				joinsBefore := ctl.joinCalls
				ctl.mu.Unlock()
				if staleID == "" {
					continue
				}
				// Replaying a consumed approval directly against the control store MUST always fail closed.
				stCode, _ := ctl.Request(context.Background(), "/api/approval/request", map[string]any{
					"action":      "node_add",
					"approval_id": staleID,
				})
				if stCode == 200 {
					t.Fatalf("trial %d step %d: single-use approval %s was replayed with HTTP 200", trial, step, staleID)
				}
				replayStep := "start"
				if rng.IntN(2) == 0 {
					replayStep = "check"
				}
				res := svc.NodeAdd(context.Background(), NodeAddParams{
					JobID: jobID, Mode: "ssh", Step: replayStep, ApprovalID: staleID,
				})
				ctl.mu.Lock()
				joinsAfter := ctl.joinCalls
				ctl.mu.Unlock()
				if joinsAfter != joinsBefore {
					t.Fatalf("trial %d step %d: replaying stale approval %s on %s executed join (%d->%d): %+v",
						trial, step, staleID, replayStep, joinsBefore, joinsAfter, res)
				}
				if replayStep == "start" && !verified && res.OK && !res.ActionRequired {
					t.Fatalf("trial %d step %d: replaying stale approval %s succeeded unexpectedly: %+v", trial, step, staleID, res)
				}

			case opMutateHostFP:
				mutationSeq++
				newFP := fmt.Sprintf("SHA256:mutated_fp_%03d_%02d", trial, mutationSeq)
				m := svc.memory(jobID)
				ctl.mu.Lock()
				ctl.remoteFP = newFP
				ctl.mu.Unlock()
				if m.fpApproved && m.pinnedFP != "" && m.pinnedFP != newFP {
					fpMutatedSincePin = true
				}

			case opExpireJoinToken:
				ctl.mu.Lock()
				ctl.expireNextJoin = true
				ctl.mu.Unlock()
				joinExpiredArmed = true

			case opVerify:
				ctl.mu.Lock()
				ctl.verifyJoined = rng.IntN(4) != 0
				ctl.verifyOK = rng.IntN(4) != 0
				ctl.verifySubClean = rng.IntN(5) != 0
				wantJoined := ctl.verifyJoined
				wantOK := ctl.verifyOK
				wantSubClean := ctl.verifySubClean
				ctl.mu.Unlock()
				st := svc.NodeStatus(context.Background(), jobID)
				if wantJoined && !wantSubClean && (st.OK || st.Code != "SUB_TOKEN_CHANGED" || st.Verified) {
					t.Fatalf("trial %d step %d: NodeStatus missed SUB_TOKEN_CHANGED: %+v", trial, step, st)
				}
				if wantJoined && wantOK && wantSubClean && st.Verified {
					verified = true
				}
			}

			// Invariants enforced after every single operation.
			ctl.mu.Lock()
			if ctl.joinWithoutConsume != 0 {
				t.Fatalf("trial %d step %d: join executed %d times without single-use approval consumption",
					trial, step, ctl.joinWithoutConsume)
			}
			for id, cnt := range ctl.consumedAddApprovals {
				if cnt > 1 {
					t.Fatalf("trial %d step %d: single-use approval %s executed join %d times", trial, step, id, cnt)
				}
			}
			if ctl.pairCalls > 1 {
				t.Fatalf("trial %d step %d: PairRelayNode called %d times", trial, step, ctl.pairCalls)
			}
			ctl.mu.Unlock()
			assertCheckpointClean(t, svc.Jobs.Dir, jobID, ctl.joinToken, ctl.joinCmd)
		}
		_ = joinExpiredArmed
	}
}
