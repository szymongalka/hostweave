// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Rule opens a port on a host. Rules only open ports, so their order does not matter.
type Rule struct {
	ID           string
	Host         int    // 0 = all hosts
	Proto, Ports string // "tcp" or "udp"; "443" or "8000-8100"
	From         string // "internet" or a CIDR outside the Hostweave network
	Note         string
}

// Ports the network itself relies on; no rule can open them.
var reservedPorts = map[string][]int{"tcp": {179, 1790, APIPort}, "udp": {3784, 3785, 4784}}

func (r Rule) PortRange() (lo, hi int, err error) { return parsePorts(r.Ports) }

func parsePorts(s string) (lo, hi int, err error) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		b = a
	}
	lo, e1 := strconv.Atoi(strings.TrimSpace(a))
	hi, e2 := strconv.Atoi(strings.TrimSpace(b))
	if e1 != nil || e2 != nil || lo < 1 || hi > 65535 || lo > hi {
		return 0, 0, fmt.Errorf("invalid port %q; use for example 443 or 8000-8100", s)
	}
	return lo, hi, nil
}

func portText(lo, hi int) string {
	if lo == hi {
		return strconv.Itoa(lo)
	}
	return fmt.Sprintf("%d-%d", lo, hi)
}

func ValidRule(r Rule) error {
	if r.Host < 0 || r.Host > MaxHosts {
		return errors.New("invalid host")
	}
	if r.Proto != "tcp" && r.Proto != "udp" {
		return errors.New("protocol must be tcp or udp")
	}
	lo, hi, err := r.PortRange()
	if err != nil {
		return err
	}
	if r.Ports != portText(lo, hi) {
		return fmt.Errorf("port %q is not in canonical form", r.Ports)
	}
	for _, p := range reservedPorts[r.Proto] {
		if p >= lo && p <= hi {
			return fmt.Errorf("port %d/%s is used by the network itself and stays closed", p, r.Proto)
		}
	}
	if r.From != "internet" {
		p, err := netip.ParsePrefix(r.From)
		switch {
		case err != nil || p != p.Masked():
			return fmt.Errorf("invalid source %q; use internet or a network such as 203.0.113.0/24", r.From)
		case p.Bits() == 0:
			return errors.New("write internet to allow the whole internet")
		case internal(p):
			return errors.New("VPN client access is set by groups, not by firewall rules")
		}
	}
	if len([]rune(r.Note)) > 60 || strings.ContainsFunc(r.Note, func(c rune) bool { return c < ' ' || c == 127 }) {
		return errors.New("note must be a single line of up to 60 characters")
	}
	return nil
}

func NormRule(r Rule) Rule {
	r.Proto = strings.ToLower(r.Proto)
	r.From = strings.ToLower(strings.TrimSpace(r.From))
	if a, err := netip.ParseAddr(r.From); err == nil {
		r.From = netip.PrefixFrom(a, a.BitLen()).String()
	}
	if p, err := netip.ParsePrefix(r.From); err == nil {
		if p.Addr().Is4In6() && p.Bits() >= 96 { // the firewall sees such an address as IPv4
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		r.From = p.Masked().String()
	}
	if lo, hi, err := r.PortRange(); err == nil {
		r.Ports = portText(lo, hi)
	}
	return r
}

func (p Policy) RuleList() []Rule {
	out := slices.Clone(p.Rules)
	slices.SortFunc(out, func(a, b Rule) int {
		x, _, _ := a.PortRange()
		y, _, _ := b.PortRange()
		return cmp.Or(a.Host-b.Host, x-y, strings.Compare(a.Proto+a.From+a.ID, b.Proto+b.From+b.ID))
	})
	return out
}

// RulesFor returns the rules that apply to the host.
func (p Policy) RulesFor(host int) []Rule {
	return slices.DeleteFunc(p.RuleList(), func(r Rule) bool { return r.Host != 0 && r.Host != host })
}

// Nft renders the rule for nftables. The rule must have passed ValidRule.
func (r Rule) Nft(nic string) string {
	if nic == "" {
		return ""
	}
	src := ""
	if r.From != "internet" {
		src = "ip saddr " + r.From + " "
		if strings.Contains(r.From, ":") {
			src = "ip6 saddr " + r.From + " "
		}
	}
	return fmt.Sprintf("    iifname %s %s%s dport %s accept\n", nic, src, r.Proto, r.Ports)
}
