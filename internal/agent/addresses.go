// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/version"
)

// addresses keeps every NIC pinned to an address unique in the whole network.
func (a *Agent) addresses() []mesh.Instance {
	insts, err := incus.Instances()
	a.setErr("incus", err)
	if err != nil {
		return nil // without the instance list no address may be released
	}
	self := a.Local.ID
	type pin struct {
		in      mesh.Instance
		dev, ip string
	}
	var pins, open []pin
	mine := map[string]string{} // MAC -> address
	a.mu.Lock()
	for i := range insts {
		for j := range insts[i].Nics {
			n := &insts[i].Nics[j]
			if n.MAC == "" {
				continue
			}
			ip := n.IP
			if ip == "" && n.Current != "" && a.state.FreeFor(n.Current, n.MAC) {
				ip = n.Current
			}
			lease := a.state.LeaseOf(n.MAC, n.Network)
			if ip == "" && n.Current == "" {
				// It is to get an address from DHCP, also when stopped, because Incus says so until the start ends.
				// Another address, also from the lease, would work only after a restart, and saving it could block the start.
				mine[n.MAC] = lease
				continue
			}
			if ip == "" {
				ip = lease
			}
			if ip == "" || mesh.PoolOf(ip) != n.Network || !a.state.FreeFor(ip, n.MAC) {
				old := ip
				if ip, err = a.state.Alloc(n.Network, n.MAC); err != nil {
					log.Print(err)
					continue
				}
				if old != "" {
					log.Printf("%s: address %s is taken or outside the pool, assigning %s", insts[i].Name, old, ip)
				}
			}
			l, had := a.state.Leases[ip]
			had = had && !l.Deleted && l.Key == n.MAC
			if had && l.Host != self && a.holds(l.Host, n.MAC) {
				mine[n.MAC] = ip // move in progress: the previous host still holds the lease
				continue
			}
			if !had || l.Host != self || l.Name != insts[i].Name || l.Project != insts[i].Project {
				nl := mesh.Lease{IP: ip, Key: n.MAC, Name: insts[i].Name, Project: insts[i].Project, Host: self, Created: l.Created, Over: l.Over, Updated: mesh.Stamp(l.Updated)}
				if !had {
					nl.Created, nl.Over = nl.Updated, l.Updated
				}
				a.state.Leases[ip] = nl
			}
			mine[n.MAC] = ip
			if n.IP != ip {
				pins = append(pins, pin{insts[i], n.Device, ip})
				n.IP = ip
			}
			if n.NeedsFilter(insts[i].Status == "Stopped") {
				open = append(open, pin{insts[i], n.Device, ip})
			}
		}
	}
	for ip, l := range a.state.Leases {
		if l.Host == self && !l.Deleted && mine[l.Key] != ip {
			l.Deleted, l.Updated = true, mesh.Stamp(l.Updated)
			a.state.Leases[ip] = l
		}
	}
	a.state.Prune(time.Now())
	a.save()
	a.mu.Unlock()
	var perr error
	for _, p := range pins {
		if err := incus.SetNIC(p.in, p.dev, incus.AddressKey, p.ip); err != nil {
			perr = errors.Join(perr, fmt.Errorf("%s: %w", p.in.Name, err))
		} else {
			log.Printf("%s: pinned address %s", p.in.Name, p.ip)
		}
	}
	a.setErr("addresses", perr)
	var ferr error
	for _, p := range open {
		if err := incus.SetNIC(p.in, p.dev, incus.FilterKey, "true"); err != nil {
			ferr = errors.Join(ferr, fmt.Errorf("%s: %w", p.in.Name, err))
		}
	}
	a.setErr("address-filter", ferr)
	return insts
}

// holds reports whether a fresh status of the host still shows a NIC with this MAC. It needs a.mu.
func (a *Agent) holds(host int, mac string) bool {
	if time.Since(a.seen[host]) > mesh.Silence {
		return false
	}
	for _, in := range a.status[host].Instances {
		for _, n := range in.Nics {
			if n.MAC == mac {
				return true
			}
		}
	}
	return false
}

func (a *Agent) publish() {
	peers, _ := network.Peers("wg0")
	st := mesh.Status{Endpoints: map[int]string{}, Paths: network.Paths(), Local: network.LocalEndpoint(), Version: version.String()}
	a.mu.Lock()
	defer a.mu.Unlock()
	st.Instances, st.Certs = a.insts, a.certs
	for id, h := range a.state.Hosts {
		if p, ok := peers[h.PubKey]; ok && p.Alive() {
			st.Endpoints[id] = p.Endpoint
		}
	}
	a.jobs = slices.DeleteFunc(a.jobs, func(j mesh.Job) bool { return j.Done && time.Now().Unix()-j.Started > 3600 })
	st.Jobs = slices.Clone(a.jobs)
	st.Policy = a.applied
	st.Clients = maps.Clone(a.clients)
	for _, k := range slices.Sorted(maps.Keys(a.errs)) {
		st.Errors = append(st.Errors, a.errs[k])
	}
	st.Seq = mesh.Stamp(a.status[a.Local.ID].Seq)
	a.status[a.Local.ID] = st
	a.seen[a.Local.ID] = time.Now()
}
