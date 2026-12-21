package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
)

const initFrame = `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
const readyFrame = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
const listFrame = `{"jsonrpc":"2.0","id":0,"method":"tools/list"}`

func exchange(t *testing.T, server *Server, frames ...string) []response {
	t.Helper()
	var out bytes.Buffer
	if err := server.Serve(t.Context(), strings.NewReader(strings.Join(frames, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var replies []response
	dec := json.NewDecoder(&out)
	for {
		var reply response
		err := dec.Decode(&reply)
		if err == io.EOF {
			return replies
		}
		if err != nil || reply.JSONRPC != "2.0" || reply.ID == nil || (reply.Result == nil) == (reply.Error == nil) {
			t.Fatal("invalid JSON-RPC response")
		}
		replies = append(replies, reply)
	}
}

func TestHandshakeAndSessionIsolation(t *testing.T) {
	server := NewServer("", agent.MockReadOnly{})
	replies := exchange(t, server,
		readyFrame, listFrame,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{}}`,
		initFrame, listFrame, readyFrame, initFrame,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"doctor"}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`,
		`{"jsonrpc":"2.0","id":"ping","method":"ping"}`, listFrame)
	want := []int{-32002, -32602, 0, -32002, -32600, 0, 0}
	if len(replies) != len(want) {
		t.Fatalf("got %d replies, want %d", len(replies), len(want))
	}
	for i, r := range replies {
		code := 0
		if r.Error != nil {
			code = r.Error.Code
		}
		if code != want[i] {
			t.Fatalf("reply %d: got %d, want %d", i, code, want[i])
		}
	}
	if string(replies[2].ID) != `"init"` || string(replies[6].ID) != "0" {
		t.Fatal("IDs not preserved")
	}
	if r := exchange(t, server, listFrame); len(r) != 1 || r[0].Error == nil || r[0].Error.Code != -32002 {
		t.Fatal("new session inherited previous initialization")
	}
}

func TestMalformedAndOversizeFrames(t *testing.T) {
	s := NewServer("test", agent.MockReadOnly{})
	for _, tc := range []struct {
		raw  string
		code int
	}{
		{"{", -32700}, {"\xff", -32700}, {"[]", -32600}, {"null", -32600},
		{`{"jsonrpc":"2.0","id":{},"method":"ping"}`, -32600},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"method":"unknown"}`, -32601},
		{`{"jsonrpc":"2.0","id":1,"method":"ping","params":[]}`, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"doctor","arguments":null}}`, -32602},
	} {
		replies := exchange(t, s, initFrame, readyFrame, tc.raw, listFrame)
		if len(replies) != 3 || replies[1].Error == nil || replies[1].Error.Code != tc.code || replies[2].Error != nil {
			t.Fatalf("expected error %d followed by recovery", tc.code)
		}
		if tc.code == -32700 && string(replies[1].ID) != "null" {
			t.Fatal("missing null parse error ID")
		}
	}
	var out bytes.Buffer
	if err := s.Serve(t.Context(), strings.NewReader(strings.Repeat("x", maxFrameBytes+1)), &out); err == nil || out.Len() != 0 {
		t.Fatal("oversize frame was accepted or echoed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Serve(ctx, strings.NewReader(initFrame+"\n"), &out); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatal("cancelled context dispatched request")
	}
}

type recordingAPI struct {
	agent.MockReadOnly
	calls int
	limit int
}

type recordingExecutor struct{}

func (recordingExecutor) Execute(_ context.Context, _ string, _ agent.Input) agent.Result {
	return agent.Result{OK: true, Mode: "live", Code: "TEST", Message: "ok", State: agent.Fields{}, Next: []string{}, Evidence: agent.Evidence{}}
}

func TestReadOnlyLiveCatalogExcludesWriteTools(t *testing.T) {
	s := NewReadOnlyLiveServer("test", recordingExecutor{})
	defs := s.definitions()
	want := map[string]bool{"doctor": true, "status": true, "plan_intent": true, "logs": true}
	if len(defs) != len(want) {
		t.Fatalf("read-only catalog has %d tools, want %d", len(defs), len(want))
	}
	for _, def := range defs {
		name, _ := def["name"].(string)
		if !want[name] {
			t.Fatalf("unexpected read-only tool %q", name)
		}
		delete(want, name)
		annotations := def["annotations"].(map[string]bool)
		if !annotations["readOnlyHint"] || annotations["destructiveHint"] {
			t.Fatalf("unsafe annotation for %q: %+v", name, annotations)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing read-only tools: %v", want)
	}
}

func (r *recordingAPI) Logs(_ context.Context, limit int) (agent.LogsView, error) {
	r.calls++
	r.limit = limit
	return agent.LogsView{}, nil
}

func (r *recordingAPI) Plan(_ context.Context, _ string) (agent.PlanView, error) {
	r.calls++
	return agent.PlanView{}, errors.New("internal-error-canary")
}

func TestToolBoundaries(t *testing.T) {
	api := &recordingAPI{}
	s := NewServer("test", api)
	call := func(name string, args object) (ToolOutput, bool) {
		t.Helper()
		b, err := json.Marshal(object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": object{"name": name, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		state := ready
		reply := s.handle(t.Context(), b, &state)
		wire, err := json.Marshal(reply)
		if err != nil || bytes.Contains(wire, []byte("canary")) {
			t.Fatal("unsafe response")
		}
		if reply.Error != nil {
			if reply.Error.Code != -32602 {
				t.Fatal("unexpected RPC error")
			}
			return ToolOutput{}, true
		}
		result := reply.Result.(object)
		out := result["structuredContent"].(ToolOutput)
		if out.Mode != "mock" || result["isError"] == out.OK {
			t.Fatal("invalid mock envelope")
		}
		return out, false
	}
	for _, name := range []string{"install", "apply", "repair", "vault_request", "ssh_check", "revoke_device", "upgrade", "logs/../install", "shell"} {
		if _, rejected := call(name, object{"confirm": true}); !rejected {
			t.Fatalf("%s not blocked", name)
		}
	}
	for _, tc := range []struct {
		name string
		args object
	}{
		{"doctor", object{"path": "canary"}}, {"status", object{"host": "canary"}},
		{"plan_intent", object{}}, {"plan_intent", object{"intent": "  "}}, {"plan_intent", object{"intent": true}},
		{"plan_intent", object{"intent": strings.Repeat("测", maxIntent+1)}}, {"plan_intent", object{"intent": "test", "confirm": true}},
		{"logs", object{"limit": 0}}, {"logs", object{"limit": 51}}, {"logs", object{"limit": 1.5}},
		{"logs", object{"limit": nil}}, {"logs", object{"limit": "10"}}, {"logs", object{"path": "canary"}},
	} {
		if out, _ := call(tc.name, tc.args); out.Code != "MCP_INVALID_ARGUMENTS" {
			t.Fatalf("%s accepted invalid input", tc.name)
		}
	}
	for _, intent := range []string{"-----BEGIN OPENSSH PRIVATE KEY-----", "https://user:canary@example.invalid", "SecretId=canary",
		"secret_key: canary", "密码：canary", "Bearer canary", "https://example.invalid/s/canary", "vh_canary", "example.invalid:1234:name:canary"} {
		if out, _ := call("plan_intent", object{"intent": intent}); out.Code != "MCP_SECRET_INPUT_FORBIDDEN" {
			t.Fatal("sensitive intent passed guard")
		}
	}
	if api.calls != 0 {
		t.Fatal("invalid call reached implementation")
	}
	for _, n := range []int{0, 1, 50} {
		args := object{}
		if n > 0 {
			args["limit"] = n
		} else {
			n = defaultLogs
		}
		if out, _ := call("logs", args); !out.OK || api.limit != n {
			t.Fatalf("incorrect limit: %d", n)
		}
	}
	if out, _ := call("plan_intent", object{"intent": "input-canary"}); out.Code != "MCP_SERVICE_FAILED" || out.State != nil || api.calls != 4 {
		t.Fatal("backend error leaked or ignored")
	}
	s = NewServer("test", nil)
	if out, _ := call("status", object{}); out.Code != "MCP_UNAVAILABLE" || out.OK {
		t.Fatal("missing service succeeded")
	}
}

func TestMockSchemasAndViews(t *testing.T) {
	s := NewServer("test", agent.MockReadOnly{})
	expected := map[string]string{
		"doctor": "checked", "status": "observed", "plan_intent": "step_count", "logs": "event_count",
	}
	for _, def := range definitions() {
		name := def["name"].(string)
		field := expected[name]
		delete(expected, name)
		input, output := def["inputSchema"].(object), def["outputSchema"].(object)
		stateSchema := output["properties"].(object)["state"].(object)
		annotations := def["annotations"].(map[string]bool)
		if field == "" || input["additionalProperties"] != false || output["additionalProperties"] != false || stateSchema["additionalProperties"] != false || stateSchema["properties"].(object)[field] == nil ||
			!annotations["readOnlyHint"] || annotations["destructiveHint"] || annotations["openWorldHint"] {
			t.Fatalf("invalid contract for %s", name)
		}
		args := object{}
		if name == "plan_intent" {
			args["intent"] = strings.Repeat("测", maxIntent)
		}
		req, err := json.Marshal(object{"jsonrpc": "2.0", "method": "tools/call", "id": 2, "params": object{"name": name, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		replies := exchange(t, s, initFrame, readyFrame, string(req))
		if len(replies) != 2 || replies[1].Error != nil {
			t.Fatalf("missing result for %s", name)
		}
		out := replies[1].Result.(object)["structuredContent"].(object)
		view, ok := out["state"].(object)
		if !ok || len(view) != 1 || (view[field] != false && view[field] != float64(0)) || out["code"] != "MCP_MOCK" {
			t.Fatalf("unexpected mock view for %s", name)
		}
	}
	if len(expected) != 0 {
		t.Fatal("incomplete tool list")
	}
}
