package ownlinecli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

const nodeBillingTimeout = 2 * time.Minute

func postNodeBilling(payload agent.Fields, allowStartDaemon bool) (map[string]any, int, string, string) {
	st := localsetup.ProbeRunningDaemon(localsetup.DefaultStatePath())
	if st == nil && allowStartDaemon {
		var err error
		st, err = ensureLocalDaemon()
		if err != nil {
			return nil, 1, "DAEMON_START_FAILED", "本机服务启动失败。"
		}
	}
	if st == nil {
		return nil, 1, "DAEMON_NOT_RUNNING", "本机服务未运行。请先启动 OwnLine 或重新发起 prepare。"
	}
	code, resp := agent.LocalRequestWithTimeout(context.Background(), st, "/api/agent/node-billing", payload, nodeBillingTimeout)
	if code != http.StatusOK && code != http.StatusBadRequest {
		return nil, 1, "NODE_BILLING_UNAVAILABLE", "本机多节点计费入口不可用，请核对守护进程版本。"
	}
	return resp, 0, "", ""
}

func runNodeBilling(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	prog := cfg.ProgramName
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprintf(stdout, "usage: %s node billing <status|set|topup|calibrate|resume> [flags]\n\n", prog)
		fmt.Fprintf(stdout, "subcommands:\n")
		fmt.Fprintf(stdout, "  status     Show fleet and per-host RX/TX traffic, balance, and breaker status\n")
		fmt.Fprintf(stdout, "  set        Configure package, prepaid balance, or unlimited billing rule\n")
		fmt.Fprintf(stdout, "  topup      Record a prepaid balance topup for a host\n")
		fmt.Fprintf(stdout, "  calibrate  Align measured cycle traffic or balance with cloud provider bill\n")
		fmt.Fprintf(stdout, "  resume     Resume or manually pause a host circuit breaker\n")
		return 0
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "status":
		return runNodeBillingStatus(rest, cfg)
	case "set":
		return runNodeBillingSet(rest, cfg)
	case "topup":
		return runNodeBillingTopup(rest, cfg)
	case "calibrate":
		return runNodeBillingCalibrate(rest, cfg)
	case "resume":
		return runNodeBillingResume(rest, cfg)
	default:
		return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("unknown node billing subcommand: %s", sub))
	}
}

func runNodeBillingStatus(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	fs := flag.NewFlagSet("node billing status", flag.ContinueOnError)
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node billing status [--json]", cfg.ProgramName)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node billing status 参数无效。")
	}
	resp, rc, code, msg := postNodeBilling(agent.Fields{"action": "status"}, true)
	if rc != 0 {
		return emitError(stdout, code, msg)
	}
	return finishNodeBillingOutput(stdout, resp, *asJSON, writeBillingStatusText)
}

