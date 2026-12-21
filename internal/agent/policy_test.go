// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"hostweave/internal/mesh"
)

func mustPolicy(t *testing.T, a *Agent, q mesh.Change) mesh.ChangeResult {
	t.Helper()
	r, err := a.policy(q)
	if err != nil {
		t.Fatalf("%+v: %v", q, err)
	}
	return r
}

// applied udaje, że wszystkie hosty wdrożyły bieżącą wersję.
func applied(a *Agent) {
	a.seen = map[int]time.Time{}
	for id := range a.state.Hosts {
		a.status[id] = mesh.Status{Policy: a.state.Access.Updated}
		a.seen[id] = time.Now()
	}
}

// joined zwraca konfigurację po ponownym połączeniu rozłączonych części sieci.
func joined(a, b mesh.Access) mesh.Access {
	s := mesh.State{Access: a}
	s.Merge(mesh.State{Access: b})
	return s.Access
}

func TestPolicyTrial(t *testing.T) {
	a := testAgent(t)
	if r := mustPolicy(t, a, mesh.Change{Action: "group", Name: "www", List: []string{"100.80.0.5:443", "100.80.0.5:443/tcp"}}); r.Until == 0 {
		t.Fatal("zmiana bez próby")
	}
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono zmianę, której host nie wdrożył")
	}
	applied(a)
	mustPolicy(t, a, mesh.Change{Action: "confirm"})
	if a.state.Access.Prev != nil || !slices.Equal(a.state.Access.Cur.Groups["www"], []string{"100.80.0.5:443/tcp"}) {
		t.Fatalf("%+v", a.state.Access)
	}
	base := a.state.Access.Cur.Clone()

	// Dwie zmiany w jednej próbie cofają się razem.
	mustPolicy(t, a, mesh.Change{Action: "user", Name: "anna", List: []string{"www"}})
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 1})
	acc := a.state.Access
	late := time.Unix(0, acc.Until)
	if p, v := acc.At(late); !p.Equal(base) || v == acc.Updated {
		t.Fatalf("po terminie obowiązuje %+v", p)
	}
	if p, _ := acc.At(late.Add(-time.Second)); !p.IsLocked(1) {
		t.Fatal("zmiana nie działa w czasie próby")
	}
	settled, ok := acc.Settle(late)
	if !ok || !settled.Cur.Equal(base) || settled.Prev != nil {
		t.Fatalf("%+v", settled)
	}
	if got := joined(settled, acc); !reflect.DeepEqual(got, settled) {
		t.Fatal("po scaleniu wróciła cofnięta zmiana")
	}

	mustPolicy(t, a, mesh.Change{Action: "revert"})
	if !a.state.Access.Cur.Equal(base) {
		t.Fatal("ręczne cofnięcie")
	}
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono nieistniejącą zmianę")
	}
}

func TestConfirmNeedsReachableHosts(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 2})
	applied(a)
	a.state.Access.Since -= int64(time.Minute)
	a.seen[2] = time.Now().Add(-40 * time.Second)
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono, choć host zamilkł")
	}
	delete(a.seen, 2)
	delete(a.status, 2)
	a.started = time.Now()
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono tuż po restarcie, bez wiadomości od hosta")
	}
	a.seen[2] = time.Now().Add(-time.Hour)
	mustPolicy(t, a, mesh.Change{Action: "confirm"})
}

func TestPolicyRejects(t *testing.T) {
	a := testAgent(t)
	mustPolicy(t, a, mesh.Change{Action: "group", Name: "www", List: []string{"instances"}})
	mustPolicy(t, a, mesh.Change{Action: "user", Name: "anna", List: []string{"www"}})
	for _, q := range []mesh.Change{
		{Action: "group", Name: "admin", List: []string{"hosts"}},
		{Action: "group", Name: "x y", List: []string{"hosts"}},
		{Action: "group", Name: "pusta"},
		{Action: "group-remove", Name: "www"},
		{Action: "group-remove", Name: "admin"},
		{Action: "user", Name: "anna", List: []string{"nieznana"}},
		{Action: "user", Name: "anna", List: []string{"www"}},
		{Action: "lock", Host: 9},
		{Action: "close", Rule: mesh.Rule{ID: "7"}},
		{Action: "open", Rule: mesh.Rule{Host: 9, Proto: "tcp", Ports: "80", From: "internet"}},
	} {
		before := a.state.Access
		if _, err := a.policy(q); err == nil {
			t.Errorf("przyjęto %+v", q)
		} else if !reflect.DeepEqual(before, a.state.Access) {
			t.Errorf("odrzucona zmiana coś zmieniła: %+v", q)
		}
	}
	bad := mesh.NewState()
	bad.Access = mesh.Access{Cur: mesh.Policy{Users: map[string][]string{"anna": {"nieznana"}}}, Updated: 1 << 62}
	a.state.Merge(bad)
	if a.state.Access.Updated == 1<<62 {
		t.Fatal("przyjęto błędną politykę z sieci")
	}
}

func TestDropHost(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 2})
	mustPolicy(t, a, mesh.Change{Action: "open", Rule: mesh.Rule{Host: 2, Proto: "tcp", Ports: "80", From: "internet"}})
	applied(a)
	mustPolicy(t, a, mesh.Change{Action: "confirm"})
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 1})
	if err := a.removeHost(2); err != nil {
		t.Fatal(err)
	}
	acc := a.state.Access
	if acc.Cur.IsLocked(2) || acc.Prev.IsLocked(2) || len(acc.Cur.Rules)+len(acc.Prev.Rules) != 0 || !acc.Cur.IsLocked(1) {
		t.Fatalf("%+v %+v", acc.Cur, acc.Prev)
	}
}

// Druga zmiana w tej samej próbie nie może ukryć hosta odciętego przez pierwszą.
func TestSecondChangeKeepsCheck(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 2})
	a.state.Access.Since -= int64(100 * time.Second)
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 1})
	applied(a)
	a.seen[2] = time.Now().Add(-90 * time.Second)
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono mimo odciętego hosta")
	}
}

func TestConfirmBeatsRollback(t *testing.T) {
	a := testAgent(t)
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 1})
	a.state.Access.Updated = time.Now().Add(time.Hour).UnixNano() // zmiana z hosta ze śpieszącym się zegarem
	applied(a)
	cut, _ := a.state.Access.Settle(time.Unix(0, a.state.Access.Until))
	mustPolicy(t, a, mesh.Change{Action: "confirm"})
	if got := joined(cut, a.state.Access); !got.Cur.IsLocked(1) {
		t.Fatal("cofnięcie na odciętym hoście skasowało zatwierdzoną zmianę")
	}
}
