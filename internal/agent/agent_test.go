// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"testing"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/system"
)

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func testAgent(t *testing.T) *Agent {
	t.Helper()
	stateDirForTest(t)
	a := &Agent{Local: network.Local{ID: 1}, state: mesh.NewState(), status: map[int]mesh.Status{}, errs: map[string]string{}, clients: map[string]mesh.ClientStat{}, acls: map[string]aclMark{}, kick: make(chan struct{}, 1)}
	a.state.Hosts[1] = mesh.Host{ID: 1, Name: "waw", PubKey: testKey, Endpoint: "203.0.113.5:51820", Updated: 1}
	return a
}

func stateDirForTest(t *testing.T) {
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
}

func TestNews(t *testing.T) {
	a := testAgent(t)
	a.status[1] = mesh.Status{Seq: 1}
	if !a.news() || a.news() {
		t.Fatal("bez zmian wysyłamy raz")
	}
	a.status[1] = mesh.Status{Seq: 2, Clients: map[string]mesh.ClientStat{"100.96.0.5": {Rx: 5}}}
	if a.news() {
		t.Fatal("licznik klienta nie jest zmianą")
	}
	a.status[1] = mesh.Status{Seq: 3, Policy: 7}
	if !a.news() {
		t.Fatal("wdrożenie polityki trzeba zgłosić od razu")
	}
	a.toldAt = a.toldAt.Add(-mesh.Heartbeat)
	if !a.news() {
		t.Fatal("brak znaku życia")
	}
}

func TestJoinRetry(t *testing.T) {
	a := testAgent(t)
	_, temp, _ := network.GenKey()
	_, pub, _ := network.GenKey()
	a.state.Hosts[2] = mesh.Host{ID: 2, PubKey: temp, Pending: true, Inviter: 1, Expires: time.Now().Add(time.Hour).Unix()}
	for range 2 {
		if _, err := a.join(2, api.JoinReq{Name: "krk", PubKey: pub}); err != nil {
			t.Fatal("ponowienie po zgubionej odpowiedzi:", err)
		}
	}
	if _, err := a.join(2, api.JoinReq{Name: "krk", PubKey: temp}); err == nil {
		t.Fatal("zaproszenie użyte drugi raz")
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

func TestLastPublicHostStays(t *testing.T) {
	a := testAgent(t)
	a.Local.ID = 2
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "dom", PubKey: testKey}
	if a.removeHost(1) == nil || a.state.Hosts[1].Deleted {
		t.Fatal("usunięto jedyny host publiczny")
	}
}

// Po restarcie agenta klient, który przeszedł na nas ze śpieszącego się hosta, zostaje u nas.
func TestClaimSurvivesRestart(t *testing.T) {
	const ip = "100.96.0.5"
	a := testAgent(t)
	a.seen = map[int]time.Time{}
	a.absorb(mesh.Snapshot{State: mesh.NewState(), Status: map[int]mesh.Status{
		1: {Seq: 5, Clients: map[string]mesh.ClientStat{ip: {Claim: 901, Handshake: 100}}},
		2: {Seq: 5, Clients: map[string]mesh.ClientStat{ip: {Claim: 900, Handshake: 900}}},
	}})
	observe(1, a.clients, map[string]mesh.ClientStat{ip: {Handshake: 100}}, a.status)
	if a.clients[ip].Claim != 901 {
		t.Fatal(a.clients[ip])
	}
}
