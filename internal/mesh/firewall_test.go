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

func TestPortsMustBeCanonical(t *testing.T) {
	for _, p := range []string{"+443", "0443", "80-080", "80-80"} {
		if ValidRule(Rule{Proto: "tcp", Ports: p, From: "internet"}) == nil {
			t.Errorf("accepted port %q", p)
		}
	}
}
