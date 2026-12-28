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

// The host that receives an instance must not leave in the middle of the copy either.
func TestIncomingMove(t *testing.T) {
	view := func(text string, done bool, age int) mesh.View {
		v := mesh.View{Self: 1, State: mesh.NewState(), Status: map[int]mesh.Status{}, Age: map[int]int{1: 0, 2: age}}
		v.State.Hosts[1] = mesh.Host{ID: 1, Name: "waw"}
		v.State.Hosts[2] = mesh.Host{ID: 2, Name: "krk"}
		v.Status[2] = mesh.Status{Jobs: []mesh.Job{{ID: "default/db@1", Text: text, Done: done}}}
		return v
	}
	if err := noIncoming(view("db → waw: copying data", false, 3), nil); err == nil || !strings.Contains(err.Error(), "krk") {
		t.Fatal("the copy would break off:", err)
	}
	for name, v := range map[string]mesh.View{
		"finished":            view("db → waw: done in 5 s", true, 3),
		"to another host":     view("db → waw2: copying data", false, 3),
		"an old report":       view("db → waw: copying data", false, 600),
		"the agent is silent": {},
	} {
		if err := noIncoming(v, nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := noIncoming(view("db → waw: copying data", false, 3), errors.New("agent is down")); err != nil {
		t.Error("a dead agent must not keep the host in the network:", err)
	}
}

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

// Many people name their own WireGuard interface wg0, and leave also runs on hosts that never joined.
func TestOwnLink(t *testing.T) {
	for _, c := range []struct {
		name, addr string
		want       bool
	}{
		{"wg0", "169.254.0.7/24", true}, {"wg0", "10.8.0.1/24", false}, {"wg0", "", false},
		{network.ClientDev, "", true}, {"mesh0", "100.64.0.7/32", true}, {"gre-h3", "169.254.1.7/32", true}, {"eth0", "169.254.0.7/16", false},
	} {
		var addrs []net.Addr
		if ip, n, err := net.ParseCIDR(c.addr); err == nil {
			addrs = append(addrs, &net.IPNet{IP: ip, Mask: n.Mask})
		}
		if got := ownLink(c.name, addrs); got != c.want {
			t.Errorf("%s with %q: %v", c.name, c.addr, got)
		}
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

// "remove" and "endpoint none" refuse to take the only public host away from the others, and so must "leave".
func TestLastPublic(t *testing.T) {
	view := func(change func(v *mesh.View)) mesh.View {
		v := mesh.View{Self: 1, State: mesh.NewState(), Age: map[int]int{1: 0, 2: 3}}
		v.State.Hosts[1] = mesh.Host{ID: 1, Name: "waw", Endpoint: "203.0.113.5:51820"}
		v.State.Hosts[2] = mesh.Host{ID: 2, Name: "home"}
		change(&v)
		return v
	}
	if err := lastPublic(view(func(*mesh.View) {}), nil); err == nil || !strings.Contains(err.Error(), "home") {
		t.Fatal("home would lose the network:", err)
	}
	for name, change := range map[string]func(v *mesh.View){
		"another public host": func(v *mesh.View) { v.State.Hosts[2] = mesh.Host{ID: 2, Name: "home", Endpoint: "203.0.113.6:51820"} },
		"behind NAT itself":   func(v *mesh.View) { v.Self = 2 },
		"the other is gone":   func(v *mesh.View) { v.Age[2] = 600 },
		"no other host":       func(v *mesh.View) { delete(v.State.Hosts, 2) },
		"already removed": func(v *mesh.View) {
			v.State.Hosts[1] = mesh.Host{ID: 1, Name: "waw", Endpoint: "203.0.113.5:51820", Deleted: true}
		},
	} {
		if err := lastPublic(view(change), nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := lastPublic(mesh.View{}, errors.New("agent is down")); err != nil {
		t.Fatal("a dead agent must not keep the host in the network:", err)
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

// The installed program run as "hostweave upgrade" cannot upgrade itself, and must not say that it has.
func TestUpgradeText(t *testing.T) {
	for _, c := range []struct{ before, now, want string }{
		{"26.12.4 (aaaaaaa)", "26.12.5 (bbbbbbb)", "Replaced version 26.12.4 (aaaaaaa) with 26.12.5 (bbbbbbb)."},
		{"26.12.5 (bbbbbbb)", "26.12.5 (bbbbbbb)", "Version 26.12.5 (bbbbbbb) was already running; its files and services were set up again. To get another version, use the installer of that version."},
		{"", "26.12.5 (bbbbbbb)", "Installed version 26.12.5 (bbbbbbb)."}, // the agent was down
	} {
		if got := upgradeText(c.before, c.now); got != c.want {
			t.Errorf("%s -> %s: %s", c.before, c.now, got)
		}
	}
}
