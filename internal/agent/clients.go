// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"strconv"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/system"
)

func (a *Agent) client(r api.ClientReq) (mesh.Client, error) {
	a.Lock()
	defer a.Unlock()
	var c mesh.Client
	if (r.Action == "add" || r.Action == "rekey") && len(a.State.PublicHosts()) == 0 {
		return c, errors.New("there is no public host for the client to connect to")
	}
	if r.Action == "add" {
		for _, o := range a.State.ClientList() {
			if o.Name == r.Name && o.User == r.User {
				return c, fmt.Errorf("client %s already exists", o.Label())
			}
		}
		network, ip := mesh.InternalNet, r.IP
		if r.External {
			network = mesh.ExternalNet
		}
		if ip == "" {
			var err error
			if ip, err = a.State.AllocClient(network); err != nil {
				return c, err
			}
		}
		if mesh.ClientNet(ip) != network {
			return c, fmt.Errorf("address must belong to %s", network)
		}
		if old, ok := a.State.Clients[ip]; ok && old.Deleted {
			// A host that does not know about the removal yet would restore the old device.
			return c, fmt.Errorf("address %s belonged to the removed client %s and is blocked; choose another", ip, old.Label())
		} else if ok {
			return c, fmt.Errorf("address %s is already used by client %s", ip, old.Label())
		}
		now := mesh.Stamp(0)
		c = mesh.Client{IP: ip, Name: r.Name, User: r.User, PubKey: r.PubKey, Keepalive: r.Keepalive, Created: now, Updated: now}
	} else {
		var ok bool
		if c, ok = a.State.Clients[r.IP]; !ok || c.Deleted {
			return c, errNoClient
		}
		switch r.Action {
		case "remove":
			c.Deleted = true
		case "enable":
			c.Disabled = false
		case "disable":
			c.Disabled = true
		case "rekey":
			c.PubKey = r.PubKey
		default:
			return c, errors.New("unknown action")
		}
		c.Updated = mesh.Stamp(c.Updated)
	}
	if err := mesh.ValidClient(c); err != nil {
		return c, err
	}
	for _, o := range a.State.ClientList() {
		if o.IP != c.IP && o.PubKey == c.PubKey {
			return c, errors.New("another client already uses this key")
		}
	}
	a.State.Clients[c.IP] = c
	a.Save()
	a.Poke()
	return c, nil
}

// observe updates the claims after reading WireGuard. It reports whether a client has moved to this host.
func observe(self int, stats map[string]mesh.ClientStat, now map[string]mesh.ClientStat, status map[int]mesh.Status) bool {
	moved := false
	for ip, n := range now {
		old, known := stats[ip]
		n.Claim = old.Claim
		switch {
		case !known: // agent start: no guessing, the last handshake counts
			n.Claim = n.Handshake
		case n.Handshake > old.Handshake:
			owner, top := mesh.ClientOwner(ip, status)
			if owner != self {
				n.Claim, moved = max(n.Handshake, top+1), true
			}
		}
		stats[ip] = n
	}
	for ip := range stats {
		if _, ok := now[ip]; !ok {
			delete(stats, ip)
		}
	}
	return moved
}

// ownRoutes returns the clients that connect through this host now. What it has just read counts, not its last report,
// which does not exist yet when the agent starts.
func ownRoutes(self int, clients map[string]mesh.ClientStat, status map[int]mesh.Status) map[string]bool {
	status = maps.Clone(status)
	status[self] = mesh.Status{Clients: clients}
	want := map[string]bool{}
	for ip, c := range clients {
		owner, _ := mesh.ClientOwner(ip, status)
		if owner == self && time.Since(time.Unix(c.Handshake, 0)) < mesh.ClientStale {
			want[ip] = true
		}
	}
	return want
}

// trackClients announces routes for clients connected through this host.
func (a *Agent) trackClients() {
	for range time.Tick(time.Second) {
		a.SetErr("clients", a.trackOnce())
	}
}

func (a *Agent) trackOnce() error {
	now := map[string]mesh.ClientStat{}
	if system.LinkExists(network.ClientDev) {
		peers, err := network.Peers(network.ClientDev)
		if err != nil {
			return err
		}
		for _, p := range peers {
			ip, _ := strings.CutSuffix(p.Allowed, "/32")
			hs := int64(0)
			if !p.Handshake.IsZero() {
				hs = p.Handshake.Unix()
			}
			now[ip] = mesh.ClientStat{Handshake: hs, Rx: p.Rx, Tx: p.Tx}
		}
	}
	self := a.Local.ID
	a.Lock()
	moved := observe(self, a.clients, now, a.Status)
	if st, ok := a.Status[self]; ok && moved { // the rest of the network should know at once
		st.Clients, st.Seq = maps.Clone(a.clients), mesh.Stamp(st.Seq)
		a.Status[self] = st
	}
	want := ownRoutes(self, a.clients, a.Status)
	a.Unlock()
	if moved {
		go a.gossip()
	}
	table, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return err
	}
	var errs []error
	for _, ip := range network.ClientRoutes(string(table)) {
		if want[ip] {
			delete(want, ip)
			continue
		}
		_, err := system.Run("ip", "route", "del", ip+"/32", "dev", network.ClientDev)
		errs = append(errs, err)
	}
	for ip := range want {
		_, err := system.Run("ip", "route", "replace", ip+"/32", "dev", network.ClientDev, "src", mesh.HostIP(self), "proto", strconv.Itoa(network.ClientProto))
		if err == nil {
			log.Printf("client %s connects through this host", ip)
		}
		errs = append(errs, err)
	}
	return system.Join(errs)
}
