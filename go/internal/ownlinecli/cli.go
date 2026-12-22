package ownlinecli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/mcpserver"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

type RunConfig struct {
	ProgramName string
	Version     string
	DefaultToUI bool
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
}

type eventSpec struct {
	Code     string
	Stage    string
	Severity string
	Summary  string
}

var eventSpecs = []eventSpec{
	{"local_ui_started", "lifecycle", "info", "启动本地安装与盲签守护进程"},
	{"local_ui_stopped", "lifecycle", "info", "关闭本地守护进程并清空内存凭据"},
	{"local_cli_doctor", "diagnostics", "info", "运行本地环境与构建自检"},
	{"local_env_bootstrapped", "lifecycle", "info", "自动创建或补齐本地锁定虚拟环境依赖"},
	{"local_env_bootstrap_failed", "lifecycle", "error", "本地锁定虚拟环境依赖自举失败"},
	{"local_update_checked", "update", "info", "检查远端系统版本更新"},
	{"skill_auto_registered", "lifecycle", "info", "自动将 OwnLine Agent Skill 注册到本机 AI 助手目录"},
	{"vault_request_created", "vault", "info", "创建盲签凭据输入请求"},
	{"vault_submitted", "vault", "info", "用户凭据已存入本机内存并生成不透明句柄"},
	{"vault_cancelled", "vault", "warn", "用户取消盲签凭据输入"},
	{"vault_consumed", "vault", "info", "一次性消耗内存凭据句柄"},
	{"vault_expired", "vault", "warn", "盲签请求或内存句柄到期并清除"},
	{"vault_cleared", "vault", "info", "清空指定或全部内存凭据句柄"},
	{"vault_tty_fallback", "vault", "info", "无图形桌面环境下启用终端隐身输入回退"},
	{"ssh_check_started", "ssh_check", "info", "开始检测目标服务器 SSH 连通性与系统条件"},
	{"ssh_check_passed", "ssh_check", "info", "目标服务器身份、环境与 SSH 预检通过"},
	{"ssh_check_failed", "ssh_check", "error", "目标服务器 SSH 预检或连接未通过"},
	{"ssh_fingerprint_prompted", "ssh_check", "warn", "需要人工核对首次连接的服务器 SSH 指纹"},
	{"tencent_lookup_started", "cloud_discovery", "info", "开始通过只读 API 查询腾讯云轻量与 CVM 实例"},
	{"tencent_lookup_done", "cloud_discovery", "info", "完成腾讯云轻量与 CVM 实例列表读取"},
	{"tencent_lookup_failed", "cloud_discovery", "error", "读取腾讯云轻量与 CVM 实例列表失败"},
	{"install_started", "install", "info", "用户已确认目标并触发首次安装任务"},
	{"install_stage_changed", "install", "info", "安装任务进入下一阶段"},
	{"install_done", "install", "info", "首次安装与交付验收全部通过"},
	{"install_attention", "install", "error", "安装或交付验收未完成，等待人工核查"},
	{"fallback_ui_opened", "ui", "info", "打开本机图形回退界面"},
	{"capability_started", "capability", "info", "开始执行可插拔能力模块"},
	{"capability_succeeded", "capability", "info", "可插拔能力模块执行完成"},
	{"capability_failed", "capability", "error", "可插拔能力模块执行失败"},
	{"topology_plan_started", "topology", "info", "开始执行声明式拓扑编排计划"},
	{"topology_plan_completed", "topology", "info", "声明式拓扑编排计划全部完成"},
	{"topology_plan_failed", "topology", "error", "声明式拓扑编排在某一步骤中止"},
	{"ux_episode_recorded", "ui", "info", "记录脱敏用户意图回合与按需显现闭环指标"},
}

var (
	forbiddenSecretKeys = map[string]struct{}{
		"password":      {},
		"passwd":        {},
		"passphrase":    {},
		"private_key":   {},
		"secret_key":    {},
		"secret_id":     {},
		"proxy_url":     {},
		"temp_password": {},
		"current":       {},
		"new":           {},
		"confirm":       {},
		"secret":        {},
	}
	rawSecretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----`),
		regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s/@'"]+:[^\s/@'"]+@`),
		regexp.MustCompile(`^\s*(?:(?:\d{1,3}\.){3}\d{1,3}|[A-Za-z0-9.-]+\.[A-Za-z]{2,}):(\d{1,5}):([^\s:]+):([^\s]+)\s*$`),
	}
	aiKeywords     = []string{"chatgpt", "openai", "claude", "ai", "住宅", "家宽", "webshare", "isp", "防封", "解锁"}
	relayKeywords  = []string{"中转", "专线", "晚高峰", "丢包", "卡顿", "稳定", "relay", "peak", "domestic", "latency"}
	budgetKeywords = []string{"便宜", "入门", "基础", "省钱", "免费", "0元", "budget", "basic", "cheap", "single"}
)

func emitJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func emitError(w io.Writer, code, msg string) int {
	emitJSON(w, map[string]any{"ok": false, "code": code, "message": msg})
	return 1
}

