package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var (
	idPattern = regexp.MustCompile(`^job_[0-9a-f]{32}$`)
	hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
	deviceID  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	errJob    = errors.New("invalid or expired task")
)

func ValidJobID(id string) bool { return idPattern.MatchString(id) }

type Evidence struct {
	Fingerprint  bool  `json:"fingerprint_verified"`
	HTTPS        bool  `json:"https_ok"`
	Login        bool  `json:"login_ok"`
	Subscription bool  `json:"subscription_ok"`
	Fetched      bool  `json:"subscription_fetched"`
	Egress       bool  `json:"egress_verified"`
	VerifiedAt   int64 `json:"verified_at,omitempty"`
}

type SafeNodeView struct {
	ID       string `json:"id"`
	Protocol string `json:"protocol"`
	Role     string `json:"role"`
	Enabled  bool   `json:"enabled"`
}

type Event struct {
	Time  int64  `json:"time"`
	Phase string `json:"phase"`
}

// Job is the entire on-disk checkpoint. Approval IDs, browser URLs, vault
// references and raw responses only exist in the current process.
type Job struct {
	ID         string   `json:"job_id"`
	PlanDigest string   `json:"plan_digest"`
	Goal       string   `json:"goal"`
	Phase      string   `json:"phase"`
	Target     string   `json:"target_digest,omitempty"`
	Panel      string   `json:"panel_digest,omitempty"`
	Device     string   `json:"device_id,omitempty"`
	Evidence   Evidence `json:"evidence"`
	Started       bool     `json:"install_dispatched"`
	NodeAddMode   string   `json:"node_add_mode,omitempty"`
	NodeName      string   `json:"node_name,omitempty"`
	NodeRole      string   `json:"node_role,omitempty"`
	NodePort      int      `json:"node_port,omitempty"`
	LandingHost   string   `json:"landing_host,omitempty"`
	AutoPair      bool     `json:"auto_pair,omitempty"`
	MasterOrigin  string   `json:"master_origin,omitempty"`
	TargetHost    string   `json:"target_host,omitempty"`
	JoinExpiresAt int64    `json:"join_expires_at,omitempty"`
	NodeVerified  bool     `json:"node_verified,omitempty"`
	RelayPaired   bool     `json:"relay_paired,omitempty"`
	Created       int64    `json:"created_at"`
	Expires       int64    `json:"expires_at"`
	History       []Event  `json:"history"`
}

func newAddNodeJob(p NodeAddParams) Job {
	var raw [16]byte
	rand.Read(raw[:])
	now := time.Now()
	j := Job{
		ID:          "job_" + hex.EncodeToString(raw[:]),
		Goal:        "add_node",
		NodeAddMode: p.Mode,
		NodeName:    p.Name,
		NodeRole:    p.Role,
		NodePort:    p.Port,
		LandingHost: p.LandingHost,
		AutoPair:    p.AutoPair,
		Created:     now.Unix(),
		Expires:     now.Add(7 * 24 * time.Hour).Unix(),
	}
	j.PlanDigest = digest("v1/" + j.ID + "/" + j.Goal)
	j.move("created")
	return j
}

func newJob(slot string) Job {
	var raw [16]byte
	rand.Read(raw[:])
	now := time.Now()
	j := Job{ID: "job_" + hex.EncodeToString(raw[:]), Goal: "connect_existing_node", Created: now.Unix(), Expires: now.Add(7 * 24 * time.Hour).Unix()}
	if slot == "ssh" {
		j.Goal = "deploy_node"
	}
	j.PlanDigest = digest("v1/" + j.ID + "/" + j.Goal)
	j.move("created")
	return j
}

func (j *Job) move(phase string) {
	if j.Phase == phase {
		return
	}
	j.commitPhase(phase)
}

func (j *Job) commitPhase(phase string) {
	j.Phase = phase
	if len(j.History) > 0 && j.History[len(j.History)-1].Phase == phase {
		return
	}
	j.History = append(j.History, Event{Time: time.Now().Unix(), Phase: phase})
	if len(j.History) > 100 {
		j.History = j.History[len(j.History)-100:]
	}
}

func knownPhase(p string) bool {
	switch p {
	case "created", "awaiting_ssh", "awaiting_panel_auth", "ssh_ready", "panel_ready", "awaiting_fingerprint", "checked", "awaiting_install", "installing", "delivery_verified", "attention", "cancel_pending", "cancelled", "awaiting_pair", "pairing_created", "paired", "subscription_fetched", "challenge_pending", "egress_verified", "revoked", "expired", "awaiting_verify", "verifying",
		"awaiting_ssh_vault", "awaiting_node_join", "awaiting_fingerprint_approval", "awaiting_node_add_approval", "joining_node", "pairing_relay", "verifying_node", "node_verified":
		return true
	}
	return false
}

