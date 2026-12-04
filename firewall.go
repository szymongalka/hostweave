// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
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
	ID               string
	Host             int    // 0 = wszystkie hosty
	Proto, Ports     string // "tcp" albo "udp"; "443" albo "8000-8100"
	From             string // "internet", "external" albo CIDR
	Note             string
	Created, Updated int64
	Deleted          bool
}

type ruleReq struct {
	Action string // "add" albo "remove"
	Rule   Rule
}

type lockReq struct {
	Host   int
	Action string // "try", "confirm" albo "off"
}

const trialLock = 2 * time.Minute

// Porty, na których polega sama sieć; nie da się ich otworzyć regułą.
var reservedPorts = map[string][]int{"tcp": {179, 1790, apiPort}, "udp": {3784, 3785, 4784}}

func (r Rule) ports() (lo, hi int, err error) {
	a, b, ok := strings.Cut(r.Ports, "-")
	if !ok {
		b = a
	}
	lo, e1 := strconv.Atoi(a)
	hi, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || lo < 1 || hi > 65535 || lo > hi {
		return 0, 0, fmt.Errorf("nieprawidłowy port %q; podaj np. 443 albo 8000-8100", r.Ports)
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
	if r.From != "internet" && r.From != "external" {
		if p, err := netip.ParsePrefix(r.From); err != nil || p != p.Masked() {
			return fmt.Errorf("nieprawidłowe źródło %q; podaj internet, external albo sieć, np. 203.0.113.0/24", r.From)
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

func mergeRule(a, b Rule) Rule {
	if a.Updated != b.Updated {
		if a.Updated > b.Updated {
			return a
		}
		return b
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if string(x) >= string(y) {
		return a
	}
	return b
}

func (s *State) ruleList() []Rule {
	var out []Rule
	for _, r := range s.Rules {
		if !r.Deleted {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Rule) int {
		if a.Host != b.Host {
			return a.Host - b.Host
		}
		x, _, _ := a.ports()
		y, _, _ := b.ports()
		if x != y {
			return x - y
		}
		return strings.Compare(a.Proto+a.From+a.ID, b.Proto+b.From+b.ID)
	})
	return out
}

// rulesFor zwraca reguły obowiązujące na danym hoście.
func (s *State) rulesFor(host int) []Rule {
	return slices.DeleteFunc(s.ruleList(), func(r Rule) bool { return r.Host != 0 && r.Host != host })
}

func (r Rule) from() string {
	switch r.From {
	case "internet":
		return "internet"
	case "external":
		return "klienci zewnętrzni"
	}
	return r.From
}

// nft zamienia regułę na wpis zapory. Wołać tylko dla reguł po validRule.
func (r Rule) nft(nic string) string {
	match := ""
	switch r.From {
	case "internet":
		if nic == "" {
			return ""
		}
		match = fmt.Sprintf("iifname %q", nic)
	case "external":
		match = "ip saddr " + externalNet
		if nic != "" { // podrobiony adres z internetu nie może skorzystać z tej reguły
			match = fmt.Sprintf("iifname != %q ", nic) + match
		}
	default:
		match = "ip saddr " + r.From
		if strings.Contains(r.From, ":") {
			match = "ip6 saddr " + r.From
		}
	}
	return fmt.Sprintf("    %s %s dport %s accept\n", match, r.Proto, r.Ports)
}

func (a *Agent) rule(q ruleReq) (Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := normRule(q.Rule)
	switch q.Action {
	case "add":
		if err := validRule(r); err != nil {
			return r, err
		}
		if h, ok := a.state.Hosts[r.Host]; r.Host != 0 && (!ok || h.Deleted || h.Pending) {
			return r, errors.New("nie ma takiego hosta")
		}
		for _, o := range a.state.ruleList() {
			if o.Host == r.Host && o.Proto == r.Proto && o.Ports == r.Ports && o.From == r.From {
				return r, fmt.Errorf("taka reguła już istnieje (%s)", o.ID)
			}
		}
		r.Deleted, r.Created, r.Updated = false, stamp(0), 0
		r.Updated = r.Created
		r.ID = strconv.FormatInt(int64(a.local.ID), 36) + "-" + strconv.FormatInt(r.Created/int64(time.Millisecond), 36)
		for i := 1; a.state.Rules[r.ID].ID != ""; i++ {
			r.ID += strconv.Itoa(i)
		}
	case "remove":
		var ok bool
		if r, ok = a.state.Rules[r.ID]; !ok || r.Deleted {
			return r, errors.New("nie ma takiej reguły")
		}
		r.Deleted, r.Updated = true, stamp(r.Updated)
	default:
		return r, errors.New("nieznana akcja")
	}
	a.state.Rules[r.ID] = r
	a.save()
	a.poke()
	return r, nil
}

// lockHost włącza lub wyłącza zaporę na dowolnym hoście. Potwierdzenie z innego hosta
// dochodzi przez WireGuard, więc samo dowodzi, że dostęp przez VPN działa.
func (a *Agent) lockHost(q lockReq) error {
	if q.Host == 0 || q.Host == a.local.ID {
		return a.lock(q.Action)
	}
	a.mu.Lock()
	h, ok := a.state.Hosts[q.Host]
	a.mu.Unlock()
	if !ok || h.Deleted || h.Pending {
		return errors.New("nie ma takiego hosta")
	}
	var done bool
	return a.call(meshHTTP, hostIP(q.Host), "/lock", q, &done)
}

// lockText opisuje zaporę hosta od strony internetu.
func (v View) lockText(id int) string {
	s := v.Status[id]
	if left := s.LockTil - time.Now().Unix(); left > 0 {
		return fmt.Sprintf("próba, cofnie się za %d s", left)
	}
	if s.Locked {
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
  hostweave firewall on|confirm|off [HOST]
  hostweave firewall open PORT[/udp] [--host HOST|all] [--from internet|external|SIEĆ] [--note OPIS]
  hostweave firewall close ID`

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
		fmt.Fprintln(w, "\nID\tHOST\tPORT\tDOSTĘP Z\tOPIS")
		for _, h := range v.State.active() {
			port := fmt.Sprintf("%d/udp", wgPort)
			if h.Endpoint != "" {
				port = fmt.Sprintf("%d-%d/udp", wgPort, clientPort)
			}
			fmt.Fprintf(w, "stała\t%s\t%s\tinternet\tWireGuard\n", h.Name, port)
		}
		for _, r := range v.State.ruleList() {
			fmt.Fprintf(w, "%s\t%s\t%s/%s\t%s\t%s\n", r.ID, v.ruleHost(r), r.Ports, r.Proto, r.from(), r.Note)
		}
		return w.Flush()
	}
	var ok bool
	switch args[0] {
	case "on", "confirm", "off":
		q := lockReq{Host: v.Self, Action: args[0]}
		if len(args) == 2 {
			if q.Host, err = v.hostByName(args[1]); err != nil {
				return err
			}
		} else if len(args) > 2 {
			return errors.New(firewallUsage)
		}
		if q.Action == "on" {
			q.Action = "try"
		}
		if err := localCall("POST", "/lock", q, &ok); err != nil {
			return err
		}
		name := v.State.Hosts[q.Host].Name
		switch args[0] {
		case "on":
			fmt.Printf("Zapora na %s działa próbnie przez 2 minuty. Sprawdź dostęp przez VPN i wykonaj: hostweave firewall confirm %s\n", name, name)
		case "confirm":
			fmt.Println("Zapora włączona na stałe:", name)
		case "off":
			fmt.Println("Zapora wyłączona:", name)
		}
		return nil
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
		if err := localCall("POST", "/rule", ruleReq{"add", r}, &r); err != nil {
			return err
		}
		fmt.Printf("Otwarto %s/%s, host: %s, dostęp z: %s (ID %s)\n", r.Ports, r.Proto, v.ruleHost(r), r.from(), r.ID)
		return nil
	case "close":
		if len(args) != 2 {
			return errors.New(firewallUsage)
		}
		var r Rule
		if err := localCall("POST", "/rule", ruleReq{"remove", Rule{ID: args[1]}}, &r); err != nil {
			return err
		}
		fmt.Printf("Zamknięto %s/%s, host: %s\n", r.Ports, r.Proto, v.ruleHost(r))
		return nil
	}
	return errors.New(firewallUsage)
}
