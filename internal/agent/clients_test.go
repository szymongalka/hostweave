// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"slices"
	"testing"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
)

func TestClientLifecycle(t *testing.T) {
	a := testAgent(t)
	_, pub, _ := network.GenKey()
	c, err := a.client(api.ClientReq{Action: "add", Name: "laptop", User: "anna", PubKey: pub, Keepalive: 5})
	if err != nil || mesh.ClientNet(c.IP) != mesh.InternalNet {
		t.Fatal(c, err)
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "laptop", User: "anna", PubKey: testKey}); err == nil {
		t.Fatal("accepted a second client with the same name")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "laptop", User: "jan", PubKey: pub}); err == nil {
		t.Fatal("accepted a duplicate key")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "x", User: "jan", PubKey: testKey, IP: c.IP}); err == nil {
		t.Fatal("accepted a taken address")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "x", User: "jan", PubKey: testKey, IP: "100.96.0.9", External: true}); err == nil {
		t.Fatal("an external client got an internal address")
	}
	_, pub2, _ := network.GenKey()
	n, err := a.client(api.ClientReq{Action: "rekey", IP: c.IP, PubKey: pub2})
	if err != nil || n.IP != c.IP || n.PubKey != pub2 {
		t.Fatal(n, err)
	}
	if _, err := a.client(api.ClientReq{Action: "remove", IP: c.IP}); err != nil || len(a.State.ClientList()) != 0 {
		t.Fatal(err)
	}
	if _, err := a.client(api.ClientReq{Action: "enable", IP: c.IP}); err == nil {
		t.Fatal("enabled a removed client")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "new", User: "jan", PubKey: pub2, IP: c.IP}); err == nil {
		t.Fatal("reused the address of a removed client")
	}
}

// A client moves from host 1 to 2 and back although the clock of host 1 is an hour fast.
func TestClientRoaming(t *testing.T) {
	const ip = "100.96.0.5"
	t0 := time.Now().Unix()
	stats := map[int]map[string]mesh.ClientStat{1: {ip: {}}, 2: {ip: {}}}
	status := map[int]mesh.Status{}
	see := func(host int, handshake int64) {
		observe(host, stats[host], map[string]mesh.ClientStat{ip: {Handshake: handshake}}, status)
		status[host] = mesh.Status{Clients: map[string]mesh.ClientStat{ip: stats[host][ip]}}
	}
	owner := func() int { id, _ := mesh.ClientOwner(ip, status); return id }
	see(1, t0+3600)
	if owner() != 1 {
		t.Fatal("first connection")
	}
	see(2, t0+10)
	see(1, t0+3600)
	if owner() != 2 {
		t.Fatal("after moving to host 2 the route stayed on host 1")
	}
	see(1, t0+3620)
	see(2, t0+10)
	if owner() != 1 {
		t.Fatal("after returning to host 1 the route stayed on host 2")
	}
	stats[1] = map[string]mesh.ClientStat{} // an agent restart does not change the owner
	see(1, t0+3620)
	if owner() != 1 {
		t.Fatal("an agent restart lost the client")
	}
}

func TestSettingsForms(t *testing.T) {
	a := testAgent(t)
	if err := a.setDNS(mesh.Settings{DNS: []string{"192.0.2.53", "192.0.2.53"}, Search: []string{"App.Example.com.", "app.example.com", "example.org"}}); err != nil {
		t.Fatal(err)
	}
	if s := a.State.Settings; !slices.Equal(s.DNS, []string{"192.0.2.53"}) || !slices.Equal(s.Search, []string{"app.example.com", "example.org"}) {
		t.Fatal(s)
	}
}

func TestSettingsReject(t *testing.T) {
	a := testAgent(t)
	for _, s := range []mesh.Settings{{DNS: []string{"dns.example.com"}}, {Search: []string{"a b"}}, {Search: []string{"x.example.com\nPostUp=id"}}} {
		if a.setDNS(s) == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
	if err := a.setEndpoint("none"); err == nil {
		t.Fatal("the last public host lost its address")
	}
}

// A host on an older version expects an address in every endpoint.
func TestNameNeedsUpgradedHosts(t *testing.T) {
	a := testAgent(t)
	a.State.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey}
	if a.setEndpoint("waw.example.com") == nil {
		t.Fatal("krk would not understand the name")
	}
	if err := a.setEndpoint("203.0.113.6"); err != nil {
		t.Fatal(err)
	}
	a.publish()
	if !a.Status[1].Names {
		t.Fatal("the others do not learn that this host understands names")
	}
	a.Status[2] = mesh.Status{Names: true} // without an IPv4 default route there is no Local
	if err := a.setEndpoint("waw.example.com"); err != nil || a.State.Hosts[1].Endpoint != "waw.example.com:51820" {
		t.Fatal(err, a.State.Hosts[1])
	}
}

// The first report of the host waits for the list of instances, which may take many seconds after a restart.
func TestClientKeepsRouteWhenAgentStarts(t *testing.T) {
	const ip = "100.96.0.5"
	now := time.Now().Unix()
	for name, status := range map[string]map[int]mesh.Status{
		"nothing published yet":            {},
		"published before reading clients": {1: {}},
		"was on another host before":       {2: {Clients: map[string]mesh.ClientStat{ip: {Claim: now - 500}}}},
	} {
		clients := map[string]mesh.ClientStat{}
		observe(1, clients, map[string]mesh.ClientStat{ip: {Handshake: now}}, status)
		if !ownRoutes(1, clients, status)[ip] {
			t.Error(name, "- the route is removed")
		}
	}
	moved := map[int]mesh.Status{2: {Clients: map[string]mesh.ClientStat{ip: {Claim: now + 5}}}}
	if ownRoutes(1, map[string]mesh.ClientStat{ip: {Handshake: now, Claim: now}}, moved)[ip] {
		t.Error("the client has moved to host 2")
	}
}
