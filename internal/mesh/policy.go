// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

func SplitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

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

type Change struct {
	Action string // lock, unlock, open, close, group, group-remove, user, confirm, revert
	Host   int
	Rule   Rule
	Name   string
	List   []string
}

type ChangeResult struct {
	ID    string // nowa reguła
	Until int64  // koniec próby; 0 = zmiana jest trwała
}

const (
	TrialTime  = 2 * time.Minute
	AdminGroup = "admin" // wbudowana: dostęp do całej sieci
	meshNets   = "100.64.0.0/10, 172.16.0.0/16"
)

var Targets = map[string]string{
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

func ParseTarget(s string) (target, error) {
	var t target
	where, port, hasPort := strings.Cut(strings.ToLower(s), ":")
	if _, ok := Targets[where]; ok {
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

func (t target) Nft() string {
	n := t.net
	if v, ok := Targets[n]; ok {
		n = v
	}
	s := "ip daddr { " + n + " }"
	if t.ports != "" {
		s += " " + t.proto + " dport " + t.ports
	}
	return s
}

func NormTargets(list []string) ([]string, error) {
	var out []string
	for _, s := range list {
		t, err := ParseTarget(s)
		if err != nil {
			return nil, err
		}
		out = append(out, t.String())
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (p Policy) Clone() Policy {
	return Policy{slices.Clone(p.Locked), slices.Clone(p.Rules), maps.Clone(p.Groups), maps.Clone(p.Users)}
}

func (p Policy) Equal(q Policy) bool {
	eq := func(a, b []string) bool { return slices.Equal(a, b) }
	return slices.Equal(p.Locked, q.Locked) && slices.Equal(p.Rules, q.Rules) &&
		maps.EqualFunc(p.Groups, q.Groups, eq) && maps.EqualFunc(p.Users, q.Users, eq)
}

func (p Policy) IsLocked(host int) bool { return slices.Contains(p.Locked, host) }

func (p Policy) GroupNames() []string {
	return append([]string{AdminGroup}, slices.Sorted(maps.Keys(p.Groups))...)
}

func (p Policy) Members(group string) []string {
	var out []string
	for _, u := range slices.Sorted(maps.Keys(p.Users)) {
		if slices.Contains(p.Users[u], group) {
			out = append(out, u)
		}
	}
	return out
}

// Allowed zwraca wszystkie miejsca dostępne dla użytkownika, bez powtórzeń.
func (p Policy) Allowed(user string) []string {
	var out []string
	for _, g := range p.Users[user] {
		if g == AdminGroup {
			return []string{"all"}
		}
		out = append(out, p.Groups[g]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func validPolicy(p Policy) error {
	for _, h := range p.Locked {
		if h < 1 || h > MaxHosts {
			return errors.New("nieprawidłowy host")
		}
	}
	ids := map[string]bool{}
	for _, r := range p.Rules {
		if err := ValidRule(r); err != nil {
			return err
		}
		if n, err := strconv.Atoi(r.ID); err != nil || n < 1 || strconv.Itoa(n) != r.ID || ids[r.ID] {
			return errors.New("nieprawidłowy numer reguły")
		}
		ids[r.ID] = true
	}
	for name, list := range p.Groups {
		if !LabelRE.MatchString(name) || name == AdminGroup {
			return fmt.Errorf("nieprawidłowa nazwa grupy %q", name)
		}
		norm, err := NormTargets(list)
		if err != nil {
			return err
		}
		if len(norm) == 0 || !slices.Equal(norm, list) {
			return fmt.Errorf("nieprawidłowy zapis grupy %s", name)
		}
	}
	for user, groups := range p.Users {
		if !LabelRE.MatchString(user) {
			return fmt.Errorf("nieprawidłowa nazwa użytkownika %q", user)
		}
		for _, g := range groups {
			if _, ok := p.Groups[g]; !ok && g != AdminGroup {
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

// At zwraca politykę obowiązującą w danej chwili i numer jej wersji.
func (a Access) At(now time.Time) (Policy, int64) {
	if a.Prev != nil && now.UnixNano() >= a.Until {
		return *a.Prev, a.Updated + 1
	}
	return a.Cur, a.Updated
}

// Settle zapisuje cofnięcie po terminie. Wynik jest taki sam na każdym hoście.
func (a Access) Settle(now time.Time) (Access, bool) {
	if a.Prev == nil || now.UnixNano() < a.Until {
		return a, false
	}
	p, v := a.At(now)
	return Access{Cur: p, Updated: v}, true
}

// Apply wykonuje jedną zmianę na kopii polityki.
func (q Change) Apply(p Policy, st State) (Policy, string, error) {
	p = p.Clone()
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
		if !p.IsLocked(q.Host) {
			p.Locked = append(p.Locked, q.Host)
			slices.Sort(p.Locked)
		}
	case "unlock":
		p.Locked = slices.DeleteFunc(p.Locked, func(h int) bool { return h == q.Host })
	case "open":
		r := NormRule(q.Rule)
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
		list, err := NormTargets(q.List)
		if err != nil {
			return p, "", err
		}
		if q.Name == AdminGroup {
			return fail("grupa %s jest wbudowana i obejmuje całą sieć", AdminGroup)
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
		if m := p.Members(q.Name); len(m) > 0 {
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

// DropHost usuwa z polityki ślady po usuniętym hoście, także z wersji do cofnięcia.
func (a *Access) DropHost(id int) {
	clean := func(p Policy) Policy {
		p = p.Clone()
		p.Locked = slices.DeleteFunc(p.Locked, func(h int) bool { return h == id })
		p.Rules = slices.DeleteFunc(p.Rules, func(r Rule) bool { return r.Host == id })
		return p
	}
	a.Cur = clean(a.Cur)
	if a.Prev != nil {
		p := clean(*a.Prev)
		a.Prev = &p
	}
	a.Updated = Stamp(a.Updated + 1)
}
