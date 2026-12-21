package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
)

const Version = "v1.3.12"

func main() {
	os.Exit(run(os.Args[1:]))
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

func printUsage(w io.Writer) {
	_, _ = io.WriteString(w, `usage: ownline-setup [ui|serve|doctor|version|help] [flags]

commands:
  ui       Launch local setup wizard and open browser (default)
  serve    Run headless local setup daemon without opening browser
  doctor   Check bundled assets and contracts
  version  Print version JSON
  help     Show this help message

Run "ownline-setup <command> --help" for command flags.
`)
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

func run(args []string) int {
	return runWithIO(args, os.Stdout, os.Stderr)
}

func runWithIO(args []string, stdout, stderr io.Writer) int {
	args = stripLaunchServicesArgs(args)
	if len(args) == 0 {
		return localsetup.RunUI(localsetup.RunOptions{Version: Version})
	}
	if isHelpArg(args[0]) {
		printUsage(stdout)
		return 0
	}
	switch args[0] {
	case "help":
		if len(args) > 1 && !isHelpArg(args[1]) && args[1] != "help" {
			return runWithIO(append(append([]string{}, args[1:]...), "--help"), stdout, stderr)
		}
		printUsage(stdout)
		return 0
	case "ui", "serve":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		port := fs.Int("port", 0, "listen port")
		noBrowser := fs.Bool("no-browser", args[0] == "serve", "headless mode")
		forceNew := fs.Bool("force-new", false, "force new daemon")
		stateFile := fs.String("state-file", "", "state file path")
		diagLog := fs.String("diag-log", "", "diag log path")
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprintf(stdout, "usage: ownline-setup %s [flags]\n", args[0])
				fs.SetOutput(stdout)
				fs.PrintDefaults()
				return 0
			}
			fmt.Fprintln(stderr, err)
			fmt.Fprintf(stderr, "usage: ownline-setup %s [flags]\n", args[0])
			fs.SetOutput(stderr)
			fs.PrintDefaults()
			return 2
		}
		if args[0] == "serve" {
			*noBrowser = true
		}
		return localsetup.RunUI(localsetup.RunOptions{
			Port:      *port,
			NoBrowser: *noBrowser,
			ForceNew:  *forceNew,
			StateFile: *stateFile,
			DiagLog:   *diagLog,
			Version:   Version,
		})
	case "doctor":
		if hasHelpArg(args[1:]) {
			fmt.Fprintln(stdout, "usage: ownline-setup doctor")
			return 0
		}
		ob, obErr := contracts.LoadOnboarding()
		cat, errErr := contracts.LoadErrors()
		deps, depsErr := contracts.LoadDependencies()
		bundleReady := len(assets.LocalSetupHTML()) > 0 && len(assets.LocalVaultHTML()) > 0 && len(assets.DeployPayloadTarGz()) > 0
		ok := obErr == nil && errErr == nil && depsErr == nil && len(ob.VPSOptions) > 0 && len(cat.Errors) > 0 && len(deps.Components) >= 2 && bundleReady
		diag := localsetup.NewDiagLogger(localsetup.DefaultDiagLogPath())
		diag.Emit("local_cli_doctor", map[string]any{
			"ok":              ok,
			"frozen":          true,
			"bundle_ready":    bundleReady,
			"ca_bundle_ready": true,
			"platform":        runtime.GOOS,
			"gui_available":   localsetup.IsGUIAvailable(),
			"runtime":         "go",
		})
		_ = json.NewEncoder(stdout).Encode(map[string]any{
			"ok":              ok,
			"version":         Version,
			"runtime":         "go",
			"platform":        runtime.GOOS,
			"arch":            runtime.GOARCH,
			"frozen":          true,
			"bundle_ready":    bundleReady,
			"ca_bundle_ready": true,
		})
		if !ok {
			return 1
		}
		return 0
	case "version":
		if hasHelpArg(args[1:]) {
			fmt.Fprintln(stdout, "usage: ownline-setup version")
			return 0
		}
		_ = json.NewEncoder(stdout).Encode(map[string]any{
			"ok":       true,
			"version":  Version,
			"runtime":  "go",
			"platform": runtime.GOOS,
			"arch":     runtime.GOARCH,
		})
		return 0
	default:
		if strings.HasPrefix(args[0], "-") {
			fmt.Fprintf(stderr, "unknown flag: %s\n", args[0])
			printUsage(stderr)
			return 2
		}
		return localsetup.RunUI(localsetup.RunOptions{Version: Version})
	}
}
