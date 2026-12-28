// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mesh is the network model: hosts, addresses, clients and access rules. It does not touch the system.
package mesh

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"
)

// Host is a host entry, replicated between agents (the newer wins).
type Host struct {
	ID       int
	Name     string
	PubKey   string
	Endpoint string // public address:port or name:port; empty for a host behind NAT
	Updated  int64
	Deleted  bool
	Pending  bool // invite waiting to be used; PubKey is then a one-time key
	Inviter  int
	Expires  int64
}

// Lease is an address reserved by an instance NIC (Key is its MAC).
type Lease struct {
	IP, Key, Name, Project string
	Host                   int
	Created, Updated       int64
	Over                   int64 // version of the deleted entry this lease replaced
	Deleted                bool
}

type State struct {
	Hosts    map[int]Host
	Leases   map[string]Lease
	Clients  map[string]Client
	ACLs     map[string]ACL
	Certs    map[string]Cert // key: fingerprint
	Edits    map[string]Edit // changes in Incus that some hosts have missed
	Access   Access
	Settings Settings
}

// Status is published only by its owner; a higher Seq is newer.
type Status struct {
	Seq       int64
	Endpoints map[int]string // where this host sees the others
	Local     string         // address:port in its own network, for hosts behind the same NAT
	Paths     map[int]int    // which host the route goes through (the same one = direct)
	Instances []Instance
	Jobs      []Job
	Clients   map[string]ClientStat // key: client address
	Certs     []string              // fingerprints from the registry that Incus on this host accepts
	Policy    int64                 // access policy version applied on this host
	Errors    []string
	Version   string // program version on this host
	Names     bool   `json:",omitempty"` // understands a domain name in an endpoint; versions before 26.12.6 do not
}

type Instance struct {
	Profiles                    []string `json:"-"`
	Name, Project, Type, Status string
	Nics                        []Nic

	Ephemeral bool `json:"-"` // Incus deletes it when it stops
}

type Nic struct {
	Device, Network, MAC, IP, Current string

	Filter string `json:"-"` // security.ipv4_filtering of the NIC; empty = not set
	VLAN   bool   `json:"-"` // Incus cannot filter addresses on such a NIC
}

// NeedsFilter reports whether the NIC could still use the address of another instance. The filter waits until
// an instance that is on uses its pinned address, or it would cut the instance off: a new one may be just getting
// another address from DHCP. A value set by the user stays.
func (n Nic) NeedsFilter(off bool) bool {
	return n.Filter == "" && !n.VLAN && n.IP != "" && (n.Current == n.IP || n.Current == "" && off)
}

type Job struct {
	ID, Text    string
	Done, Error bool
	Started     int64
	Ended       int64 `json:",omitempty"` // versions before 26.12.6 do not send it
}

// Finished returns when a done job ended, as far as it is known.
func (j Job) Finished() int64 { return max(j.Started, j.Ended) }

type Snapshot struct {
	State  State
	Status map[int]Status
}

func NewState() State {
	return State{Hosts: map[int]Host{}, Leases: map[string]Lease{}, Clients: map[string]Client{}, ACLs: map[string]ACL{}, Certs: map[string]Cert{}, Edits: map[string]Edit{}}
}

func Stamp(prev int64) int64 { return max(time.Now().UnixNano(), prev+1) }

