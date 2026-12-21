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

// Rule otwiera port na hoście. Reguły wyłącznie otwierają, więc ich kolejność nie ma znaczenia.
type Rule struct {
	ID           string
	Host         int    // 0 = wszystkie hosty
	Proto, Ports string // "tcp" albo "udp"; "443" albo "8000-8100"
	From         string // "internet" albo CIDR spoza sieci Hostweave
	Note         string
}

// Porty, na których polega sama sieć; nie da się ich otworzyć regułą.
var reservedPorts = map[string][]int{"tcp": {179, 1790, APIPort}, "udp": {3784, 3785, 4784}}

func (r Rule) PortRange() (lo, hi int, err error) { return parsePorts(r.Ports) }

func parsePorts(s string) (lo, hi int, err error) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		b = a
	}
	lo, e1 := strconv.Atoi(a)
	hi, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || lo < 1 || hi > 65535 || lo > hi {
		return 0, 0, fmt.Errorf("nieprawidłowy port %q; podaj np. 443 albo 8000-8100", s)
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
		return errors.New("nieprawidłowy host")
	}
	if r.Proto != "tcp" && r.Proto != "udp" {
		return errors.New("protokół musi być tcp albo udp")
	}
	lo, hi, err := r.PortRange()
	if err != nil {
		return err
	}
	if r.Ports != portText(lo, hi) {
		return fmt.Errorf("nieprawidłowy zapis portu %q", r.Ports)
	}
	for _, p := range reservedPorts[r.Proto] {
		if p >= lo && p <= hi {
			return fmt.Errorf("port %d/%s obsługuje samą sieć i pozostaje zamknięty", p, r.Proto)
		}
	}
	if r.From != "internet" {
		p, err := netip.ParsePrefix(r.From)
		switch {
		case err != nil || p != p.Masked():
			return fmt.Errorf("nieprawidłowe źródło %q; podaj internet albo sieć, np. 203.0.113.0/24", r.From)
		case p.Bits() == 0:
			return errors.New("cały internet zapisz jako internet")
		case internal(p):
			return errors.New("dostęp klientów VPN ustawiają grupy, nie reguły zapory")
		}
	}
	if len([]rune(r.Note)) > 60 || strings.ContainsFunc(r.Note, func(c rune) bool { return c < ' ' || c == 127 }) {
		return errors.New("opis może mieć do 60 znaków w jednym wierszu")
	}
	return nil
}

func NormRule(r Rule) Rule {
	r.Proto = strings.ToLower(r.Proto)
	if a, err := netip.ParseAddr(r.From); err == nil {
		r.From = netip.PrefixFrom(a, a.BitLen()).String()
	} else if p, err := netip.ParsePrefix(r.From); err == nil {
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

// RulesFor zwraca reguły obowiązujące na danym hoście.
func (p Policy) RulesFor(host int) []Rule {
	return slices.DeleteFunc(p.RuleList(), func(r Rule) bool { return r.Host != 0 && r.Host != host })
}

// Nft zamienia regułę na wpis zapory. Wołać tylko dla reguł po validRule.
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
