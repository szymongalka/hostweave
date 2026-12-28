// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"flag"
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

// "hostweave firewall off --host $H" with an unset H must not turn off the firewall of this host.
func TestEmptyOption(t *testing.T) {
	if len(os.Getenv("HOSTWEAVE_TEST_OPTION")) > 0 {
		os.Args = []string{os.Args[0], "client", "list", "--user", ""} // harmless even when this check fails
		main()
		os.Exit(0)
	}
	c := exec.Command(os.Args[0], "-test.run=^TestEmptyOption$")
	c.Env = append(os.Environ(), "HOSTWEAVE_TEST_OPTION=1", "LC_ALL=C")
	out, _ := c.CombinedOutput()
	if c.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), "option --user is empty") {
		t.Fatalf("%d: %s", c.ProcessState.ExitCode(), out)
	}
	for _, x := range []struct {
		args []string
		want string
	}{
		{[]string{"--host", ""}, "host"},
		{[]string{"--host= "}, "host"},
		{[]string{"--host", "krk", "--note", ""}, ""}, // no description is fine
		{nil, ""},
	} {
		fs := flag.NewFlagSet("firewall", flag.ContinueOnError)
		fs.String("host", "", "")
		fs.String("note", "", "")
		_ = fs.Parse(x.args)
		if got := emptyOption(fs); got != x.want {
			t.Errorf("%q: %q", x.args, got)
		}
	}
}
