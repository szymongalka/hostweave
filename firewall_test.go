// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"
)

func TestValidRule(t *testing.T) {
	ok := []Rule{
		{Proto: "tcp", Ports: "443", From: "internet"},
		{Proto: "udp", Ports: "8000-8100", From: "external", Host: 3},
		{Proto: "TCP", Ports: "22-22", From: "203.0.113.7", Note: "biuro"},
		{Proto: "tcp", Ports: "22", From: "2001:db8::/32"},
		{Proto: "udp", Ports: "7946", From: "internet"},
	}
	for _, r := range ok {
		if err := validRule(normRule(r)); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := []Rule{
		{Proto: "icmp", Ports: "1", From: "internet"},
		{Proto: "tcp", Ports: "0", From: "internet"},
		{Proto: "tcp", Ports: "65536", From: "internet"},
		{Proto: "tcp", Ports: "90-80", From: "internet"},
		{Proto: "tcp", Ports: "80 accept; #", From: "internet"},
		{Proto: "tcp", Ports: "7946", From: "internet"},
		{Proto: "tcp", Ports: "100-200", From: "internet"},
		{Proto: "tcp", Ports: "80", From: "wszyscy"},
		{Proto: "tcp", Ports: "80", From: "internet", Note: "a\nb"},
		{Proto: "tcp", Ports: "80", From: "internet", Host: -1},
	}
	for _, r := range bad {
		if validRule(normRule(r)) == nil {
			t.Errorf("przyjęto %+v", r)
		}
	}
}

func TestPortsMustBeCanonical(t *testing.T) {
	for _, p := range []string{"+443", "0443", "80-080", "80-80"} {
		if validRule(Rule{Proto: "tcp", Ports: p, From: "internet"}) == nil {
			t.Errorf("przyjęto port %q", p)
		}
	}
}

func TestRules(t *testing.T) {
	a := testAgent(t)
	all, err := a.rule(ruleReq{"add", Rule{Proto: "tcp", Ports: "443", From: "internet"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.rule(ruleReq{"add", Rule{Host: 1, Proto: "tcp", Ports: "22", From: "203.0.113.7"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.rule(ruleReq{"add", Rule{Proto: "tcp", Ports: "443", From: "internet"}}); err == nil {
		t.Fatal("przyjęto powtórzoną regułę")
	}
	if _, err := a.rule(ruleReq{"add", Rule{Host: 9, Proto: "tcp", Ports: "80", From: "internet"}}); err == nil {
		t.Fatal("przyjęto regułę dla nieistniejącego hosta")
	}
	if n1, n2 := len(a.state.rulesFor(1)), len(a.state.rulesFor(2)); n1 != 2 || n2 != 1 {
		t.Fatal(n1, n2)
	}
	other := newState()
	other.merge(a.state)
	if _, err := a.rule(ruleReq{"remove", Rule{ID: all.ID}}); err != nil {
		t.Fatal(err)
	}
	other.merge(a.state)
	a.state.merge(other)
	if len(other.ruleList()) != 1 || len(a.state.ruleList()) != 1 {
		t.Fatal("usunięta reguła wróciła")
	}
}

func TestFirewallRules(t *testing.T) {
	rules := []Rule{{Proto: "tcp", Ports: "443", From: "internet"}, {Proto: "tcp", Ports: "80", From: "external"}, {Proto: "udp", Ports: "53", From: "2001:db8::/32"}}
	s := firewallRules(Local{Locked: true}, "eth0", false, rules)
	in := s[strings.Index(s, "chain input"):strings.Index(s, "chain forward")]
	drop := strings.LastIndex(in, `iifname "eth0" drop`)
	reserved := strings.Index(in, "tcp dport { 179")
	for _, want := range []string{
		`iifname "eth0" tcp dport 443 accept`,
		`iifname != "eth0" ip saddr 100.112.0.0/12 tcp dport 80 accept`,
		`ip6 saddr 2001:db8::/32 udp dport 53 accept`,
	} {
		if i := strings.Index(in, want); i < reserved || i > drop || i > strings.Index(in, "100.112.0.0/12 drop") {
			t.Errorf("reguła %q w złym miejscu:\n%s", want, in)
		}
	}
	pre := s[:strings.Index(s, "chain input")]
	if !strings.Contains(firewallRules(Local{}, "eth0", false, nil), `iifname "eth0" ip daddr { 100.64.0.0/10, 172.16.0.0/16 } drop`) || !strings.Contains(pre, "ip daddr") {
		t.Error("adresy wewnętrzne dostępne wprost z segmentu WAN")
	}
}