func defaultPresets() map[string]map[string]any {
	base := func() map[string]any {
		return map[string]any{
			"rotate_initial_password": map[string]any{"new_panel_handle": "<vh_panel_auth>"},
			"verify":                  map[string]any{"quick": false, "check_subscription": true},
		}
	}
	aiPlan := base()
	aiPlan["residential_isp"] = map[string]any{"isp_handle": "<vh_webshare_isp>"}

	peakPlan := base()
	peakPlan["relay"] = map[string]any{"method": "reverse_join", "role": "relay", "name": "国内中继-01"}

	fullPlan := base()
	fullPlan["residential_isp"] = map[string]any{"isp_handle": "<vh_webshare_isp>"}
	fullPlan["relay"] = map[string]any{"method": "reverse_join", "role": "relay", "name": "国内中继-01"}

	return map[string]map[string]any{
		"budget_basic": {
			"title":                "极简入门：单台海外节点（Reality + HY2 双通道）",
			"rationale":            "最低成本（0~99 元/年），默认双协议抗普通丢包，适合个人日常联网。",
			"required_vault_slots": []string{"ssh", "panel_auth"},
			"apply_plan_template":  base(),
		},
		"ai_clean_ip": {
			"title":                "AI 防封专线：单台海外 + Webshare 静态住宅出口",
			"rationale":            "为海外节点挂载真实美国家宽 IP（约 +85 元/年），彻底解决 ChatGPT/Claude 机房风控拒访。",
			"required_vault_slots": []string{"ssh", "panel_auth", "webshare_isp"},
			"apply_plan_template":  aiPlan,
		},
		"peak_stable": {
			"title":                "晚高峰抗丢包：海外落地 + 国内轻量中转专线",
			"rationale":            "利用国内云机 BGP 骨干网转发至海外出口，消除晚高峰跨国骨干丢包与卡顿。",
			"required_vault_slots": []string{"ssh", "panel_auth"},
			"apply_plan_template":  peakPlan,
		},
		"full_stack": {
			"title":                "全配稳定版：国内中转 + 海外落地 + Webshare 静态住宅",
			"rationale":            "兼顾晚高峰低延迟与纯净住宅出口，适合重度 AI 办公与稳定性优先场景。",
			"required_vault_slots": []string{"ssh", "panel_auth", "webshare_isp"},
			"apply_plan_template":  fullPlan,
		},
	}
}

func defaultEvents() map[string]any {
	out := make(map[string]any, len(eventSpecs))
	for _, ev := range eventSpecs {
		out[ev.Code] = map[string]string{
			"stage":    ev.Stage,
			"severity": ev.Severity,
			"summary":  ev.Summary,
		}
	}
	return out
}

func renderEventsMarkdown() string {
	var sb strings.Builder
	sb.WriteString("# 本地诊断事件注册表 (Local Diagnostic Event Registry)\n\n")
	sb.WriteString("> 单一事实源：由 `go/internal/localsetup/diag.go` 代码驱动生成；新增或调整事件后须同步更新本文档，离线门禁强制校验完全一致。\n\n")
	sb.WriteString("| 事件代码 (`event`) | 所属阶段 (`stage`) | 级别 (`severity`) | 语义说明 |\n")
	sb.WriteString("| :--- | :--- | :--- | :--- |\n")
	for _, ev := range eventSpecs {
		sb.WriteString(fmt.Sprintf("| `%s` | `%s` | `%s` | %s |\n", ev.Code, ev.Stage, ev.Severity, ev.Summary))
	}
	return sb.String()
}

func defaultCapabilities() []map[string]any {
	return []map[string]any{
		{
			"name":           "panel-password",
			"title":          "面板初始改密与凭据接管",
			"description":    "使用内存首装交付密码或已有句柄向管理面板发起改密，并颁发新句柄供后续编排自动沿用。",
			"required_slots": []string{"panel_auth"},
			"params_schema": map[string]any{
				"new_panel_handle":     map[string]any{"type": "vault_handle:panel_auth", "required": true},
				"current_panel_handle": map[string]any{"type": "vault_handle:panel_auth", "required": false},
				"dashboard_url":        map[string]any{"type": "string", "required": false},
				"insecure_tls":         map[string]any{"type": "boolean", "required": false, "default": false},
			},
			"supports_dry_run": true,
		},
		{
			"name":           "relay-expand",
			"title":          "国内中继/海外节点扩容与专线配对",
			"description":    "支持反向免密自举（生成一次性入网命令）、SSH 盲签纳管以及国内中转-海外落地自动配对。",
			"required_slots": []string{"panel_auth"},
			"params_schema": map[string]any{
				"panel_handle":  map[string]any{"type": "vault_handle:panel_auth", "required": true},
				"method":        map[string]any{"type": "enum:reverse_join|ssh_managed|pair_only", "required": false, "default": "reverse_join"},
				"name":          map[string]any{"type": "string", "required": false},
				"role":          map[string]any{"type": "enum:relay|exit|auto", "required": false, "default": "relay"},
				"port":          map[string]any{"type": "integer", "required": false},
				"landing_host":  map[string]any{"type": "string", "required": false},
				"fallback_host": map[string]any{"type": "string", "required": false},
				"ssh_handle":    map[string]any{"type": "vault_handle:ssh", "required": false},
				"fingerprint":   map[string]any{"type": "string", "required": false},
				"auto_pair":     map[string]any{"type": "boolean", "required": false, "default": true},
				"insecure_tls":  map[string]any{"type": "boolean", "required": false, "default": false},
			},
			"supports_dry_run": true,
		},
		{
			"name":           "residential-isp",
			"title":          "Webshare 静态住宅 IP 挂载与解绑",
			"description":    "通过盲签 webshare_isp 句柄将静态住宅代理配置为海外落地节点的唯一纯净出口，返回脱敏出口状态。",
			"required_slots": []string{"panel_auth", "webshare_isp"},
			"params_schema": map[string]any{
				"panel_handle": map[string]any{"type": "vault_handle:panel_auth", "required": true},
				"isp_handle":   map[string]any{"type": "vault_handle:webshare_isp", "required": false},
				"node_name":    map[string]any{"type": "string", "required": false},
				"unbind":       map[string]any{"type": "boolean", "required": false, "default": false},
				"insecure_tls": map[string]any{"type": "boolean", "required": false, "default": false},
			},
			"supports_dry_run": true,
		},
		{
			"name":           "topology-verify",
			"title":          "全链路拓扑漂移、节点出网与订阅验真",
			"description":    "核对声明式配置零漂移、中转拓扑状态，触发节点实际出网探测并验收 /s/<token> 与 Clash 订阅渲染。",
			"required_slots": []string{"panel_auth"},
			"params_schema": map[string]any{
				"panel_handle":       map[string]any{"type": "vault_handle:panel_auth", "required": true},
				"node_names":         map[string]any{"type": "array:string", "required": false},
				"quick":              map[string]any{"type": "boolean", "required": false, "default": false},
				"check_subscription": map[string]any{"type": "boolean", "required": false, "default": true},
				"include_sub_url":    map[string]any{"type": "boolean", "required": false, "default": false},
				"insecure_tls":       map[string]any{"type": "boolean", "required": false, "default": false},
			},
			"supports_dry_run": true,
		},
	}
}

