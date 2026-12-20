package main

import (
	"encoding/json"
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

const Version = "v1.3.10"

func main() {
	os.Exit(run(os.Args[1:]))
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
	args = stripLaunchServicesArgs(args)
	if len(args) == 0 {
		return localsetup.RunUI(localsetup.RunOptions{Version: Version})
	}
	switch args[0] {
	case "ui", "serve":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		port := fs.Int("port", 0, "listen port")
		noBrowser := fs.Bool("no-browser", args[0] == "serve", "headless mode")
		forceNew := fs.Bool("force-new", false, "force new daemon")
		stateFile := fs.String("state-file", "", "state file path")
		diagLog := fs.String("diag-log", "", "diag log path")
		if err := fs.Parse(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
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
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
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
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"ok":       true,
			"version":  Version,
			"runtime":  "go",
			"platform": runtime.GOOS,
			"arch":     runtime.GOARCH,
		})
		return 0
	default:
		return localsetup.RunUI(localsetup.RunOptions{Version: Version})
	}
}
