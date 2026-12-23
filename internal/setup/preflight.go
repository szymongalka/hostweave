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

// preflight wykrywa przed instalacją rzeczy, które hostweave mógłby zepsuć.
func preflight() error {
	if os.Geteuid() != 0 {
		return errors.New("uruchom jako root")
	}
	var bad []string
	for _, c := range []string{"ip", "wg", "nft", "bird", "birdc", "incus", "systemctl"} {
		if _, err := exec.LookPath(c); err != nil {
			bad = append(bad, "brak programu "+c)
		}
	}
	_, active := system.Run("systemctl", "is-active", "--quiet", "frr")
	_, enabled := system.Run("systemctl", "is-enabled", "--quiet", "frr")
	if active == nil || enabled == nil {
		bad = append(bad, "jest włączony FRR, który koliduje z BIRD na porcie BGP")
	}
	own := []string{"wg0", network.ClientDev, "mesh0", mesh.NetMain, mesh.NetPub}
	if out, err := system.Run("ip", "-j", "-4", "route", "show", "table", "all"); err == nil {
		var rs []struct{ Dst, Dev string }
		_ = json.Unmarshal([]byte(out), &rs)
		for _, r := range rs {
			if slices.Contains(own, r.Dev) || strings.HasPrefix(r.Dev, "gre-h") || r.Dst == "default" || r.Dst == "169.254.0.0/16" { // trasa avahi jest ogólniejsza od naszej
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
					bad = append(bad, fmt.Sprintf("trasa %s (%s) koliduje z %s", r.Dst, r.Dev, x))
				}
			}
		}
	}
	links, _ := net.Interfaces()
	for _, l := range links {
		if l.Name == "wg0" || l.Name == "mesh0" || l.Name == network.ClientDev || strings.HasPrefix(l.Name, "gre-h") {
			bad = append(bad, "interfejs "+l.Name+" już istnieje")
		}
	}
	for _, port := range []int{mesh.WGPort, mesh.ClientPort} {
		c, err := net.ListenPacket("udp", fmt.Sprintf(":%d", port))
		if err != nil {
			bad = append(bad, fmt.Sprintf("port UDP %d jest zajęty", port))
			continue
		}
		c.Close()
	}
	for _, port := range []int{179, mesh.APIPort} { // na 179 słucha BGP
		l, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
		if err != nil {
			bad = append(bad, fmt.Sprintf("port TCP %d jest zajęty", port))
			continue
		}
		l.Close()
	}
	for name, p := range mesh.Pools {
		var cur struct{ Config map[string]string }
		if incus.Call("GET", "/1.0/networks/"+name, nil, &cur) == nil && cur.Config["ipv4.address"] != p.Gateway {
			bad = append(bad, "Incus ma już inną sieć o nazwie "+name)
		}
	}
	if len(bad) > 0 {
		return errors.New("nie mogę zainstalować:\n  - " + strings.Join(bad, "\n  - "))
	}
	return incus.Supported()
}
