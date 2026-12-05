// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Policy to cała konfiguracja dostępu: zapory hostów, otwarte porty i prawa użytkowników.
// Zmienia się i cofa w całości, więc sieć nigdy nie działa na mieszance dwóch wersji.
type Policy struct {
	Locked []int               // hosty z włączoną zaporą od strony internetu
	Rules  []Rule              // otwarte porty
	Groups map[string][]string // grupa -> dozwolone miejsca
	Users  map[string][]string // użytkownik -> grupy
}

// Access trzyma bieżącą politykę, a w czasie próby także poprzednią. Po terminie każdy host
// sam wraca do poprzedniej, również odcięty od reszty sieci.
type Access struct {
	Cur     Policy
	Prev    *Policy
	Since   int64 // początek pierwszej niezatwierdzonej zmiany
	Until   int64
	Updated int64
}

type policyReq struct {
	Action string // lock, unlock, open, close, group, group-remove, user, confirm, revert
	Host   int
	Rule   Rule
	Name   string
	List   []string
}

type policyResp struct {
	ID    string // nowa reguła
	Until int64  // koniec próby; 0 = zmiana jest trwała
}

const (
	trialTime  = 2 * time.Minute
	adminGroup = "admin" // wbudowana: dostęp do całej sieci
	meshNets   = "100.64.0.0/10, 172.16.0.0/16"
)

var targets = map[string]string{
	"all":       meshNets,
	"hosts":     "100.64.0.0/13",
	"instances": "100.72.0.0-100.95.255.255",
	"isolated":  "172.16.0.0/16",
	"clients":   "100.96.0.0/11",
}

// target to jedno miejsce z grupy, np. "instances", "100.80.0.5:443/tcp" albo "hosts:22/tcp".
type target struct {
	net, proto, ports string
}

func parseTarget(s string) (target, error) {
	var t target
	where, port, hasPort := strings.Cut(strings.ToLower(s), ":")
	if _, ok := targets[where]; ok {
		t.net = where
	} else {
		p, err := netip.ParsePrefix(where)
		if a, e := netip.ParseAddr(where); e == nil {
			p, err = netip.PrefixFrom(a, a.BitLen()), nil
		}
		if err != nil || !p.Addr().Is4() {
			return t, fmt.Errorf("nieprawidłowe miejsce %q; podaj all, hosts, instances, isolated, clients albo adres, np. 100.80.0.5:443", s)
		}
		p = p.Masked()
		if !internal(p) {
			return t, fmt.Errorf("%s leży poza siecią Hostweave", p)
		}
		t.net = strings.TrimSuffix(p.String(), "/32")
	}
	if hasPort {
		ports, proto, ok := strings.Cut(port, "/")
		if !ok {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" {
			return t, errors.New("protokół musi być tcp albo udp")
		}
		lo, hi, err := parsePorts(ports)
		if err != nil {
			return t, err
		}
		t.proto, t.ports = proto, portText(lo, hi)
	}
	return t, nil
}

// internal mówi, czy cała sieć mieści się w puli Hostweave.
func internal(p netip.Prefix) bool {
	for _, n := range []string{"100.64.0.0/10", "172.16.0.0/16"} {
		if q := netip.MustParsePrefix(n); q.Contains(p.Addr()) && p.Bits() >= q.Bits() {
			return true
		}
	}
	return false
}

func (t target) String() string {
	if t.ports == "" {
		return t.net
	}
	return t.net + ":" + t.ports + "/" + t.proto
}

func (t target) nft() string {
	n := t.net
	if v, ok := targets[n]; ok {
		n = v
	}
	s := "ip daddr { " + n + " }"
	if t.ports != "" {
		s += " " + t.proto + " dport " + t.ports
	}
	return s
}

