// Package mcpserver implements a bounded subset of MCP over stdio. Each
// Serve call owns one handshake. It never opens a listener or starts a daemon.
package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
)

const (
	protocolVersion = "2025-11-25"
	maxFrameBytes   = 64 << 10
)

type Server struct {
	version  string
	api      agent.ReadOnlyAPI
	executor agent.Executor
	readOnly bool
}

func NewServer(version string, api agent.ReadOnlyAPI) *Server {
	if version == "" {
		version = "scaffold"
	}
	return &Server{version: version, api: api}
}

func NewLiveServer(version string, executor agent.Executor) *Server {
	return newLiveServer(version, executor, false)
}

// NewReadOnlyLiveServer keeps the real local executor but exposes only the
// four read tools. This is a server-side boundary for audit sessions, not a
// prompt-level hint.
func NewReadOnlyLiveServer(version string, executor agent.Executor) *Server {
	return newLiveServer(version, executor, true)
}

func newLiveServer(version string, executor agent.Executor, readOnly bool) *Server {
	if version == "" {
		version = "live"
	}
	return &Server{version: version, executor: executor, readOnly: readOnly}
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type phase int

const (
	fresh phase = iota
	negotiated
	ready
)

func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 4096), maxFrameBytes)
	enc := json.NewEncoder(out)
	state := fresh
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		reply := s.handle(ctx, sc.Bytes(), &state)
		if reply != nil {
			if err := enc.Encode(reply); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

func validID(id json.RawMessage) bool {
	if len(id) == 0 || id[0] == '"' {
		return true
	}
	var n int64
	return string(id) != "null" && json.Unmarshal(id, &n) == nil
}

func (s *Server) handle(ctx context.Context, line []byte, state *phase) *response {
	res := &response{JSONRPC: "2.0"}
	fail := func(code int, msg string) *response {
		res.Error = &rpcError{Code: code, Message: msg}
		return res
	}
	if !utf8.Valid(line) || !json.Valid(line) {
		return fail(-32700, "Parse error")
	}
	var req request
	if json.Unmarshal(line, &req) != nil || req.JSONRPC != "2.0" || req.Method == "" || !validID(req.ID) {
		return fail(-32600, "Invalid Request")
	}
	if req.ID == nil {
		// Notifications never trigger a tool or write a response.
		if req.Method == "notifications/initialized" && *state == negotiated && objectOrAbsent(req.Params) {
			*state = ready
		}
		return nil
	}
	res.ID = req.ID
	if !objectOrAbsent(req.Params) {
		return fail(-32602, "Invalid params")
	}
	switch req.Method {
	case "initialize":
		if *state != fresh {
			return fail(-32600, "Already initialized")
		}
		var p struct {
			ProtocolVersion string                         `json:"protocolVersion"`
			Capabilities    map[string]json.RawMessage     `json:"capabilities"`
			ClientInfo      struct{ Name, Version string } `json:"clientInfo"`
		}
		if json.Unmarshal(req.Params, &p) != nil || p.ProtocolVersion == "" || p.Capabilities == nil ||
			p.ClientInfo.Name == "" || p.ClientInfo.Version == "" {
			return fail(-32602, "Invalid initialize params")
		}
		*state = negotiated
		instructions := "Mock only. No live diagnostics, network, logs or deployment."
		if s.executor != nil {
			instructions = "Live OwnLine local control. Credentials and approvals stay in the local browser."
			if s.readOnly {
				instructions = "Live OwnLine read-only audit. Only doctor, status, plan_intent and logs are exposed."
			}
		}
		res.Result = map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]bool{"listChanged": false}},
			"serverInfo":      map[string]string{"name": "ownline-mcp", "version": s.version},
			"instructions":    instructions,
		}
	case "ping":
		res.Result = struct{}{}
	case "tools/list", "tools/call":
		if *state != ready {
			return fail(-32002, "Server not initialized")
		}
		if req.Method == "tools/list" {
			res.Result = map[string]any{"tools": s.definitions()}
			break
		}
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &call) != nil || call.Name == "" || !objectOrAbsent(call.Arguments) {
			return fail(-32602, "Invalid tool params")
		}
		var args map[string]json.RawMessage
		if call.Arguments != nil && json.Unmarshal(call.Arguments, &args) != nil {
			return fail(-32602, "Invalid tool arguments")
		}
		tool, found := s.lookup(call.Name)
		if !found {
			return fail(-32602, "Unknown tool")
		}
		if s.executor != nil {
			res.Result = tool.invokeLive(ctx, s.executor, args)
		} else {
			res.Result = tool.invoke(ctx, s.api, args)
		}
	default:
		return fail(-32601, "Method not found")
	}
	return res
}

func (s *Server) lookup(name string) (tool, bool) {
	for _, t := range s.catalog() {
		if t.name == name {
			return t, true
		}
	}
	return tool{}, false
}

func (s *Server) catalog() []tool {
	if s.executor != nil {
		if s.readOnly {
			return readOnlyCatalog()
		}
		return liveCatalog[:]
	}
	return mockCatalog[:]
}

func readOnlyCatalog() []tool {
	allowed := map[string]bool{"doctor": true, "status": true, "plan_intent": true, "logs": true}
	out := make([]tool, 0, len(allowed))
	for _, item := range liveCatalog {
		if allowed[item.name] {
			out = append(out, item)
		}
	}
	return out
}

func (s *Server) definitions() []object {
	return definitionsFor(s.catalog(), s.executor != nil)
}

// RawMessage has already been validated and stripped of leading whitespace.
func objectOrAbsent(raw json.RawMessage) bool {
	return raw == nil || len(raw) > 0 && raw[0] == '{'
}