// newer picks the newer version of an entry. Content breaks a tie, so that every host picks the same one.
func newer[T any](a, b T, aUpdated, bUpdated int64) T {
	if aUpdated != bUpdated {
		if aUpdated > bUpdated {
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

// mergeHost keeps a removed host from coming back when it does not know about the removal yet.
func mergeHost(a, b Host) Host {
	if a.PubKey == b.PubKey && a.Deleted != b.Deleted {
		if a.Deleted {
			return a
		}
		return b
	}
	return newer(a, b, a.Updated, b.Updated)
}

// mergeLease is commutative. When two instances claim an address, the older lease wins.
func mergeLease(a, b Lease) Lease {
	switch {
	case a.Over >= b.Updated && a.Over > 0:
		return a
	case b.Over >= a.Updated && b.Over > 0:
		return b
	case a.Key == b.Key || (a.Deleted && b.Deleted):
		return newer(a, b, a.Updated, b.Updated)
	case b.Deleted:
		return a
	case a.Deleted || b.Created < a.Created || (b.Created == a.Created && b.Key < a.Key):
		return b
	}
	return a
}

func (s *State) Merge(o State) {
	for id, h := range o.Hosts {
		if id < 1 || id > MaxHosts {
			continue
		}
		if cur, ok := s.Hosts[id]; ok {
			h = mergeHost(cur, h)
		}
		s.Hosts[id] = h
	}
	for ip, l := range o.Leases {
		if l.IP != ip || PoolOf(ip) == "" {
			continue
		}
		if cur, ok := s.Leases[ip]; ok {
			l = mergeLease(cur, l)
		}
		s.Leases[ip] = l
	}
	for ip, c := range o.Clients {
		if c.IP != ip || ValidClient(c) != nil {
			continue
		}
		if cur, ok := s.Clients[ip]; ok {
			c = mergeClient(cur, c)
		}
		s.Clients[ip] = c
	}
	for n, c := range o.ACLs {
		if c.Name != n || n == "" {
			continue
		}
		cur := s.ACLs[n]
		s.ACLs[n] = newer(cur, c, cur.Updated, c.Updated)
	}
	for f, c := range o.Certs {
		if c.Fingerprint != f || ValidCert(c) != nil {
			continue
		}
		if cur, ok := s.Certs[f]; ok {
			c = mergeCert(cur, c)
		}
		s.Certs[f] = c
	}
	for k, e := range o.Edits {
		if h, ok := s.Hosts[e.Host]; !ok || h.Deleted || e.Key() != k {
			continue
		}
		if cur, ok := s.Edits[k]; ok {
			e = mergeEdit(cur, e)
		}
		s.Edits[k] = e
	}
	if validAccess(o.Access) == nil {
		s.Access = newer(s.Access, o.Access, s.Access.Updated, o.Access.Updated)
	}
	s.Settings = newer(s.Settings, o.Settings, s.Settings.Updated, o.Settings.Updated)
}

func (s State) Clone() State {
	return State{maps.Clone(s.Hosts), maps.Clone(s.Leases), maps.Clone(s.Clients), maps.Clone(s.ACLs), maps.Clone(s.Certs), maps.Clone(s.Edits), s.Access, s.Settings}
}

func (s *State) Prune(now time.Time) {
	for ip, l := range s.Leases {
		if !l.Deleted && s.Hosts[l.Host].Deleted { // nobody else would release it
			l.Deleted, l.Updated = true, Stamp(l.Updated)
			s.Leases[ip] = l
		}
		if l.Deleted && now.Sub(time.Unix(0, l.Updated)) > tombstoneTTL {
			delete(s.Leases, ip)
		}
	}
	maps.DeleteFunc(s.Edits, func(_ string, e Edit) bool { return s.Hosts[e.Host].Deleted })
	// Removed clients, ACLs and certificates and finished edits stay, so that a host returning after a long time cannot restore them.
}

// Active returns the hosts that have joined and have not been removed.
func (s *State) Active() []Host {
	var out []Host
	for id := 1; id <= MaxHosts; id++ {
		if h, ok := s.Hosts[id]; ok && !h.Deleted && !h.Pending {
			out = append(out, h)
		}
	}
	return out
}

// FreeID skips as many free numbers as there are public hosts before the inviter,
// so two hosts inviting at the same moment do not hand out the same one.
func (s *State) FreeID(inviter int) (int, error) {
	skip := slices.IndexFunc(s.PublicHosts(), func(h Host) bool { return h.ID == inviter })
	for id := 1; id <= MaxHosts; id++ {
		h, ok := s.Hosts[id]
		if !ok || (h.Pending && time.Now().Unix() > h.Expires+86400) { // invite expired long ago
			if skip > 0 {
				skip--
				continue
			}
			return id, nil
		}
	}
	return 0, fmt.Errorf("no free host numbers")
}