func normTargets(list []string) ([]string, error) {
	var out []string
	for _, s := range list {
		t, err := parseTarget(s)
		if err != nil {
			return nil, err
		}
		out = append(out, t.String())
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (p Policy) clone() Policy {
	return Policy{slices.Clone(p.Locked), slices.Clone(p.Rules), maps.Clone(p.Groups), maps.Clone(p.Users)}
}

func (p Policy) equal(q Policy) bool {
	eq := func(a, b []string) bool { return slices.Equal(a, b) }
	return slices.Equal(p.Locked, q.Locked) && slices.Equal(p.Rules, q.Rules) &&
		maps.EqualFunc(p.Groups, q.Groups, eq) && maps.EqualFunc(p.Users, q.Users, eq)
}

func (p Policy) locked(host int) bool { return slices.Contains(p.Locked, host) }

func (p Policy) groupNames() []string {
	return append([]string{adminGroup}, slices.Sorted(maps.Keys(p.Groups))...)
}

func (p Policy) members(group string) []string {
	var out []string
	for _, u := range slices.Sorted(maps.Keys(p.Users)) {
		if slices.Contains(p.Users[u], group) {
			out = append(out, u)
		}
	}
	return out
}

// allowed zwraca wszystkie miejsca dostępne dla użytkownika, bez powtórzeń.
func (p Policy) allowed(user string) []string {
	var out []string
	for _, g := range p.Users[user] {
		if g == adminGroup {
			return []string{"all"}
		}
		out = append(out, p.Groups[g]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func validPolicy(p Policy) error {
	for _, h := range p.Locked {
		if h < 1 || h > maxHosts {
			return errors.New("nieprawidłowy host")
		}
	}
	ids := map[string]bool{}
	for _, r := range p.Rules {
		if err := validRule(r); err != nil {
			return err
		}
		if n, err := strconv.Atoi(r.ID); err != nil || n < 1 || strconv.Itoa(n) != r.ID || ids[r.ID] {
			return errors.New("nieprawidłowy numer reguły")
		}
		ids[r.ID] = true
	}
	for name, list := range p.Groups {
		if !labelRE.MatchString(name) || name == adminGroup {
			return fmt.Errorf("nieprawidłowa nazwa grupy %q", name)
		}
		norm, err := normTargets(list)
		if err != nil {
			return err
		}
		if len(norm) == 0 || !slices.Equal(norm, list) {
			return fmt.Errorf("nieprawidłowy zapis grupy %s", name)
		}
	}
	for user, groups := range p.Users {
		if !labelRE.MatchString(user) {
			return fmt.Errorf("nieprawidłowa nazwa użytkownika %q", user)
		}
		for _, g := range groups {
			if _, ok := p.Groups[g]; !ok && g != adminGroup {
				return fmt.Errorf("nie ma grupy %s", g)
			}
		}
	}
	return nil
}

func validAccess(a Access) error {
	if a.Prev != nil {
		if err := validPolicy(*a.Prev); err != nil {
			return err
		}
	}
	return validPolicy(a.Cur)
}

// at zwraca politykę obowiązującą w danej chwili i numer jej wersji.
func (a Access) at(now time.Time) (Policy, int64) {
	if a.Prev != nil && now.UnixNano() >= a.Until {
		return *a.Prev, a.Updated + 1
	}
	return a.Cur, a.Updated
}

func (a Access) trialLeft(now time.Time) time.Duration {
	if a.Prev == nil {
		return 0
	}
	return max(0, time.Unix(0, a.Until).Sub(now))
}

// settle zapisuje cofnięcie po terminie. Wynik jest taki sam na każdym hoście.
func (a Access) settle(now time.Time) (Access, bool) {
	if a.Prev == nil || now.UnixNano() < a.Until {
		return a, false
	}
	p, v := a.at(now)
	return Access{Cur: p, Updated: v}, true
}

func mergeAccess(a, b Access) Access {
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

// apply wykonuje jedną zmianę na kopii polityki.
func (q policyReq) apply(p Policy, st State) (Policy, string, error) {
	p = p.clone()
	fail := func(format string, args ...any) (Policy, string, error) {
		return p, "", fmt.Errorf(format, args...)
	}
	hostOK := func(id int) bool {
		h, ok := st.Hosts[id]
		return ok && !h.Deleted && !h.Pending
	}
	id := ""
	switch q.Action {
	case "lock":
		if !hostOK(q.Host) {
			return fail("nie ma takiego hosta")
		}
		if !p.locked(q.Host) {
			p.Locked = append(p.Locked, q.Host)
			slices.Sort(p.Locked)
		}
	case "unlock":
		p.Locked = slices.DeleteFunc(p.Locked, func(h int) bool { return h == q.Host })
	case "open":
		r := normRule(q.Rule)
		if r.Host != 0 && !hostOK(r.Host) {
			return fail("nie ma takiego hosta")
		}
		next := 1
		for _, o := range p.Rules {
			n, _ := strconv.Atoi(o.ID)
			next = max(next, n+1)
			if o.Host == r.Host && o.Proto == r.Proto && o.Ports == r.Ports && o.From == r.From {
				return fail("taka reguła już istnieje (nr %s)", o.ID)
			}
		}
		id = strconv.Itoa(next)
		r.ID = id
		p.Rules = append(p.Rules, r)
	case "close":
		n := len(p.Rules)
		p.Rules = slices.DeleteFunc(p.Rules, func(r Rule) bool { return r.ID == q.Rule.ID })
		if len(p.Rules) == n {
			return fail("nie ma takiej reguły")
		}
	case "group":
		list, err := normTargets(q.List)
		if err != nil {
			return p, "", err
		}
		if q.Name == adminGroup {
			return fail("grupa %s jest wbudowana i obejmuje całą sieć", adminGroup)
		}
		if len(list) == 0 {
			return fail("podaj co najmniej jedno miejsce")
		}
		if p.Groups == nil {
			p.Groups = map[string][]string{}
		}
		p.Groups[q.Name] = list
	case "group-remove":
		if _, ok := p.Groups[q.Name]; !ok {
			return fail("nie ma takiej grupy")
		}
		if m := p.members(q.Name); len(m) > 0 {
			return fail("grupę mają użytkownicy: %s; najpierw ją im odbierz", strings.Join(m, ", "))
		}
		delete(p.Groups, q.Name)
	case "user":
		groups := slices.Clone(q.List)
		slices.Sort(groups)
		if p.Users == nil {
			p.Users = map[string][]string{}
		}
		if p.Users[q.Name] = slices.Compact(groups); len(groups) == 0 {
			delete(p.Users, q.Name)
		}
	default:
		return fail("nieznana akcja")
	}
	return p, id, validPolicy(p)
}

func (a *Agent) policy(q policyReq) (policyResp, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	acc := a.state.Access
	acc, _ = acc.settle(now)
	var resp policyResp
	switch q.Action {
	case "confirm", "revert":
		if acc.Prev == nil {
			return resp, errors.New("żadna zmiana nie czeka na potwierdzenie")
		}
		if q.Action == "confirm" {
			if err := a.allApplied(acc, now); err != nil {
				return resp, err
			}
		} else {
			acc.Cur = *acc.Prev
		}
		acc.Prev, acc.Since, acc.Until = nil, 0, 0
	default:
		next, id, err := q.apply(acc.Cur, a.state)
		if err != nil {
			return resp, err
		}
		if next.equal(acc.Cur) {
			return resp, errors.New("bez zmian, tak już jest ustawione")
		}
		if acc.Prev == nil { // kolejna zmiana w czasie próby nadal cofa się do ostatniej potwierdzonej
			prev := acc.Cur
			acc.Prev, acc.Since = &prev, now.UnixNano()
		}
		acc.Cur, acc.Until = next, now.Add(trialTime).UnixNano()
		resp = policyResp{id, acc.Until}
		time.AfterFunc(trialTime+100*time.Millisecond, a.poke)
	}
	acc.Updated = stamp(acc.Updated + 1) // następny numer jest zarezerwowany dla cofnięcia
	a.state.Access = acc
	a.save()
	a.poke()
	return resp, nil
}

// allApplied nie pozwala utrwalić zmiany, po której któryś host zamilkł albo jej nie wdrożył.
func (a *Agent) allApplied(acc Access, now time.Time) error {
	start := time.Unix(0, acc.Since)
	for _, h := range a.state.active() {
		seen := a.seen[h.ID]
		if seen.IsZero() { // po restarcie agenta nie wiemy, kto milczał już wcześniej
			seen = a.started
		}
		if h.ID != a.local.ID && now.Sub(seen) > 15*time.Second {
			if seen.After(start.Add(-30 * time.Second)) {
				return fmt.Errorf("host %s przestał odpowiadać po zmianie; poczekaj, aż wróci, albo pozwól jej się cofnąć", h.Name)
			}
			continue // był niedostępny już wcześniej
		}
		if a.status[h.ID].Policy != acc.Updated {
			return fmt.Errorf("host %s jeszcze nie wdrożył zmiany; spróbuj za chwilę", h.Name)
		}
	}
	return nil
}

// settle utrwala cofnięcie po terminie.
func (a *Agent) settle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if acc, ok := a.state.Access.settle(time.Now()); ok {
		log.Print("brak potwierdzenia, przywrócono poprzednią konfigurację dostępu")
		a.state.Access = acc
		a.save()
	}
}

// dropHost usuwa z polityki ślady po usuniętym hoście, także z wersji do cofnięcia.
func (a *Access) dropHost(id int) {
	clean := func(p Policy) Policy {
		p = p.clone()
		p.Locked = slices.DeleteFunc(p.Locked, func(h int) bool { return h == id })
		p.Rules = slices.DeleteFunc(p.Rules, func(r Rule) bool { return r.Host == id })
		return p
	}
	a.Cur = clean(a.Cur)
	if a.Prev != nil {
		p := clean(*a.Prev)
		a.Prev = &p
	}
	a.Updated = stamp(a.Updated + 1)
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

// --- polecenia

func (v View) policy() Policy {
	p, _ := v.State.Access.at(time.Now())
	return p
}

// trialLeft zwraca, ile sekund zostało na potwierdzenie zmiany; 0 = nic nie czeka.
func (v View) trialLeft() int {
	return int(v.State.Access.trialLeft(time.Now()).Round(time.Second).Seconds())
}

// change wysyła zmianę i mówi, co z nią dalej.
func change(q policyReq, done string) error {
	var r policyResp
	if err := localCall("POST", "/policy", q, &r); err != nil {
		return err
	}
	if r.ID != "" {
		done += " (nr " + r.ID + ")"
	}
	fmt.Println(done)
	if r.Until != 0 {
		fmt.Println("Zmiana działa próbnie przez 2 minuty. Sprawdź dostęp w nowym połączeniu i wykonaj: hostweave confirm")
		fmt.Println("Bez potwierdzenia każdy host sam wróci do poprzedniej konfiguracji.")
	}
	if v, err := view(); err == nil {
		for _, h := range v.State.active() {
			if v.stale(h.ID) {
				fmt.Printf("Uwaga: %s nie odpowiada i dostanie tę zmianę dopiero po powrocie.\n", h.Name)
			}
		}
	}
	return nil
}

func cmdGroup(args []string) error {
	v, err := view()
	if err != nil {
		return err
	}
	p := v.policy()
	switch {
	case len(args) == 0:
		w := newTable()
		fmt.Fprintln(w, "GRUPA\tDOSTĘP DO\tUŻYTKOWNICY")
		for _, g := range p.groupNames() {
			list := p.Groups[g]
			if g == adminGroup {
				list = []string{"all"}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", g, strings.Join(list, ", "), strings.Join(p.members(g), ", "))
		}
		return w.Flush()
	case args[0] == "set" && len(args) > 2:
		return change(policyReq{Action: "group", Name: args[1], List: splitList(strings.Join(args[2:], ","))}, "Zapisano grupę "+args[1])
	case args[0] == "remove" && len(args) == 2:
		return change(policyReq{Action: "group-remove", Name: args[1]}, "Usunięto grupę "+args[1])
	}
	return errors.New("użycie: hostweave group [set NAZWA MIEJSCE... | remove NAZWA]")
}

func (v View) userNames() []string {
	names := map[string]bool{}
	for u := range v.policy().Users {
		names[u] = true
	}
	for _, c := range v.State.clientList() {
		names[c.User] = true
	}
	return slices.Sorted(maps.Keys(names))
}

func cmdUser(args []string) error {
	v, err := view()
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		p := v.policy()
		w := newTable()
		fmt.Fprintln(w, "UŻYTKOWNIK\tGRUPY\tURZĄDZENIA")
		for _, u := range v.userNames() {
			var devs []string
			for _, c := range v.State.clientList() {
				if c.User == u {
					devs = append(devs, c.Name)
				}
			}
			groups := strings.Join(p.Users[u], ", ")
			if groups == "" {
				groups = "brak dostępu"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", u, groups, strings.Join(devs, ", "))
		}
		return w.Flush()
	case args[0] == "set" && len(args) > 2:
		groups := splitList(strings.Join(args[2:], ","))
		if len(groups) == 1 && groups[0] == "none" {
			groups = nil
		}
		return change(policyReq{Action: "user", Name: args[1], List: groups}, "Zapisano grupy użytkownika "+args[1])
	}
	return errors.New("użycie: hostweave user [set UŻYTKOWNIK GRUPA... | set UŻYTKOWNIK none]")
}
