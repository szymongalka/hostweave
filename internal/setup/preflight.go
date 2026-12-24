// SPDX-License-Identifier: AGPL-3.0-or-later

package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/system"
)

// preflight finds things that hostweave could break, before installing.
func preflight() error {
	if os.Geteuid() != 0 {
		return errors.New("run as root")
	}
	var bad []string
	for _, c := range []string{"ip", "wg", "nft", "bird", "birdc", "incus", "systemctl"} {
		if _, err := exec.LookPath(c); err != nil {
			bad = append(bad, fmt.Sprintf("missing program %s", c))
		}
	}
	_, active := system.Run("systemctl", "is-active", "--quiet", "frr")
	_, enabled := system.Run("systemctl", "is-enabled", "--quiet", "frr")
	if active == nil || enabled == nil {
		bad = append(bad, "FRR is enabled and conflicts with BIRD on the BGP port")
	}
	own := []string{"wg0", network.ClientDev, "mesh0", mesh.NetMain, mesh.NetPub}
	if out, err := system.Run("ip", "-j", "-4", "route", "show", "table", "all"); err == nil {
		var rs []struct{ Dst, Dev string }
		_ = json.Unmarshal([]byte(out), &rs)
		for _, r := range rs {
			if slices.Contains(own, r.Dev) || strings.HasPrefix(r.Dev, "gre-h") || r.Dst == "default" || r.Dst == "169.254.0.0/16" { // the avahi route is less specific than ours
				continue
			}
			dst := r.Dst
			if !strings.Contains(dst, "/") {
				dst += "/32"
			}
			p, err := netip.ParsePrefix(dst)
			if err != nil {
				continue
			}
			for _, x := range []string{"100.64.0.0/10", "172.16.0.0/16", "169.254.0.0/23"} {
				if p.Bits() > 0 && p.Overlaps(netip.MustParsePrefix(x)) {
					bad = append(bad, fmt.Sprintf("route %s (%s) conflicts with %s", r.Dst, r.Dev, x))
				}
			}
		}
	}
	links, _ := net.Interfaces()
	for _, l := range links {
		if l.Name == "wg0" || l.Name == "mesh0" || l.Name == network.ClientDev || strings.HasPrefix(l.Name, "gre-h") {
			bad = append(bad, fmt.Sprintf("interface %s already exists", l.Name))
		}
	}
	for _, port := range []int{mesh.WGPort, mesh.ClientPort} {
		c, err := net.ListenPacket("udp", fmt.Sprintf(":%d", port))
		if err != nil {
			bad = append(bad, fmt.Sprintf("UDP port %d is in use", port))
			continue
		}
		c.Close()
	}
	for _, port := range []int{179, mesh.APIPort} { // 179 is BGP
		l, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
		if err != nil {
			bad = append(bad, fmt.Sprintf("TCP port %d is in use", port))
			continue
		}
		l.Close()
	}
	for name, p := range mesh.Pools {
		var cur struct{ Config map[string]string }
		if incus.Call("GET", "/1.0/networks/"+name, nil, &cur) == nil && cur.Config["ipv4.address"] != p.Gateway {
			bad = append(bad, fmt.Sprintf("Incus already has another network named %s", name))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("cannot install:\n  - %s", strings.Join(bad, "\n  - "))
	}
	return incus.Supported()
}
