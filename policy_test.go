// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func mustPolicy(t *testing.T, a *Agent, q policyReq) policyResp {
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
		a.status[id] = Status{Policy: a.state.Access.Updated}
		a.seen[id] = time.Now()
	}
}

func TestTargets(t *testing.T) {
	for in, want := range map[string]string{
		"all": "all", "HOSTS:22": "hosts:22/tcp", "100.80.0.5:443/tcp": "100.80.0.5:443/tcp",
		"100.80.0.5/24": "100.80.0.0/24", "172.16.0.9/32": "172.16.0.9", "instances:8000-8100/udp": "instances:8000-8100/udp",
	} {
		if got, err := parseTarget(in); err != nil || got.String() != want {
			t.Errorf("%s -> %s, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "0.0.0.0/0", "192.168.1.1", "100.0.0.0/8", "172.16.0.0/12", "all:", "all:0", "all:80/icmp", "all:80 accept", "fd00::1", "::ffff:100.80.0.5", "100.80.0.5 } accept #"} {
		if got, err := parseTarget(in); err == nil {
			t.Errorf("przyjęto %q jako %s", in, got)
		}
	}
}

func TestPolicyTrial(t *testing.T) {
	a := testAgent(t)
	if r := mustPolicy(t, a, policyReq{Action: "group", Name: "www", List: []string{"100.80.0.5:443", "100.80.0.5:443/tcp"}}); r.Until == 0 {
		t.Fatal("zmiana bez próby")
	}
	if _, err := a.policy(policyReq{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono zmianę, której host nie wdrożył")
	}
	applied(a)
	mustPolicy(t, a, policyReq{Action: "confirm"})
	if a.state.Access.Prev != nil || !slices.Equal(a.state.Access.Cur.Groups["www"], []string{"100.80.0.5:443/tcp"}) {
		t.Fatalf("%+v", a.state.Access)
	}
	base := a.state.Access.Cur.clone()

	// Dwie zmiany w jednej próbie cofają się razem.
	mustPolicy(t, a, policyReq{Action: "user", Name: "anna", List: []string{"www"}})
	mustPolicy(t, a, policyReq{Action: "lock", Host: 1})
	acc := a.state.Access
	late := time.Unix(0, acc.Until)
	if p, v := acc.at(late); !p.equal(base) || v == acc.Updated {
		t.Fatalf("po terminie obowiązuje %+v", p)
	}
	if p, _ := acc.at(late.Add(-time.Second)); !p.locked(1) {
		t.Fatal("zmiana nie działa w czasie próby")
	}
	settled, ok := acc.settle(late)
	if !ok || !settled.Cur.equal(base) || settled.Prev != nil {
		t.Fatalf("%+v", settled)
	}
	if got := newer(settled, acc, settled.Updated, acc.Updated); !reflect.DeepEqual(got, settled) {
		t.Fatal("po scaleniu wróciła cofnięta zmiana")
	}

	mustPolicy(t, a, policyReq{Action: "revert"})
	if !a.state.Access.Cur.equal(base) {
		t.Fatal("ręczne cofnięcie")
	}
	if _, err := a.policy(policyReq{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono nieistniejącą zmianę")
	}
}

func TestConfirmNeedsReachableHosts(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	mustPolicy(t, a, policyReq{Action: "lock", Host: 2})
	applied(a)
	a.state.Access.Since -= int64(time.Minute)
	a.seen[2] = time.Now().Add(-40 * time.Second)
	if _, err := a.policy(policyReq{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono, choć host zamilkł")
	}
	delete(a.seen, 2)
	delete(a.status, 2)
	a.started = time.Now()
	if _, err := a.policy(policyReq{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono tuż po restarcie, bez wiadomości od hosta")
	}
	a.seen[2] = time.Now().Add(-time.Hour)
	mustPolicy(t, a, policyReq{Action: "confirm"})
}

func TestPolicyRejects(t *testing.T) {
	a := testAgent(t)
	mustPolicy(t, a, policyReq{Action: "group", Name: "www", List: []string{"instances"}})
	mustPolicy(t, a, policyReq{Action: "user", Name: "anna", List: []string{"www"}})
	for _, q := range []policyReq{
		{Action: "group", Name: "admin", List: []string{"hosts"}},
		{Action: "group", Name: "x y", List: []string{"hosts"}},
		{Action: "group", Name: "pusta"},
		{Action: "group-remove", Name: "www"},
		{Action: "group-remove", Name: "admin"},
		{Action: "user", Name: "anna", List: []string{"nieznana"}},
		{Action: "user", Name: "anna", List: []string{"www"}},
		{Action: "lock", Host: 9},
		{Action: "close", Rule: Rule{ID: "7"}},
		{Action: "open", Rule: Rule{Host: 9, Proto: "tcp", Ports: "80", From: "internet"}},
	} {
		before := a.state.Access
		if _, err := a.policy(q); err == nil {
			t.Errorf("przyjęto %+v", q)
		} else if !reflect.DeepEqual(before, a.state.Access) {
			t.Errorf("odrzucona zmiana coś zmieniła: %+v", q)
		}
	}
	bad := newState()
	bad.Access = Access{Cur: Policy{Users: map[string][]string{"anna": {"nieznana"}}}, Updated: 1 << 62}
	a.state.merge(bad)
	if a.state.Access.Updated == 1<<62 {
		t.Fatal("przyjęto błędną politykę z sieci")
	}
}

func TestDropHost(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	mustPolicy(t, a, policyReq{Action: "lock", Host: 2})
	mustPolicy(t, a, policyReq{Action: "open", Rule: Rule{Host: 2, Proto: "tcp", Ports: "80", From: "internet"}})
	applied(a)
	mustPolicy(t, a, policyReq{Action: "confirm"})
	mustPolicy(t, a, policyReq{Action: "lock", Host: 1})
	if err := a.removeHost(2); err != nil {
		t.Fatal(err)
	}
	acc := a.state.Access
	if acc.Cur.locked(2) || acc.Prev.locked(2) || len(acc.Cur.Rules)+len(acc.Prev.Rules) != 0 || !acc.Cur.locked(1) {
		t.Fatalf("%+v %+v", acc.Cur, acc.Prev)
	}
}

func TestNewerCommutative(t *testing.T) {
	for range 5000 {
		mk := func() Access { return Access{Cur: Policy{Locked: []int{rand.IntN(3)}}, Updated: rand.Int64N(3)} }
		a, b := mk(), mk()
		if !reflect.DeepEqual(newer(a, b, a.Updated, b.Updated), newer(b, a, b.Updated, a.Updated)) {
			t.Fatalf("%+v %+v", a, b)
		}
	}
}

func TestFirewallRules(t *testing.T) {
	st := newState()
	st.Settings.DNS = []string{"100.80.0.53"}
	for ip, c := range map[string]Client{
		"100.96.0.5":  {Name: "laptop", User: "anna"},
		"100.96.0.6":  {Name: "telefon", User: "anna"},
		"100.96.0.7":  {Name: "stary", User: "anna", Disabled: true},
		"100.112.0.5": {Name: "laptop", User: "jan"},
	} {
		c.IP = ip
		st.Clients[ip] = c
	}
	p := Policy{
		Locked: []int{1},
		Rules:  []Rule{{ID: "1", Proto: "tcp", Ports: "443", From: "internet"}, {ID: "2", Host: 2, Proto: "udp", Ports: "53", From: "2001:db8::/32"}},
		Groups: map[string][]string{"www": {"100.80.0.5:443/tcp"}},
		Users:  map[string][]string{"anna": {"www"}},
	}
	s := firewallRules(1, st, p, `"eth0"`, false)
	clients := s[strings.Index(s, "chain clients"):strings.Index(s, "chain antispoof")]
	if !strings.Contains(clients, "ip saddr { 100.96.0.5, 100.96.0.6 } ip daddr { 100.80.0.5 } tcp dport 443 accept") {
		t.Error(clients)
	}
	if strings.Contains(clients, "100.96.0.7") || strings.Contains(clients, "100.112.0.5") || !strings.HasSuffix(strings.TrimSpace(clients), "drop\n  }") {
		t.Error("dostęp bez uprawnień:\n", clients)
	}
	input := s[strings.Index(s, "chain input"):strings.Index(s, "chain forward")]
	order := []string{"tcp dport { 179", `iifname "wgc0" ip daddr != 100.64.0.0/13 drop`, `iifname "wgc0" jump clients`, `iifname "eth0" tcp dport 443 accept`, `iifname "eth0" drop`}
	last := -1
	for _, want := range order {
		i := strings.Index(input, want)
		if i <= last {
			t.Errorf("%q w złym miejscu:\n%s", want, input)
		}
		last = i
	}
	forward := s[strings.Index(s, "chain forward"):]
	if strings.Index(forward, `iifname "wgc0" jump clients`) > strings.Index(forward, "ct state established") {
		t.Error("stare połączenia omijają grupy")
	}
	if strings.Contains(s, "2001:db8") {
		t.Error("reguła cudzego hosta")
	}
	off := firewallRules(2, st, p, `"eth0"`, false)
	if strings.Contains(off, `iifname "eth0" drop`) || !strings.Contains(off, `iifname "eth0" ip6 saddr 2001:db8::/32 udp dport 53 accept`) {
		t.Error("host bez zapory:\n", off)
	}
	if !strings.Contains(off, `iifname "eth0" ip daddr { 100.64.0.0/10, 172.16.0.0/16 } drop`) {
		t.Error("adresy wewnętrzne dostępne wprost z segmentu WAN")
	}
}

// Druga zmiana w tej samej próbie nie może ukryć hosta odciętego przez pierwszą.
func TestSecondChangeKeepsCheck(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = Host{ID: 2, Name: "krk", PubKey: testKey, Updated: 1}
	mustPolicy(t, a, policyReq{Action: "lock", Host: 2})
	a.state.Access.Since -= int64(100 * time.Second)
	mustPolicy(t, a, policyReq{Action: "lock", Host: 1})
	applied(a)
	a.seen[2] = time.Now().Add(-90 * time.Second)
	if _, err := a.policy(policyReq{Action: "confirm"}); err == nil {
		t.Fatal("zatwierdzono mimo odciętego hosta")
	}
}

func TestConfirmBeatsRollback(t *testing.T) {
	a := testAgent(t)
	mustPolicy(t, a, policyReq{Action: "lock", Host: 1})
	a.state.Access.Updated = time.Now().Add(time.Hour).UnixNano() // zmiana z hosta ze śpieszącym się zegarem
	applied(a)
	cut, _ := a.state.Access.settle(time.Unix(0, a.state.Access.Until))
	mustPolicy(t, a, policyReq{Action: "confirm"})
	if got := newer(cut, a.state.Access, cut.Updated, a.state.Access.Updated); !got.Cur.locked(1) {
		t.Fatal("cofnięcie na odciętym hoście skasowało zatwierdzoną zmianę")
	}
}

func TestLockedForward(t *testing.T) {
	s := firewallRules(1, newState(), Policy{Locked: []int{1}}, nicSet([]string{"eth0", "eth1"}), false)
	for _, want := range []string{
		`iifname { "eth0", "eth1" } oifname != { "eth0", "eth1" } drop`,
		`iifname { "eth0", "eth1" } drop`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("brak %q w:\n%s", want, s)
		}
	}
}
