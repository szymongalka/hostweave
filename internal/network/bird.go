// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

const (
	birdConf = system.Root + "/etc/bird.conf"
	BirdLink = "/etc/bird/bird.conf"
)

const birdMark = "# Managed by hostweave"

func birdConfig(id int, st mesh.State) string {
	var b strings.Builder
	fmt.Fprintf(&b, `%s - manual changes will be overwritten.
log syslog all;
router id %[2]s;
define INST = [ 100.72.0.0/13{32,32}, 100.80.0.0/12{32,32}, 172.16.0.0/16{32,32} ];
define MESH = [ 100.64.0.0/10{32,32}, 172.16.0.0/16{32,32} ];
protocol device {}
protocol direct own { ipv4; interface "mesh0"; }
protocol kernel { learn; ipv4 { import filter {
  if krt_source = %[4]d && net ~ [ 100.96.0.0/11{32,32} ] then { preference = 200; accept; } reject; }; export filter {
  if source != RTS_BGP || proto = "incus" then reject;
  krt_prefsrc = %[2]s; accept; }; }; }
protocol bfd { interface "gre-*" { interval 1 s; multiplier 3; }; }
protocol bgp incus { local %[2]s as %[3]d; neighbor %[2]s port 1790 as %[3]d; multihop; strict bind;
  connect retry time 5; error wait time 2, 10;
  ipv4 { import filter { if net !~ INST then reject;
    if net ~ 172.16.0.0/16 then ifname = "pub0"; else ifname = "net0"; accept; }; export none; }; }
template bgp mesh { strict bind; direct; hold time 9; keepalive time 3; connect retry time 5; error wait time 2, 10; bfd;
  ipv4 { import where net ~ MESH; export where net ~ MESH; next hop self; }; }
`, birdMark, mesh.HostIP(id), mesh.ASN(id), ClientProto)
	for _, h := range st.Active() {
		if h.ID != id {
			fmt.Fprintf(&b, "protocol bgp h%[1]d from mesh { local %[2]s as %[3]d; neighbor %[4]s as %[5]d; interface \"gre-h%[1]d\"; }\n",
				h.ID, mesh.TunnelIP(id), mesh.ASN(id), mesh.TunnelIP(h.ID), mesh.ASN(h.ID))
		}
	}
	return b.String()
}

var birdReload = true // also after start, since the previous process may not have got to it

func ensureBird(id int, st mesh.State) error {
	want := birdConfig(id, st)
	if old, _ := os.ReadFile(birdConf); string(old) != want {
		// Check the syntax on a copy, so that an error leaves the running configuration alone.
		next := birdConf + ".new"
		if err := os.WriteFile(next, []byte(want), 0o644); err != nil {
			return err
		}
		if _, err := system.Run("bird", "-p", "-c", next); err != nil {
			return err
		}
		if err := os.Rename(next, birdConf); err != nil {
			return err
		}
		birdReload = true
	}
	if cur, _ := os.Readlink(BirdLink); cur != birdConf {
		if bak := BirdLink + ".before-hostweave"; !system.Exists(bak) && system.Exists(BirdLink) {
			if err := os.Rename(BirdLink, bak); err != nil {
				return err
			}
		}
		if err := system.Link(birdConf, BirdLink); err != nil {
			return err
		}
		birdReload = true
	}
	if birdReload {
		if _, err := system.Run("systemctl", "is-active", "--quiet", "bird"); err != nil {
			return nil // it reads the file when it starts
		}
		if _, err := system.Run("birdc", "configure"); err != nil {
			return err
		}
		birdReload = false
	}
	return nil
}

// KeepBird starts BIRD again when it has stopped; without it the host loses its routes to the others.
// Only the agent may call it: BIRD waits for net-up, so starting it from there would never finish.
func KeepBird() error {
	if _, err := system.Run("systemctl", "is-active", "--quiet", "bird"); err == nil {
		return nil
	}
	if _, err := system.Run("systemctl", "start", "bird"); err != nil {
		return err
	}
	log.Print("BIRD was not running, started it again")
	return nil
}

func Paths() map[int]int {
	out, err := system.Run("ip", "-j", "-4", "route", "show", "proto", "bird")
	var rs []struct{ Dst, Dev string }
	res := map[int]int{}
	if err != nil || json.Unmarshal([]byte(out), &rs) != nil {
		return res
	}
	for _, r := range rs {
		var id, via int
		if n, _ := fmt.Sscanf(r.Dst, "100.64.0.%d", &id); n != 1 {
			continue
		}
		if n, _ := fmt.Sscanf(r.Dev, "gre-h%d", &via); n == 1 {
			res[id] = via
		}
	}
	return res
}
