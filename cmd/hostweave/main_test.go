// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// "hostweave leave krk" must not disconnect this host.
func TestExtraArguments(t *testing.T) {
	if args := os.Getenv("HOSTWEAVE_TEST_ARGS"); args != "" {
		os.Args = append(os.Args[:1], strings.Fields(args)...)
		main()
		os.Exit(0)
	}
	run := func(args string) int {
		c := exec.Command(os.Args[0], "-test.run=^TestExtraArguments$")
		c.Env = append(os.Environ(), "HOSTWEAVE_TEST_ARGS="+args)
		_ = c.Run()
		return c.ProcessState.ExitCode()
	}
	if code := run("version"); code != 0 {
		t.Fatal("version:", code)
	}
	for _, cmd := range []string{"version", "status", "invite"} { // harmless even when this check fails
		if code := run(cmd + " krk"); code != 2 {
			t.Errorf("%s with an argument: %d", cmd, code)
		}
	}
	if !alone["leave"] {
		t.Error("leave takes no arguments")
	}
}
