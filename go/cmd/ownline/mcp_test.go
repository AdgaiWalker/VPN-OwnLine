package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Run the real CLI entry point over pipes. Keep stdin open until the last
// response so buffering until EOF, extra stdout and notification replies fail.
func TestOwnLineMCPStdio(t *testing.T) {
	if os.Getenv("OWNLINE_MCP_TEST_CHILD") == "1" {
		os.Args = []string{"ownline", "mcp", "--mock"}
		main()
		return
	}
	const canary = "do-not-echo-test-marker"
	dir := t.TempDir()
	logPath := filepath.Join(dir, "diag.jsonl")
	logData := []byte(`{"event":"` + canary + `"}` + "\n")
	if err := os.WriteFile(logPath, logData, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOwnLineMCPStdio$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OWNLINE_MCP_TEST_CHILD=1", "OWNLINE_DIAG_LOG="+logPath,
		"OWNLINE_LOCAL_STATE="+filepath.Join(dir, "absent.json"))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	stream := bufio.NewReader(out)
	type response struct {
		JSONRPC string              `json:"jsonrpc"`
		ID      int                 `json:"id"`
		Error   *struct{ Code int } `json:"error"`
		Result  struct {
			ProtocolVersion string `json:"protocolVersion"`
			Tools           []struct {
				Name        string
				Annotations struct{ ReadOnlyHint bool }
			}
			IsError           bool
			Content           []struct{ Type, Text string }
			StructuredContent map[string]any
		}
	}
	rpc := func(id int, method string, params any) response {
		t.Helper()
		req := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if id > 0 {
			req["id"] = id
		}
		if err := json.NewEncoder(in).Encode(req); err != nil {
			t.Fatal(err)
		}
		var reply response
		if id == 0 {
			return reply
		}
		line, err := stream.ReadBytes('\n')
		if err != nil || bytes.Contains(line, []byte(canary)) ||
			json.Unmarshal(line, &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != id {
			t.Fatalf("invalid, missing or unsafe reply to %s (id=%d, read=%v)", method, id, err)
		}
		return reply
	}
	const version = "2025-11-25"
	init := rpc(1, "initialize", map[string]any{"protocolVersion": version, "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "ownline-offline-test", "version": "1"}})
	if init.Result.ProtocolVersion != version {
		t.Fatal("protocol negotiation failed")
	}
	rpc(0, "notifications/initialized", struct{}{})
	tools := rpc(2, "tools/list", struct{}{}).Result.Tools
	want := map[string]bool{"doctor": true, "status": true, "plan_intent": true, "logs": true}
	for _, tool := range tools {
		if !want[tool.Name] || !tool.Annotations.ReadOnlyHint {
			t.Fatal("unexpected, duplicate or writable tool")
		}
		delete(want, tool.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing tools: %v", want)
	}
	call := func(id int, name string, args any) response {
		t.Helper()
		return rpc(id, "tools/call", map[string]any{"name": name, "arguments": args})
	}
	for i, name := range []string{"doctor", "status", "plan_intent", "logs"} {
		args := map[string]any{}
		switch name {
		case "plan_intent":
			args["intent"] = "检查本机"
		case "logs":
			args["limit"] = 1
		}
		r := call(i+3, name, args).Result
		data := r.StructuredContent
		message, _ := data["message"].(string)
		var text map[string]any
		if r.IsError || data["ok"] != true || data["mode"] != "mock" || data["code"] != "MCP_MOCK" || message == "" ||
			len(r.Content) != 1 || r.Content[0].Type != "text" ||
			json.Unmarshal([]byte(r.Content[0].Text), &text) != nil || !reflect.DeepEqual(text, data) {
			t.Fatalf("%s did not return identical text and structured mock results", name)
		}
	}
	for i, name := range []string{"install", "apply", "doctor"} {
		args := map[string]any{}
		if name == "doctor" {
			args["password"] = canary
		}
		r := call(i+7, name, args)
		if r.Error == nil && !r.Result.IsError {
			t.Fatalf("unexpected success for forbidden %s request", name)
		}
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.ReadByte(); err != io.EOF {
		t.Fatal("expected clean EOF with no extra stdout")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("MCP subprocess failed: %v", err)
	}
	if bytes.Contains(stderr.Bytes(), []byte(canary)) {
		t.Fatal("unexpected diagnostic content")
	}
	if got, err := os.ReadFile(logPath); err != nil || !bytes.Equal(got, logData) {
		t.Fatal("mock tools changed the diagnostic log")
	}
}

func TestMCPRejectsModeSwitches(t *testing.T) {
	for _, args := range [][]string{{"mcp", "--live"}, {"mcp", "install"}, {"mcp", "--mock", "--read-only"}, {"--json", "mcp"}} {
		var stdout bytes.Buffer
		if code := runWithIO(args, bytes.NewReader(nil), &stdout); code == 0 || stdout.Len() != 0 {
			t.Fatal("unexpected mode switch or non-protocol stdout")
		}
	}
}

func TestReadOnlyLiveMCPStdioCatalog(t *testing.T) {
	if os.Getenv("OWNLINE_READONLY_MCP_CHILD") == "1" {
		os.Args = []string{"ownline", "mcp", "--read-only"}
		main()
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReadOnlyLiveMCPStdioCatalog$")
	cmd.Env = append(os.Environ(), "OWNLINE_READONLY_MCP_CHILD=1", "OWNLINE_HEADLESS=1", "OWNLINE_LOCAL_STATE="+filepath.Join(t.TempDir(), "missing-state.json"))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(out)
	write := func(id int, method string, params any) map[string]any {
		t.Helper()
		req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
		if err := json.NewEncoder(in).Encode(req); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var response map[string]any
		if err := json.Unmarshal(line, &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	write(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "readonly-test", "version": "1"}})
	if err := json.NewEncoder(in).Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	listed := write(2, "tools/list", map[string]any{})
	tools := listed["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 4 {
		t.Fatalf("read-only tool count=%d", len(tools))
	}
	for _, raw := range tools {
		def := raw.(map[string]any)
		name := def["name"].(string)
		if name != "doctor" && name != "status" && name != "plan_intent" && name != "logs" {
			t.Fatalf("unexpected read-only tool %q", name)
		}
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnLineLiveMCPReadOnlyTools(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOwnLineLiveMCPReadOnlyTools$")
	cmd.Env = append(os.Environ(), "OWNLINE_LIVE_MCP_CHILD=1", "OWNLINE_HEADLESS=1",
		"HOME="+dir, "OWNLINE_LOCAL_STATE="+filepath.Join(dir, "missing-state.json"),
		"OWNLINE_DIAG_LOG="+filepath.Join(dir, "diag.jsonl"))
	if os.Getenv("OWNLINE_LIVE_MCP_CHILD") == "1" {
		os.Args = []string{"ownline", "mcp"}
		main()
		return
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(out)
	write := func(id int, method string, params any, notify bool) map[string]any {
		req := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if !notify {
			req["id"] = id
		}
		if err := json.NewEncoder(in).Encode(req); err != nil {
			t.Fatal(err)
		}
		if notify {
			return nil
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var response map[string]any
		if err := json.Unmarshal(line, &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	init := write(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "live-test", "version": "1"}}, false)
	if init["result"] == nil {
		t.Fatalf("initialize failed: %v", init)
	}
	write(0, "notifications/initialized", map[string]any{}, true)
	listed := write(2, "tools/list", map[string]any{}, false)
	tools := listed["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 10 {
		t.Fatalf("live tool count=%d", len(tools))
	}
	for i, name := range []string{"doctor", "status", "plan_intent", "logs"} {
		args := map[string]any{}
		if name == "plan_intent" {
			args["intent"] = "已有节点，只给 iPhone 接入"
		}
		if name == "logs" {
			args["limit"] = 1
		}
		res := write(i+3, "tools/call", map[string]any{"name": name, "arguments": args}, false)
		out := res["result"].(map[string]any)["structuredContent"].(map[string]any)
		if out["ok"] != true || out["mode"] != "live" {
			t.Fatalf("%s returned %v", name, out)
		}
	}
	_ = in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
