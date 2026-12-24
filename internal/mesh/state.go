// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mesh zawiera model sieci: hosty, adresy, klientów i reguły dostępu. Nie dotyka systemu.
package mesh

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"
)

// Host to wpis o hoście, replikowany między agentami (wygrywa nowszy).
type Host struct {
	ID       int
	Name     string
	PubKey   string
	Endpoint string // publiczny adres:port; puste dla hosta za NAT
	Updated  int64
	Deleted  bool
	Pending  bool // zaproszenie czekające na dołączenie; PubKey jest wtedy kluczem jednorazowym
	Inviter  int
	Expires  int64
}

// Lease to rezerwacja adresu przez kartę instancji (kluczem jest jej MAC).
type Lease struct {
	IP, Key, Name, Project string
	Host                   int
	Created, Updated       int64
	Over                   int64 // wersja usuniętego wpisu, który ta rezerwacja zastąpiła
	Deleted                bool
}

type State struct {
	Hosts    map[int]Host
	Leases   map[string]Lease
	Clients  map[string]Client
	ACLs     map[string]ACL
	Access   Access
	Settings Settings
}

// Status publikuje wyłącznie jego właściciel; większy Seq jest nowszy.
type Status struct {
	Seq       int64
	Endpoints map[int]string // skąd ten host widzi pozostałe
	Paths     map[int]int    // przez który host prowadzi trasa (ten sam = bezpośrednio)
	Instances []Instance
	Jobs      []Job
	Clients   map[string]ClientStat // klucz: adres klienta
	Policy    int64                 // wersja konfiguracji dostępu wdrożona na tym hoście
	Errors    []string
	Version   string // wersja programu na tym hoście
}

type Instance struct {
	Name, Project, Type, Status string
	Nics                        []Nic
}

type Nic struct {
	Device, Network, MAC, IP, Current string
}

type Job struct {
	ID, Text    string
	Done, Error bool
	Started     int64
}

type Snapshot struct {
	State  State
	Status map[int]Status
}

func NewState() State {
	return State{Hosts: map[int]Host{}, Leases: map[string]Lease{}, Clients: map[string]Client{}, ACLs: map[string]ACL{}}
}

func Stamp(prev int64) int64 { return max(time.Now().UnixNano(), prev+1) }

// newer wybiera nowszą wersję wpisu. Przy remisie decyduje treść, żeby każdy host wybrał tak samo.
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

// mergeLease jest przemienne. Przy sporze dwóch instancji wygrywa starsza rezerwacja.
// mergeHost nie pozwala wrócić usuniętemu hostowi, który o usunięciu jeszcze nie wie.
func mergeHost(a, b Host) Host {
	if a.PubKey == b.PubKey && a.Deleted != b.Deleted {
		if a.Deleted {
			return a
		}
		return b
	}
	return newer(a, b, a.Updated, b.Updated)
}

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
	if validAccess(o.Access) == nil {
		s.Access = newer(s.Access, o.Access, s.Access.Updated, o.Access.Updated)
	}
	s.Settings = newer(s.Settings, o.Settings, s.Settings.Updated, o.Settings.Updated)
}

func (s State) Clone() State {
	return State{maps.Clone(s.Hosts), maps.Clone(s.Leases), maps.Clone(s.Clients), maps.Clone(s.ACLs), s.Access, s.Settings}
}

func (s *State) Prune(now time.Time) {
	for ip, l := range s.Leases {
		if l.Deleted && now.Sub(time.Unix(0, l.Updated)) > tombstoneTTL {
			delete(s.Leases, ip)
		}
	}
	// Usunięci klienci i ACL zostają, żeby host wracający po długiej przerwie ich nie przywrócił.
}

// Active zwraca hosty, które dołączyły i nie zostały usunięte.
func (s *State) Active() []Host {
	var out []Host
	for id := 1; id <= MaxHosts; id++ {
		if h, ok := s.Hosts[id]; ok && !h.Deleted && !h.Pending {
			out = append(out, h)
		}
	}
	return out
}

// FreeID pomija tyle wolnych numerów, ile hostów publicznych jest przed zapraszającym,
// więc dwa hosty zapraszające w tej samej chwili nie wydadzą tego samego.
func (s *State) FreeID(inviter int) (int, error) {
	skip := slices.IndexFunc(s.PublicHosts(), func(h Host) bool { return h.ID == inviter })
	for id := 1; id <= MaxHosts; id++ {
		h, ok := s.Hosts[id]
		if !ok || (h.Pending && time.Now().Unix() > h.Expires+86400) { // dawno wygasłe zaproszenie
			if skip > 0 {
				skip--
				continue
			}
			return id, nil
		}
	}
	return 0, fmt.Errorf("brak wolnych numerów hostów")
}
