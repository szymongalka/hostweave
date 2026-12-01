// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"math/rand/v2"
	"reflect"
	"testing"
)

func TestMergeLeaseCommutative(t *testing.T) {
	for range 20000 {
		mk := func() Lease {
			return Lease{IP: "100.80.0.5", Key: string(rune('a' + rand.IntN(3))), Host: rand.IntN(3), Created: rand.Int64N(3), Updated: rand.Int64N(3), Deleted: rand.IntN(2) == 0}
		}
		a, b := mk(), mk()
		if a.Key == b.Key && a.Host == b.Host && a.Updated == b.Updated { // ten sam właściciel nie wyda dwóch wersji o jednym czasie
			continue
		}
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
