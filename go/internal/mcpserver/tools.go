package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
)

const (
	maxIntent   = 512
	maxLogs     = 50
	defaultLogs = 20
)

// This is an allowlist, not a reflection of the CLI's command table.
// The tool catalogue and dispatch consult the same four entries.
type tool struct {
	name, description, field, fieldType string
}

var mockCatalog = [...]tool{
	{"doctor", "模拟本地自检接口，不检查真实环境。", "checked", "boolean"},
	{"status", "模拟状态查询，不接触本地服务或远程节点。", "observed", "boolean"},
	{"plan_intent", "模拟意图输入，不生成或执行真实计划。请勿输入凭据。", "step_count", "integer"},
	{"logs", "模拟事件查询，不读取真实日志。", "event_count", "integer"},
}

var liveCatalog = [...]tool{
	{"doctor", "检查本机 OwnLine 环境和已安装包。", "checked", "boolean"},
	{"status", "读取当前任务和面板的脱敏状态。", "phase", "string"},
	{"plan_intent", "根据用户目标和已验证状态生成最小计划。", "goal", "string"},
	{"logs", "读取任务关联的脱敏事件。", "event_count", "integer"},
	{"vault_request", "在本机打开安全凭据输入卡。", "slot", "string"},
	{"ssh_check", "使用用户在本机授权的 SSH 句柄检查服务器和指纹。", "phase", "string"},
	{"install", "在已确认目标上启动一次性安装任务。", "phase", "string"},
	{"apply", "执行已有面板的受限验证，或按任务 action 恢复/取消。", "phase", "string"},
	{"create_device_pairing", "在自有面板创建一次性设备配对。", "phase", "string"},
	{"verify_device", "读取目标设备的最新出网证据。", "phase", "string"},
}

type object = map[string]any

func (t tool) outputSchema(live bool) object {
	props := object{"ok": object{"type": "boolean"}, "code": object{"type": "string"}, "message": object{"type": "string"}}
	required := []string{"ok", "code", "mode", "message"}
	if live {
		props["mode"] = object{"type": "string", "const": "live"}
		props["requires_confirmation"] = object{"type": "boolean"}
		props["next_actions"] = object{"type": "array", "items": object{"type": "string"}}
		props["state"] = object{"type": "object"}
		props["evidence"] = object{"type": "object"}
		required = append(required, "state", "requires_confirmation", "next_actions", "evidence")
	} else {
		props["mode"] = object{"type": "string", "const": "mock"}
		props["state"] = object{"type": "object", "additionalProperties": false, "properties": object{t.field: object{"type": t.fieldType}}, "required": []string{t.field}}
	}
	return object{"type": "object", "additionalProperties": false, "properties": props, "required": required}
}

func definitions() []object { return definitionsFor(mockCatalog[:], false) }

func (t tool) inputSchema(live bool) object {
	props := object{}
	input := object{"type": "object", "properties": props, "additionalProperties": false}
	job := object{"type": "string", "pattern": "^job_[0-9a-f]{32}$"}
	if live && t.name != "doctor" {
		props["job_id"] = job
	}
	switch t.name {
	case "plan_intent":
		props["intent"] = object{"type": "string", "minLength": 1, "maxLength": maxIntent}
		input["required"] = []string{"intent"}
	case "logs":
		props["limit"] = object{"type": "integer", "minimum": 1, "maximum": maxLogs, "default": defaultLogs}
	case "vault_request":
		props["slot"] = object{"type": "string", "enum": []string{"ssh", "panel_auth"}}
		input["required"] = []string{"slot"}
	case "ssh_check", "install", "create_device_pairing", "verify_device", "apply":
		input["required"] = []string{"job_id"}
		if t.name == "apply" {
			props["action"] = object{"type": "string", "enum": []string{"verify", "resume", "cancel"}}
		}
	}
	return input
}
func definitionsFor(catalog []tool, live bool) []object {
	tools := make([]object, 0, len(catalog))
	for _, t := range catalog {
		localRead := !live || t.name == "doctor" || t.name == "logs" || t.name == "status" || t.name == "plan_intent"
		read := localRead || t.name == "verify_device"
		annotations := map[string]bool{"readOnlyHint": read, "idempotentHint": read, "openWorldHint": !localRead && t.name != "vault_request", "destructiveHint": live && (t.name == "install" || t.name == "apply")}
		tools = append(tools, object{"name": t.name, "description": t.description, "inputSchema": t.inputSchema(live), "outputSchema": t.outputSchema(live), "annotations": annotations})
	}
	return tools
}

// Input rejection is best effort. The stronger boundary is that no free
// text, including backend errors, is projected into the response or logs.
var sensitive = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|[a-z][a-z0-9+.-]*://[^\s/]*@|(?:password|passwd|passphrase|secret[_ -]?(?:id|key)|private[_ -]?key|token|密码|口令|私钥)\s*["']?\s*[:=：]|\bbearer\s+\S+|/s/[^\s/]+|\bvh_[a-z0-9_-]+|(?:[a-z0-9.-]+):[0-9]{1,5}:[^\s:]+:[^\s:]+`)

type ToolOutput struct {
	OK      bool   `json:"ok"`
	Code    string `json:"code"`
	Mode    string `json:"mode"`
	Message string `json:"message"`
	State   any    `json:"state,omitempty"`
}

