// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"math/rand/v2"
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
		t.Fatal("a newer instance took the address of an older one")
	}
}

func TestAlloc(t *testing.T) {
	s := NewState()
	for i := range 5000 {
		key := string(rune(i + 1000))
		ip, err := s.Alloc(NetMain, key)
		if err != nil || PoolOf(ip) != NetMain {
			t.Fatal(ip, err)
		}
		if l, ok := s.Leases[ip]; ok {
			t.Fatal("duplicate address", l)
		}
		s.Leases[ip] = Lease{IP: ip, Key: key}
	}
	if ip, _ := s.Alloc(NetPub, "x"); PoolOf(ip) != NetPub {
		t.Fatal(ip)
	}
	for _, ip := range []string{"100.72.0.1", "100.96.0.1", "100.64.0.1", "172.16.0.1", "8.8.8.8", "x"} {
		if PoolOf(ip) != "" {
			t.Fatal(ip, "should not be in the pool")
		}
	}
}

func TestToken(t *testing.T) {
	priv, pub := testKey, testKey
	in := Token{2, priv, 1, pub, "203.0.113.5:51820"}
	if out, err := DecodeToken(EncodeToken(in)); err != nil || out != in {
		t.Fatal(out, err)
	}
	if _, err := DecodeToken("hostweave1.broken"); err == nil {
		t.Fatal("accepted a broken token")
	}
}

func TestLastSeen(t *testing.T) {
	v := View{Age: map[int]int{1: 3, 2: 900, 3: 10 * 86400}}
	for id, want := range map[int]string{1: "3 s ago", 2: "15 min ago", 3: "10 days ago", 4: "never"} {
		if s := v.LastSeen(id); s != want {
			t.Errorf("host %d: %q, want %q", id, s, want)
		}
	}
}

// What a silent host reported last says nothing about its instances now.
func TestInstanceStateOnSilentHost(t *testing.T) {
	v := View{Age: map[int]int{1: 3, 2: 900}}
	for host, want := range map[int]string{1: "Running", 2: "unknown"} {
		if s := v.InstanceState(Row{Host: host, In: Instance{Status: "Running"}}); s != want {
			t.Errorf("host %d: %q, want %q", host, s, want)
		}
	}
}

func TestRemovedHostStaysRemoved(t *testing.T) {
	live := Host{ID: 2, PubKey: testKey, Endpoint: "203.0.113.9:51820", Updated: 90}
	gone := Host{ID: 2, PubKey: testKey, Deleted: true, Updated: 50}
	if !mergeHost(live, gone).Deleted || !mergeHost(gone, live).Deleted {
		t.Fatal("a removed host came back")
	}
}

// Removed leases are forgotten after a month. A host that was off for longer still has them, and nobody else can
// release the ones of a removed host.
func TestLeaseOfRemovedHostIsReleased(t *testing.T) {
	const ip = "100.80.0.5"
	s, returning := NewState(), NewState()
	s.Hosts[2] = Host{ID: 2, PubKey: testKey, Deleted: true, Updated: 50}
	s.Hosts[3] = Host{ID: 3, Updated: 1}
	returning.Leases[ip] = Lease{IP: ip, Key: "a", Host: 2, Created: 10, Updated: 10}
	returning.Leases["100.80.0.6"] = Lease{IP: "100.80.0.6", Key: "b", Host: 3, Created: 10, Updated: 10}
	s.Merge(returning)
	s.Prune(time.Now())
	if !s.FreeFor(ip, "new") {
		t.Error("the address stays taken by an instance of a removed host")
	}
	if s.FreeFor("100.80.0.6", "new") {
		t.Error("released the address of a host that is only silent")
	}
	s.Merge(returning)
	if !s.FreeFor(ip, "new") {
		t.Error("the old copy took the address again")
	}
}

// A new instance takes over the address of a deleted one; a host that missed the deletion cannot undo this.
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

// A name made of digits is allowed, and "hostweave remove 2" must not remove another host.
func TestHostByName(t *testing.T) {
	v := View{State: NewState()}
	for id, name := range map[int]string{1: "waw", 2: "krk", 3: "2"} {
		v.State.Hosts[id] = Host{ID: id, Name: name}
	}
	for name, want := range map[string]int{"2": 3, "KRK": 2, "1": 1, "3": 3, "4": 0} {
		if id, err := v.HostByName(name); id != want || (err == nil) != (want > 0) {
			t.Errorf("%s: got %d %v, want %d", name, id, err, want)
		}
	}
}
