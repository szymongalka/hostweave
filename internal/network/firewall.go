// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

// uplinks returns the interfaces of all IPv4 and IPv6 default routes: the internet side.
func uplinks() []string {
	v4, _ := os.ReadFile("/proc/net/route")
	v6, _ := os.ReadFile("/proc/net/ipv6_route")
	return defaultNICs(string(v4), string(v6))
}

func defaultNICs(v4, v6 string) []string {
	var nics []string
	for l := range strings.Lines(v4) {
		if f := strings.Fields(l); len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" && f[0] != "*" { // "*": unreachable
			nics = append(nics, f[0])
		}
	}
	for l := range strings.Lines(v6) {
		if f := strings.Fields(l); len(f) == 10 && f[1] == "00" && strings.Trim(f[0], "0") == "" && f[9] != "lo" {
			nics = append(nics, f[9])
		}
	}
	slices.Sort(nics)
	return slices.Compact(nics)
}

// behindNAT reports whether none of the interfaces has a public IPv4 address.
func behindNAT(nics []string) bool {
	for _, n := range nics {
		ifc, err := net.InterfaceByName(n)
		if err != nil {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && mesh.IsPublic(p.Addr()) {
				return false
			}
		}
	}
	return true
}

// nicSet renders the interfaces as an nft expression.
func nicSet(nics []string) string {
	var q []string
	for _, n := range nics {
		q = append(q, strconv.Quote(n))
	}
	if len(q) < 2 {
		return strings.Join(q, "")
	}
	return "{ " + strings.Join(q, ", ") + " }"
}

// firewallRules is a pure function: the same state always gives the same rules.
func firewallRules(id int, st mesh.State, p mesh.Policy, nic string, private bool) string {
	open := ""
	for _, r := range p.RulesFor(id) {
		open += r.Nft(nic)
	}
	lock := ""
	if p.IsLocked(id) && nic != "" {
		lan := ""
		if private { // behind NAT: emergency SSH from the local network
			lan = fmt.Sprintf("    iifname %s ip saddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } tcp dport 22 accept\n", nic)
		}
		lock = fmt.Sprintf(`    iifname %[1]s ct state established,related accept
    iifname %[1]s udp dport { %[2]d, %[3]d } accept
    iifname %[1]s udp sport 67 udp dport 68 accept
    iifname %[1]s udp sport 547 udp dport 546 accept
    iifname %[1]s meta l4proto { icmp, ipv6-icmp } accept
%[4]s    iifname %[1]s drop
`, nic, mesh.WGPort, mesh.ClientPort, lan)
	}
	wan, nat, direct := "", "", ""
	if nic != "" {
		wan = fmt.Sprintf("    ip saddr %s oifname %s drop\n", mesh.Targets["clients"], nic)
		if p.IsLocked(id) { // ports forwarded to containers and VMs; traffic within the bridge stays
			wan += fmt.Sprintf("    iifname %[1]s oifname != %[1]s drop\n", nic)
		}
		// Internal addresses arrive only through WireGuard, never directly from a neighbour on the WAN segment.
		direct = fmt.Sprintf("    iifname %s ip daddr { 100.64.0.0/10, 172.16.0.0/16 } drop\n", nic)
		nat = fmt.Sprintf("    oifname %s ip saddr { 100.64.0.0/10, 172.16.0.0/16 } ip daddr != { 100.64.0.0/10, 172.16.0.0/16 } masquerade\n", nic)
	}
	return `table inet hostweave
delete table inet hostweave
table inet hostweave {
  chain clients {
` + clientRules(st, p) + `  }
  chain antispoof {
    type filter hook prerouting priority raw; policy accept;
    iifname "net0" ip saddr != { 0.0.0.0, 100.72.0.0-100.95.255.255 } drop
    iifname "pub0" ip saddr != { 0.0.0.0, 172.16.0.0/16 } drop
` + direct + `  }
  chain input {
    type filter hook input priority -10; policy accept;
    iifname { "lo", "wg0" } accept
    ip protocol gre drop
    iifname "gre-*" ip saddr { 100.64.0.0/24, 169.254.1.0/24 } accept
    tcp dport { 179, 1790, ` + strconv.Itoa(mesh.APIPort) + ` } drop
    udp dport { 3784, 3785, 4784 } drop
    iifname "` + ClientDev + `" ip daddr != 100.64.0.0/13 drop
    iifname "` + ClientDev + `" jump clients
` + open + `    iifname "pub0" ct state established,related accept
    iifname "pub0" udp dport { 53, 67 } accept
    iifname "pub0" ip daddr 172.16.0.1 tcp dport 53 accept
    iifname "pub0" ip daddr 172.16.0.1 icmp type echo-request accept
    iifname "pub0" drop
` + lock + `  }
  chain forward {
    type filter hook forward priority -10; policy accept;
    tcp flags syn tcp option maxseg size set rt mtu
    iifname "` + ClientDev + `" jump clients
    ct state established,related accept
    iifname "pub0" ip daddr 172.16.0.0/16 accept
    iifname "pub0" ip daddr { 100.64.0.0/10, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 } drop
    ip saddr 172.16.0.0/16 ip daddr 100.64.0.0/10 drop
` + wan + `  }
  chain nat {
    type nat hook postrouting priority 100;
` + nat + `  }
}
`
}

var (
	lastRules  string
	LastPolicy int64 // access policy version actually running in the kernel
	lastNICs   []string
)

func ensureFirewall(id int, st mesh.State) error {
	if nics := uplinks(); len(nics) > 0 {
		lastNICs = nics // a route missing for a moment must not take the firewall down
	}
	p, ver := st.Access.At(time.Now())
	rules := firewallRules(id, st, p, nicSet(lastNICs), behindNAT(lastNICs))
	_, err := system.Run("nft", "list", "chain", "inet", "hostweave", "input")
	loaded := err == nil
	blind := p.IsLocked(id) && len(lastNICs) == 0
	if loaded && !blind && rules == lastRules {
		LastPolicy = ver
		return nil
	}
	lastRules, LastPolicy = "", -1
	if !blind || !loaded { // rules from before the agent restart are better than a firewall without an interface
		if _, err := system.RunIn(10*time.Second, rules, "nft", "-f", "-"); err != nil {
			return err
		}
	}
	if blind {
		return errors.New("firewall is waiting for a default route to know which interface leads to the internet")
	}
	lastRules, LastPolicy = rules, ver
	return nil
}

// clientRules is the only place that decides client rights: on the host they are connected to.
// The source address can be trusted because WireGuard ties it to the key.
func clientRules(st mesh.State, p mesh.Policy) string {
	var b strings.Builder
	b.WriteString("    ct state related accept\n    ct state established ct direction reply accept\n")
	if dns := st.Settings.DNS; len(dns) > 0 {
		fmt.Fprintf(&b, "    ip daddr { %s } meta l4proto { tcp, udp } th dport 53 accept\n", strings.Join(dns, ", "))
	}
	ips := map[string][]string{}
	for _, c := range st.ClientList() {
		if !c.Disabled {
			ips[c.User] = append(ips[c.User], c.IP)
		}
	}
	for _, u := range slices.Sorted(maps.Keys(ips)) {
		slices.Sort(ips[u])
		for _, s := range p.Allowed(u) {
			if t, err := mesh.ParseTarget(s); err == nil {
				fmt.Fprintf(&b, "    ip saddr { %s } %s accept\n", strings.Join(ips[u], ", "), t.Nft())
			}
		}
	}
	b.WriteString("    drop\n")
	return b.String()
}
