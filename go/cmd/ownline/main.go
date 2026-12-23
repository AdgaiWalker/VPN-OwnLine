package main

import (
	"io"
	"os"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ownlinecli"
)

const Version = "v1.3.15"

func cliInstallWorkflow(statePath string) localsetup.InstallWorkflowFactory {
	return ownlinecli.CLIInstallWorkflow(Version, statePath)
}

func runWithIO(args []string, stdin io.Reader, stdout io.Writer) int {
	return ownlinecli.Run(args, ownlinecli.RunConfig{
		ProgramName: "ownline",
		Version:     Version,
		DefaultToUI: false,
		Stdin:       stdin,
		Stdout:      stdout,
		Stderr:      os.Stderr,
	})
}

func run(args []string) int {
	return runWithIO(args, os.Stdin, os.Stdout)
}

func main() {
	os.Exit(run(os.Args[1:]))
}
