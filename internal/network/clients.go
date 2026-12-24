// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

const (
	ClientDev   = "wgc0"
	ClientProto = 201 // how BIRD recognizes client routes
)

// ensureClients maintains the client interface on a public host.
func ensureClients(l Local, st mesh.State) error {
	if h := st.Hosts[l.ID]; h.Endpoint == "" || h.Deleted {
		if system.LinkExists(ClientDev) {
			_, err := system.Run("ip", "link", "del", ClientDev)
			return err
		}
		return nil
	}
	if !system.LinkExists(ClientDev) {
		if _, err := system.Run("ip", "link", "add", ClientDev, "type", "wireguard"); err != nil {
			return err
		}
	}
	if !ready(ClientDev, "") { // it is brought up last, so when it is up it is configured
		if _, err := system.RunIn(5*time.Second, l.PrivateKey+"\n", "wg", "set", ClientDev, "listen-port", strconv.Itoa(mesh.ClientPort), "private-key", "/dev/stdin"); err != nil {
			return err
		}
		if _, err := system.Run("ip", "link", "set", ClientDev, "mtu", strconv.Itoa(mesh.InnerMTU), "up"); err != nil {
			return err
		}
	}
	cur, err := Peers(ClientDev)
	if err != nil {
		return err
	}
	want := map[string]string{}
	for _, c := range st.ClientList() {
		if !c.Disabled {
			want[c.PubKey] = c.IP + "/32"
		}
	}
	var errs []error
	for pub := range cur { // remove first: a new key may take over the address of an old one
		if _, ok := want[pub]; !ok {
			_, err := system.Run("wg", "set", ClientDev, "peer", pub, "remove")
			errs = append(errs, err)
		}
	}
	for pub, ip := range want {
		if cur[pub].Allowed != ip {
			_, err := system.Run("wg", "set", ClientDev, "peer", pub, "allowed-ips", ip)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ClientRoutes picks client routes from /proc/net/route, where addresses are hexadecimal in reverse byte order.
func ClientRoutes(table string) []string {
	var out []string
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != ClientDev {
			continue
		}
		if v, err := strconv.ParseUint(f[1], 16, 32); err == nil {
			out = append(out, netip.AddrFrom4([4]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}).String())
		}
	}
	return out
}