func runNodeBillingSet(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	fs := flag.NewFlagSet("node billing set", flag.ContinueOnError)
	host := fs.String("host", "", "physical host IP or hostname")
	mode := fs.String("mode", "", "billing mode: package|prepaid|unlimited")
	direction := fs.String("direction", "tx_only", "billing direction: tx_only|rx_only|rx_plus_tx|max_rx_tx|min_rx_tx")
	currency := fs.String("currency", "USD", "currency code (e.g. USD, CNY)")
	cycleMode := fs.String("cycle-mode", "monthly", "cycle mode: monthly|fixed_days|manual")
	resetDay := fs.Int("reset-day", 1, "monthly reset day (1-31)")
	intervalDays := fs.Int("interval-days", 30, "interval days for fixed_days cycle")
	limitGB := fs.Float64("limit-gb", 1000, "package limit in GiB")
	monthlyFee := fs.Float64("monthly-fee", 0, "optional fixed monthly fee")
	balance := fs.Float64("balance", 10, "prepaid balance anchor amount")
	freeTierGB := fs.Float64("free-tier-gb", 1, "free tier per cycle in GiB (prepaid)")
	unitPrice := fs.Float64("unit-price", 0.12, "unit price per GiB over free tier (prepaid)")
	budgetCap := fs.Float64("budget-cap", 0, "optional monthly spend cap (prepaid)")
	minBalance := fs.Float64("min-balance", 1, "minimum balance threshold to auto-pause (prepaid)")
	autoPause := fs.Bool("auto-pause", true, "automatically pause sing-box when limit/balance is hit")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node billing set --host <ip> --mode <package|prepaid|unlimited> [--direction tx_only|rx_only|rx_plus_tx|max_rx_tx|min_rx_tx] [--currency USD] [--cycle-mode monthly|fixed_days|manual] [--reset-day 1] [--interval-days 30] [--limit-gb 1000] [--monthly-fee 0] [--balance 10] [--free-tier-gb 1] [--unit-price 0.12] [--budget-cap 0] [--min-balance 1] [--auto-pause=true] [--json]", cfg.ProgramName)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node billing set 参数无效。")
	}

	h := strings.TrimSpace(*host)
	m := strings.ToLower(strings.TrimSpace(*mode))
	if h == "" {
		return emitError(stdout, "CLI_INVALID_ARGS", "请指定 --host。")
	}
	if m != core.BillingModePackage && m != core.BillingModePrepaid && m != core.BillingModeUnlimited {
		return emitError(stdout, "CLI_INVALID_ARGS", "--mode 必须是 package、prepaid 或 unlimited。")
	}
	dir, okDir := core.NormalizeBillingDirection(*direction)
	if !okDir {
		return emitError(stdout, "CLI_INVALID_ARGS", "--direction 无效。")
	}
	cm := strings.ToLower(strings.TrimSpace(*cycleMode))
	if cm != core.CycleModeMonthly && cm != core.CycleModeFixedDays && cm != core.CycleModeManual {
		return emitError(stdout, "CLI_INVALID_ARGS", "--cycle-mode 必须是 monthly、fixed_days 或 manual。")
	}
	if *resetDay < 1 || *resetDay > 31 {
		return emitError(stdout, "CLI_INVALID_ARGS", "--reset-day 必须在 1 到 31 之间。")
	}
	if cm == core.CycleModeFixedDays && *intervalDays < 1 {
		return emitError(stdout, "CLI_INVALID_ARGS", "--interval-days 必须大于等于 1。")
	}
	for _, n := range []float64{*limitGB, *monthlyFee, *balance, *freeTierGB, *unitPrice, *budgetCap, *minBalance} {
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return emitError(stdout, "CLI_INVALID_ARGS", "计费数值必须是有效有限数。")
		}
	}
	for _, n := range []float64{*limitGB, *monthlyFee, *freeTierGB, *unitPrice, *budgetCap} {
		if n < 0 {
			return emitError(stdout, "CLI_INVALID_ARGS", "限额、费用、免费额度和单价不能为负数。")
		}
	}
	if m == core.BillingModePackage && *limitGB <= 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "package 模式下 --limit-gb 必须大于 0。")
	}
	if m == core.BillingModePrepaid && *unitPrice <= 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "prepaid 模式下 --unit-price 必须大于 0。")
	}

	cycle := agent.Fields{
		"mode":          cm,
		"reset_day":     *resetDay,
		"interval_days": *intervalDays,
	}
	if cm == core.CycleModeFixedDays {
		cycle["anchor_at"] = time.Now().UTC().Format(time.RFC3339)
	}

	rule := agent.Fields{
		"mode":               m,
		"direction":          dir,
		"currency":           strings.ToUpper(strings.TrimSpace(*currency)),
		"cycle":              cycle,
		"monthly_fee":        *monthlyFee,
		"auto_pause":         *autoPause,
		"package_limit_gb":   *limitGB,
		"balance_anchor":     agent.Fields{"amount": *balance},
		"free_tier_gb":       *freeTierGB,
		"unit_price_per_gb":  *unitPrice,
		"monthly_budget_cap": *budgetCap,
		"min_balance_stop":   *minBalance,
	}

	resp, rc, code, msg := postNodeBilling(agent.Fields{"action": "set", "host": h, "rule": rule}, true)
	if rc != 0 {
		return emitError(stdout, code, msg)
	}
	return finishNodeBillingOutput(stdout, resp, *asJSON, writeBillingActionText)
}

