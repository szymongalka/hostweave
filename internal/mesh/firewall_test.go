// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"testing"
)

func TestValidRule(t *testing.T) {
	ok := []Rule{
		{Proto: "tcp", Ports: "443", From: "internet"},
		{Proto: "udp", Ports: "8000-8100", From: "10.0.0.0/8", Host: 3},
		{Proto: "TCP", Ports: "22-22", From: "203.0.113.7", Note: "office"},
		{Proto: "tcp", Ports: "22", From: "2001:db8::/32"},
		{Proto: "udp", Ports: "7946", From: "internet"},
	}
	for _, r := range ok {
		if err := ValidRule(NormRule(r)); err != nil {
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
		{Proto: "tcp", Ports: "80", From: "everyone"},
		{Proto: "tcp", Ports: "80", From: "0.0.0.0/0"},
		{Proto: "tcp", Ports: "80", From: "::/0"},
		{Proto: "tcp", Ports: "80", From: "100.96.0.5"},
		{Proto: "tcp", Ports: "80", From: "internet", Note: "a\nb"},
		{Proto: "tcp", Ports: "80", From: "internet", Host: -1},
	}
	for _, r := range bad {
		if ValidRule(NormRule(r)) == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestRuleSourceForms(t *testing.T) {
	for from, want := range map[string]string{
		"Internet":               "internet",
		" 203.0.113.7 ":          "203.0.113.7/32",
		"::ffff:203.0.113.7":     "203.0.113.7/32", // nftables sees such packets as IPv4, so an IPv6 rule would never match
		"::ffff:203.0.113.0/120": "203.0.113.0/24",
		"2001:DB8::1/32":         "2001:db8::/32",
	} {
		if r := NormRule(Rule{Proto: "tcp", Ports: "443", From: from}); r.From != want {
			t.Errorf("%q: %q, want %q", from, r.From, want)
		}
	}
	if ValidRule(NormRule(Rule{Proto: "tcp", Ports: "443", From: "::ffff:100.96.0.5"})) == nil {
		t.Error("accepted a VPN client written as IPv6")
	}
}

func TestPortsMustBeCanonical(t *testing.T) {
	for _, p := range []string{"+443", "0443", "80-080", "80-80"} {
		if ValidRule(Rule{Proto: "tcp", Ports: p, From: "internet"}) == nil {
			t.Errorf("accepted port %q", p)
		}
	}
}

// Two ports are not one: without the space, "80 81" would open 8081.
func TestSpacesInPorts(t *testing.T) {
	for ports, want := range map[string]string{" 443 ": "443", "8000 - 8100": "8000-8100", "80 81": "", "80 443": "", "4 43": ""} {
		r := NormRule(Rule{Proto: "tcp", Ports: ports, From: "internet"})
		if err := ValidRule(r); (err == nil) != (want != "") || err == nil && r.Ports != want {
			t.Errorf("%q: got %q, want %q; %v", ports, r.Ports, want, err)
		}
	}
}
