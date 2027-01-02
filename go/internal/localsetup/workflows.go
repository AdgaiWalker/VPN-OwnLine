package localsetup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
)

var validVaultRequestID = regexp.MustCompile(`^vr_[0-9a-f]{32}$`)

type memoryResponseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (m *memoryResponseWriter) Header() http.Header {
	if m.header == nil {
		m.header = make(http.Header)
	}
	return m.header
}

func (m *memoryResponseWriter) WriteHeader(code int) {
	if m.status == 0 {
		m.status = code
	}
}

func (m *memoryResponseWriter) Write(p []byte) (int, error) {
	if m.status == 0 {
		m.status = http.StatusOK
	}
	return m.body.Write(p)
}

func installStep(step, jobID string) string {
	if jobID != "" && !agent.ValidJobID(jobID) {
		return ""
	}
	switch step {
	case "prepare":
		return "vault_request"
	case "check":
		if jobID != "" {
			return "ssh_check"
		}
	case "start":
		if jobID != "" {
			return "install"
		}
	}
	return ""
}

func intField(m map[string]any, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	default:
		return 0
	}
}

func (s *Server) workflowJobsDir() string {
	sp := s.statePath
	if sp == "" {
		sp = DefaultStatePath()
	}
	return filepath.Join(filepath.Dir(sp), "jobs")
}

// workflowControl implements agent.Control and node-add execution directly
// against *Server in-process without opening a TCP loopback connection.
type workflowControl struct {
	srv *Server
}

func (w workflowControl) OpenVault(requestID string) bool {
	if w.srv == nil || w.srv.Guard == nil || w.srv.openLocal == nil || !validVaultRequestID.MatchString(requestID) {
		return false
	}
	w.srv.openLocal(w.srv.Guard.Origin + "/vault?req=" + url.QueryEscape(requestID))
	return true
}

func (w workflowControl) Request(ctx context.Context, path string, body map[string]any) (int, map[string]any) {
	if w.srv == nil || w.srv.Guard == nil || w.srv.Guard.Token == "" || !strings.HasPrefix(path, "/api/") {
		return 0, nil
	}
	u, err := url.Parse(w.srv.Guard.Origin + path)
	if err != nil || u.Scheme != "http" || u.Host != w.srv.Guard.Host || !strings.HasPrefix(u.Path, "/api/") {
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
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return 0, nil
	}
	if ctx.Err() != nil {
		return 0, nil
	}
	req.RemoteAddr = w.srv.Guard.Host
	req.Host = w.srv.Guard.Host
	req.Header.Set("Cookie", w.srv.Guard.CookieName()+"="+w.srv.Guard.Token)
	if body != nil {
		req.Header.Set("Origin", w.srv.Guard.Origin)
		req.Header.Set("Content-Type", "application/json")
	}
	rw := &memoryResponseWriter{}
	w.srv.ServeHTTP(rw, req)
	status := rw.status
	if status == 0 {
		status = http.StatusOK
	}
	var data map[string]any
	if json.NewDecoder(io.LimitReader(&rw.body, 1<<20)).Decode(&data) != nil || data == nil {
		return 0, nil
	}
	if u.Path == "/api/vault/request" && status == http.StatusCreated {
		if id, _ := data["request_id"].(string); validVaultRequestID.MatchString(id) {
			w.OpenVault(id)
		}
	}
	return status, data
}

func (w workflowControl) CheckMasterForNodeAdd(ctx context.Context, panelHandle, nodeName string) (agent.MasterCheckResult, error) {
	return w.srv.CheckMasterForNodeAdd(ctx, panelHandle, nodeName)
}
func (w workflowControl) IssueNodeJoinToken(ctx context.Context, panelHandle string, req agent.NodeJoinTokenSpec) (agent.NodeJoinTokenOutput, error) {
	return w.srv.IssueNodeJoinToken(ctx, panelHandle, req)
}
func (w workflowControl) PreflightNodeSSH(ctx context.Context, sshHandle, pinnedFP string) (agent.NodeSSHPreflightResult, error) {
	return w.srv.PreflightNodeSSH(ctx, sshHandle, pinnedFP)
}
func (w workflowControl) ExecuteNodeSSHJoin(ctx context.Context, panelHandle, sshHandle, pinnedFP string, req agent.NodeJoinTokenSpec) (agent.NodeSSHJoinResult, error) {
	return w.srv.ExecuteNodeSSHJoin(ctx, panelHandle, sshHandle, pinnedFP, req)
}
func (w workflowControl) PairRelayNode(ctx context.Context, panelHandle, nodeName, landingHost string) error {
	return w.srv.PairRelayNode(ctx, panelHandle, nodeName, landingHost)
}
func (w workflowControl) PollAndVerifyNode(ctx context.Context, panelHandle, nodeName string) (agent.NodeVerifyResult, error) {
	return w.srv.PollAndVerifyNode(ctx, panelHandle, nodeName)
}
func (w workflowControl) ClearVaultHandle(handle string) {
	w.srv.ClearVaultHandle(handle)
}

