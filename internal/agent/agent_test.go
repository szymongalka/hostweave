// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"strings"
	"testing"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/registry"
	"hostweave/internal/system"
)

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func testAgent(t *testing.T) *Agent {
	t.Helper()
	stateDirForTest(t)
	a := newAgent(network.Local{ID: 1}, registry.New(1))
	a.State.Hosts[1] = mesh.Host{ID: 1, Name: "waw", PubKey: testKey, Endpoint: "203.0.113.5:51820", Updated: 1}
	return a
}

func stateDirForTest(t *testing.T) {
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
}

func TestNews(t *testing.T) {
	a := testAgent(t)
	a.Status[1] = mesh.Status{Seq: 1}
	if !a.news() || a.news() {
		t.Fatal("without changes send once")
	}
	a.Status[1] = mesh.Status{Seq: 2, Clients: map[string]mesh.ClientStat{"100.96.0.5": {Rx: 5}}}
	if a.news() {
		t.Fatal("a client counter is not a change")
	}
	a.Status[1] = mesh.Status{Seq: 3, Policy: 7}
	if !a.news() {
		t.Fatal("an applied policy must be reported at once")
	}
	a.toldAt = a.toldAt.Add(-mesh.Heartbeat)
	if !a.news() {
		t.Fatal("no sign of life")
	}
}

func TestJoinRetry(t *testing.T) {
	a := testAgent(t)
	_, temp, _ := network.GenKey()
	_, pub, _ := network.GenKey()
	a.State.Hosts[2] = mesh.Host{ID: 2, PubKey: temp, Pending: true, Inviter: 1, Expires: time.Now().Add(time.Hour).Unix()}
	for range 2 {
		if _, err := a.join(2, api.JoinReq{Name: "krk", PubKey: pub}); err != nil {
			t.Fatal("retry after a lost reply:", err)
		}
	}
	if _, err := a.join(2, api.JoinReq{Name: "krk", PubKey: temp}); err == nil {
		t.Fatal("invite used twice")
	}
}

// Two hosts behind one router easily get its address both, but a port leads to only one of them.
func TestPublicAddressOfAnotherHost(t *testing.T) {
	a := testAgent(t)
	_, temp, _ := network.GenKey()
	_, pub, _ := network.GenKey()
	a.State.Hosts[2] = mesh.Host{ID: 2, PubKey: temp, Pending: true, Inviter: 1, Expires: time.Now().Add(time.Hour).Unix()}
	req := api.JoinReq{Name: "krk", PubKey: pub, Endpoint: a.State.Hosts[1].Endpoint}
	if _, err := a.join(2, req); err == nil || !strings.Contains(err.Error(), "waw") {
		t.Fatal("joined with the address of waw:", err)
	}
	req.Endpoint = "203.0.113.5:51821" // the same router, another port
	if _, err := a.join(2, req); err != nil {
		t.Fatal("the invite should still work:", err)
	}
	if err := a.setEndpoint(req.Endpoint); err == nil || !strings.Contains(err.Error(), "krk") {
		t.Fatal("waw took the address of krk:", err)
	}
	if err := a.setEndpoint("203.0.113.5"); err != nil {
		t.Fatal("the address that this host already has:", err)
	}
	gone := a.State.Hosts[2]
	gone.Deleted = true
	a.State.Hosts[2] = gone
	if err := a.setEndpoint(req.Endpoint); err != nil {
		t.Fatal("the address of a removed host is free:", err)
	}
}

// Anyone on this host can connect to /join, and public keys of hosts are in every client profile.
// "all" is what the commands and the TUI call every host at once, so a rule for this one would open the port everywhere.
func TestJoinNamedAll(t *testing.T) {
	a := testAgent(t)
	_, temp, _ := network.GenKey()
	_, pub, _ := network.GenKey()
	a.State.Hosts[2] = mesh.Host{ID: 2, PubKey: temp, Pending: true, Inviter: 1, Expires: time.Now().Add(time.Hour).Unix()}
	if _, err := a.join(2, api.JoinReq{Name: "All", PubKey: pub}); err == nil {
		t.Fatal("accepted")
	}
}

func TestJoinKeepsSecret(t *testing.T) {
	a := testAgent(t)
	_, pub, _ := network.GenKey()
	joined := mesh.Stamp(0)
	a.State.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: pub, Updated: joined}
	a.State.Hosts[3] = mesh.Host{ID: 3, Name: "gda", PubKey: pub, Updated: joined - int64(2*time.Hour)}
	for name, c := range map[string]struct {
		id  int
		pub string
	}{
		"an address outside the network":        {0, ""},
		"a number that no host has":             {9, ""},
		"this host":                             {1, testKey},
		"a host that joined long ago":           {3, pub},
		"a host that joined, with another key":  {2, testKey},
		"a host that joined, but without a key": {2, ""},
	} {
		if r, err := a.join(c.id, api.JoinReq{Name: "x", PubKey: c.pub}); err == nil || r.Snap.State.Hosts != nil {
			t.Errorf("%s got the secret", name)
		}
	}
	if _, err := a.join(2, api.JoinReq{Name: "krk", PubKey: pub}); err != nil {
		t.Error("a host that has just joined may ask again:", err)
	}
}

