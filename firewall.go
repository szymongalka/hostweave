// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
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
	return fmt.Sprintf("    iifname %s %s%s dport %s accept\n", nic, src, r.Proto, r.Ports)
}

// uplinks zwraca karty wszystkich domyślnych tras IPv4 i IPv6, czyli stronę internetu.
func uplinks() []string {
	var nics []string
	v4, _ := os.ReadFile("/proc/net/route")
	for l := range strings.Lines(string(v4)) {
		if f := strings.Fields(l); len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" {
			nics = append(nics, f[0])
		}
	}
	v6, _ := os.ReadFile("/proc/net/ipv6_route")
	for l := range strings.Lines(string(v6)) {
		if f := strings.Fields(l); len(f) == 10 && f[1] == "00" && strings.Trim(f[0], "0") == "" && f[9] != "lo" {
			nics = append(nics, f[9])
		}
	}
	slices.Sort(nics)
	return slices.Compact(nics)
}

// behindNAT mówi, czy żadna z kart nie ma publicznego adresu IPv4.
func behindNAT(nics []string) bool {
	for _, n := range nics {
		ifc, err := net.InterfaceByName(n)
		if err != nil {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsPrivate() {
				return false
			}
		}
	}
	return true
}

// nicSet zapisuje karty jako wyrażenie nft.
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

// firewallRules jest czystą funkcją stanu, więc ten sam stan zawsze daje te same reguły.
func firewallRules(id int, st State, p Policy, nic string, private bool) string {
	open := ""
	for _, r := range p.rulesFor(id) {
		open += r.nft(nic)
	}
	lock := ""
	if p.locked(id) && nic != "" {
		lan := ""
		if private { // host za NAT: awaryjne SSH z sieci lokalnej
			lan = fmt.Sprintf("    iifname %s ip saddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } tcp dport 22 accept\n", nic)
		}
		lock = fmt.Sprintf(`    iifname %[1]s ct state established,related accept
    iifname %[1]s udp dport { %[2]d, %[3]d } accept
    iifname %[1]s udp sport 67 udp dport 68 accept
    iifname %[1]s udp sport 547 udp dport 546 accept
    iifname %[1]s meta l4proto { icmp, ipv6-icmp } accept
%[4]s    iifname %[1]s drop
`, nic, wgPort, clientPort, lan)
	}
	wan, nat, direct := "", "", ""
	if nic != "" {
		wan = fmt.Sprintf("    ip saddr %s oifname %s drop\n", targets["clients"], nic)
		if p.locked(id) { // porty przekazane do kontenerów i VM; ruch wewnątrz mostka zostaje
			wan += fmt.Sprintf("    iifname %[1]s oifname != %[1]s drop\n", nic)
		}
		// Sieć wewnętrzna przychodzi wyłącznie przez WireGuard, nigdy wprost od sąsiada z segmentu WAN.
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
    tcp dport { 179, 1790, ` + strconv.Itoa(apiPort) + ` } drop
    udp dport { 3784, 3785, 4784 } drop
    iifname "` + clientDev + `" ip daddr != 100.64.0.0/13 drop
    iifname "` + clientDev + `" jump clients
` + open + `    iifname "pub0" ct state established,related accept
    iifname "pub0" udp dport { 53, 67 } accept
    iifname "pub0" ip daddr 172.16.0.1 tcp dport 53 accept
    iifname "pub0" ip daddr 172.16.0.1 icmp type echo-request accept
    iifname "pub0" drop
` + lock + `  }
  chain forward {
    type filter hook forward priority -10; policy accept;
    tcp flags syn tcp option maxseg size set rt mtu
    iifname "` + clientDev + `" jump clients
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
	lastPolicy int64 // wersja konfiguracji dostępu, która faktycznie działa w jądrze
	lastNICs   []string
)

func ensureFirewall(id int, st State) error {
	if nics := uplinks(); len(nics) > 0 {
		lastNICs = nics // chwilowy brak trasy nie może zdjąć zapory
	}
	p, ver := st.Access.at(time.Now())
	rules := firewallRules(id, st, p, nicSet(lastNICs), behindNAT(lastNICs))
	_, err := run("nft", "list", "chain", "inet", "hostweave", "input")
	loaded := err == nil
	blind := p.locked(id) && len(lastNICs) == 0
	if loaded && !blind && rules == lastRules {
		lastPolicy = ver
		return nil
	}
	lastRules, lastPolicy = "", -1
	if !blind || !loaded { // reguły sprzed restartu agenta są lepsze niż zapora bez karty
		if _, err := runIn(10*time.Second, rules, "nft", "-f", "-"); err != nil {
			return err
		}
	}
	if blind {
		return errors.New("zapora czeka na trasę domyślną, bo nie wiadomo, która karta prowadzi do internetu")
	}
	lastRules, lastPolicy = rules, ver
	return nil
}

// clientRules to jedyne miejsce, które decyduje o prawach klientów: host, z którym są połączeni.
// Adres źródłowy jest pewny, bo WireGuard wiąże go z kluczem.
func clientRules(st State, p Policy) string {
	var b strings.Builder
	b.WriteString("    ct state related accept\n    ct state established ct direction reply accept\n")
	if dns := st.Settings.DNS; len(dns) > 0 {
		fmt.Fprintf(&b, "    ip daddr { %s } meta l4proto { tcp, udp } th dport 53 accept\n", strings.Join(dns, ", "))
	}
	ips := map[string][]string{}
	for _, c := range st.clientList() {
		if !c.Disabled {
			ips[c.User] = append(ips[c.User], c.IP)
		}
	}
	for _, u := range slices.Sorted(maps.Keys(ips)) {
		slices.Sort(ips[u])
		for _, s := range p.allowed(u) {
			if t, err := parseTarget(s); err == nil {
				fmt.Fprintf(&b, "    ip saddr { %s } %s accept\n", strings.Join(ips[u], ", "), t.nft())
			}
		}
	}
	b.WriteString("    drop\n")
	return b.String()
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
		if len(args) == 2 && host == "" {
			host = args[1]
		} else if len(args) > 1 {
			return errors.New(firewallUsage)
		}
		id := v.Self
		if host != "" {
			if id, err = v.hostByName(host); err != nil {
				return err
			}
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
