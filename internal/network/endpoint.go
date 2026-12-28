// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"hostweave/internal/mesh"
)

const (
	silent    = 3 * mesh.Keepalive * time.Second // a peer that sent nothing for so long needs another address
	tryFor    = 15 * time.Second                 // how long to try one address: a few WireGuard handshakes
	resolveIn = 5 * time.Second
	nameAge   = 30 * time.Second // how old the address of a name may be
)

// endpoints lists the addresses at which the host may answer, the most likely one first.
//
// A host behind NAT does not know its external address, but the hosts it talks to do. They publish it, so two hosts
// behind different NATs both learn where to send, and by sending at the same time they open the way for each other.
// The same goes for a public host whose address has changed. Hosts behind the same NAT see one external address,
// at which most routers do not let them reach each other, so they use the local one.
func endpoints(self, id int, st mesh.State, status map[int]mesh.Status) []string {
	var out []string
	add := func(ep string) {
		if ep != "" && !slices.Contains(out, ep) {
			out = append(out, ep)
		}
	}
	add(names.address(st.Hosts[id].Endpoint))
	if sameNAT(self, id, st, status) {
		add(status[id].Local)
	}
	add(observed(id, st, status, true, true))
	add(observed(id, st, status, true, false)) // the only one when all hosts are in one local network
	add(observed(id, st, status, false, true))
	return out
}

// choose tries the addresses in turn. The clock decides, so that both sides switch together.
func choose(eps []string, now time.Time) string {
	if len(eps) == 0 {
		return ""
	}
	return eps[now.Unix()/int64(tryFor.Seconds())%int64(len(eps))]
}

// observed returns the address of the host in the newest report of public hosts, or of those behind NAT. A host sees
// others in its own local network at private addresses, which mean nothing elsewhere, so these are asked for separately.
func observed(id int, st mesh.State, status map[int]mesh.Status, byPublic, publicAddr bool) string {
	best, bestSeq := "", int64(0)
	for _, h := range st.Active() {
		s := status[h.ID]
		if ep := s.Endpoints[id]; h.ID != id && (h.Endpoint != "") == byPublic && s.Seq > bestSeq && ep != "" && mesh.IsPublic(addr(ep)) == publicAddr {
			best, bestSeq = ep, s.Seq
		}
	}
	return best
}

// sameNAT reports whether some other host sees both at the same external address.
func sameNAT(self, id int, st mesh.State, status map[int]mesh.Status) bool {
	return slices.ContainsFunc(st.Active(), func(h mesh.Host) bool {
		a, b := addr(status[h.ID].Endpoints[self]), addr(status[h.ID].Endpoints[id])
		return h.ID != self && h.ID != id && a.IsValid() && a == b
	})
}

func addr(ep string) netip.Addr {
	ap, _ := netip.ParseAddrPort(ep)
	return ap.Addr()
}

// LocalEndpoint returns the address of this host in its own network, or nothing without a default route.
func LocalEndpoint() string {
	c, err := net.Dial("udp4", "192.0.2.1:9") // sends nothing, only picks the source address
	if err != nil {
		return ""
	}
	defer c.Close()
	ip := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr()
	return netip.AddrPortFrom(ip, mesh.WGPort).String()
}

// Resolve turns NAME:PORT into ADDRESS:PORT; an address stays as it is.
func Resolve(ep string) (string, error) {
	if ep == "" || addr(ep).IsValid() {
		return ep, nil
	}
	host, port, err := net.SplitHostPort(ep)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), resolveIn)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return "", err
	}
	if len(ips) == 0 {
		return "", errors.New("no address for " + host)
	}
	ip := ips[0]
	if i := slices.IndexFunc(ips, func(a netip.Addr) bool { return a.Unmap().Is4() }); i >= 0 {
		ip = ips[i]
	}
	return net.JoinHostPort(ip.Unmap().String(), port), nil
}

// names remembers the addresses of names. DNS may be slow or down, also because it runs in this network,
// so it is asked in the background and the last known address stays.
var names nameCache

type nameCache struct {
	mu    sync.Mutex
	known map[string]*name
}

type name struct {
	address string
	asked   time.Time
	busy    bool
}

func (c *nameCache) address(ep string) string {
	if ep == "" || addr(ep).IsValid() {
		return ep
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.known[ep]
	if n == nil {
		n = &name{}
		if c.known == nil {
			c.known = map[string]*name{}
		}
		c.known[ep] = n
	}
	if !n.busy && (n.address == "" || time.Since(n.asked) > nameAge) {
		n.busy = true
		go func() {
			a, err := Resolve(ep)
			c.mu.Lock()
			defer c.mu.Unlock()
			n.busy, n.asked = false, time.Now()
			if err == nil {
				n.address = a
			}
		}()
	}
	return n.address
}

// problem tells that a name has no address. The text is always the same, because every change of it goes to the other hosts.
func (c *nameCache) problem(ep string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.known[ep]; n == nil || n.asked.IsZero() || n.address != "" {
		return nil
	}
	host, _, _ := net.SplitHostPort(ep)
	return fmt.Errorf("cannot find the address of %s; check the name and the DNS on this host", host)
}

// hearing remembers when each peer last sent anything, because WireGuard only tells about handshakes,
// which are up to three minutes apart.
var hearing = ear{heard: map[string]sound{}}

type ear struct {
	mu    sync.Mutex
	heard map[string]sound
}

type sound struct {
	rx int64
	at time.Time
}

func (e *ear) last(p Peer, now time.Time) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, known := e.heard[p.pub]
	switch {
	case !known && now.Sub(p.Handshake) < 3*time.Minute: // after a start: the benefit of the doubt
		s = sound{p.Rx, now}
	case !known:
		s = sound{rx: p.Rx}
	case p.Rx == 0: // wg0 was created anew, and the peer has not answered at the address set then
		s = sound{}
	case p.Rx != s.rx:
		s = sound{p.Rx, now}
	}
	e.heard[p.pub] = s
	return s.at
}