func assertNoRawSecrets(obj any, path string) (string, bool) {
	switch v := obj.(type) {
	case nil, bool, float64, int, int64:
		return "", true
	case string:
		for _, re := range rawSecretPatterns {
			if re.MatchString(v) {
				loc := path
				if loc == "" {
					loc = "input"
				}
				return fmt.Sprintf("raw secret pattern detected at %s; use vault handle instead", loc), false
			}
		}
		return "", true
	case map[string]any:
		for k, val := range v {
			nxt := k
			if path != "" {
				nxt = path + "." + k
			}
			low := strings.ToLower(strings.TrimSpace(k))
			if _, forbidden := forbiddenSecretKeys[low]; forbidden {
				if val != nil && val != "" && val != false {
					return fmt.Sprintf("forbidden raw secret field %q; use vault handle instead", nxt), false
				}
			}
			if msg, ok := assertNoRawSecrets(val, nxt); !ok {
				return msg, false
			}
		}
		return "", true
	case []any:
		for i, item := range v {
			if msg, ok := assertNoRawSecrets(item, fmt.Sprintf("%s[%d]", path, i)); !ok {
				return msg, false
			}
		}
		return "", true
	default:
		return "", true
	}
}

func containsAnyKeyword(lower string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func resolveIntentPreset(intent string) (string, string) {
	low := strings.ToLower(strings.TrimSpace(intent))
	presets := defaultPresets()
	if _, ok := presets[low]; ok {
		return low, "preset_id"
	}
	hasAI := containsAnyKeyword(low, aiKeywords)
	hasRelay := containsAnyKeyword(low, relayKeywords)
	if hasAI && hasRelay {
		return "full_stack", "keyword"
	}
	if hasAI {
		return "ai_clean_ip", "keyword"
	}
	if hasRelay {
		return "peak_stable", "keyword"
	}
	if containsAnyKeyword(low, budgetKeywords) {
		return "budget_basic", "keyword"
	}
	return "budget_basic", "default"
}

func compileTopologySteps(plan map[string]any) ([]map[string]any, string, string) {
	if msg, ok := assertNoRawSecrets(plan, ""); !ok {
		return nil, "RAW_SECRET_FORBIDDEN", msg
	}
	steps := make([]map[string]any, 0, 4)

	if rot, exists := plan["rotate_initial_password"]; exists && rot != nil && rot != false {
		rotMap, ok := rot.(map[string]any)
		if !ok {
			return nil, "TOPOLOGY_PLAN_INVALID", "rotate_initial_password must be a JSON object"
		}
		steps = append(steps, map[string]any{
			"step":       len(steps) + 1,
			"capability": "panel-password",
			"params":     rotMap,
		})
	}
	if isp, exists := plan["residential_isp"]; exists && isp != nil && isp != false {
		ispMap, ok := isp.(map[string]any)
		if !ok {
			return nil, "TOPOLOGY_PLAN_INVALID", "residential_isp must be a JSON object"
		}
		steps = append(steps, map[string]any{
			"step":       len(steps) + 1,
			"capability": "residential-isp",
			"params":     ispMap,
		})
	}
	if relay, exists := plan["relay"]; exists && relay != nil && relay != false {
		switch rv := relay.(type) {
		case map[string]any:
			steps = append(steps, map[string]any{
				"step":       len(steps) + 1,
				"capability": "relay-expand",
				"params":     rv,
			})
		case []any:
			for _, item := range rv {
				rm, ok := item.(map[string]any)
				if !ok {
					return nil, "TOPOLOGY_PLAN_INVALID", "relay items must be JSON objects"
				}
				steps = append(steps, map[string]any{
					"step":       len(steps) + 1,
					"capability": "relay-expand",
					"params":     rm,
				})
			}
		default:
			return nil, "TOPOLOGY_PLAN_INVALID", "relay must be a JSON object or array"
		}
	}
	verifyVal, verifyExists := plan["verify"]
	if !verifyExists || verifyVal != false {
		params := map[string]any{}
		if verifyExists && verifyVal != nil && verifyVal != true {
			vm, ok := verifyVal.(map[string]any)
			if !ok {
				return nil, "TOPOLOGY_PLAN_INVALID", "verify must be a boolean or JSON object"
			}
			params = vm
		}
		steps = append(steps, map[string]any{
			"step":       len(steps) + 1,
			"capability": "topology-verify",
			"params":     params,
		})
	}
	if len(steps) == 0 {
		return nil, "TOPOLOGY_PLAN_EMPTY", "topology plan contains no executable steps"
	}
	return steps, "", ""
}

func appendDiagEvent(event string, detail map[string]any) {
	logPath := strings.TrimSpace(os.Getenv("OWNLINE_DIAG_LOG"))
	if logPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
	rec := map[string]any{
		"ts":       time.Now().UTC().Format(time.RFC3339),
		"event":    event,
		"stage":    "diagnostics",
		"severity": "info",
		"detail":   detail,
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func readRecentLogs(limit int) []map[string]any {
	return agent.SafeEvents(localsetup.NewDiagLogger(localsetup.DefaultDiagLogPath()).ReadRecent(limit))
}

func parsePortSpecs(raw string) ([]sshkit.PortSpec, error) {
	if strings.TrimSpace(raw) == "" {
		return sshkit.DefaultRequiredPorts(), nil
	}
	parts := strings.Split(raw, ",")
	out := make([]sshkit.PortSpec, 0, len(parts))
	for _, p := range parts {
		item := strings.TrimSpace(p)
		if item == "" {
			continue
		}
		proto := "tcp"
		portStr := item
		if idx := strings.Index(item, "/"); idx >= 0 {
			portStr = strings.TrimSpace(item[:idx])
			proto = strings.ToLower(strings.TrimSpace(item[idx+1:]))
		}
		if proto != "tcp" && proto != "udp" {
			return nil, fmt.Errorf("invalid protocol %q", proto)
		}
		portNum, err := strconv.Atoi(portStr)
		if err != nil || portNum < 1 || portNum > 65535 {
			return nil, fmt.Errorf("invalid port %q", portStr)
		}
		out = append(out, sshkit.PortSpec{Port: portNum, Proto: proto})
	}
	if len(out) == 0 {
		return sshkit.DefaultRequiredPorts(), nil
	}
	return out, nil
}

func isHelpArg(s string) bool {
	return s == "-h" || s == "--help" || s == "-help"
}

func hasHelpArg(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if isHelpArg(a) {
			return true
		}
	}
	return false
}

func stripLaunchServicesArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func printTopLevelUsage(w io.Writer, cfg RunConfig) {
	prog := cfg.ProgramName
	header := fmt.Sprintf("usage: %s <command> [flags]", prog)
	uiDesc := "Launch local setup UI and open browser"
	if cfg.DefaultToUI {
		header = fmt.Sprintf("usage: %s [command] [flags]", prog)
		uiDesc = "Launch local setup wizard and open browser (default)"
	}
	fmt.Fprintf(w, `%s

commands:
  ui                 %s
  serve              Run headless local setup daemon
  stop               Stop running local setup daemon
  skill              Print runtime Agent Skill manual or manage local registration [setup|status|remove]
  doctor             Check local runtime, embedded bundle and contracts
  mcp                Serve MCP protocol over stdio [--mock|--read-only]
  plan               List deployment presets or parse intent
  events             Print local diagnostic event registry
  errors             Print error catalog
  parse-paste        Parse server connection text from stdin (redacted)
  probe-ports        Probe target host TCP/UDP ports
  vault              Manage blind-vault requests and handles <request|list|clear>
  check              Run SSH preflight check using a vault handle
  tencent-instances  List Tencent Cloud instances using a vault handle
  install            Run tracked install step or legacy confirmed install
  cap                List supported capabilities <list>
  apply              Validate or execute topology verification plan
  logs               Read redacted local diagnostic events
  status             Show local daemon or job status
  update-check       Check for updates
  version            Print version information
  help               Show help for %s or a subcommand

Run "%s <command> --help" for command flags.
`, header, uiDesc, prog, prog)
}

func parseFlags(fs *flag.FlagSet, args []string, stdout io.Writer, usage string) (bool, error) {
	fs.SetOutput(io.Discard)
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, usage)
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		return true, nil
	}
	return false, err
}