func (s *Server) newWorkflowService() *agent.Service {
	ctrl := workflowControl{srv: s}
	svc := agent.NewService(s.Version, ctrl)
	svc.Jobs.Dir = s.workflowJobsDir()
	return svc
}

func (s *Server) installWorkflowService() *agent.Service {
	s.workflowMu.Lock()
	defer s.workflowMu.Unlock()
	if s.installSvc == nil {
		s.installSvc = s.newWorkflowService()
	}
	return s.installSvc
}

func (s *Server) nodeWorkflowService() *agent.Service {
	s.workflowMu.Lock()
	defer s.workflowMu.Unlock()
	if s.nodeSvc == nil {
		s.nodeSvc = s.newWorkflowService()
	}
	return s.nodeSvc
}

func (s *Server) handleInstallWorkflow(w http.ResponseWriter, r *http.Request, body map[string]any) {
	step, stepOK := body["step"].(string)
	jobID, jobOK := body["job_id"].(string)
	tool := installStep(step, jobID)
	if len(body) != 2 || !stepOK || !jobOK || tool == "" {
		s.writeJSON(w, http.StatusBadRequest, agent.Fields{"ok": false, "code": "CLI_INVALID_ARGS"})
		return
	}
	if s.openLocal == nil {
		s.writeJSON(w, http.StatusOK, agent.Fields{
			"ok": false, "code": "APPROVAL_UI_UNAVAILABLE", "message": "请在可打开本机 OwnLine 窗口的桌面会话中继续。",
		})
		return
	}
	svc := s.installWorkflowService()
	s.writeJSON(w, http.StatusOK, svc.Execute(r.Context(), tool, agent.Input{JobID: jobID, Slot: "ssh"}))
}

func (s *Server) handleNodeWorkflow(w http.ResponseWriter, r *http.Request, body map[string]any) {
	svc := s.nodeWorkflowService()
	switch textField(body, "action") {
	case "add":
		params := agent.NodeAddParams{
			Mode:        textField(body, "mode"),
			Step:        textField(body, "step"),
			JobID:       textField(body, "job_id"),
			Name:        textField(body, "name"),
			Role:        textField(body, "role"),
			Port:        intField(body, "port"),
			LandingHost: textField(body, "landing_host"),
			AutoPair:    body["auto_pair"] == true,
			ApprovalID:  textField(body, "approval_id"),
			CheckToken:  textField(body, "check_token"),
		}
		res := svc.NodeAdd(r.Context(), params)
		if res.ActionRequired && s.openLocal == nil {
			s.writeJSON(w, http.StatusOK, agent.NodeAddResult{
				OK:      false,
				Code:    "APPROVAL_UI_UNAVAILABLE",
				Message: "请在可打开本机 OwnLine 窗口的桌面会话中完成凭据填写或确认。",
				JobID:   res.JobID,
			})
			return
		}
		if res.Mode == "ssh" {
			res.Command = ""
		}
		s.writeJSON(w, http.StatusOK, res)
	case "status":
		res := svc.NodeStatus(r.Context(), textField(body, "job_id"))
		if res.ActionRequired && s.openLocal == nil {
			s.writeJSON(w, http.StatusOK, agent.NodeStatusResult{
				OK:      false,
				Code:    "APPROVAL_UI_UNAVAILABLE",
				Message: "缺少本机总控面板授权，请在可打开本机 OwnLine 窗口的桌面会话中先完成登录。",
				JobID:   res.JobID,
			})
			return
		}
		s.writeJSON(w, http.StatusOK, res)
	default:
		s.writeJSON(w, http.StatusBadRequest, agent.Fields{"ok": false, "code": "CLI_INVALID_ARGS"})
	}
}
