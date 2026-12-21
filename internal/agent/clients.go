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
	a.mu.Lock()
	defer a.mu.Unlock()
	var c mesh.Client
	if (r.Action == "add" || r.Action == "rekey") && len(a.state.PublicHosts()) == 0 {
		return c, errors.New("brak hosta publicznego, z którym klient mógłby się połączyć")
	}
	if r.Action == "add" {
		for _, o := range a.state.ClientList() {
			if o.Name == r.Name && o.User == r.User {
				return c, fmt.Errorf("klient %s już istnieje", o.Label())
			}
		}
		network, ip := mesh.InternalNet, r.IP
		if r.External {
			network = mesh.ExternalNet
		}
		if ip == "" {
			var err error
			if ip, err = a.state.AllocClient(network); err != nil {
				return c, err
			}
		}
		if mesh.ClientNet(ip) != network {
			return c, fmt.Errorf("adres musi należeć do %s", network)
		}
		if old, ok := a.state.Clients[ip]; ok && old.Deleted {
			// Host, który nie zna jeszcze usunięcia, przywróciłby stare urządzenie.
			return c, fmt.Errorf("adres %s należał do usuniętego klienta %s i jest zablokowany; wybierz inny", ip, old.Label())
		} else if ok {
			return c, fmt.Errorf("adres %s ma już klient %s", ip, old.Label())
		}
		now := mesh.Stamp(0)
		c = mesh.Client{IP: ip, Name: r.Name, User: r.User, PubKey: r.PubKey, Keepalive: r.Keepalive, Created: now, Updated: now}
	} else {
		var ok bool
		if c, ok = a.state.Clients[r.IP]; !ok || c.Deleted {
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
			return c, errors.New("nieznana akcja")
		}
		c.Updated = mesh.Stamp(c.Updated)
	}
	if err := mesh.ValidClient(c); err != nil {
		return c, err
	}
	for _, o := range a.state.ClientList() {
		if o.IP != c.IP && o.PubKey == c.PubKey {
			return c, errors.New("ten klucz ma już inny klient")
		}
	}
	a.state.Clients[c.IP] = c
	a.save()
	a.poke()
	return c, nil
}

// observe aktualizuje deklaracje po odczycie WireGuarda. Zwraca prawdę, gdy klient do nas przeszedł.
func observe(self int, stats map[string]mesh.ClientStat, now map[string]mesh.ClientStat, status map[int]mesh.Status) bool {
	moved := false
	for ip, n := range now {
		old, known := stats[ip]
		n.Claim = old.Claim
		switch {
		case !known: // start agenta: bez zgadywania, liczy się czas ostatniego połączenia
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

// trackClients ogłasza trasy klientów, którzy łączą się przez ten host.
func (a *Agent) trackClients() {
	for range time.Tick(time.Second) {
		a.setErr("klienci", a.trackOnce())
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
	a.mu.Lock()
	moved := observe(self, a.clients, now, a.status)
	if st, ok := a.status[self]; ok && moved { // reszta sieci ma się dowiedzieć od razu
		st.Clients, st.Seq = maps.Clone(a.clients), mesh.Stamp(st.Seq)
		a.status[self] = st
	}
	want := map[string]bool{}
	for ip, c := range a.clients {
		owner, _ := mesh.ClientOwner(ip, a.status)
		if owner == self && time.Since(time.Unix(c.Handshake, 0)) < mesh.ClientStale {
			want[ip] = true
		}
	}
	a.mu.Unlock()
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
			log.Printf("klient %s łączy się przez ten host", ip)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
