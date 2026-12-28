// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"flag"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// "hostweave endpoint $IP" with an unset IP must not take the address away.
func TestEmptyArgument(t *testing.T) {
	if len(os.Getenv("HOSTWEAVE_TEST_EMPTY")) > 0 {
		os.Args = []string{os.Args[0], "remove", ""} // harmless even when this check fails: no host has such a name
		main()
		os.Exit(0)
	}
	c := exec.Command(os.Args[0], "-test.run=^TestEmptyArgument$")
	c.Env = append(os.Environ(), "HOSTWEAVE_TEST_EMPTY=1", "LC_ALL=C")
	out, _ := c.CombinedOutput()
	if c.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), "an argument is empty") {
		t.Fatalf("%d: %s", c.ProcessState.ExitCode(), out)
	}
}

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
	// "hostweave leave --host krk" must not disconnect this host either.
	for _, args := range []string{"version --host krk", "status --name krk", "invite --project web"} {
		if code := run(args); code != 2 {
			t.Errorf("%s, an option of another command: %d", args, code)
		}
	}
}

// Every command accepts the options from its description, and no others.
func TestOptions(t *testing.T) {
	described, cmd := map[string][]string{}, ""
	for _, l := range strings.Split(usage, "\n") {
		if m := regexp.MustCompile(`^  (?:\./)?hostweave ([a-z]+)`).FindStringSubmatch(l); m != nil {
			cmd = m[1]
		}
		for _, m := range regexp.MustCompile(`--([a-z-]+)`).FindAllStringSubmatch(l, -1) {
			if !slices.Contains(described[cmd], m[1]) {
				described[cmd] = append(described[cmd], m[1])
			}
		}
	}
	for cmd, want := range described {
		if got := slices.Sorted(slices.Values(options[cmd])); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s accepts %v, described %v", cmd, got, want)
		}
	}
	for cmd := range options {
		if described[cmd] == nil {
			t.Errorf("the options of %s are not described", cmd)
		}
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
		{[]string{"--host="}, "host"},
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