func runNodeBillingTopup(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	fs := flag.NewFlagSet("node billing topup", flag.ContinueOnError)
	host := fs.String("host", "", "physical host IP or hostname")
	amount := fs.Float64("amount", 0, "topup amount (> 0)")
	note := fs.String("note", "", "optional note")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node billing topup --host <ip> --amount <num> [--note text] [--json]", cfg.ProgramName)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node billing topup 参数无效。")
	}
	h := strings.TrimSpace(*host)
	if h == "" || math.IsNaN(*amount) || math.IsInf(*amount, 0) || *amount <= 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "请指定 --host 和大于 0 的 --amount。")
	}
	payload := agent.Fields{"action": "topup", "host": h, "amount": *amount}
	if n := strings.TrimSpace(*note); n != "" {
		payload["note"] = n
	}
	resp, rc, code, msg := postNodeBilling(payload, true)
	if rc != 0 {
		return emitError(stdout, code, msg)
	}
	return finishNodeBillingOutput(stdout, resp, *asJSON, writeBillingActionText)
}

func runNodeBillingCalibrate(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	fs := flag.NewFlagSet("node billing calibrate", flag.ContinueOnError)
	host := fs.String("host", "", "physical host IP or hostname")
	targetRxGB := fs.Float64("target-rx-gb", 0, "actual RX traffic in GiB")
	targetTxGB := fs.Float64("target-tx-gb", 0, "actual TX traffic in GiB")
	targetTotalGB := fs.Float64("target-total-gb", 0, "actual total billed traffic in GiB")
	actualBalance := fs.Float64("actual-balance", 0, "actual remaining balance from provider console")
	note := fs.String("note", "", "optional note")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node billing calibrate --host <ip> [--target-rx-gb N] [--target-tx-gb N] [--target-total-gb N] [--actual-balance N] [--note text] [--json]", cfg.ProgramName)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node billing calibrate 参数无效。")
	}
	h := strings.TrimSpace(*host)
	if h == "" {
		return emitError(stdout, "CLI_INVALID_ARGS", "请指定 --host。")
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	payload := agent.Fields{"action": "calibrate", "host": h}
	hasTarget := false
	addNum := func(flagName, key string, val float64) bool {
		if !setFlags[flagName] {
			return true
		}
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return false
		}
		payload[key] = val
		hasTarget = true
		return true
	}
	if !addNum("target-rx-gb", "target_rx_gb", *targetRxGB) ||
		!addNum("target-tx-gb", "target_tx_gb", *targetTxGB) ||
		!addNum("target-total-gb", "target_total_gb", *targetTotalGB) ||
		!addNum("actual-balance", "actual_balance", *actualBalance) {
		return emitError(stdout, "CLI_INVALID_ARGS", "校准数值必须是有效有限数。")
	}
	if !hasTarget {
		return emitError(stdout, "CLI_INVALID_ARGS", "请至少指定 --target-rx-gb、--target-tx-gb、--target-total-gb 或 --actual-balance。")
	}
	if n := strings.TrimSpace(*note); n != "" {
		payload["note"] = n
	}
	resp, rc, code, msg := postNodeBilling(payload, true)
	if rc != 0 {
		return emitError(stdout, code, msg)
	}
	return finishNodeBillingOutput(stdout, resp, *asJSON, writeBillingActionText)
}

func runNodeBillingResume(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	fs := flag.NewFlagSet("node billing resume", flag.ContinueOnError)
	host := fs.String("host", "", "physical host IP or hostname")
	pause := fs.Bool("pause", false, "manually pause instead of resume")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node billing resume --host <ip> [--pause] [--json]", cfg.ProgramName)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node billing resume 参数无效。")
	}
	h := strings.TrimSpace(*host)
	if h == "" {
		return emitError(stdout, "CLI_INVALID_ARGS", "请指定 --host。")
	}
	resp, rc, code, msg := postNodeBilling(agent.Fields{"action": "resume", "host": h, "paused": *pause}, true)
	if rc != 0 {
		return emitError(stdout, code, msg)
	}
	return finishNodeBillingOutput(stdout, resp, *asJSON, writeBillingActionText)
}