func result(out ToolOutput) object {
	out.Mode = "mock"
	text, _ := json.Marshal(out)
	return object{
		"content":           []map[string]string{{"type": "text", "text": string(text)}},
		"structuredContent": out, "isError": !out.OK,
	}
}

func failure(code, message string) object {
	return result(ToolOutput{Code: code, Message: message})
}

func (t tool) invoke(ctx context.Context, api agent.ReadOnlyAPI, args map[string]json.RawMessage) object {
	if api == nil {
		return failure("MCP_UNAVAILABLE", "模拟服务未接入。")
	}
	badArgs := func() object { return failure("MCP_INVALID_ARGUMENTS", "请检查工具参数和取值范围。") }
	var state any
	var err error
	switch t.name {
	case "doctor", "status":
		if len(args) != 0 {
			return badArgs()
		}
		if t.name == "doctor" {
			state, err = api.Doctor(ctx)
		} else {
			state, err = api.Status(ctx)
		}
	case "plan_intent":
		var intent string
		if len(args) != 1 || json.Unmarshal(args["intent"], &intent) != nil ||
			strings.TrimSpace(intent) == "" || utf8.RuneCountInString(intent) > maxIntent {
			return badArgs()
		}
		if sensitive.MatchString(intent) {
			return failure("MCP_SECRET_INPUT_FORBIDDEN", "请移除凭据后重试。")
		}
		state, err = api.Plan(ctx, intent)
	case "logs":
		limit := defaultLogs
		if len(args) > 0 {
			limit = 0
			if len(args) != 1 || json.Unmarshal(args["limit"], &limit) != nil || limit < 1 || limit > maxLogs {
				return badArgs()
			}
		}
		state, err = api.Logs(ctx, limit)
	default:
		return badArgs()
	}
	if err != nil {
		return failure("MCP_SERVICE_FAILED", "模拟服务调用失败。")
	}
	return result(ToolOutput{OK: true, Code: "MCP_MOCK", Message: "仅模拟接口调用，未执行真实操作。", State: state})
}

func liveFailure(code, msg string) object {
	return resultLive(agent.Result{Mode: "live", Code: code, Message: msg, State: agent.Fields{}, Next: []string{}})
}

func (t tool) invokeLive(ctx context.Context, executor agent.Executor, args map[string]json.RawMessage) object {
	invalid := func() object { return liveFailure("MCP_INVALID_ARGUMENTS", "请检查工具参数和取值范围。") }
	schema := t.inputSchema(true)
	props := schema["properties"].(object)
	required, _ := schema["required"].([]string)
	for _, key := range required {
		if _, ok := args[key]; !ok {
			return invalid()
		}
	}
	var input agent.Input
	for key, raw := range args {
		if _, ok := props[key]; !ok || string(raw) == "null" {
			return invalid()
		}
		if key == "limit" {
			if json.Unmarshal(raw, &input.Limit) != nil || input.Limit < 1 || input.Limit > maxLogs {
				return invalid()
			}
			continue
		}
		var value string
		if json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) == "" {
			return invalid()
		}
		switch key {
		case "slot":
			if value != "ssh" && value != "panel_auth" {
				return invalid()
			}
			input.Slot = value
		case "action":
			if value != "verify" && value != "resume" && value != "cancel" {
				return invalid()
			}
			input.Action = value
		case "job_id":
			if !agent.ValidJobID(value) {
				return invalid()
			}
			input.JobID = value
		case "intent":
			if utf8.RuneCountInString(value) > maxIntent {
				return invalid()
			}
			if sensitive.MatchString(value) {
				return liveFailure("MCP_SECRET_INPUT_FORBIDDEN", "请移除凭据后重试。")
			}
			input.Intent = value
		default:
			return invalid()
		}
	}
	out := executor.Execute(ctx, t.name, input)
	if out.Mode != "live" || guardLive(out) != nil {
		return liveFailure("MCP_OUTPUT_REDACTION_FAILED", "已阻止不安全的 Agent 输出。")
	}
	return resultLive(out)
}

// Normalize typed projections before checking them, so []Struct, maps,
// JSON tags and nested rows all receive exactly the same boundary checks.
func guardLive(value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var v any
	if err = json.Unmarshal(raw, &v); err != nil {
		return err
	}
	return guardValue(v)
}

func guardValue(v any) error {
	switch x := v.(type) {
	case object:
		for k, item := range x {
			k = strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(k))
			switch k {
			case "password", "passwd", "obfspassword", "passphrase", "privatekey", "secretid", "secretkey", "controlsecret", "subtoken", "suburl", "token", "vaulturl", "handle", "vaulthandle", "panelhandle", "checktoken", "approvalid", "proof", "grant", "authorization", "cookie", "importurl":
				return errors.New("unsafe field")
			}
			if err := guardValue(item); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range x {
			if err := guardValue(item); err != nil {
				return err
			}
		}
	case string:
		if _, err := time.Parse(time.RFC3339, x); err == nil {
			return nil
		}
		if sensitive.MatchString(x) || strings.Contains(x, "-----BEGIN") || strings.Contains(x, "/approval#") {
			return errors.New("unsafe value")
		}
	}
	return nil
}

func resultLive(out agent.Result) object {
	b, _ := json.Marshal(out)
	return object{"content": []map[string]string{{"type": "text", "text": string(b)}}, "structuredContent": out, "isError": !out.OK}
}
