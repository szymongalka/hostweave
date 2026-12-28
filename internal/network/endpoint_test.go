// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"slices"
	"strings"
	"testing"
	"time"

	"hostweave/internal/mesh"
)

func TestEndpoints(t *testing.T) {
	st := mesh.NewState()
	for id, ep := range map[int]string{1: "203.0.113.1:51820", 2: "", 3: "203.0.113.3:51820", 4: "", 5: ""} {
		st.Hosts[id] = mesh.Host{ID: id, Endpoint: ep}
	}
	type sees = map[int]string
	for _, c := range []struct {
		name     string
		self, id int
		status   map[int]mesh.Status
		want     []string
	}{
		{"nobody reported", 4, 2, nil, nil},
		{"a public host", 2, 1, nil, []string{"203.0.113.1:51820"}},
		{"a public host after a change of address", 2, 1, map[int]mesh.Status{3: {Seq: 1, Endpoints: sees{1: "203.0.113.9:51820"}}},
			[]string{"203.0.113.1:51820", "203.0.113.9:51820"}},
		{"different NATs, the newest report of a public host wins", 4, 2, map[int]mesh.Status{
			1: {Seq: 5, Endpoints: sees{2: "198.51.100.2:7", 4: "198.51.100.4:1"}},
			2: {Seq: 9, Local: "192.168.1.2:51820"},
			3: {Seq: 2, Endpoints: sees{2: "198.51.100.9:1"}},
		}, []string{"198.51.100.2:7"}},
		{"the same NAT: first the local address", 4, 2, map[int]mesh.Status{
			1: {Seq: 5, Endpoints: sees{2: "198.51.100.2:7", 4: "198.51.100.2:8"}},
			2: {Seq: 9, Local: "192.168.1.2:51820"},
		}, []string{"192.168.1.2:51820", "198.51.100.2:7"}},
		{"the same NAT, but the other host has an older version", 4, 2, map[int]mesh.Status{
			1: {Seq: 5, Endpoints: sees{2: "198.51.100.2:7", 4: "198.51.100.2:8"}},
		}, []string{"198.51.100.2:7"}},
		{"a public host in the local network of the other one does not hide the address that works everywhere", 4, 2, map[int]mesh.Status{
			1: {Seq: 9, Endpoints: sees{2: "192.168.1.2:51820"}},
			3: {Seq: 5, Endpoints: sees{2: "198.51.100.2:7"}},
		}, []string{"198.51.100.2:7", "192.168.1.2:51820"}},
		{"hosts in one local network without internet", 4, 2, map[int]mesh.Status{1: {Seq: 9, Endpoints: sees{2: "192.168.1.2:51820"}}}, []string{"192.168.1.2:51820"}},
		{"hosts behind NAT report as well", 4, 2, map[int]mesh.Status{5: {Seq: 5, Endpoints: sees{2: "198.51.100.2:7"}}}, []string{"198.51.100.2:7"}},
		{"but not a private address", 4, 2, map[int]mesh.Status{5: {Seq: 5, Endpoints: sees{2: "192.168.1.2:51820"}}}, nil},
		{"nor one from inside the network of a provider", 4, 2, map[int]mesh.Status{5: {Seq: 5, Endpoints: sees{2: "100.70.1.2:51820"}}}, nil},
		{"nor one without a network", 4, 2, map[int]mesh.Status{5: {Seq: 5, Endpoints: sees{2: "169.254.7.2:51820"}}}, nil},
	} {
		if got := endpoints(c.self, c.id, st, c.status); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestChoose(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	eps := []string{"a", "b"}
	if choose(nil, now) != "" || choose(eps[:1], now.Add(tryFor)) != "a" {
		t.Error("nothing to choose from")
	}
	if x, y, z := choose(eps, now), choose(eps, now.Add(tryFor)), choose(eps, now.Add(2*tryFor)); x == y || x != z {
		t.Error("both should get their turn:", x, y, z)
	}
}

func TestAlive(t *testing.T) {
	e := ear{heard: map[string]sound{}}
	now := time.Now()
	hear := func(pub string, rx int64, handshake, at time.Duration) bool {
		return Peer{heard: e.last(Peer{pub: pub, Rx: rx, Handshake: now.Add(-handshake)}, now.Add(at)).Add(-at)}.Alive()
	}
	if !hear("a", 100, time.Minute, 0) || !hear("a", 100, time.Minute, 10*time.Second) {
		t.Error("a connected peer is alive after the agent starts")
	}
	if hear("a", 100, time.Minute, 20*time.Second) {
		t.Error("a peer silent for 20 s is not alive, although its last handshake is fresh")
	}
	if !hear("a", 132, time.Minute, 24*time.Second) {
		t.Error("it spoke again")
	}
	if hear("b", 100, time.Hour, 0) || hear("c", 0, 1<<62, 0) {
		t.Error("peers without a fresh handshake are not alive")
	}
}

// WireGuard counts from zero again when wg0 is created anew.
func TestAliveAfterCounterReset(t *testing.T) {
	e := ear{heard: map[string]sound{}}
	now := time.Now()
	e.last(Peer{pub: "a", Rx: 5000}, now)
	if at := e.last(Peer{pub: "a"}, now.Add(time.Minute)); !at.IsZero() {
		t.Error("a peer that has sent nothing since the reset is taken for alive")
	}
	if at := e.last(Peer{pub: "a", Rx: 148}, now.Add(2*time.Minute)); !at.Equal(now.Add(2 * time.Minute)) {
		t.Error("it spoke after the reset:", at)
	}
	if at := e.last(Peer{pub: "a", Rx: 100}, now.Add(3*time.Minute)); !at.Equal(now.Add(3 * time.Minute)) {
		t.Error("it spoke after another reset:", at)
	}
}

func TestResolve(t *testing.T) {
	for _, ep := range []string{"", "203.0.113.5:51820", "[2001:db8::1]:51820"} {
		if got, err := Resolve(ep); err != nil || got != ep {
			t.Errorf("%q: %q %v", ep, got, err)
		}
	}
	if got, err := Resolve("localhost:51820"); err != nil || got != "127.0.0.1:51820" {
		t.Error("the IPv4 address comes first:", got, err)
	}
	var c nameCache
	if got := c.address("localhost:7"); got != "" {
		t.Error("the first answer should not wait for DNS:", got)
	}
	for range 500 {
		if c.address("localhost:7") == "127.0.0.1:7" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the name was not resolved")
}

// A mistyped name must not look like a host that is off.
func TestUnknownName(t *testing.T) {
	var c nameCache
	const ep = "missing.invalid:7" // the domain .invalid never exists
	c.address(ep)
	if c.problem(ep) != nil {
		t.Fatal("DNS has not answered yet")
	}
	for range 100 {
		if err := c.problem(ep); err != nil {
			if !strings.Contains(err.Error(), "missing.invalid") {
				t.Fatal(err)
			}
			if c.known[ep].address = "203.0.113.5:7"; c.problem(ep) != nil {
				t.Fatal("the last known address still works")
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("nobody learns that the name has no address")
}
