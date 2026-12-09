// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Local to ustawienia tylko tego hosta; nie są replikowane.
type Local struct {
	ID         int
	PrivateKey string
	Secret     string // wspólny sekret agentów
}

const birdConf = "/etc/bird/bird.conf"
const birdMark = "# Zarządzane przez hostweave"

func runIn(d time.Duration, stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.WaitDelay = 2 * time.Second
	c.Stdin = strings.NewReader(stdin)
	c.Env = append(os.Environ(), "LC_ALL=C", "INCUS_CONF="+stateDir+"/incus")
	var out, serr bytes.Buffer
	c.Stdout, c.Stderr = &out, &serr
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(serr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("%s: %s", name, msg)
	}
	return out.String(), nil
}

func run(name string, args ...string) (string, error) {
	return runIn(15*time.Second, "", name, args...)
}

func genKey() (priv, pub string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	e := base64.StdEncoding.EncodeToString
	return e(k.Bytes()), e(k.PublicKey().Bytes()), nil
}

func linkExists(name string) bool { _, err := os.Stat("/sys/class/net/" + name); return err == nil }

// ready mówi, czy interfejs jest włączony i ma ten adres; pusty addr pomija adres.
func ready(dev, addr string) bool {
	i, err := net.InterfaceByName(dev)
	if err != nil || i.Flags&net.FlagUp == 0 {
		return false
	}
	addrs, _ := i.Addrs()
	return addr == "" || slices.ContainsFunc(addrs, func(a net.Addr) bool { return a.String() == addr })
}

func sysctl(key, val string) error {
	path := "/proc/sys/" + strings.ReplaceAll(key, ".", "/")
	if cur, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(cur)) == val {
		return nil
	}
	return os.WriteFile(path, []byte(val), 0o644)
}

type wgPeer struct {
	pub, endpoint, allowed, keepalive string
	handshake                         time.Time
	rx, tx                            int64
}

func (p wgPeer) fresh() bool { return time.Since(p.handshake) < 180*time.Second }

func wgPeers(dev string) (map[string]wgPeer, error) {
	out, err := run("wg", "show", dev, "dump")
	if err != nil {
		return nil, err
	}
	res := map[string]wgPeer{}
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if i == 0 || len(f) < 8 {
			continue
		}
		p := wgPeer{pub: f[0], allowed: f[3], keepalive: f[7]}
		if f[2] != "(none)" {
			p.endpoint = f[2]
		}
		if s, _ := strconv.ParseInt(f[4], 10, 64); s > 0 {
			p.handshake = time.Unix(s, 0)
		}
		p.rx, _ = strconv.ParseInt(f[5], 10, 64)
		p.tx, _ = strconv.ParseInt(f[6], 10, 64)
		res[p.pub] = p
	}
	return res, nil
}

// wgAddr obejmuje wszystkie hosty, więc jądro samo utrzymuje trasę do nich przez wg0.
func wgAddr(id int) string { return underlayIP(id) + "/24" }

func ensureWG(id int, priv string) error {
	if !linkExists("wg0") {
		if _, err := run("ip", "link", "add", "wg0", "type", "wireguard"); err != nil {
			return err
		}
	}
	if _, err := runIn(5*time.Second, priv+"\n", "wg", "set", "wg0", "listen-port", strconv.Itoa(wgPort), "private-key", "/dev/stdin"); err != nil {
		return err
	}
	if _, err := run("ip", "addr", "replace", wgAddr(id), "dev", "wg0"); err != nil {
		return err
	}
	_, err := run("ip", "link", "set", "wg0", "mtu", strconv.Itoa(meshMTU), "up")
	return err
}

func ensurePeer(id int, pub, endpoint string, cur wgPeer) error {
	args := []string{"set", "wg0", "peer", pub}
	n := len(args)
	if cur.allowed != underlayIP(id)+"/32" {
		args = append(args, "allowed-ips", underlayIP(id)+"/32")
	}
	if cur.keepalive != strconv.Itoa(keepalive) {
		args = append(args, "persistent-keepalive", strconv.Itoa(keepalive))
	}
	if endpoint != "" && !cur.fresh() && cur.endpoint != endpoint {
		args = append(args, "endpoint", endpoint)
	}
	if len(args) == n {
		return nil
	}
	_, err := run("wg", args...)
	return err
}

