// SPDX-License-Identifier: AGPL-3.0-or-later

package setup

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hostweave/internal/agent"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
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

// The services may not exist yet, or not start with the system, so restarting them does not finish the installation.
func TestFailedInstallation(t *testing.T) {
	tempState(t)
	old := install
	install = func() error { return errors.New("no space left on device") }
	t.Cleanup(func() { install = old })
	err := finish(network.Local{ID: 1}, mesh.NewState())
	if err == nil || !strings.Contains(err.Error(), "no space left on device") || !strings.Contains(err.Error(), " upgrade") || strings.Contains(err.Error(), "systemctl") {
		t.Fatal(err)
	}
	if !InNetwork() {
		t.Fatal("upgrade refuses to finish the installation of a host outside a network")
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

func TestNoMoves(t *testing.T) {
	v := mesh.View{Self: 1, Status: map[int]mesh.Status{
		1: {Jobs: []mesh.Job{{ID: "a", Done: true}}},
		2: {Jobs: []mesh.Job{{ID: "b"}}},
	}}
	if err := noMoves(v, nil); err != nil {
		t.Fatal("only unfinished moves from this host count:", err)
	}
	v.Status[1] = mesh.Status{Jobs: []mesh.Job{{ID: "a", Done: true}, {ID: "c"}}}
	if noMoves(v, nil) == nil {
		t.Fatal("the agent would stop in the middle of a move")
	}
	if err := noMoves(mesh.View{}, errors.New("agent is down")); err != nil {
		t.Fatal("a dead agent must not block the upgrade:", err)
	}
}

func TestWaitForAgent(t *testing.T) {
	dir, err := os.MkdirTemp("", "hw") // t.TempDir is too long for a socket path on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	if waitForSocket(path, 0) == nil {
		t.Fatal("there is no agent")
	}
	time.AfterFunc(300*time.Millisecond, func() { _, _ = net.Listen("unix", path) })
	if err := waitForSocket(path, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if startLimit <= agent.IncusPatience {
		t.Fatal("a hung Incus makes a good installation look failed")
	}
}
