// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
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

// Wszystkie pliki są w jednym katalogu, a system ma do nich tylko linki.
const root = "/opt/hostweave"

var stateDir = root + "/data"

const (
	wgPort         = 51820
	clientPort     = 51821
	apiPort        = 7946
	maxHosts       = 250
	meshMTU        = 1304
	innerMTU       = 1280
	keepalive      = 5
	phoneKeepalive = 25
	netMain        = "net0"
	netPub         = "pub0"
	heartbeat      = 12 * time.Second // znak życia, gdy nic się nie zmienia
	silence        = 30 * time.Second // po tym czasie host uznajemy za niedostępny
	tombstoneTTL   = 30 * 24 * time.Hour
)

type pool struct {
	first, last netip.Addr
	gateway     string
	mac         string
}

var pools = map[string]pool{
	netMain: {netip.MustParseAddr("100.72.1.0"), netip.MustParseAddr("100.95.255.254"), "100.72.0.1/10", "02:00:64:48:00:01"},
	netPub:  {netip.MustParseAddr("172.16.1.0"), netip.MustParseAddr("172.16.255.254"), "172.16.0.1/16", "02:00:ac:10:00:01"},
}

func hostIP(id int) string     { return fmt.Sprintf("100.64.0.%d", id) }
func underlayIP(id int) string { return fmt.Sprintf("169.254.0.%d", id) }
func tunnelIP(id int) string   { return fmt.Sprintf("169.254.1.%d", id) }
func asn(id int) int           { return 4200000000 + id }

func newState() State {
	return State{Hosts: map[int]Host{}, Leases: map[string]Lease{}, Clients: map[string]Client{}, ACLs: map[string]ACL{}}
}

func stamp(prev int64) int64 { return max(time.Now().UnixNano(), prev+1) }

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

func (s *State) merge(o State) {
	for id, h := range o.Hosts {
		if id < 1 || id > maxHosts {
			continue
		}
		if cur, ok := s.Hosts[id]; ok {
			h = mergeHost(cur, h)
		}
		s.Hosts[id] = h
	}
	for ip, l := range o.Leases {
		if l.IP != ip || poolOf(ip) == "" {
			continue
		}
		if cur, ok := s.Leases[ip]; ok {
			l = mergeLease(cur, l)
		}
		s.Leases[ip] = l
	}
	for ip, c := range o.Clients {
		if c.IP != ip || validClient(c) != nil {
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

func (s State) clone() State {
	return State{maps.Clone(s.Hosts), maps.Clone(s.Leases), maps.Clone(s.Clients), maps.Clone(s.ACLs), s.Access, s.Settings}
}

func (s *State) prune(now time.Time) {
	for ip, l := range s.Leases {
		if l.Deleted && now.Sub(time.Unix(0, l.Updated)) > tombstoneTTL {
			delete(s.Leases, ip)
		}
	}
	for ip, c := range s.Clients {
		if c.Deleted && now.Sub(time.Unix(0, c.Updated)) > tombstoneTTL {
			delete(s.Clients, ip)
		}
	}
	for n, c := range s.ACLs {
		if c.Deleted && now.Sub(time.Unix(0, c.Updated)) > tombstoneTTL {
			delete(s.ACLs, n)
		}
	}
}

// active zwraca hosty, które dołączyły i nie zostały usunięte.
func (s *State) active() []Host {
	var out []Host
	for id := 1; id <= maxHosts; id++ {
		if h, ok := s.Hosts[id]; ok && !h.Deleted && !h.Pending {
			out = append(out, h)
		}
	}
	return out
}

// freeID pomija tyle wolnych numerów, ile hostów publicznych jest przed zapraszającym,
// więc dwa hosty zapraszające w tej samej chwili nie wydadzą tego samego.
func (s *State) freeID(inviter int) (int, error) {
	skip := slices.IndexFunc(s.publicHosts(), func(h Host) bool { return h.ID == inviter })
	for id := 1; id <= maxHosts; id++ {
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

// leaseOf zwraca adres, który karta już ma w rejestrze.
func (s *State) leaseOf(key, network string) string {
	for ip, l := range s.Leases {
		if l.Key == key && !l.Deleted && poolOf(ip) == network {
			return ip
		}
	}
	return ""
}

func (s *State) freeFor(ip, key string) bool {
	l, ok := s.Leases[ip]
	return !ok || l.Deleted || l.Key == key
}

func poolOf(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	for name, p := range pools {
		if a.Compare(p.first) >= 0 && a.Compare(p.last) <= 0 {
			return name
		}
	}
	return ""
}

func toU32(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// alloc losuje wolny adres ze wspólnej puli całej sieci.
func (s *State) alloc(network, key string) (string, error) {
	p, ok := pools[network]
	if !ok {
		return "", fmt.Errorf("nieznana sieć %s", network)
	}
	lo, hi := toU32(p.first), toU32(p.last)
	for range 10000 {
		v := lo + rand.Uint32N(hi-lo+1)
		if v&255 == 0 || v&255 == 255 {
			continue
		}
		ip := netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}).String()
		if s.freeFor(ip, key) {
			return ip, nil
		}
	}
	return "", fmt.Errorf("brak wolnych adresów w sieci %s", network)
}

func writeJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(stateDir, name), data, 0o600)
}

// link wskazuje target pod ścieżką path i zastępuje to, co tam było.
func link(target, path string) error {
	if cur, err := os.Readlink(path); err == nil && cur == target {
		return nil
	}
	next := path + ".nowy"
	_ = os.Remove(next)
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, path)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func readJSON(name string, v any) error {
	data, err := os.ReadFile(filepath.Join(stateDir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// writeFile zapisuje atomowo, żeby przerwa w zasilaniu nie zostawiła połowy pliku.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync() // bez tego po utracie zasilania mogłaby wrócić stara wersja
}
