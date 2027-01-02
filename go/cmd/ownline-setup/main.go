package main

import (
	"io"
	"os"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ownlinecli"
)

var Version = contracts.Version

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	return runWithIO(args, os.Stdout, os.Stderr)
}

func runWithIO(args []string, stdout, stderr io.Writer) int {
	return ownlinecli.Run(args, ownlinecli.RunConfig{
		ProgramName: "ownline-setup",
		Version:     Version,
		DefaultToUI: true,
		Stdin:       os.Stdin,
		Stdout:      stdout,
		Stderr:      stderr,
	})
}
