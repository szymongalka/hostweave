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

// Policy is the whole access configuration: host firewalls, open ports and user rights.
// It changes and reverts as a whole, so the network never runs a mix of two versions.
type Policy struct {
	Locked []int               // hosts with the firewall on
	Rules  []Rule              // open ports
	Groups map[string][]string // group -> allowed targets
	Users  map[string][]string // user -> groups
}

// Access holds the current policy and, during a trial, the previous one. After the deadline every host
// returns to the previous one by itself, even when cut off from the network.
type Access struct {
	Cur     Policy
	Prev    *Policy
	Since   int64 // start of the first unconfirmed change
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
	ID    string // new rule
	Until int64  // end of the trial; 0 = the change is permanent
}

const (
	TrialTime  = 2 * time.Minute
	AdminGroup = "admin" // built in: access to the whole network
	meshNets   = "100.64.0.0/10, 172.16.0.0/16"
)

var Targets = map[string]string{
	"all":       meshNets,
	"hosts":     "100.64.0.0/13",
	"instances": "100.72.0.0-100.95.255.255",
	"isolated":  "172.16.0.0/16",
	"clients":   "100.96.0.0/11",
}

// target is one entry of a group, such as "instances", "100.80.0.5:443/tcp" or "hosts:22/tcp".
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
			return t, fmt.Errorf("invalid target %q; use all, hosts, instances, isolated, clients or an address such as 100.80.0.5:443", s)
		}
		p = p.Masked()
		if !internal(p) {
			return t, fmt.Errorf("%s is outside the Hostweave network", p)
		}
		t.net = strings.TrimSuffix(p.String(), "/32")
	}
	if hasPort {
		ports, proto, ok := strings.Cut(port, "/")
		if !ok {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" {
			return t, errors.New("protocol must be tcp or udp")
		}
		lo, hi, err := parsePorts(ports)
		if err != nil {
			return t, err
		}
		t.proto, t.ports = proto, portText(lo, hi)
	}
	return t, nil
}

// internal reports whether the whole prefix lies within the Hostweave ranges.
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

// Allowed returns every target the user can reach, without duplicates.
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
			return errors.New("invalid host")
		}
	}
	ids := map[string]bool{}
	for _, r := range p.Rules {
		if err := ValidRule(r); err != nil {
			return err
		}
		if n, err := strconv.Atoi(r.ID); err != nil || n < 1 || strconv.Itoa(n) != r.ID || ids[r.ID] {
			return errors.New("invalid rule number")
		}
		ids[r.ID] = true
	}
	for name, list := range p.Groups {
		if !LabelRE.MatchString(name) || name == AdminGroup {
			return fmt.Errorf("invalid group name %q", name)
		}
		norm, err := NormTargets(list)
		if err != nil {
			return err
		}
		if len(norm) == 0 || !slices.Equal(norm, list) {
			return fmt.Errorf("targets of group %s are not in canonical form", name)
		}
	}
	for user, groups := range p.Users {
		if !LabelRE.MatchString(user) {
			return fmt.Errorf("invalid user name %q", user)
		}
		for _, g := range groups {
			if _, ok := p.Groups[g]; !ok && g != AdminGroup {
				return fmt.Errorf("no such group: %s", g)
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

// At returns the policy in force at the given time and its version.
func (a Access) At(now time.Time) (Policy, int64) {
	if a.Prev != nil && now.UnixNano() >= a.Until {
		return *a.Prev, a.Updated + 1
	}
	return a.Cur, a.Updated
}

// Settle records the revert after the deadline. Every host gets the same result.
func (a Access) Settle(now time.Time) (Access, bool) {
	if a.Prev == nil || now.UnixNano() < a.Until {
		return a, false
	}
	p, v := a.At(now)
	return Access{Cur: p, Updated: v}, true
}

// Apply makes one change on a copy of the policy.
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
			return fail("no such host")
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
			return fail("no such host")
		}
		next := 1
		for _, o := range p.Rules {
			n, _ := strconv.Atoi(o.ID)
			next = max(next, n+1)
			if o.Host == r.Host && o.Proto == r.Proto && o.Ports == r.Ports && o.From == r.From {
				return fail("this rule already exists (no. %s)", o.ID)
			}
		}
		id = strconv.Itoa(next)
		r.ID = id
		p.Rules = append(p.Rules, r)
	case "close":
		n := len(p.Rules)
		p.Rules = slices.DeleteFunc(p.Rules, func(r Rule) bool { return r.ID == q.Rule.ID })
		if len(p.Rules) == n {
			return fail("no such rule")
		}
	case "group":
		list, err := NormTargets(q.List)
		if err != nil {
			return p, "", err
		}
		if q.Name == AdminGroup {
			return fail("group %s is built in and covers the whole network", AdminGroup)
		}
		if len(list) == 0 {
			return fail("give at least one target")
		}
		if p.Groups == nil {
			p.Groups = map[string][]string{}
		}
		p.Groups[q.Name] = list
	case "group-remove":
		if _, ok := p.Groups[q.Name]; !ok {
			return fail("no such group")
		}
		if m := p.Members(q.Name); len(m) > 0 {
			return fail("the group is assigned to: %s; remove it from these users first", strings.Join(m, ", "))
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
		return fail("unknown action")
	}
	return p, id, validPolicy(p)
}

// DropHost clears a removed host from the policy, including the version to revert to.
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