// ensureNetwork doprowadza WireGuard, GRE, firewall i BIRD do stanu zgodnego z rejestrem.
// Wielokrotne wywołanie nic nie zmienia, jeśli nic się nie zmieniło.
func ensureNetwork(l Local, st State, status map[int]Status) error {
	var errs []error
	try := func(_ string, err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	// Zapora idzie pierwsza: ma działać i cofać próby nawet przy zepsutym WireGuardzie.
	errs = append(errs, ensureFirewall(l.ID, st), sysctl("net.ipv4.ip_forward", "1"))
	if !ready("wg0", wgAddr(l.ID)) {
		if err := ensureWG(l.ID, l.PrivateKey); err != nil {
			return errors.Join(append(errs, err)...)
		}
	}
	if !linkExists("mesh0") {
		try(run("ip", "link", "add", "mesh0", "type", "dummy"))
	}
	if !ready("mesh0", hostIP(l.ID)+"/32") {
		try(run("ip", "addr", "replace", hostIP(l.ID)+"/32", "dev", "mesh0"))
		try(run("ip", "link", "set", "mesh0", "up"))
	}

	cur, err := wgPeers("wg0")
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
			if pub != h.PubKey && p.allowed == underlayIP(id)+"/32" {
				try(run("wg", "set", "wg0", "peer", pub, "remove"))
				delete(cur, pub)
			}
		}
		errs = append(errs, ensurePeer(id, h.PubKey, ep, cur[h.PubKey]))
		if h.Pending {
			continue
		}
		dev := fmt.Sprintf("gre-h%d", id)
		tunnels[dev] = true
		if !linkExists(dev) {
			try(run("ip", "link", "add", dev, "type", "gre", "local", underlayIP(l.ID), "remote", underlayIP(id), "ttl", "64"))
			try(run("ip", "addr", "replace", tunnelIP(l.ID), "peer", tunnelIP(id)+"/32", "dev", dev))
			try(run("ip", "link", "set", dev, "mtu", strconv.Itoa(innerMTU), "up"))
		}
	}
	for pub := range cur {
		if !want[pub] {
			try(run("wg", "set", "wg0", "peer", pub, "remove"))
		}
	}
	if ents, err := os.ReadDir("/sys/class/net"); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), "gre-h") && !tunnels[e.Name()] {
				try(run("ip", "link", "del", e.Name()))
			}
		}
	}
	for n := range pools {
		if linkExists(n) {
			errs = append(errs, sysctl("net.ipv4.conf."+n+".proxy_arp", "1"), sysctl("net.ipv4.neigh."+n+".proxy_delay", "0"))
		}
	}
	errs = append(errs, ensureClients(l, st), ensureBird(l.ID, st))
	return errors.Join(errs...)
}

// observedEndpoint zwraca zewnętrzny adres hosta za NAT widziany przez host publiczny.
func observedEndpoint(id int, st State, status map[int]Status) string {
	best, bestSeq := "", int64(0)
	for _, h := range st.active() {
		if s := status[h.ID]; h.Endpoint != "" && s.Endpoints[id] != "" && s.Seq > bestSeq {
			best, bestSeq = s.Endpoints[id], s.Seq
		}
	}
	return best
}

// uplinks zwraca karty wszystkich domyślnych tras IPv4 i IPv6, czyli stronę internetu.
func uplinks() []string {
	var nics []string
	v4, _ := os.ReadFile("/proc/net/route")
	for l := range strings.Lines(string(v4)) {
		if f := strings.Fields(l); len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" {
			nics = append(nics, f[0])
		}
	}
	v6, _ := os.ReadFile("/proc/net/ipv6_route")
	for l := range strings.Lines(string(v6)) {
		if f := strings.Fields(l); len(f) == 10 && f[1] == "00" && strings.Trim(f[0], "0") == "" && f[9] != "lo" {
			nics = append(nics, f[9])
		}
	}
	slices.Sort(nics)
	return slices.Compact(nics)
}

