package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestSetupHelpFlagsDoNotLaunchUI(t *testing.T) {
	t.Setenv("OWNLINE_HEADLESS", "1")
	cases := []struct {
		args     []string
		contains string
	}{
		{[]string{"--help"}, "usage: ownline-setup"},
		{[]string{"-h"}, "usage: ownline-setup"},
		{[]string{"-help"}, "usage: ownline-setup"},
		{[]string{"help"}, "usage: ownline-setup"},
		{[]string{"help", "help"}, "usage: ownline-setup"},
		{[]string{"help", "serve"}, "usage: ownline-setup serve"},
		{[]string{"serve", "--help"}, "-state-file"},
		{[]string{"serve", "-h"}, "-force-new"},
		{[]string{"ui", "--help"}, "usage: ownline-setup ui"},
		{[]string{"ui", "-h"}, "-no-browser"},
		{[]string{"doctor", "--help"}, "usage: ownline-setup doctor"},
		{[]string{"version", "--help"}, "usage: ownline-setup version"},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		rc := runWithIO(tc.args, &stdout, &stderr)
		if rc != 0 {
			t.Fatalf("%v exited %d, want 0 (stdout=%q stderr=%q)", tc.args, rc, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), tc.contains) {
			t.Fatalf("%v stdout %q missing %q", tc.args, stdout.String(), tc.contains)
		}
		if stderr.Len() != 0 {
			t.Fatalf("%v wrote unexpected stderr: %q", tc.args, stderr.String())
		}
		if strings.Contains(stdout.String()+stderr.String(), "flag: help requested") {
			t.Fatalf("%v printed raw flag help error instead of usage", tc.args)
		}
	}
}

func TestSetupUnknownFlagsReturnErrorWithoutLaunchingUI(t *testing.T) {
	t.Setenv("OWNLINE_HEADLESS", "1")
	for _, args := range [][]string{{"--unknown-flag"}, {"-x"}, {"serve", "--bogus"}, {"ui", "--bogus"}} {
		var stdout, stderr bytes.Buffer
		rc := runWithIO(args, &stdout, &stderr)
		if rc != 2 {
			t.Fatalf("%v exited %d, want 2 (stdout=%q stderr=%q)", args, rc, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "usage: ownline-setup") {
			t.Fatalf("%v stderr %q missing usage text", args, stderr.String())
		}
	}
}
