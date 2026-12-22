package ownlinecli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/skillreg"
)

func printSkillUsage(w io.Writer, prog string) {
	fmt.Fprintf(w, `usage: %s skill [setup|status|remove] [--json]

subcommands:
  (none)   Print the full, version-matched OwnLine Agent Skill manual
  setup    Register thin SKILL.md stubs into detected local Agent skill directories
  status   Show current local Agent Skill registration status
  remove   Remove OwnLine-managed SKILL.md stubs and ~/.local/bin/ownline link
`, prog)
}

func resolveCurrentExec() string {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return "ownline"
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	return filepath.Clean(exe)
}

func formatSkillResultText(w io.Writer, res skillreg.Result) {
	if res.Message != "" {
		fmt.Fprintln(w, res.Message)
	}
	if res.ExecPath != "" {
		fmt.Fprintf(w, "Executable: %s\n", res.ExecPath)
	}
	if res.BinLink != "" {
		fmt.Fprintf(w, "CLI symlink: %s (%s)\n", res.BinLink, res.BinLinkState)
	}
	for _, tg := range res.Targets {
		fmt.Fprintf(w, "  - [%s] %s (%s)\n", tg.Host, tg.State, tg.Path)
	}
}

func runSkillCommand(rest []string, cfg RunConfig, globalJSON bool) int {
	stdout := cfg.Stdout
	prog := cfg.ProgramName
	if len(rest) > 0 && isHelpArg(rest[0]) {
		printSkillUsage(stdout, prog)
		return 0
	}

	sub := ""
	subRest := rest
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		sub = rest[0]
		subRest = rest[1:]
	}

	switch sub {
	case "":
		fs := flag.NewFlagSet("skill", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "json output")
		if help, err := parseFlags(fs, subRest, stdout, fmt.Sprintf("usage: %s skill [setup|status|remove] [--json]", prog)); help {
			return 0
		} else if err != nil || fs.NArg() != 0 {
			return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("usage: %s skill [setup|status|remove] [--json]", prog))
		}
		execPath := resolveCurrentExec()
		guide := skillreg.FormatGuide(string(assets.OwnLineSkillMD()), cfg.Version, execPath, runtime.GOOS)
		if *asJSON || globalJSON {
			emitJSON(stdout, map[string]any{
				"ok":         true,
				"skill_name": skillreg.OwnLineSkillName,
				"version":    cfg.Version,
				"exec_path":  execPath,
				"command":    skillreg.ShellCommand(execPath, runtime.GOOS),
				"content":    guide,
			})
			return 0
		}
		_, _ = io.WriteString(stdout, guide)
		return 0

	case "setup", "status", "remove":
		fs := flag.NewFlagSet("skill "+sub, flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "json output")
		if help, err := parseFlags(fs, subRest, stdout, fmt.Sprintf("usage: %s skill %s [--json]", prog, sub)); help {
			return 0
		} else if err != nil || fs.NArg() != 0 {
			return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("usage: %s skill %s [--json]", prog, sub))
		}
		skOpts := skillreg.Options{OptOutFile: localsetup.DefaultSkillOptOutPath()}
		var res skillreg.Result
		switch sub {
		case "setup":
			res = skillreg.Setup(skOpts)
		case "status":
			res = skillreg.Status(skOpts)
		case "remove":
			res = skillreg.Remove(skOpts)
		}
		if *asJSON || globalJSON {
			emitJSON(stdout, res)
		} else {
			formatSkillResultText(stdout, res)
		}
		if !res.OK {
			return 1
		}
		return 0

	default:
		return emitError(stdout, "CLI_INVALID_ARGS", fmt.Sprintf("unknown skill subcommand: %s", sub))
	}
}