func normalizeConfig(cfg RunConfig) RunConfig {
	if cfg.ProgramName == "" {
		cfg.ProgramName = "ownline"
	}
	if cfg.Stdin == nil {
		cfg.Stdin = os.Stdin
	}
	if cfg.Stdout == nil {
		cfg.Stdout = os.Stdout
	}
	if cfg.Stderr == nil {
		cfg.Stderr = os.Stderr
	}
	return cfg
}

// Run executes the unified OwnLine CLI, MCP server, Skill manager, and local UI entrypoint.
func Run(args []string, cfg RunConfig) int {
	cfg = normalizeConfig(cfg)
	stdin, stdout, stderr := cfg.Stdin, cfg.Stdout, cfg.Stderr
	prog := cfg.ProgramName

	if cfg.DefaultToUI {
		args = stripLaunchServicesArgs(args)
		if len(args) == 0 {
			return localsetup.RunUI(localsetup.RunOptions{
				Version:           cfg.Version,
				InstallWorkflow:   CLIInstallWorkflow(cfg.Version, ""),
				AutoRegisterSkill: true,
			})
		}
	}

	globalJSON := false
	for len(args) > 0 && args[0] == "--json" {
		globalJSON = true
		args = args[1:]
	}
	if len(args) == 0 {
		return emitError(stdout, "CLI_MISSING_COMMAND", fmt.Sprintf("usage: %s <doctor|ui|serve|stop|skill|mcp|plan|events|errors|parse-paste|probe-ports|vault|check|tencent-instances|install|cap|apply|logs|status|update-check|version|help> [--json]", prog))
	}
	cmd := args[0]
	rest := args[1:]
	if isHelpArg(cmd) {
		printTopLevelUsage(stdout, cfg)
		return 0
	}
	if cfg.DefaultToUI && strings.HasPrefix(cmd, "-") {
		fmt.Fprintf(stderr, "unknown flag: %s\n", cmd)
		printTopLevelUsage(stderr, cfg)
		return 2
	}

	switch cmd {
	case "help":
		if len(rest) == 0 || isHelpArg(rest[0]) || rest[0] == "help" {
			printTopLevelUsage(stdout, cfg)
			return 0
		}
		helpArgs := append(append([]string{}, rest...), "--help")
		return Run(helpArgs, cfg)

	case "skill":
		return runSkillCommand(rest, cfg, globalJSON)

	case "doctor":
		fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
		_ = fs.Bool("json", true, "json output")
		checkUpdate := fs.Bool("check-update", false, "check update")
		_ = fs.Bool("ensure-deps", false, "ensure deps")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s doctor [--json] [--check-update]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		res := agent.Doctor(cfg.Version)
		ok := res["ok"] == true
		bundleReady := res["bundle_ready"] == true
		res["diag_log"] = localsetup.DefaultDiagLogPath()
		if *checkUpdate {
			res["update"] = map[string]any{"ok": true, "current_version": cfg.Version, "has_update": false, "offline": true}
		}
		appendDiagEvent("local_cli_doctor", map[string]any{
			"ok":              ok,
			"frozen":          true,
			"bundle_ready":    bundleReady,
			"ca_bundle_ready": true,
			"platform":        runtime.GOOS,
			"gui_available":   localsetup.IsGUIAvailable(),
			"runtime":         "go",
		})
		emitJSON(stdout, res)
		if !ok {
			return 1
		}
		return 0

	case "ui", "serve":
		fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
		port := fs.Int("port", 0, "listen port")
		noBrowser := fs.Bool("no-browser", cmd == "serve", "headless mode")
		forceNew := fs.Bool("force-new", false, "force new daemon")
		stateFile := fs.String("state-file", "", "state file path")
		diagLog := fs.String("diag-log", "", "diag log path")
		usage := fmt.Sprintf("usage: %s %s [flags]", prog, cmd)
		if help, err := parseFlags(fs, rest, stdout, usage); help {
			return 0
		} else if err != nil {
			if cfg.DefaultToUI {
				fmt.Fprintln(stderr, err)
				fmt.Fprintln(stderr, usage)
				fs.SetOutput(stderr)
				fs.PrintDefaults()
				return 2
			}
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		if cmd == "serve" {
			*noBrowser = true
		}
		return localsetup.RunUI(localsetup.RunOptions{
			Port:              *port,
			NoBrowser:         *noBrowser,
			ForceNew:          *forceNew,
			StateFile:         *stateFile,
			DiagLog:           *diagLog,
			Version:           cfg.Version,
			InstallWorkflow:   CLIInstallWorkflow(cfg.Version, *stateFile),
			AutoRegisterSkill: cmd == "ui",
		})

	case "stop":
		fs := flag.NewFlagSet("stop", flag.ContinueOnError)
		stateFile := fs.String("state-file", "", "state file path")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s stop [--state-file path] [--json]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		statePath := strings.TrimSpace(*stateFile)
		if statePath == "" {
			statePath = localsetup.DefaultStatePath()
		}
		st := localsetup.ProbeRunningDaemon(statePath)
		if st == nil {
			emitJSON(stdout, map[string]any{"ok": true, "stopped": false, "message": "本地守护进程未运行"})
			return 0
		}
		code, resp := daemonPost(st, "/api/quit", map[string]any{})
		if code != 200 {
			return emitError(stdout, "DAEMON_STOP_FAILED", fmt.Sprintf("关闭失败 (status=%d)", code))
		}
		emitJSON(stdout, map[string]any{"ok": true, "stopped": true, "detail": resp})
		return 0

	case "mcp":
		if hasHelpArg(rest) {
			fmt.Fprintf(stdout, "usage: %s mcp [--mock|--read-only]\n", prog)
			return 0
		}
		mock := len(rest) == 1 && rest[0] == "--mock"
		readOnly := len(rest) == 1 && rest[0] == "--read-only"
		if (len(rest) != 0 && !mock && !readOnly) || globalJSON {
			fmt.Fprintf(stderr, "usage: %s mcp [--mock|--read-only]\n", prog)
			return 2
		}
		var server *mcpserver.Server
		if mock {
			server = mcpserver.NewServer(cfg.Version, agent.MockReadOnly{})
		} else if readOnly {
			server = mcpserver.NewReadOnlyLiveServer(cfg.Version, localAgent(cfg.Version).ReadOnlyExecutor())
		} else {
			server = mcpserver.NewLiveServer(cfg.Version, localAgent(cfg.Version))
		}
		if err := server.Serve(context.Background(), stdin, stdout); err != nil {
			fmt.Fprintf(stderr, "%s mcp: stdio session failed\n", prog)
			return 1
		}
		return 0

	case "plan":
		fs := flag.NewFlagSet("plan", flag.ContinueOnError)
		list := fs.Bool("list", false, "list presets")
		intent := fs.String("intent", "", "intent")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s plan (--list | --intent text) [--json]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		if *list && strings.TrimSpace(*intent) != "" {
			return emitError(stdout, "CLI_INVALID_ARGS", "cannot specify both --list and --intent")
		}
		presets := defaultPresets()
		if *list {
			emitJSON(stdout, map[string]any{"ok": true, "presets": presets})
			return 0
		}
		trimmed := strings.TrimSpace(*intent)
		if trimmed != "" {
			if msg, ok := assertNoRawSecrets(trimmed, "intent"); !ok {
				return emitError(stdout, "RAW_SECRET_FORBIDDEN", msg)
			}
			suggestion := localAgent(cfg.Version).Execute(context.Background(), "plan_intent", agent.Input{Intent: trimmed})
			plan, _ := suggestion.State["plan"].(agent.Plan)
			if plan.Goal == "pair_device" || plan.Goal == "connect_existing_node" || plan.Goal == "inspect" {
				slots := []string{"panel_auth"}
				if plan.Goal == "inspect" {
					slots = nil
				}
				emitJSON(stdout, map[string]any{"ok": true, "preset": plan.Goal, "matched_by": "goal", "title": "复用现有资源，按需验证", "plan": plan, "required_vault_slots": slots, "apply_plan_template": map[string]any{"verify": map[string]any{"panel_handle": "<vh_panel_auth>"}}})
				return 0
			}
			presetID, matchedBy := resolveIntentPreset(trimmed)
			chosen := presets[presetID]
			out := map[string]any{
				"ok":             true,
				"preset":         presetID,
				"matched_by":     matchedBy,
				"plan":           plan,
				"onboarding_ref": "contracts/onboarding.json",
				"security_note":  "所有敏感凭据必须通过 ownline vault request 获取句柄，禁止传入明文。",
			}
			for k, v := range chosen {
				out[k] = v
			}
			emitJSON(stdout, out)
			return 0
		}
		return emitError(stdout, "CLI_INVALID_ARGS", "specify --list or --intent")

	case "events":
		fs := flag.NewFlagSet("events", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "json output")
		asMarkdown := fs.Bool("markdown", false, "markdown output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s events [--json|--markdown]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		if *asMarkdown && !*asJSON && !globalJSON {
			_, _ = io.WriteString(stdout, renderEventsMarkdown())
			return 0
		}
		emitJSON(stdout, map[string]any{"ok": true, "events": defaultEvents()})
		return 0

	case "errors":
		fs := flag.NewFlagSet("errors", flag.ContinueOnError)
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s errors [--json]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		cat, err := contracts.LoadErrors()
		if err != nil {
			return emitError(stdout, "CONTRACTS_LOAD_FAILED", err.Error())
		}
		emitJSON(stdout, map[string]any{"ok": true, "catalog": cat})
		return 0

	case "parse-paste":
		fs := flag.NewFlagSet("parse-paste", flag.ContinueOnError)
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s parse-paste [--json] < input", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		raw, err := io.ReadAll(io.LimitReader(stdin, 128*1024))
		if err != nil {
			return emitError(stdout, "STDIN_READ_FAILED", err.Error())
		}
		parsed := sshkit.ParseServerInput(string(raw))
		emitJSON(stdout, map[string]any{"ok": true, "parsed": parsed})
		return 0

	case "probe-ports":
		fs := flag.NewFlagSet("probe-ports", flag.ContinueOnError)
		host := fs.String("host", "", "target host or IP")
		timeoutMS := fs.Int("timeout", 2000, "per-port timeout in milliseconds")
		portsArg := fs.String("ports", "", "optional comma-separated port/proto specs")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s probe-ports --host host [flags]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		cleanHost := strings.TrimSpace(*host)
		if cleanHost == "" || strings.ContainsAny(cleanHost, " \t\r\n") {
			return emitError(stdout, "CLI_INVALID_ARGS", "valid --host is required")
		}
		specs, err := parsePortSpecs(*portsArg)
		if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		t := time.Duration(*timeoutMS) * time.Millisecond
		if t <= 0 {
			t = 2 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), t*time.Duration(len(specs)+1))
		defer cancel()
		results := sshkit.ProbePorts(ctx, cleanHost, specs, t)
		emitJSON(stdout, map[string]any{"ok": true, "host": cleanHost, "results": results})
		return 0

	case "vault":
		if len(rest) == 0 {
			return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("usage: %s vault <request|list|clear> [--json]", prog))
		}
		subCmd := rest[0]
		subRest := rest[1:]
		if isHelpArg(subCmd) {
			fmt.Fprintf(stdout, "usage: %s vault <request|list|clear> [--json]\n", prog)
			return 0
		}
		switch subCmd {
		case "list":
			fs := flag.NewFlagSet("vault list", flag.ContinueOnError)
			_ = fs.Bool("json", true, "json output")
			if help, err := parseFlags(fs, subRest, stdout, fmt.Sprintf("usage: %s vault list [--json]", prog)); help {
				return 0
			} else if err != nil {
				return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
			}
			st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
			if st == nil {
				emitJSON(stdout, map[string]any{"ok": true, "handles": []any{}})
				return 0
			}
			_, resp := daemonGet(st, "/api/vault/handles")
			handles, _ := resp["handles"].([]any)
			if handles == nil {
				handles = []any{}
			}
			emitJSON(stdout, map[string]any{"ok": true, "handles": handles})
			return 0
		case "clear":
			fs := flag.NewFlagSet("vault clear", flag.ContinueOnError)
			handle := fs.String("handle", "", "optional handle")
			_ = fs.Bool("json", true, "json output")
			if help, err := parseFlags(fs, subRest, stdout, fmt.Sprintf("usage: %s vault clear [--handle id] [--json]", prog)); help {
				return 0
			} else if err != nil {
				return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
			}
			st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
			cleared := 0
			if st != nil {
				code, resp := daemonPost(st, "/api/vault/clear", map[string]any{"handle": *handle})
				if code == 200 {
					if f, ok := resp["cleared"].(float64); ok {
						cleared = int(f)
					}
				}
			}
			emitJSON(stdout, map[string]any{"ok": true, "cleared": cleared})
			return 0
		case "request":
			fs := flag.NewFlagSet("vault request", flag.ContinueOnError)
			slot := fs.String("slot", "", "credential slot")
			label := fs.String("label", "", "label")
			hint := fs.String("hint", "", "target hint")
			ttl := fs.Int("timeout", 300, "timeout seconds")
			noBrowser := fs.Bool("no-browser", false, "do not open browser")
			_ = fs.String("mode", "auto", "mode")
			_ = fs.Bool("json", true, "json output")
			if help, err := parseFlags(fs, subRest, stdout, fmt.Sprintf("usage: %s vault request --slot <ssh|tencent_api|webshare_isp|panel_auth> [flags]", prog)); help {
				return 0
			} else if err != nil || strings.TrimSpace(*slot) == "" {
				return emitError(stdout, "CLI_INVALID_ARGS", "specify --slot <ssh|tencent_api|webshare_isp|panel_auth>")
			}
			st, err := ensureLocalDaemon()
			if err != nil {
				return emitError(stdout, "DAEMON_START_FAILED", err.Error())
			}
			code, req := daemonPost(st, "/api/vault/request", map[string]any{"slot": *slot, "label": *label, "target_hint": *hint, "ttl": *ttl})
			if code != 200 && code != 201 {
				return emitError(stdout, "VAULT_REQUEST_FAILED", fmt.Sprintf("vault request failed (%d)", code))
			}
			if !*noBrowser {
				if u, ok := req["vault_url"].(string); ok {
					localsetup.OpenBrowser(u)
				}
			}
			emitJSON(stdout, map[string]any{"ok": true, "request": req})
			return 0
		default:
			return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("unknown vault subcommand: %s", subCmd))
		}

	case "check":
		fs := flag.NewFlagSet("check", flag.ContinueOnError)
		vh := fs.String("vault-handle", "", "ssh vault handle")
		fp := fs.String("fingerprint", "", "host key fingerprint")
		host := fs.String("host", "", "target host")
		user := fs.String("user", "", "ssh user")
		port := fs.Int("port", 0, "ssh port")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s check --vault-handle handle [flags]", prog)); help {
			return 0
		} else if err != nil || strings.TrimSpace(*vh) == "" {
			return emitError(stdout, "CLI_INVALID_ARGS", "specify --vault-handle")
		}
		st, err := ensureLocalDaemon()
		if err != nil {
			return emitError(stdout, "DAEMON_START_FAILED", err.Error())
		}
		body := map[string]any{"vault_handle": *vh, "fingerprint": *fp, "host": *host, "username": *user}
		if *port > 0 {
			body["ssh_port"] = *port
		}
		code, resp := daemonPost(st, "/api/check", body)
		emitJSON(stdout, resp)
		if code != 200 {
			if resp["code"] == "HOST_KEY_CONFIRMATION" {
				return 2
			}
			return 1
		}
		return 0

	case "tencent-instances":
		fs := flag.NewFlagSet("tencent-instances", flag.ContinueOnError)
		vh := fs.String("vault-handle", "", "tencent vault handle")
		product := fs.String("product", "all", "product filter")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s tencent-instances --vault-handle handle [flags]", prog)); help {
			return 0
		} else if err != nil || strings.TrimSpace(*vh) == "" {
			return emitError(stdout, "CLI_INVALID_ARGS", "specify --vault-handle")
		}
		st, err := ensureLocalDaemon()
		if err != nil {
			return emitError(stdout, "DAEMON_START_FAILED", err.Error())
		}
		code, resp := daemonPost(st, "/api/tencent/instances", map[string]any{"vault_handle": *vh, "product": *product})
		emitJSON(stdout, resp)
		if code != 200 {
			return 1
		}
		return 0

	case "install":
		fs := flag.NewFlagSet("install", flag.ContinueOnError)
		token := fs.String("check-token", "", "check token")
		confirm := fs.Bool("confirm", false, "explicit confirm")
		step := fs.String("step", "", "job-backed install step: prepare, check or start")
		jobID := fs.String("job-id", "", "existing install job ID")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s install (--step <prepare|check|start> [--job-id id] | --check-token token [--confirm]) [--json]", prog)); help {
			return 0
		} else if err != nil || fs.NArg() != 0 {
			return emitError(stdout, "CLI_INVALID_ARGS", "安装参数无效。")
		}
		if *step != "" || *jobID != "" {
			if *token != "" || *confirm {
				return emitError(stdout, "CLI_INVALID_ARGS", "任务安装通过本机页面确认，不能传入 --check-token 或 --confirm。")
			}
			return runTrackedInstall(stdout, *step, *jobID)
		}
		if strings.TrimSpace(*token) == "" {
			return emitError(stdout, "CLI_INVALID_ARGS", "指定 --step prepare 启动任务安装，或为旧入口指定 --check-token。")
		}
		st, err := ensureLocalDaemon()
		if err != nil {
			return emitError(stdout, "DAEMON_START_FAILED", err.Error())
		}
		code, resp := daemonPost(st, "/api/install", map[string]any{"check_token": *token, "confirm": *confirm})
		emitJSON(stdout, resp)
		if code != 200 && code != 202 {
			return 1
		}
		return 0

	case "cap":
		if len(rest) == 0 {
			return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("usage: %s cap <list> [--json]", prog))
		}
		subCmd := rest[0]
		subRest := rest[1:]
		if isHelpArg(subCmd) {
			fmt.Fprintf(stdout, "usage: %s cap <list> [--json]\n", prog)
			return 0
		}
		switch subCmd {
		case "list":
			fs := flag.NewFlagSet("cap list", flag.ContinueOnError)
			_ = fs.Bool("json", true, "json output")
			if help, err := parseFlags(fs, subRest, stdout, fmt.Sprintf("usage: %s cap list [--json]", prog)); help {
				return 0
			} else if err != nil {
				return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
			}
			emitJSON(stdout, map[string]any{"ok": true, "capabilities": defaultCapabilities()})
			return 0
		default:
			return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("unknown cap subcommand: %s", subCmd))
		}

	case "apply":
		fs := flag.NewFlagSet("apply", flag.ContinueOnError)
		jobID := fs.String("job-id", "", "existing job ID")
		approvalID := fs.String("approval-id", "", "local approval request ID")
		planFile := fs.String("plan", "", "path to plan JSON file")
		planJSON := fs.String("plan-json", "", "inline plan JSON")
		dryRun := fs.Bool("dry-run", false, "validate and simulate plan without mutating remote hosts")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s apply (--plan file | --plan-json json) [flags]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		if (*planFile == "" && *planJSON == "") || (*planFile != "" && *planJSON != "") {
			return emitError(stdout, "CLI_INVALID_ARGS", "specify exactly one of --plan or --plan-json")
		}
		var rawBytes []byte
		if *planFile != "" {
			b, err := os.ReadFile(*planFile)
			if err != nil {
				return emitError(stdout, "INVALID_PLAN", "failed to read plan file")
			}
			rawBytes = b
		} else {
			rawBytes = []byte(*planJSON)
		}
		var plan map[string]any
		if err := json.Unmarshal(rawBytes, &plan); err != nil || plan == nil {
			return emitError(stdout, "INVALID_PLAN", "plan must be a valid JSON object")
		}
		steps, errCode, errMsg := compileTopologySteps(plan)
		if errCode != "" {
			return emitError(stdout, errCode, errMsg)
		}
		if *dryRun {
			emitJSON(stdout, map[string]any{
				"ok":      true,
				"dry_run": true,
				"steps":   steps,
			})
			return 0
		}
		return applyPanel(stdout, plan, *jobID, *approvalID)

	case "logs":
		fs := flag.NewFlagSet("logs", flag.ContinueOnError)
		limit := fs.Int("limit", 30, "maximum log entries to return")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s logs [--limit n] [--json]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		emitJSON(stdout, map[string]any{"ok": true, "events": readRecentLogs(*limit)})
		return 0

	case "status":
		fs := flag.NewFlagSet("status", flag.ContinueOnError)
		jobID := fs.String("job-id", "", "job ID")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s status [--job-id id] [--json]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		if *jobID != "" {
			r := localAgent(cfg.Version).Execute(context.Background(), "status", agent.Input{JobID: *jobID})
			emitJSON(stdout, r)
			if !r.OK {
				return 1
			}
			return 0
		}
		statePath := localsetup.DefaultStatePath()
		st := localsetup.ProbeRunningDaemon(statePath)
		if st != nil {
			code, resp := daemonGet(st, "/api/status")
			if code != 200 {
				return emitError(stdout, "STATUS_UNAVAILABLE", "无法核对本机安装状态。")
			}
			emitJSON(stdout, agent.SafeStatus(resp))
			return 0
		}
		_, err := os.Stat(statePath)
		emitJSON(stdout, map[string]any{"ok": true, "state": "idle", "daemon_running": false, "state_file_present": err == nil})
		return 0

	case "update-check":
		fs := flag.NewFlagSet("update-check", flag.ContinueOnError)
		force := fs.Bool("force", false, "force refresh")
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s update-check [--force] [--json]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		if st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath()); st != nil {
			q := ""
			if *force {
				q = "?force=1"
			}
			_, resp := daemonGet(st, "/api/update"+q)
			emitJSON(stdout, resp)
			return 0
		}
		emitJSON(stdout, map[string]any{"ok": true, "current_version": cfg.Version, "latest_version": cfg.Version, "has_update": false, "cached": false})
		return 0

	case "version":
		fs := flag.NewFlagSet("version", flag.ContinueOnError)
		_ = fs.Bool("json", true, "json output")
		if help, err := parseFlags(fs, rest, stdout, fmt.Sprintf("usage: %s version [--json]", prog)); help {
			return 0
		} else if err != nil {
			return emitError(stdout, "CLI_INVALID_ARGS", err.Error())
		}
		emitJSON(stdout, map[string]any{
			"ok":       true,
			"version":  cfg.Version,
			"runtime":  "go",
			"platform": runtime.GOOS,
			"arch":     runtime.GOARCH,
		})
		return 0

	default:
		return emitError(stdout, "CLI_UNKNOWN_COMMAND", fmt.Sprintf("unknown command: %s", cmd))
	}
}