// behindNAT mówi, czy żadna z kart nie ma publicznego adresu IPv4.
func behindNAT(nics []string) bool {
	for _, n := range nics {
		ifc, err := net.InterfaceByName(n)
		if err != nil {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsPrivate() {
				return false
			}
		}
	}
	return true
}

// nicSet zapisuje karty jako wyrażenie nft.
func nicSet(nics []string) string {
	var q []string
	for _, n := range nics {
		q = append(q, strconv.Quote(n))
	}
	if len(q) < 2 {
		return strings.Join(q, "")
	}
	return "{ " + strings.Join(q, ", ") + " }"
}

// firewallRules jest czystą funkcją stanu, więc ten sam stan zawsze daje te same reguły.
func firewallRules(id int, st State, p Policy, nic string, private bool) string {
	open := ""
	for _, r := range p.rulesFor(id) {
		open += r.nft(nic)
	}
	lock := ""
	if p.locked(id) && nic != "" {
		lan := ""
		if private { // host za NAT: awaryjne SSH z sieci lokalnej
			lan = fmt.Sprintf("    iifname %s ip saddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } tcp dport 22 accept\n", nic)
		}
		lock = fmt.Sprintf(`    iifname %[1]s ct state established,related accept
    iifname %[1]s udp dport { %[2]d, %[3]d } accept
    iifname %[1]s udp sport 67 udp dport 68 accept
    iifname %[1]s udp sport 547 udp dport 546 accept
    iifname %[1]s meta l4proto { icmp, ipv6-icmp } accept
%[4]s    iifname %[1]s drop
`, nic, wgPort, clientPort, lan)
	}
	wan, nat, direct := "", "", ""
	if nic != "" {
		wan = fmt.Sprintf("    iifname %s oifname { \"net0\", \"pub0\", \"%s\" } drop\n    ip saddr %s oifname %s drop\n", nic, clientDev, targets["clients"], nic)
		if p.locked(id) { // porty przekazane do kontenerów i VM; ruch wewnątrz mostka zostaje
			wan += fmt.Sprintf("    iifname %[1]s oifname != %[1]s drop\n", nic)
		}
		// Sieć wewnętrzna przychodzi wyłącznie przez WireGuard, nigdy wprost od sąsiada z segmentu WAN.
		direct = fmt.Sprintf("    iifname %s ip daddr { 100.64.0.0/10, 172.16.0.0/16 } drop\n", nic)
		nat = fmt.Sprintf("    oifname %s ip saddr { 100.64.0.0/10, 172.16.0.0/16 } ip daddr != { 100.64.0.0/10, 172.16.0.0/16 } masquerade\n", nic)
	}
	return `table inet hostweave
delete table inet hostweave
table inet hostweave {
  chain clients {
` + clientRules(st, p) + `  }
  chain antispoof {
    type filter hook prerouting priority raw; policy accept;
    iifname "net0" ip saddr != { 0.0.0.0, 100.72.0.0-100.95.255.255 } drop
    iifname "pub0" ip saddr != { 0.0.0.0, 172.16.0.0/16 } drop
` + direct + `  }
  chain input {
    type filter hook input priority -10; policy accept;
    iifname { "lo", "wg0" } accept
    ip protocol gre drop
    iifname "gre-*" ip saddr { 100.64.0.0/24, 169.254.1.0/24 } accept
    tcp dport { 179, 1790, ` + strconv.Itoa(apiPort) + ` } drop
    udp dport { 3784, 3785, 4784 } drop
    iifname "` + clientDev + `" ip daddr != 100.64.0.0/13 drop
    iifname "` + clientDev + `" jump clients
` + open + `    iifname "pub0" ct state established,related accept
    iifname "pub0" udp dport { 53, 67 } accept
    iifname "pub0" ip daddr 172.16.0.1 tcp dport 53 accept
    iifname "pub0" ip daddr 172.16.0.1 icmp type echo-request accept
    iifname "pub0" drop
` + lock + `  }
  chain forward {
    type filter hook forward priority -10; policy accept;
    tcp flags syn tcp option maxseg size set rt mtu
    iifname "` + clientDev + `" jump clients
    ct state established,related accept
    iifname "pub0" ip daddr 172.16.0.0/16 accept
    iifname "pub0" ip daddr { 100.64.0.0/10, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 } drop
    ip saddr 172.16.0.0/16 ip daddr 100.64.0.0/10 drop
` + wan + `  }
  chain nat {
    type nat hook postrouting priority 100;
` + nat + `  }
}
`
}

