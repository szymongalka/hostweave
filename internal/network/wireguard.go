// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

// Local holds the settings of this host only; they are not replicated.
type Local struct {
	ID         int
	PrivateKey string
	Secret     string // secret shared by the agents
}

func GenKey() (priv, pub string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	e := base64.StdEncoding.EncodeToString
	return e(k.Bytes()), e(k.PublicKey().Bytes()), nil
}

// ready reports whether the interface is up and has the address; an empty addr skips the address check.
func ready(dev, addr string) bool {
	i, err := net.InterfaceByName(dev)
	if err != nil || i.Flags&net.FlagUp == 0 {
		return false
	}
	addrs, _ := i.Addrs()
	return addr == "" || slices.ContainsFunc(addrs, func(a net.Addr) bool { return a.String() == addr })
}

type Peer struct {
	pub, Endpoint, Allowed, keepalive string
	Handshake                         time.Time
	Rx, Tx                            int64
}

func (p Peer) Fresh() bool { return time.Since(p.Handshake) < 180*time.Second }

func Peers(dev string) (map[string]Peer, error) {
	out, err := system.Run("wg", "show", dev, "dump")
	if err != nil {
		return nil, err
	}
	res := map[string]Peer{}
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if i == 0 || len(f) < 8 {
			continue
		}
		p := Peer{pub: f[0], Allowed: f[3], keepalive: f[7]}
		if f[2] != "(none)" {
			p.Endpoint = f[2]
		}
		if s, _ := strconv.ParseInt(f[4], 10, 64); s > 0 {
			p.Handshake = time.Unix(s, 0)
		}
		p.Rx, _ = strconv.ParseInt(f[5], 10, 64)
		p.Tx, _ = strconv.ParseInt(f[6], 10, 64)
		res[p.pub] = p
	}
	return res, nil
}

// wgAddr covers all hosts, so the kernel keeps the route to them through wg0.
func wgAddr(id int) string { return mesh.UnderlayIP(id) + "/24" }

func EnsureWG(id int, priv string) error {
	if !system.LinkExists("wg0") {
		if _, err := system.Run("ip", "link", "add", "wg0", "type", "wireguard"); err != nil {
			return err
		}
	}
	if _, err := system.RunIn(5*time.Second, priv+"\n", "wg", "set", "wg0", "listen-port", strconv.Itoa(mesh.WGPort), "private-key", "/dev/stdin"); err != nil {
		return err
	}
	if _, err := system.Run("ip", "addr", "replace", wgAddr(id), "dev", "wg0"); err != nil {
		return err
	}
	_, err := system.Run("ip", "link", "set", "wg0", "mtu", strconv.Itoa(mesh.MeshMTU), "up")
	return err
}

func EnsurePeer(id int, pub, endpoint string, cur Peer) error {
	args := []string{"set", "wg0", "peer", pub}
	n := len(args)
	if cur.Allowed != mesh.UnderlayIP(id)+"/32" {
		args = append(args, "allowed-ips", mesh.UnderlayIP(id)+"/32")
	}
	if cur.keepalive != strconv.Itoa(mesh.Keepalive) {
		args = append(args, "persistent-keepalive", strconv.Itoa(mesh.Keepalive))
	}
	if endpoint != "" && !cur.Fresh() && cur.Endpoint != endpoint {
		args = append(args, "endpoint", endpoint)
	}
	if len(args) == n {
		return nil
	}
	_, err := system.Run("wg", args...)
	return err
}

// observedEndpoint returns the external address of a host behind NAT as seen by a public host.
func observedEndpoint(id int, st mesh.State, status map[int]mesh.Status) string {
	best, bestSeq := "", int64(0)
	for _, h := range st.Active() {
		if s := status[h.ID]; h.Endpoint != "" && s.Endpoints[id] != "" && s.Seq > bestSeq {
			best, bestSeq = s.Endpoints[id], s.Seq
		}
	}
	return best
}
