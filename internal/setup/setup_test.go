// SPDX-License-Identifier: AGPL-3.0-or-later

package setup

import (
	"errors"
	"slices"
	"testing"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

func TestJoinKey(t *testing.T) {
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
	key := func(token string) string {
		_, pub, err := joinKey(mesh.Token{Key: token})
		if err != nil {
			t.Fatal(err)
		}
		return pub
	}
	first := key("a")
	if key("a") != first {
		t.Fatal("a retry with the same token changed the key")
	}
	if key("b") == first {
		t.Fatal("two invites got the same host key")
	}
}

func TestAgentStartsAfterFailedNetwork(t *testing.T) {
	var ran []string
	failing := func(name string) func(...string) error {
		ran = nil
		return func(args ...string) error {
			ran = append(ran, args[0]+" "+args[len(args)-1])
			if args[len(args)-1] == name {
				return errors.New("failed")
			}
			return nil
		}
	}
	if err := startServices(failing("hostweave-net")); err == nil || !slices.Contains(ran, "restart hostweave") {
		t.Fatal("the host stayed without the agent, or the error got lost", ran, err)
	}
	if err := startServices(failing("daemon-reload")); err == nil || slices.Contains(ran, "stop hostweave") {
		t.Fatal("stopped the old agent although the new one cannot start", ran, err)
	}
}
