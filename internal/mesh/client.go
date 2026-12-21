// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"errors"
	"math/rand/v2"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Client to urządzenie użytkownika. Kluczem w rejestrze jest adres, więc nie powtórzy się w sieci.
type Client struct {
	IP, Name, User, PubKey string
	Keepalive              int
	Disabled, Deleted      bool
	Created, Updated       int64
}

// Settings to ustawienia wspólne dla całej sieci (wygrywa nowsze).
type Settings struct {
	DNS, Search []string
	Updated     int64
}

// ClientStat to stan klienta widziany przez jeden host.
// Claim rośnie, gdy klient przychodzi z innego hosta; trasę ogłasza host z najwyższym.
type ClientStat struct{ Claim, Handshake, Rx, Tx int64 }

const (
	ClientStale = 190 * time.Second
	InternalNet = "100.96.0.0/12"
	ExternalNet = "100.112.0.0/12"
)

var (
	LabelRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
	DomainRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9-]{2,}$`)
)

func (c Client) Label() string { return c.User + "/" + c.Name }

func (c Client) external() bool { return ClientNet(c.IP) == ExternalNet }

func (c Client) Group() string {
	if c.external() {
		return "zewnętrzny"
	}
	return "wewnętrzny"
}

func ClientNet(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	for _, n := range []string{InternalNet, ExternalNet} {
		if netip.MustParsePrefix(n).Contains(a) {
			return n
		}
	}
	return ""
}

func ValidClient(c Client) error {
	if ClientNet(c.IP) == "" {
		return errors.New("adres klienta jest spoza puli")
	}
	if !LabelRE.MatchString(c.Name) || !LabelRE.MatchString(c.User) {
		return errors.New("nazwa klienta i użytkownika: małe litery bez polskich znaków, cyfry i myślniki")
	}
	if c.Keepalive < 0 || c.Keepalive > 600 {
		return errors.New("keepalive musi mieścić się w zakresie 0-600 s")
	}
	return ValidPeer(c.PubKey, "")
}

// mergeClient jest przemienne. O adres dwóch różnych klientów wygrywa starszy.
func mergeClient(a, b Client) Client {
	switch {
	case a.Created == b.Created && a.Deleted != b.Deleted: // usunięcia nie cofa równoczesna zmiana
		if a.Deleted {
			return a
		}
		return b
	case a.Created == b.Created || (a.Deleted && b.Deleted):
		return newer(a, b, a.Updated, b.Updated)
	case b.Deleted:
		return a
	case a.Deleted || b.Created < a.Created:
		return b
	}
	return a
}

func (s *State) AllocClient(network string) (string, error) {
	p := netip.MustParsePrefix(network)
	lo := toU32(p.Addr())
	for range 10000 {
		v := lo + rand.Uint32N(1<<(32-p.Bits()))
		if v&255 == 0 || v&255 == 255 {
			continue
		}
		ip := netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}).String()
		if _, ok := s.Clients[ip]; !ok {
			return ip, nil
		}
	}
	return "", errors.New("brak wolnych adresów dla klientów")
}

func (s *State) ClientList() []Client {
	var out []Client
	for _, c := range s.Clients {
		if !c.Deleted {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Client) int { return strings.Compare(a.Label()+" "+a.IP, b.Label()+" "+b.IP) })
	return out
}

func (s *State) PublicHosts() []Host {
	return slices.DeleteFunc(s.Active(), func(h Host) bool { return h.Endpoint == "" })
}

// ClientOwner zwraca host, przez który klient łączy się ostatnio, i jego deklarację.
func ClientOwner(ip string, status map[int]Status) (owner int, claim int64) {
	for id, s := range status {
		c, ok := s.Clients[ip]
		if ok && c.Claim > 0 && (c.Claim > claim || (c.Claim == claim && id < owner)) {
			owner, claim = id, c.Claim
		}
	}
	return owner, claim
}
