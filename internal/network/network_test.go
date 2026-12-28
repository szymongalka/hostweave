// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"reflect"
	"strings"
	"testing"

	"hostweave/internal/mesh"
)

// Other tunnels may have names that begin the same way.
func TestOwnTunnel(t *testing.T) {
	for name, want := range map[string]bool{"gre-h1": true, "gre-h250": true, "gre-home": false, "gre-hq": false, "gre-h": false, "gre-h1-old": false, "gre-office": false, "wg0": false} {
		if IsTunnel(name) != want {
			t.Error(name)
		}
	}
}

func TestClientRoutes(t *testing.T) {
	table := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\n" +
		"eth0\t00000000\t010200C0\t0003\t0\t0\t0\t00000000\n" +
		"wgc0\t05006064\t00000000\t0005\t0\t0\t0\tFFFFFFFF\n"
	if got := ClientRoutes(table); !reflect.DeepEqual(got, []string{"100.96.0.5"}) {
		t.Fatal(got)
	}
}

func TestFirewallRules(t *testing.T) {
	st := mesh.NewState()
	st.Settings.DNS = []string{"100.80.0.53"}
	for ip, c := range map[string]mesh.Client{
		"100.96.0.5":  {Name: "laptop", User: "anna"},
		"100.96.0.6":  {Name: "phone", User: "anna"},
		"100.96.0.7":  {Name: "old", User: "anna", Disabled: true},
		"100.112.0.5": {Name: "laptop", User: "jan"},
	} {
		c.IP = ip
		st.Clients[ip] = c
	}
	p := mesh.Policy{
		Locked: []int{1},
		Rules:  []mesh.Rule{{ID: "1", Proto: "tcp", Ports: "443", From: "internet"}, {ID: "2", Host: 2, Proto: "udp", Ports: "53", From: "2001:db8::/32"}},
		Groups: map[string][]string{"www": {"100.80.0.5:443/tcp"}},
		Users:  map[string][]string{"anna": {"www"}},
	}
	s := firewallRules(1, st, p, `"eth0"`, false)
	clients := s[strings.Index(s, "chain clients"):strings.Index(s, "chain antispoof")]
	if !strings.Contains(clients, "ip saddr { 100.96.0.5, 100.96.0.6 } ip daddr { 100.80.0.5 } tcp dport 443 accept") {
		t.Error(clients)
	}
	if strings.Contains(clients, "100.96.0.7") || strings.Contains(clients, "100.112.0.5") || !strings.HasSuffix(strings.TrimSpace(clients), "drop\n  }") {
		t.Error("access without permission:\n", clients)
	}
	input := s[strings.Index(s, "chain input"):strings.Index(s, "chain forward")]
	order := []string{"tcp dport { 179", `iifname "wgc0" ip daddr != 100.64.0.0/13 drop`, `iifname "wgc0" jump clients`, `iifname "eth0" tcp dport 443 accept`, `iifname "eth0" drop`}
	last := -1
	for _, want := range order {
		i := strings.Index(input, want)
		if i <= last {
			t.Errorf("%q in the wrong place:\n%s", want, input)
		}
		last = i
	}
	forward := s[strings.Index(s, "chain forward"):]
	if strings.Index(forward, `iifname "wgc0" jump clients`) > strings.Index(forward, "ct state established") {
		t.Error("old connections bypass groups")
	}
	if strings.Contains(s, "2001:db8") {
		t.Error("a rule of another host")
	}
	off := firewallRules(2, st, p, `"eth0"`, false)
	if strings.Contains(off, `iifname "eth0" drop`) || !strings.Contains(off, `iifname "eth0" ip6 saddr 2001:db8::/32 udp dport 53 accept`) {
		t.Error("host without a firewall:\n", off)
	}
	if !strings.Contains(off, `iifname "eth0" ip daddr { 100.64.0.0/10, 172.16.0.0/16 } drop`) {
		t.Error("internal addresses reachable directly from the WAN segment")
	}
}

// "ip route add unreachable default metric 9999" is a common way to stop packets when the real default route is gone.
// The kernel lists it with "*" for the interface, which nft refuses together with all other rules.
func TestDefaultNICs(t *testing.T) {
	const zero = "00000000000000000000000000000000"
	v4 := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t010200C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"*\t00000000\t00000000\t0200\t0\t0\t9999\t00000000\t0\t0\t0\n" +
		"eth2\t000200C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n"
	v6 := zero + " 00 " + zero + " 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003     eth1\n" +
		zero + " 00 " + zero + " 00 " + zero + " ffffffff 00000001 00000000 00200200       lo\n"
	if got := defaultNICs(v4, v6); !reflect.DeepEqual(got, []string{"eth0", "eth1"}) {
		t.Errorf("got %q", got)
	}
}

func TestLockedForward(t *testing.T) {
	s := firewallRules(1, mesh.NewState(), mesh.Policy{Locked: []int{1}}, nicSet([]string{"eth0", "eth1"}), false)
	for _, want := range []string{
		`iifname { "eth0", "eth1" } oifname != { "eth0", "eth1" } drop`,
		`iifname { "eth0", "eth1" } drop`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in:\n%s", want, s)
		}
	}
}

// Groups decide which VPN clients reach the panel, and no rule opens it to the internet.
func TestPanelFirewall(t *testing.T) {
	st := mesh.NewState()
	st.Clients["100.96.0.5"] = mesh.Client{IP: "100.96.0.5", Name: "laptop", User: "anna"}
	st.Clients["100.96.0.6"] = mesh.Client{IP: "100.96.0.6", Name: "laptop", User: "jan"}
	p := mesh.Policy{
		Rules:  []mesh.Rule{{ID: "1", Proto: "tcp", Ports: "7443", From: "internet"}},
		Groups: map[string][]string{"panel": {"hosts:7443/tcp"}, "ssh": {"hosts:22/tcp"}},
		Users:  map[string][]string{"anna": {"panel"}, "jan": {"ssh"}},
	}
	rules := firewallRules(1, st, p, `"eth0"`, false)
	clients, rest, _ := strings.Cut(rules, "chain antispoof")
	if strings.Count(clients, "7443") != 1 || !strings.Contains(clients, "ip saddr { 100.96.0.5 } ip daddr { 100.64.0.0/13 } tcp dport 7443 accept") {
		t.Error(clients)
	}
	raw, input, _ := strings.Cut(rest, "chain input")
	if !strings.Contains(raw, `iifname "eth0" ip daddr { 100.64.0.0/10, 172.16.0.0/16 } drop`) {
		t.Error("panel reachable from the internet:\n", raw)
	}
	if strings.Index(input, `iifname "wgc0" jump clients`) > strings.Index(input, "7443") {
		t.Error("a firewall rule bypasses groups:\n", input)
	}
}