func TestInvitesFromTwoHosts(t *testing.T) {
	s := mesh.NewState()
	for id := 1; id <= 3; id++ {
		s.Hosts[id] = mesh.Host{ID: id, Endpoint: "203.0.113.5:51820"}
	}
	a, _ := s.FreeID(1)
	b, _ := s.FreeID(2)
	if a != 4 || b != 5 {
		t.Fatal(a, b)
	}
}

// A host behind NAT asks the public ones for an invite. The user sees this error only when none of them answers.
func TestInviteBehindNAT(t *testing.T) {
	a := testAgent(t)
	h := a.State.Hosts[a.Local.ID]
	h.Endpoint = ""
	a.State.Hosts[a.Local.ID] = h
	if _, err := a.invite(); err == nil || !strings.Contains(err.Error(), "no public host is responding") {
		t.Fatal(err)
	}
}

// The first answer after an agent restart also brings the last status of hosts that have been off for days.
func TestSilentHostAfterRestart(t *testing.T) {
	a := testAgent(t)
	a.State.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey}
	a.State.Hosts[3] = mesh.Host{ID: 3, Name: "gda", PubKey: testKey}
	now := time.Now()
	a.absorb(mesh.Snapshot{State: mesh.NewState(), Status: map[int]mesh.Status{
		2: {Seq: now.Add(-72 * time.Hour).UnixNano()},
		3: {Seq: now.Add(time.Hour).UnixNano()}, // its clock is ahead
	}})
	if off := time.Since(a.Seen[2]); off < 71*time.Hour {
		t.Errorf("a host silent for three days was seen %s ago", off.Round(time.Second))
	}
	if a.Seen[3].After(time.Now()) {
		t.Error("seen in the future:", a.Seen[3])
	}
	a.absorb(mesh.Snapshot{State: mesh.NewState(), Status: map[int]mesh.Status{2: {Seq: now.Add(-71 * time.Hour).UnixNano()}}})
	if time.Since(a.Seen[2]) > mesh.Silence {
		t.Error("a host whose clock is behind has just sent something new")
	}
}

func TestLastPublicHostStays(t *testing.T) {
	a := testAgent(t)
	a.Local.ID = 2
	a.State.Hosts[2] = mesh.Host{ID: 2, Name: "home", PubKey: testKey}
	if a.removeHost(1) == nil || a.State.Hosts[1].Deleted {
		t.Fatal("removed the only public host")
	}
}

// Only the host that ran the command forgot the status of the removed one; the others learn about the removal from it.
func TestStatusOfHostRemovedElsewhere(t *testing.T) {
	const ip = "100.96.0.5"
	a := testAgent(t)
	krk := mesh.Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	a.State.Hosts[2] = krk
	a.Status[2] = mesh.Status{Seq: 5, Clients: map[string]mesh.ClientStat{ip: {Claim: 900, Handshake: 900}}}
	krk.Deleted, krk.Updated = true, 2
	news := mesh.NewState()
	news.Hosts[2] = krk
	a.absorb(mesh.Snapshot{State: news})
	if owner, _ := mesh.ClientOwner(ip, a.Status); owner != 0 {
		t.Fatalf("the client is still connected through removed host %d", owner)
	}
}

// Other hosts take only a newer status, so one from before the clock went back must not hide this host.
func TestStatusAfterClockWentBack(t *testing.T) {
	a := testAgent(t)
	future := time.Now().Add(time.Hour).UnixNano()
	a.publish()
	a.absorb(mesh.Snapshot{State: mesh.NewState(), Status: map[int]mesh.Status{1: {Seq: future}}})
	a.publish()
	if got := a.Status[1].Seq; got <= future {
		t.Fatalf("the others will ignore this host for %s", time.Duration(future-got).Round(time.Minute))
	}
}

// Hosts answer in any order after an agent restart, and one that was cut off for a while remembers less.
func TestNewestClaimsSurviveRestart(t *testing.T) {
	const ip = "100.96.0.5"
	newest := mesh.Status{Seq: 9, Clients: map[string]mesh.ClientStat{ip: {Claim: 901, Handshake: 901}}}
	old := mesh.Status{Seq: 5, Clients: map[string]mesh.ClientStat{ip: {Claim: 100, Handshake: 100}}}
	for name, answers := range map[string][]mesh.Status{"old last": {newest, old}, "old first": {old, newest}} {
		a := testAgent(t)
		for _, st := range answers {
			a.absorb(mesh.Snapshot{State: mesh.NewState(), Status: map[int]mesh.Status{1: st}})
		}
		if got := a.clients[ip].Claim; got != 901 {
			t.Errorf("%s: claim %d, so another host takes the client over", name, got)
		}
	}
}

// After an agent restart, a client that moved here from a host with a fast clock stays here.
func TestClaimSurvivesRestart(t *testing.T) {
	const ip = "100.96.0.5"
	a := testAgent(t)
	a.Seen = map[int]time.Time{}
	a.absorb(mesh.Snapshot{State: mesh.NewState(), Status: map[int]mesh.Status{
		1: {Seq: 5, Clients: map[string]mesh.ClientStat{ip: {Claim: 901, Handshake: 100}}},
		2: {Seq: 5, Clients: map[string]mesh.ClientStat{ip: {Claim: 900, Handshake: 900}}},
	}})
	observe(1, a.clients, map[string]mesh.ClientStat{ip: {Handshake: 100}}, a.Status)
	if a.clients[ip].Claim != 901 {
		t.Fatal(a.clients[ip])
	}
}
