package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
)

func TestPBT_P22_NodeJoinRollbackOnAgentTokenIssueFailure(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	tokRec := srv.joinTokens.Create("jp-atomic", "exit", 443, nil, 900)

	// Obstruct agent_tokens.json with a directory so s.agentTokens.Issue fails with a real I/O error.
	agentTokPath := srv.agentTokens.Path()
	if err := os.MkdirAll(agentTokPath, 0o700); err != nil {
		t.Fatal(err)
	}

	payload := map[string]any{
		"token": tokRec.Token,
		"host":  "198.51.100.99",
		"port":  443,
		"uuid":  "88888888-8888-4888-8888-888888888888",
		"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"sid":   "abcd1234",
	}

	failRec := postJSONRequest(srv, "/join/register", payload)
	if failRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when agentTokens.Issue fails, got %d: %s", failRec.Code, failRec.Body.String())
	}
	nodesAfterFail, err := srv.nodes.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(nodesAfterFail) != 0 {
		t.Fatalf("orphan node remained after agentTokens.Issue failure: %+v", nodesAfterFail)
	}

	// Clear the obstruction and replay the exact same join token.
	if err := os.Remove(agentTokPath); err != nil {
		t.Fatal(err)
	}
	okRec := postJSONRequest(srv, "/join/register", payload)
	if okRec.Code != http.StatusOK {
		t.Fatalf("retry with restored join token expected 200, got %d: %s", okRec.Code, okRec.Body.String())
	}
	var resp struct {
		OK         bool   `json:"ok"`
		AgentHost  string `json:"agent_host"`
		AgentToken string `json:"agent_token"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.AgentHost != "198.51.100.99" || len(resp.AgentToken) != 64 {
		t.Fatalf("unexpected retry response: %+v", resp)
	}
	nodesAfterOK, err := srv.nodes.List()
	if err != nil || len(nodesAfterOK) != 1 || nodesAfterOK[0].Name != "jp-atomic" {
		t.Fatalf("expected single joined node jp-atomic after retry, got %+v err=%v", nodesAfterOK, err)
	}
	if valid, err := srv.agentTokens.Verify("198.51.100.99", resp.AgentToken); err != nil || !valid {
		t.Fatalf("issued agent token failed verification after retry: valid=%v err=%v", valid, err)
	}
}
