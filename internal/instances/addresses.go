// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"errors"
	"fmt"
	"log"
	"time"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
)

// addresses keeps every NIC pinned to an address unique in the whole network.
func (k *Keeper) addresses() []mesh.Instance {
	insts, err := incus.Instances()
	k.SetErr("incus", err)
	if err != nil {
		return nil // without the instance list no address may be released
	}
	pins, open := k.assign(insts)
	var perr error
	for _, p := range pins {
		if err := incus.SetNIC(p.in, p.dev, incus.AddressKey, p.ip); err != nil {
			perr = errors.Join(perr, fmt.Errorf("%s: %w", p.in.Name, err))
		} else {
			log.Printf("%s: pinned address %s", p.in.Name, p.ip)
		}
	}
	k.SetErr("addresses", perr)
	var ferr error
	for _, p := range open {
		if err := incus.SetNIC(p.in, p.dev, incus.FilterKey, "true"); err != nil {
			ferr = errors.Join(ferr, fmt.Errorf("%s: %w", p.in.Name, err))
		}
	}
	k.SetErr("address-filter", ferr)
	return insts
}

type pin struct {
	in      mesh.Instance
	dev, ip string
}

// assign brings the leases in line with the instances. It returns the NICs that need their address saved in Incus,
// and those that can still use the address of another instance.
func (k *Keeper) assign(insts []mesh.Instance) (pins, open []pin) {
	self := k.Self
	type nic struct{ mac, network string }
	mine := map[nic]string{} // the address of each NIC; two on separate networks may have the same MAC
	k.Lock()
	defer k.Unlock()
	for i := range insts {
		for j := range insts[i].Nics {
			n := &insts[i].Nics[j]
			if n.MAC == "" {
				continue
			}
			ip := n.IP
			if ip == "" && n.Current != "" && k.State.FreeFor(n.Current, n.MAC) {
				ip = n.Current
			}
			lease := k.State.LeaseOf(n.MAC, n.Network)
			if ip == "" && n.Current == "" {
				// It is to get an address from DHCP, also when stopped, because Incus says so until the start ends.
				// Another address, also from the lease, would work only after a restart, and saving it could block the start.
				mine[nic{n.MAC, n.Network}] = lease
				continue
			}
			if ip == "" {
				ip = lease
			}
			if ip == "" || mesh.PoolOf(ip) != n.Network || !k.State.FreeFor(ip, n.MAC) {
				var err error
				old := ip
				if ip, err = k.State.Alloc(n.Network, n.MAC); err != nil {
					log.Print(err)
					continue
				}
				if old != "" {
					log.Printf("%s: address %s is taken or outside the pool, assigning %s", insts[i].Name, old, ip)
				}
			}
			l, had := k.State.Leases[ip]
			had = had && !l.Deleted && l.Key == n.MAC
			if had && l.Host != self && k.holds(l.Host, n.MAC) {
				mine[nic{n.MAC, n.Network}] = ip // move in progress: the previous host still holds the lease
				continue
			}
			if !had || l.Host != self || l.Name != insts[i].Name || l.Project != insts[i].Project {
				nl := mesh.Lease{IP: ip, Key: n.MAC, Name: insts[i].Name, Project: insts[i].Project, Host: self, Created: l.Created, Over: l.Over, Updated: mesh.Stamp(l.Updated)}
				if !had {
					nl.Created, nl.Over = nl.Updated, l.Updated
				}
				k.State.Leases[ip] = nl
			}
			mine[nic{n.MAC, n.Network}] = ip
			if n.IP != ip {
				pins = append(pins, pin{insts[i], n.Device, ip})
				n.IP = ip
			}
			if n.NeedsFilter(insts[i].Status == "Stopped") {
				open = append(open, pin{insts[i], n.Device, ip})
			}
		}
	}
	for ip, l := range k.State.Leases {
		if l.Host == self && !l.Deleted && mine[nic{l.Key, mesh.PoolOf(ip)}] != ip {
			l.Deleted, l.Updated = true, mesh.Stamp(l.Updated)
			k.State.Leases[ip] = l
		}
	}
	k.State.Prune(time.Now())
	k.Save()
	return pins, open
}

// holds reports whether a fresh status of the host still shows a NIC with this MAC. It needs the lock.
func (k *Keeper) holds(host int, mac string) bool {
	if time.Since(k.Seen[host]) > mesh.Silence {
		return false
	}
	for _, in := range k.Status[host].Instances {
		for _, n := range in.Nics {
			if n.MAC == mac {
				return true
			}
		}
	}
	return false
}