func runNodeAttachAgent(args []string, cfg RunConfig) int {
	stdout := cfg.Stdout
	fs := flag.NewFlagSet("node attach-agent", flag.ContinueOnError)
	name := fs.String("name", "", "node name registered on master")
	mode := fs.String("mode", "reverse", "attach mode: reverse or ssh")
	step := fs.String("step", "", "step for ssh mode: prepare|check|start")
	jobID := fs.String("job-id", "", "existing attach-agent job ID (ssh mode)")
	approvalID := fs.String("approval-id", "", "optional approval ID (validated by local daemon)")
	asJSON := fs.Bool("json", true, "json output")
	usage := fmt.Sprintf("usage: %s node attach-agent --name <node> [--mode reverse|ssh] [--step prepare|check|start] [--job-id id] [--approval-id id] [--json]", cfg.ProgramName)
	if help, err := parseFlags(fs, args, stdout, usage); help {
		return 0
	} else if err != nil || fs.NArg() != 0 {
		return emitError(stdout, "CLI_INVALID_ARGS", "node attach-agent 参数无效。")
	}

	effMode := strings.ToLower(strings.TrimSpace(*mode))
	if effMode != "reverse" && effMode != "ssh" {
		return emitError(stdout, "CLI_INVALID_ARGS", "--mode 必须是 reverse 或 ssh。")
	}
	effStep := strings.ToLower(strings.TrimSpace(*step))
	effJob := strings.TrimSpace(*jobID)
	effName := strings.TrimSpace(*name)
	if effJob != "" && !agent.ValidJobID(effJob) {
		return emitError(stdout, "CLI_INVALID_ARGS", "--job-id 格式无效。")
	}
	if effMode == "reverse" && effName == "" {
		return emitError(stdout, "CLI_INVALID_ARGS", "请指定 --name。")
	}
	if effMode == "ssh" {
		if effStep == "" {
			effStep = "prepare"
		}
		if effStep != "prepare" && effStep != "check" && effStep != "start" {
			return emitError(stdout, "CLI_INVALID_ARGS", "ssh 模式仅支持 --step prepare|check|start。")
		}
		if effStep == "prepare" && effJob == "" && effName == "" {
			return emitError(stdout, "CLI_INVALID_ARGS", "prepare 步骤需要指定 --name。")
		}
		if (effStep == "check" || effStep == "start") && effJob == "" {
			return emitError(stdout, "CLI_INVALID_ARGS", "check 和 start 步骤需要指定 --job-id。")
		}
	}

	allowStart := effMode == "reverse" || (effStep == "prepare" && effJob == "")
	payload := agent.Fields{
		"action":      "attach_agent",
		"mode":        effMode,
		"step":        effStep,
		"job_id":      effJob,
		"name":        effName,
		"approval_id": strings.TrimSpace(*approvalID),
	}
	resp, rc, code, msg := postNodeBilling(payload, allowStart)
	if rc != 0 {
		return emitError(stdout, code, msg)
	}
	if effMode == "ssh" || resp["mode"] == "ssh" {
		delete(resp, "command")
		delete(resp, "agent_token")
	}
	return finishNodeBillingOutput(stdout, resp, *asJSON, writeAttachAgentText)
}

func finishNodeBillingOutput(stdout io.Writer, resp map[string]any, asJSON bool, textFn func(io.Writer, map[string]any)) int {
	if asJSON {
		emitJSON(stdout, resp)
	} else {
		textFn(stdout, resp)
	}
	if resp["ok"] != true {
		return 1
	}
	if resp["action_required"] == true {
		return 2
	}
	return 0
}

func floatVal(m map[string]any, k string) float64 {
	v, _ := m[k].(float64)
	return v
}

