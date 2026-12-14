// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func testAgent(t *testing.T) *Agent {
	t.Helper()
	stateDirForTest(t)
	a := &Agent{local: Local{ID: 1}, state: newState(), status: map[int]Status{}, errs: map[string]string{}, clients: map[string]ClientStat{}, acls: map[string]aclMark{}, kick: make(chan struct{}, 1)}
	a.state.Hosts[1] = Host{ID: 1, Name: "waw", PubKey: testKey, Endpoint: "203.0.113.5:51820", Updated: 1}
	return a
}

func stateDirForTest(t *testing.T) {
	old := stateDir
	stateDir = t.TempDir()
	t.Cleanup(func() { stateDir = old })
}

func TestClientLifecycle(t *testing.T) {
	a := testAgent(t)
	_, pub, _ := genKey()
	c, err := a.client(clientReq{Action: "add", Name: "laptop", User: "anna", PubKey: pub, Keepalive: 5})
	if err != nil || clientNet(c.IP) != internalNet {
		t.Fatal(c, err)
	}
	if _, err := a.client(clientReq{Action: "add", Name: "laptop", User: "anna", PubKey: testKey}); err == nil {
		t.Fatal("przyjęto drugiego klienta o tej samej nazwie")
	}
	if _, err := a.client(clientReq{Action: "add", Name: "laptop", User: "jan", PubKey: pub}); err == nil {
		t.Fatal("przyjęto powtórzony klucz")
	}
	if _, err := a.client(clientReq{Action: "add", Name: "x", User: "jan", PubKey: testKey, IP: c.IP}); err == nil {
		t.Fatal("przyjęto zajęty adres")
	}
	if _, err := a.client(clientReq{Action: "add", Name: "x", User: "jan", PubKey: testKey, IP: "100.96.0.9", External: true}); err == nil {
		t.Fatal("klient zewnętrzny dostał adres wewnętrzny")
	}
	_, pub2, _ := genKey()
	n, err := a.client(clientReq{Action: "rekey", IP: c.IP, PubKey: pub2})
	if err != nil || n.IP != c.IP || n.PubKey != pub2 {
		t.Fatal(n, err)
	}
	if _, err := a.client(clientReq{Action: "remove", IP: c.IP}); err != nil || len(a.state.clientList()) != 0 {
		t.Fatal(err)
	}
	if _, err := a.client(clientReq{Action: "enable", IP: c.IP}); err == nil {
		t.Fatal("włączono usuniętego klienta")
	}
	if _, err := a.client(clientReq{Action: "add", Name: "nowy", User: "jan", PubKey: pub2, IP: c.IP}); err == nil {
		t.Fatal("wydano ponownie adres usuniętego klienta")
	}
}

func TestMergeClientCommutative(t *testing.T) {
	for range 20000 {
		mk := func() Client {
			return Client{IP: "100.96.0.5", Name: string(rune('a' + rand.IntN(3))), Created: rand.Int64N(3), Updated: rand.Int64N(3), Deleted: rand.IntN(2) == 0}
		}
		a, b := mk(), mk()
		if x, y := mergeClient(a, b), mergeClient(b, a); !reflect.DeepEqual(x, y) {
			t.Fatalf("%+v %+v -> %+v / %+v", a, b, x, y)
		}
	}
}

// Klient przechodzi z hosta 1 na 2 i z powrotem, mimo że zegar hosta 1 spieszy się o godzinę.
func TestClientRoaming(t *testing.T) {
	const ip = "100.96.0.5"
	t0 := time.Now().Unix()
	stats := map[int]map[string]ClientStat{1: {ip: {}}, 2: {ip: {}}}
	status := map[int]Status{}
	see := func(host int, handshake int64) {
		observe(host, stats[host], map[string]ClientStat{ip: {Handshake: handshake}}, status)
		status[host] = Status{Clients: map[string]ClientStat{ip: stats[host][ip]}}
	}
	owner := func() int { id, _ := clientOwner(ip, status); return id }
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
	stats[1] = map[string]ClientStat{} // restart agenta nie zmienia właściciela
	see(1, t0+3620)
	if owner() != 1 {
		t.Fatal("restart agenta zgubił klienta")
	}
}

func TestClientRoutes(t *testing.T) {
	table := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\n" +
		"eth0\t00000000\t010200C0\t0003\t0\t0\t0\t00000000\n" +
		"wgc0\t05006064\t00000000\t0005\t0\t0\t0\tFFFFFFFF\n"
	if got := clientRoutes(table); !reflect.DeepEqual(got, []string{"100.96.0.5"}) {
		t.Fatal(got)
	}
}

func TestProfile(t *testing.T) {
	c := Client{IP: "100.96.0.5", Name: "bardzo-dlugi-laptop", User: "anna", Keepalive: 25}
	h := Host{ID: 7, Name: "frankfurt-nad-menem", PubKey: testKey, Endpoint: "203.0.113.5:51820"}
	if n := strings.TrimSuffix(filepath.Base(profilePath(c, h)), ".conf"); len(n) > 15 {
		t.Fatal(n)
	}
	plain := clientConfig(c, h, Settings{Search: []string{"app.example.com"}}, testKey)
	if strings.Contains(plain, "DNS") || !strings.Contains(plain, "Endpoint = 203.0.113.5:51821\n") {
		t.Fatal(plain)
	}
	if s := clientConfig(c, h, Settings{DNS: []string{"100.80.0.5"}, Search: []string{"app.example.com"}}, testKey); !strings.Contains(s, "\nDNS = 100.80.0.5, app.example.com\n") {
		t.Fatal(s)
	}
	dir := t.TempDir()
	files, err := writeProfiles(dir, c, []Host{h}, Settings{}, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(files[0]); st.Mode().Perm() != 0o600 {
		t.Fatal(st.Mode())
	}
	if _, err := writeProfiles(dir, c, []Host{h}, Settings{}, testKey); err == nil {
		t.Fatal("nadpisano istniejący profil")
	}
}

func TestSettingsReject(t *testing.T) {
	a := testAgent(t)
	for _, s := range []Settings{{DNS: []string{"dns.example.com"}}, {Search: []string{"a b"}}, {Search: []string{"x.example.com\nPostUp=id"}}} {
		if a.setDNS(s) == nil {
			t.Fatalf("przyjęto %+v", s)
		}
	}
	if err := a.setEndpoint("none"); err == nil {
		t.Fatal("ostatni host publiczny stracił adres")
	}
}

func TestRemovedClientStaysRemoved(t *testing.T) {
	gone := Client{IP: "100.96.0.5", Created: 1, Updated: 2, Deleted: true}
	rekeyed := Client{IP: "100.96.0.5", Created: 1, Updated: 3, PubKey: testKey}
	if !mergeClient(gone, rekeyed).Deleted || !mergeClient(rekeyed, gone).Deleted {
		t.Fatal("zmiana klucza przywróciła usuniętego klienta")
	}
}
