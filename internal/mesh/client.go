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

// Client is a user's device. The registry is keyed by address, so an address is unique in the network.
type Client struct {
	IP, Name, User, PubKey string
	Keepalive              int
	Disabled, Deleted      bool
	Created, Updated       int64
}

// Settings are shared by the whole network (the newer wins).
type Settings struct {
	DNS, Search []string
	Updated     int64
}

// ClientStat is a client as seen by one host.
// Claim grows when the client arrives from another host; the host with the highest one announces the route.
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
		return "external"
	}
	return "internal"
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
		return errors.New("client address is outside the pool")
	}
	if !LabelRE.MatchString(c.Name) || !LabelRE.MatchString(c.User) {
		return errors.New("client and user names may contain up to 32 lower case letters a-z, digits and hyphens, and must start and end with a letter or digit")
	}
	if c.Keepalive < 0 || c.Keepalive > 600 {
		return errors.New("keepalive must be between 0 and 600 s")
	}
	return ValidPeer(c.PubKey, "")
}

// mergeClient is commutative. When two different clients claim an address, the older one wins.
func mergeClient(a, b Client) Client {
	switch {
	case a.Created == b.Created && a.Deleted != b.Deleted: // a concurrent change does not undo a removal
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
	return "", errors.New("no free client addresses")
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

// ClientOwner returns the host the client connected through last, and its claim.
func ClientOwner(ip string, status map[int]Status) (owner int, claim int64) {
	for id, s := range status {
		c, ok := s.Clients[ip]
		if ok && c.Claim > 0 && (c.Claim > claim || (c.Claim == claim && id < owner)) {
			owner, claim = id, c.Claim
		}
	}
	return owner, claim
}