func writeBillingStatusText(w io.Writer, resp map[string]any) {
	if resp["ok"] != true || resp["action_required"] == true {
		writeAttachAgentText(w, resp)
		return
	}
	fleet, _ := resp["fleet_total"].(map[string]any)
	fmt.Fprintf(w, "fleet: hosts=%d online_agents=%d rx=%.2fGB tx=%.2fGB billed=%.2fGB\n",
		intField(fleet, "host_count"),
		intField(fleet, "online_agents"),
		floatVal(fleet, "this_cycle_rx_gb"),
		floatVal(fleet, "this_cycle_tx_gb"),
		floatVal(fleet, "this_cycle_billed_gb"),
	)
	if costs, ok := fleet["estimated_cost_by_currency"].(map[string]any); ok && len(costs) > 0 {
		curKeys := make([]string, 0, len(costs))
		for k := range costs {
			curKeys = append(curKeys, k)
		}
		sort.Strings(curKeys)
		parts := make([]string, 0, len(curKeys))
		for _, k := range curKeys {
			parts = append(parts, fmt.Sprintf("%s %.2f", k, floatVal(costs, k)))
		}
		fmt.Fprintf(w, "estimated_cost: %s\n", strings.Join(parts, ", "))
	}
	hosts, _ := resp["hosts"].(map[string]any)
	keys := make([]string, 0, len(hosts))
	for k := range hosts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h, _ := hosts[k].(map[string]any)
		st, _ := h["status"].(map[string]any)
		online := "offline"
		if h["agent_online"] == true {
			online = "online"
		}
		mode := stringField(st, "mode")
		line := fmt.Sprintf("  %s (%s, %s, %s): rx=%.2fGB tx=%.2fGB billed=%.2fGB state=%s",
			stringField(h, "name"), k, stringField(h, "role"), online,
			floatVal(st, "effective_rx_gb"), floatVal(st, "effective_tx_gb"), floatVal(st, "billed_gb"),
			stringField(st, "state"),
		)
		if mode == core.BillingModePrepaid {
			line += fmt.Sprintf(" mode=prepaid balance=%.2f %s", floatVal(st, "remaining_balance"), stringField(st, "currency"))
		} else if mode == core.BillingModePackage {
			line += fmt.Sprintf(" mode=package limit=%.2fGB", floatVal(st, "limit_gb"))
		} else {
			line += " mode=unlimited"
		}
		fmt.Fprintln(w, line)
	}
}

func writeBillingActionText(w io.Writer, resp map[string]any) {
	if resp["ok"] != true || resp["action_required"] == true {
		writeAttachAgentText(w, resp)
		return
	}
	host := stringField(resp, "host")
	st, _ := resp["status"].(map[string]any)
	fmt.Fprintf(w, "host: %s mode=%s direction=%s billed=%.2fGB state=%s\n",
		host, stringField(st, "mode"), stringField(st, "direction"), floatVal(st, "billed_gb"), stringField(st, "state"))
	if stringField(st, "mode") == core.BillingModePrepaid {
		fmt.Fprintf(w, "balance: %.2f %s (cycle_cost=%.2f)\n", floatVal(st, "remaining_balance"), stringField(st, "currency"), floatVal(st, "cycle_cost"))
	} else if stringField(st, "mode") == core.BillingModePackage {
		fmt.Fprintf(w, "limit: %.2fGB (%.1f%%)\n", floatVal(st, "limit_gb"), floatVal(st, "percent"))
	}
}

func writeAttachAgentText(w io.Writer, resp map[string]any) {
	code := stringField(resp, "code")
	msg := stringField(resp, "message")
	if code != "" || msg != "" {
		fmt.Fprintf(w, "%s: %s\n", code, msg)
	}
	if jobID := stringField(resp, "job_id"); jobID != "" {
		fmt.Fprintf(w, "job_id: %s\n", jobID)
	}
	if node := stringField(resp, "node"); node != "" {
		fmt.Fprintf(w, "node: %s\n", node)
	}
	if cmd := stringField(resp, "command"); cmd != "" && stringField(resp, "mode") != "ssh" {
		fmt.Fprintf(w, "command: %s\n", cmd)
	}
	if next := stringField(resp, "next_step"); next != "" {
		fmt.Fprintf(w, "next_step: %s\n", next)
	}
}
