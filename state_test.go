// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestMergeLeaseCommutative(t *testing.T) {
	for range 20000 {
		mk := func() Lease {
			return Lease{IP: "100.80.0.5", Key: string(rune('a' + rand.IntN(3))), Host: rand.IntN(3), Created: rand.Int64N(3), Updated: rand.Int64N(3), Deleted: rand.IntN(2) == 0}
		}
		a, b := mk(), mk()
		if x, y := mergeLease(a, b), mergeLease(b, a); !reflect.DeepEqual(x, y) {
			t.Fatalf("%+v %+v -> %+v / %+v", a, b, x, y)
		}
	}
}

func TestOlderReservationWins(t *testing.T) {
	old := Lease{IP: "100.80.0.5", Key: "a", Created: 1, Updated: 1}
	young := Lease{IP: "100.80.0.5", Key: "b", Created: 2, Updated: 99}
	if mergeLease(young, old).Key != "a" {
		t.Fatal("nowsza instancja odebrała adres starszej")
	}
}

func TestAlloc(t *testing.T) {
	s := newState()
	for i := range 5000 {
		key := string(rune(i + 1000))
		ip, err := s.alloc(netMain, key)
		if err != nil || poolOf(ip) != netMain {
			t.Fatal(ip, err)
		}
		if l, ok := s.Leases[ip]; ok {
			t.Fatal("powtórzony adres", l)
		}
		s.Leases[ip] = Lease{IP: ip, Key: key}
	}
	if ip, _ := s.alloc(netPub, "x"); poolOf(ip) != netPub {
		t.Fatal(ip)
	}
	for _, ip := range []string{"100.72.0.1", "100.96.0.1", "100.64.0.1", "172.16.0.1", "8.8.8.8", "x"} {
		if poolOf(ip) != "" {
			t.Fatal(ip, "nie powinien być w puli")
		}
	}
}

func TestDecodePacked(t *testing.T) {
	try := func(body []byte) (string, bool) {
		r := httptest.NewRequest("POST", "/sync", bytes.NewReader(body))
		r.Header.Set("Content-Encoding", "gzip")
		return decode[string](httptest.NewRecorder(), r)
	}
	if s, ok := try(pack([]byte(`"abc"`))); !ok || s != "abc" {
		t.Fatal(s, ok)
	}
	if _, ok := try([]byte(`"abc"`)); ok {
		t.Fatal("przyjęto dane, które nie są skompresowane")
	}
}

func TestToken(t *testing.T) {
	priv, pub, _ := genKey()
	in := Token{2, priv, 1, pub, "203.0.113.5:51820"}
	if out, err := decodeToken(encodeToken(in)); err != nil || out != in {
		t.Fatal(out, err)
	}
	if _, err := decodeToken("hostweave1.zepsuty"); err == nil {
		t.Fatal("przyjęto zepsuty token")
	}
}

func TestNews(t *testing.T) {
	a := testAgent(t)
	a.status[1] = Status{Seq: 1}
	if !a.news() || a.news() {
		t.Fatal("bez zmian wysyłamy raz")
	}
	a.status[1] = Status{Seq: 2, Clients: map[string]ClientStat{"100.96.0.5": {Rx: 5}}}
	if a.news() {
		t.Fatal("licznik klienta nie jest zmianą")
	}
	a.status[1] = Status{Seq: 3, Policy: 7}
	if !a.news() {
		t.Fatal("wdrożenie polityki trzeba zgłosić od razu")
	}
	a.toldAt = a.toldAt.Add(-heartbeat)
	if !a.news() {
		t.Fatal("brak znaku życia")
	}
}

func TestRemovedHostStaysRemoved(t *testing.T) {
	live := Host{ID: 2, PubKey: testKey, Endpoint: "203.0.113.9:51820", Updated: 90}
	gone := Host{ID: 2, PubKey: testKey, Deleted: true, Updated: 50}
	if !mergeHost(live, gone).Deleted || !mergeHost(gone, live).Deleted {
		t.Fatal("usunięty host wrócił")
	}
}

// Nowa instancja przejmuje adres usuniętej; host, który przespał usunięcie, nie może tego odwrócić.
func TestLeaseReuseAnyOrder(t *testing.T) {
	old := Lease{IP: "100.80.0.5", Key: "a", Created: 10, Updated: 10}
	gone := old
	gone.Deleted, gone.Updated = true, 50
	next := Lease{IP: "100.80.0.5", Key: "b", Created: 60, Updated: 60, Over: 50}
	for _, o := range [][3]Lease{{old, gone, next}, {gone, next, old}, {next, old, gone}} {
		if got := mergeLease(mergeLease(o[0], o[1]), o[2]); got != next {
			t.Fatalf("%+v", got)
		}
		if got := mergeLease(o[0], mergeLease(o[1], o[2])); got != next {
			t.Fatalf("%+v", got)
		}
	}
}

func TestJoinRetry(t *testing.T) {
	a := testAgent(t)
	_, temp, _ := genKey()
	_, pub, _ := genKey()
	a.state.Hosts[2] = Host{ID: 2, PubKey: temp, Pending: true, Inviter: 1, Expires: time.Now().Add(time.Hour).Unix()}
	for range 2 {
		if _, err := a.join(2, joinReq{Name: "krk", PubKey: pub}); err != nil {
			t.Fatal("ponowienie po zgubionej odpowiedzi:", err)
		}
	}
	if _, err := a.join(2, joinReq{Name: "krk", PubKey: temp}); err == nil {
		t.Fatal("zaproszenie użyte drugi raz")
	}
}

func TestInvitesFromTwoHosts(t *testing.T) {
	s := newState()
	for id := 1; id <= 3; id++ {
		s.Hosts[id] = Host{ID: id, Endpoint: "203.0.113.5:51820"}
	}
	a, _ := s.freeID(1)
	b, _ := s.freeID(2)
	if a != 4 || b != 5 {
		t.Fatal(a, b)
	}
}

func TestLastPublicHostStays(t *testing.T) {
	a := testAgent(t)
	a.local.ID = 2
	a.state.Hosts[2] = Host{ID: 2, Name: "dom", PubKey: testKey}
	if a.removeHost(1) == nil || a.state.Hosts[1].Deleted {
		t.Fatal("usunięto jedyny host publiczny")
	}
}

// Po restarcie agenta klient, który przeszedł na nas ze śpieszącego się hosta, zostaje u nas.
func TestClaimSurvivesRestart(t *testing.T) {
	const ip = "100.96.0.5"
	a := testAgent(t)
	a.seen = map[int]time.Time{}
	a.absorb(Snapshot{newState(), map[int]Status{
		1: {Seq: 5, Clients: map[string]ClientStat{ip: {Claim: 901, Handshake: 100}}},
		2: {Seq: 5, Clients: map[string]ClientStat{ip: {Claim: 900, Handshake: 900}}},
	}})
	observe(1, a.clients, map[string]ClientStat{ip: {Handshake: 100}}, a.status)
	if a.clients[ip].Claim != 901 {
		t.Fatal(a.clients[ip])
	}
}

func TestLinkReplacesFile(t *testing.T) {
	path := t.TempDir() + "/bird.conf"
	if err := os.WriteFile(path, []byte("stara"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/a", "/b", "/b"} {
		if err := link(target, path); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.Readlink(path); got != target {
			t.Fatal(got)
		}
	}
}