func (j Job) valid(id string) bool {
	if !ValidJobID(id) || j.ID != id || (j.Goal != "deploy_node" && j.Goal != "connect_existing_node" && j.Goal != "add_node") || j.PlanDigest != digest("v1/"+j.ID+"/"+j.Goal) || !knownPhase(j.Phase) || j.Expires <= time.Now().Unix() {
		return false
	}
	if j.Goal == "add_node" {
		if j.NodeAddMode != "" && j.NodeAddMode != "reverse" && j.NodeAddMode != "ssh" {
			return false
		}
		if j.NodeRole != "" && j.NodeRole != "exit" && j.NodeRole != "relay" {
			return false
		}
		if j.NodePort != 0 && (j.NodePort < 1 || j.NodePort > 65535) {
			return false
		}
	}
	if j.Target != "" && !hexDigest.MatchString(j.Target) || j.Panel != "" && !hexDigest.MatchString(j.Panel) || j.Device != "" && !deviceID.MatchString(j.Device) {
		return false
	}
	for _, e := range j.History {
		if !knownPhase(e.Phase) {
			return false
		}
	}
	return true
}

type Jobs struct{ Dir string }

func (s Jobs) save(j Job) error {
	if !j.valid(j.ID) {
		return errJob
	}
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return store.AtomicWriteFile(filepath.Join(s.Dir, j.ID+".json"), b, 0600)
}
func (s Jobs) read(id string) (Job, error) {
	var j Job
	if !ValidJobID(id) {
		return j, errJob
	}
	path := filepath.Join(s.Dir, id+".json")
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 65536 {
		return j, errJob
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &j) != nil || !j.valid(id) {
		return Job{}, errJob
	}
	return j, nil
}

// update serializes transitions across concurrent harnesses. Side effects
// have a checkpoint written before dispatch, so a lost reply is reconciled
// through status, never by silently installing a second time.
func (s Jobs) update(id, slot string, fn func(*Job) Result) Result {
	var j Job
	creating := id == ""
	if creating {
		if slot != "ssh" && slot != "panel_auth" {
			return invalid()
		}
		if err := os.MkdirAll(s.Dir, 0700); err != nil {
			return storeFailure()
		}
		j = newJob(slot)
		id = j.ID
	} else if !ValidJobID(id) {
		return invalid()
	} else if _, err := s.read(id); err != nil {
		return missing()
	}
	var result Result
	err := store.WithFileLock(filepath.Join(s.Dir, id+".json"), func(_ string) error {
		if !creating {
			var err error
			j, err = s.read(id)
			if err != nil {
				return err
			}
		}
		result = fn(&j)
		return s.save(j)
	})
	if errors.Is(err, errJob) {
		return missing()
	}
	if err != nil {
		return storeFailure()
	}
	return result
}

func (s Jobs) updateAddNode(id string, p NodeAddParams, fn func(*Job) NodeAddResult) NodeAddResult {
	var j Job
	creating := id == ""
	if creating {
		if err := os.MkdirAll(s.Dir, 0700); err != nil {
			return NodeAddResult{OK: false, Code: "JOB_STORE_FAILED", Message: "无法可靠保存任务进度，请核查本机状态再继续。"}
		}
		j = newAddNodeJob(p)
		id = j.ID
	} else if !ValidJobID(id) {
		return NodeAddResult{OK: false, Code: "CLI_INVALID_ARGS", Message: "参数无效，请按命令定义填写。"}
	} else if _, err := s.read(id); err != nil {
		return NodeAddResult{OK: false, Code: "JOB_NOT_FOUND", Message: "任务不存在、已过期或校验失败。请核对任务编号。"}
	}
	var res NodeAddResult
	err := store.WithFileLock(filepath.Join(s.Dir, id+".json"), func(_ string) error {
		if !creating {
			var err error
			j, err = s.read(id)
			if err != nil {
				return err
			}
		}
		res = fn(&j)
		return s.save(j)
	})
	if errors.Is(err, errJob) {
		return NodeAddResult{OK: false, Code: "JOB_NOT_FOUND", Message: "任务不存在、已过期或校验失败。请核对任务编号。"}
	}
	if err != nil {
		return NodeAddResult{OK: false, Code: "JOB_STORE_FAILED", Message: "无法可靠保存任务进度，请核查本机状态再继续。"}
	}
	return res
}
