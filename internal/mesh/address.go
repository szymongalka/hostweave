// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"time"
)

const (
	WGPort         = 51820
	ClientPort     = 51821
	APIPort        = 7946
	MaxHosts       = 250
	MeshMTU        = 1304
	InnerMTU       = 1280
	Keepalive      = 5
	PhoneKeepalive = 25
	NetMain        = "net0"
	NetPub         = "pub0"
	Heartbeat      = 12 * time.Second // sign of life when nothing changes
	Silence        = 30 * time.Second // a host silent for longer is considered unavailable
	tombstoneTTL   = 30 * 24 * time.Hour
)

type pool struct {
	First, Last netip.Addr
	Gateway     string
	Mac         string
}

var Pools = map[string]pool{
	NetMain: {netip.MustParseAddr("100.72.1.0"), netip.MustParseAddr("100.95.255.254"), "100.72.0.1/10", "02:00:64:48:00:01"},
	NetPub:  {netip.MustParseAddr("172.16.1.0"), netip.MustParseAddr("172.16.255.254"), "172.16.0.1/16", "02:00:ac:10:00:01"},
}

func HostIP(id int) string { return fmt.Sprintf("100.64.0.%d", id) }

func UnderlayIP(id int) string { return fmt.Sprintf("169.254.0.%d", id) }

func TunnelIP(id int) string { return fmt.Sprintf("169.254.1.%d", id) }

func ASN(id int) int { return 4200000000 + id }

// LeaseOf returns the address the NIC already has in the registry.
func (s *State) LeaseOf(key, network string) string {
	for ip, l := range s.Leases {
		if l.Key == key && !l.Deleted && PoolOf(ip) == network {
			return ip
		}
	}
	return ""
}

func (s *State) FreeFor(ip, key string) bool {
	l, ok := s.Leases[ip]
	return !ok || l.Deleted || l.Key == key
}

func PoolOf(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	for name, p := range Pools {
		if a.Compare(p.First) >= 0 && a.Compare(p.Last) <= 0 {
			return name
		}
	}
	return ""
}

func toU32(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// Alloc picks a random free address from the pool shared by the network.
func (s *State) Alloc(network, key string) (string, error) {
	p, ok := Pools[network]
	if !ok {
		return "", fmt.Errorf("unknown network %s", network)
	}
	lo, hi := toU32(p.First), toU32(p.Last)
	for range 10000 {
		v := lo + rand.Uint32N(hi-lo+1)
		if v&255 == 0 || v&255 == 255 {
			continue
		}
		ip := netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}).String()
		if s.FreeFor(ip, key) {
			return ip, nil
		}
	}
	return "", fmt.Errorf("no free addresses in network %s", network)
}