var (
	lastRules  string
	lastPolicy int64 // wersja konfiguracji dostępu, która faktycznie działa w jądrze
	lastNICs   []string
)

func ensureFirewall(id int, st State) error {
	if nics := uplinks(); len(nics) > 0 {
		lastNICs = nics // chwilowy brak trasy nie może zdjąć zapory
	}
	p, ver := st.Access.at(time.Now())
	rules := firewallRules(id, st, p, nicSet(lastNICs), behindNAT(lastNICs))
	if rules == lastRules {
		if _, err := run("nft", "list", "chain", "inet", "hostweave", "input"); err == nil {
			lastPolicy = ver
			return nil
		}
	}
	lastRules, lastPolicy = "", -1
	if _, err := runIn(10*time.Second, rules, "nft", "-f", "-"); err != nil {
		return err
	}
	if p.locked(id) && len(lastNICs) == 0 {
		return errors.New("zapora czeka na trasę domyślną, bo nie wiadomo, która karta prowadzi do internetu")
	}
	lastRules, lastPolicy = rules, ver
	return nil
}

func birdConfig(id int, st State) string {
	var b strings.Builder
	fmt.Fprintf(&b, `%s - zmiany ręczne zostaną nadpisane.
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
`, birdMark, hostIP(id), asn(id), clientProto)
	for _, h := range st.active() {
		if h.ID != id {
			fmt.Fprintf(&b, "protocol bgp h%[1]d from mesh { local %[2]s as %[3]d; neighbor %[4]s as %[5]d; interface \"gre-h%[1]d\"; }\n",
				h.ID, tunnelIP(id), asn(id), tunnelIP(h.ID), asn(h.ID))
		}
	}
	return b.String()
}

func ensureBird(id int, st State) error {
	want := birdConfig(id, st)
	old, _ := os.ReadFile(birdConf)
	if string(old) != want {
		if len(old) > 0 && !strings.HasPrefix(string(old), birdMark) {
			bak := birdConf + ".przed-hostweave"
			if _, err := os.Stat(bak); os.IsNotExist(err) {
				if err := os.WriteFile(bak, old, 0o640); err != nil {
					return err
				}
			}
		}
		// Sprawdzamy składnię na kopii; działająca konfiguracja zostaje nietknięta przy błędzie.
		next := birdConf + ".nowy"
		if err := os.WriteFile(next, []byte(want), 0o644); err != nil {
			return err
		}
		if _, err := run("bird", "-p", "-c", next); err != nil {
			return err
		}
		if err := os.Rename(next, birdConf); err != nil {
			return err
		}
		if _, err := run("systemctl", "is-active", "--quiet", "bird"); err == nil {
			_, err = run("birdc", "configure")
			return err
		}
	}
	return nil
}

func paths() map[int]int {
	out, err := run("ip", "-j", "-4", "route", "show", "proto", "bird")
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
	if _, err := run("systemctl", "is-active", "--quiet", "frr"); err == nil {
		bad = append(bad, "działa FRR, który koliduje z BIRD na porcie BGP")
	}
	own := []string{"wg0", clientDev, "mesh0", netMain, netPub}
	if out, err := run("ip", "-j", "-4", "route", "show"); err == nil {
		var rs []struct{ Dst, Dev string }
		_ = json.Unmarshal([]byte(out), &rs)
		for _, r := range rs {
			if slices.Contains(own, r.Dev) || strings.HasPrefix(r.Dev, "gre-h") || r.Dst == "default" {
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
	if len(bad) > 0 {
		return errors.New("nie mogę zainstalować:\n  - " + strings.Join(bad, "\n  - "))
	}
	return incusSupported()
}
