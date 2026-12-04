// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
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
var reservedPorts = map[string][]int{"tcp": {179, 1790, apiPort}, "udp": {3784, 3785, 4784}}

func (r Rule) ports() (lo, hi int, err error) { return parsePorts(r.Ports) }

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

func validRule(r Rule) error {
	if r.Host < 0 || r.Host > maxHosts {
		return errors.New("nieprawidłowy host")
	}
	if r.Proto != "tcp" && r.Proto != "udp" {
		return errors.New("protokół musi być tcp albo udp")
	}
	lo, hi, err := r.ports()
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

func normRule(r Rule) Rule {
	r.Proto = strings.ToLower(r.Proto)
	if a, err := netip.ParseAddr(r.From); err == nil {
		r.From = netip.PrefixFrom(a, a.BitLen()).String()
	} else if p, err := netip.ParsePrefix(r.From); err == nil {
		r.From = p.Masked().String()
	}
	if lo, hi, err := r.ports(); err == nil {
		r.Ports = portText(lo, hi)
	}
	return r
}

func (p Policy) ruleList() []Rule {
	out := slices.Clone(p.Rules)
	slices.SortFunc(out, func(a, b Rule) int {
		x, _, _ := a.ports()
		y, _, _ := b.ports()
		return cmp.Or(a.Host-b.Host, x-y, strings.Compare(a.Proto+a.From+a.ID, b.Proto+b.From+b.ID))
	})
	return out
}

// rulesFor zwraca reguły obowiązujące na danym hoście.
func (p Policy) rulesFor(host int) []Rule {
	return slices.DeleteFunc(p.ruleList(), func(r Rule) bool { return r.Host != 0 && r.Host != host })
}

// nft zamienia regułę na wpis zapory. Wołać tylko dla reguł po validRule.
func (r Rule) nft(nic string) string {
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
	return fmt.Sprintf("    iifname %q %s%s dport %s accept\n", nic, src, r.Proto, r.Ports)
}

// lockText opisuje zaporę hosta od strony internetu.
func (v View) lockText(id int) string {
	_, ver := v.State.Access.at(time.Now())
	switch {
	case v.stale(id):
		return "nieznana, host nie odpowiada"
	case v.Status[id].Policy != ver:
		return "w trakcie zmiany"
	case v.policy().locked(id):
		return "włączona"
	}
	return "wyłączona"
}

func (v View) ruleHost(r Rule) string {
	if r.Host == 0 {
		return "wszystkie"
	}
	return v.State.Hosts[r.Host].Name
}

const firewallUsage = `użycie:
  hostweave firewall                      zapora i otwarte porty wszystkich hostów
  hostweave firewall on|off [HOST]
  hostweave firewall open PORT[/udp] [--host HOST|all] [--from internet|SIEĆ] [--note OPIS]
  hostweave firewall close NR`

func cmdFirewall(args []string, host, from, note string) error {
	v, err := view()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		w := newTable()
		fmt.Fprintln(w, "HOST\tZAPORA OD INTERNETU")
		for _, h := range v.State.active() {
			fmt.Fprintf(w, "%s\t%s\n", h.Name, v.lockText(h.ID))
		}
		fmt.Fprintln(w, "\nNR\tHOST\tPORT\tDOSTĘP Z\tOPIS")
		fmt.Fprintf(w, "-\twszystkie\t%d-%d/udp\tinternet\tWireGuard, na stałe\n", wgPort, clientPort)
		for _, r := range v.policy().ruleList() {
			fmt.Fprintf(w, "%s\t%s\t%s/%s\t%s\t%s\n", r.ID, v.ruleHost(r), r.Ports, r.Proto, r.From, r.Note)
		}
		return w.Flush()
	}
	switch args[0] {
	case "on", "off":
		id := v.Self
		if len(args) == 2 {
			if id, err = v.hostByName(args[1]); err != nil {
				return err
			}
		} else if len(args) > 2 {
			return errors.New(firewallUsage)
		}
		name := v.State.Hosts[id].Name
		if args[0] == "on" {
			return change(policyReq{Action: "lock", Host: id}, "Włączono zaporę: "+name)
		}
		return change(policyReq{Action: "unlock", Host: id}, "Wyłączono zaporę: "+name)
	case "open":
		if len(args) != 2 {
			return errors.New(firewallUsage)
		}
		r := Rule{Host: v.Self, Proto: "tcp", Ports: args[1], From: from, Note: note}
		if p, proto, ok := strings.Cut(args[1], "/"); ok {
			r.Ports, r.Proto = p, proto
		}
		if host == "all" {
			r.Host = 0
		} else if host != "" {
			if r.Host, err = v.hostByName(host); err != nil {
				return err
			}
		}
		return change(policyReq{Action: "open", Rule: r}, fmt.Sprintf("Otwarto %s/%s, host: %s, dostęp z: %s", r.Ports, r.Proto, v.ruleHost(r), r.From))
	case "close":
		if len(args) == 2 {
			return change(policyReq{Action: "close", Rule: Rule{ID: args[1]}}, "Zamknięto port z reguły nr "+args[1])
		}
	}
	return errors.New(firewallUsage)
}
