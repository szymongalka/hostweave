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

// applied pretends that all hosts have applied the current version.
func applied(a *Agent) {
	a.seen = map[int]time.Time{}
	for id := range a.state.Hosts {
		a.status[id] = mesh.Status{Policy: a.state.Access.Updated}
		a.seen[id] = time.Now()
	}
}

// joined returns the policy after separated parts of the network reconnect.
func joined(a, b mesh.Access) mesh.Access {
	s := mesh.State{Access: a}
	s.Merge(mesh.State{Access: b})
	return s.Access
}

func TestPolicyTrial(t *testing.T) {
	a := testAgent(t)
	if r := mustPolicy(t, a, mesh.Change{Action: "group", Name: "www", List: []string{"100.80.0.5:443", "100.80.0.5:443/tcp"}}); r.Until == 0 {
		t.Fatal("change without a trial")
	}
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("confirmed a change that a host has not applied")
	}
	applied(a)
	mustPolicy(t, a, mesh.Change{Action: "confirm"})
	if a.state.Access.Prev != nil || !slices.Equal(a.state.Access.Cur.Groups["www"], []string{"100.80.0.5:443/tcp"}) {
		t.Fatalf("%+v", a.state.Access)
	}
	base := a.state.Access.Cur.Clone()

	// Two changes in one trial revert together.
	mustPolicy(t, a, mesh.Change{Action: "user", Name: "anna", List: []string{"www"}})
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 1})
	acc := a.state.Access
	late := time.Unix(0, acc.Until)
	if p, v := acc.At(late); !p.Equal(base) || v == acc.Updated {
		t.Fatalf("after the deadline the policy is %+v", p)
	}
	if p, _ := acc.At(late.Add(-time.Second)); !p.IsLocked(1) {
		t.Fatal("the change does not work during the trial")
	}
	settled, ok := acc.Settle(late)
	if !ok || !settled.Cur.Equal(base) || settled.Prev != nil {
		t.Fatalf("%+v", settled)
	}
	if got := joined(settled, acc); !reflect.DeepEqual(got, settled) {
		t.Fatal("a reverted change came back after a merge")
	}

	mustPolicy(t, a, mesh.Change{Action: "revert"})
	if !a.state.Access.Cur.Equal(base) {
		t.Fatal("manual revert")
	}
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("confirmed a change that does not exist")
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
		t.Fatal("confirmed although a host went silent")
	}
	delete(a.seen, 2)
	delete(a.status, 2)
	a.started = time.Now()
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("confirmed right after a restart without a message from the host")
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
		{Action: "group", Name: "empty"},
		{Action: "group-remove", Name: "www"},
		{Action: "group-remove", Name: "admin"},
		{Action: "user", Name: "anna", List: []string{"missing"}},
		{Action: "user", Name: "anna", List: []string{"www"}},
		{Action: "lock", Host: 9},
		{Action: "close", Rule: mesh.Rule{ID: "7"}},
		{Action: "open", Rule: mesh.Rule{Host: 9, Proto: "tcp", Ports: "80", From: "internet"}},
	} {
		before := a.state.Access
		if _, err := a.policy(q); err == nil {
			t.Errorf("accepted %+v", q)
		} else if !reflect.DeepEqual(before, a.state.Access) {
			t.Errorf("a rejected change changed something: %+v", q)
		}
	}
	bad := mesh.NewState()
	bad.Access = mesh.Access{Cur: mesh.Policy{Users: map[string][]string{"anna": {"missing"}}}, Updated: 1 << 62}
	a.state.Merge(bad)
	if a.state.Access.Updated == 1<<62 {
		t.Fatal("accepted an invalid policy from the network")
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

// A second change in the same trial must not hide a host cut off by the first one.
func TestSecondChangeKeepsCheck(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 2})
	a.state.Access.Since -= int64(100 * time.Second)
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 1})
	applied(a)
	a.seen[2] = time.Now().Add(-90 * time.Second)
	if _, err := a.policy(mesh.Change{Action: "confirm"}); err == nil {
		t.Fatal("confirmed despite a cut-off host")
	}
}

func TestConfirmBeatsRollback(t *testing.T) {
	a := testAgent(t)
	mustPolicy(t, a, mesh.Change{Action: "lock", Host: 1})
	a.state.Access.Updated = time.Now().Add(time.Hour).UnixNano() // a change from a host with a fast clock
	applied(a)
	cut, _ := a.state.Access.Settle(time.Unix(0, a.state.Access.Until))
	mustPolicy(t, a, mesh.Change{Action: "confirm"})
	if got := joined(cut, a.state.Access); !got.Cur.IsLocked(1) {
		t.Fatal("a revert on a cut-off host erased a confirmed change")
	}
}
