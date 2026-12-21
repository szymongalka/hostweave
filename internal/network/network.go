// SPDX-License-Identifier: AGPL-3.0-or-later

// Package network doprowadza WireGuard, GRE, BIRD i nftables do stanu zgodnego z modelem.
package network

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

// Ensure doprowadza WireGuard, GRE, firewall i BIRD do stanu zgodnego z rejestrem.
// Wielokrotne wywołanie nic nie zmienia, jeśli nic się nie zmieniło.
func Ensure(l Local, st mesh.State, status map[int]mesh.Status) error {
	var errs []error
	try := func(_ string, err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	// Zapora idzie pierwsza: ma działać i cofać próby nawet przy zepsutym WireGuardzie.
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
		ep := h.Endpoint
		if ep == "" {
			ep = observedEndpoint(id, st, status)
		}
		// Dwa klucze nie mogą mieć tego samego adresu, więc stary usuwamy najpierw.
		for pub, p := range cur {
			if pub != h.PubKey && p.Allowed == mesh.UnderlayIP(id)+"/32" {
				try(system.Run("wg", "set", "wg0", "peer", pub, "remove"))
				delete(cur, pub)
			}
		}
		errs = append(errs, EnsurePeer(id, h.PubKey, ep, cur[h.PubKey]))
		if h.Pending {
			continue
		}
		dev := fmt.Sprintf("gre-h%d", id)
		tunnels[dev] = true
		if !ready(dev, "") { // włączamy na końcu, więc przerwane tworzenie dokończy następny obieg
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
			if strings.HasPrefix(e.Name(), "gre-h") && !tunnels[e.Name()] {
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
	return errors.Join(errs...)
}
