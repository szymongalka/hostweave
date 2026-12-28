// SPDX-License-Identifier: AGPL-3.0-or-later

// Package network brings WireGuard, GRE, BIRD and nftables in line with the model.
package network

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

// Ensure brings WireGuard, GRE, the firewall and BIRD in line with the registry.
// Calling it again changes nothing if nothing has changed.
func Ensure(l Local, st mesh.State, status map[int]mesh.Status) error {
	var errs []error
	try := func(_ string, err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	// The firewall goes first: it must work and revert trials even when WireGuard is broken.
	errs = append(errs, ensureFirewall(l.ID, st), system.Sysctl("net.ipv4.ip_forward", "1"))
	if !ready("wg0", wgAddr(l.ID)) {
		if err := EnsureWG(l.ID, l.PrivateKey); err != nil {
			return errors.Join(append(errs, err)...)
		}
	}
	if !system.LinkExists("mesh0") {
		try(system.Run("ip", "link", "add", "mesh0", "type", "dummy"))
	}
	if !ready("mesh0", mesh.HostIP(l.ID)+"/32") {
		try(system.Run("ip", "addr", "replace", mesh.HostIP(l.ID)+"/32", "dev", "mesh0"))
		try(system.Run("ip", "link", "set", "mesh0", "up"))
	}

	cur, err := Peers("wg0")
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	want, tunnels := map[string]bool{}, map[string]bool{}
	for id, h := range st.Hosts {
		if id == l.ID || h.Deleted || (h.Pending && (h.Inviter != l.ID || time.Now().Unix() > h.Expires)) {
			continue
		}
		want[h.PubKey] = true
		ep := choose(endpoints(l.ID, id, st, status), time.Now())
		// Two keys cannot share an address, so remove the old one first.
		for pub, p := range cur {
			if pub != h.PubKey && p.Allowed == mesh.UnderlayIP(id)+"/32" {
				try(system.Run("wg", "set", "wg0", "peer", pub, "remove"))
				delete(cur, pub)
			}
		}
		errs = append(errs, EnsurePeer(id, h.PubKey, ep, cur[h.PubKey]), names.problem(h.Endpoint))
		if h.Pending {
			continue
		}
		dev := fmt.Sprintf("gre-h%d", id)
		tunnels[dev] = true
		if !ready(dev, "") { // brought up last, so the next round finishes an interrupted setup
			if !system.LinkExists(dev) {
				try(system.Run("ip", "link", "add", dev, "type", "gre", "local", mesh.UnderlayIP(l.ID), "remote", mesh.UnderlayIP(id), "ttl", "64"))
			}
			_, err := system.Run("ip", "addr", "replace", mesh.TunnelIP(l.ID), "peer", mesh.TunnelIP(id)+"/32", "dev", dev)
			if err == nil {
				_, err = system.Run("ip", "link", "set", dev, "mtu", strconv.Itoa(mesh.InnerMTU), "up")
			}
			errs = append(errs, err)
		}
	}
	for pub := range cur {
		if !want[pub] {
			try(system.Run("wg", "set", "wg0", "peer", pub, "remove"))
		}
	}
	if ents, err := os.ReadDir("/sys/class/net"); err == nil {
		for _, e := range ents {
			if IsTunnel(e.Name()) && !tunnels[e.Name()] {
				try(system.Run("ip", "link", "del", e.Name()))
			}
		}
	}
	for n := range mesh.Pools {
		if system.LinkExists(n) {
			errs = append(errs, system.Sysctl("net.ipv4.conf."+n+".proxy_arp", "1"), system.Sysctl("net.ipv4.neigh."+n+".proxy_delay", "0"))
		}
	}
	errs = append(errs, ensureClients(l, st), ensureBird(l.ID, st))
	return system.Join(errs)
}

var tunnelRE = regexp.MustCompile(`^gre-h[0-9]+$`)

// IsTunnel reports whether the network interface is one of the tunnels to other hosts. Others may be called gre-home or gre-hq.
func IsTunnel(name string) bool { return tunnelRE.MatchString(name) }
