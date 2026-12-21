// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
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
		t.Fatal("przyjęto drugiego klienta o tej samej nazwie")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "laptop", User: "jan", PubKey: pub}); err == nil {
		t.Fatal("przyjęto powtórzony klucz")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "x", User: "jan", PubKey: testKey, IP: c.IP}); err == nil {
		t.Fatal("przyjęto zajęty adres")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "x", User: "jan", PubKey: testKey, IP: "100.96.0.9", External: true}); err == nil {
		t.Fatal("klient zewnętrzny dostał adres wewnętrzny")
	}
	_, pub2, _ := network.GenKey()
	n, err := a.client(api.ClientReq{Action: "rekey", IP: c.IP, PubKey: pub2})
	if err != nil || n.IP != c.IP || n.PubKey != pub2 {
		t.Fatal(n, err)
	}
	if _, err := a.client(api.ClientReq{Action: "remove", IP: c.IP}); err != nil || len(a.state.ClientList()) != 0 {
		t.Fatal(err)
	}
	if _, err := a.client(api.ClientReq{Action: "enable", IP: c.IP}); err == nil {
		t.Fatal("włączono usuniętego klienta")
	}
	if _, err := a.client(api.ClientReq{Action: "add", Name: "nowy", User: "jan", PubKey: pub2, IP: c.IP}); err == nil {
		t.Fatal("wydano ponownie adres usuniętego klienta")
	}
}

// Klient przechodzi z hosta 1 na 2 i z powrotem, mimo że zegar hosta 1 spieszy się o godzinę.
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
		t.Fatal("pierwsze połączenie")
	}
	see(2, t0+10)
	see(1, t0+3600)
	if owner() != 2 {
		t.Fatal("po przejściu na host 2 trasa została na hoście 1")
	}
	see(1, t0+3620)
	see(2, t0+10)
	if owner() != 1 {
		t.Fatal("po powrocie na host 1 trasa została na hoście 2")
	}
	stats[1] = map[string]mesh.ClientStat{} // restart agenta nie zmienia właściciela
	see(1, t0+3620)
	if owner() != 1 {
		t.Fatal("restart agenta zgubił klienta")
	}
}

func TestSettingsReject(t *testing.T) {
	a := testAgent(t)
	for _, s := range []mesh.Settings{{DNS: []string{"dns.example.com"}}, {Search: []string{"a b"}}, {Search: []string{"x.example.com\nPostUp=id"}}} {
		if a.setDNS(s) == nil {
			t.Fatalf("przyjęto %+v", s)
		}
	}
	if err := a.setEndpoint("none"); err == nil {
		t.Fatal("ostatni host publiczny stracił adres")
	}
}
