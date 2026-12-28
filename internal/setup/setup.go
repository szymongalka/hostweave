// SPDX-License-Identifier: AGPL-3.0-or-later

// Package setup joins the host to a network, upgrades the program and removes the host.
package setup

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"hostweave/internal/agent"
	"hostweave/internal/api"
	"hostweave/internal/i18n"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/system"
	"hostweave/internal/version"
)

// Leave removes Hostweave from this host. The Incus networks stay because instances use them.
func Leave() error {
	if os.Geteuid() != 0 {
		return errors.New("run as root")
	}
	v, down := api.View()
	if err := errors.Join(noMoves(v, down), lastPublic(v, down)); err != nil {
		return err
	}
	if err := noIncoming(api.View()); err != nil {
		return err
	}
	var err error
	if system.Exists("/etc/systemd/system/hostweave.service") {
		_, err = system.Run("systemctl", "disable", "--now", "hostweave", "hostweave-net")
	}
	if system.Exists(incus.SocketPath) { // after the agent has stopped, because it would give the access back
		if e := incus.RevokeAll(); e != nil {
			err = errors.Join(err, fmt.Errorf("could not take away the access to Incus: %w", e))
		}
	}
	links, _ := net.Interfaces()
	for _, l := range links {
		addrs, _ := l.Addrs()
		if ownLink(l.Name, addrs) {
			_, e := system.Run("ip", "link", "del", l.Name)
			err = errors.Join(err, e)
		}
	}
	_, e := system.Run("nft", "destroy", "table", "inet", "hostweave")
	err = errors.Join(err, e)
	if bak := network.BirdLink + ".before-hostweave"; system.Exists(bak) {
		err = errors.Join(err, os.Rename(bak, network.BirdLink))
		_, _ = system.Run("birdc", "configure")
	}
	err = errors.Join(err, os.RemoveAll(system.StateDir))
	if _, e := system.Run("sync"); errors.Join(err, e) != nil { // the keys must not come back after a power loss
		return errors.Join(err, e)
	}
	fmt.Println(i18n.T("This host is no longer in the network. If it is still listed, run on another host: hostweave remove NAME"))
	return nil
}

// ownLink reports whether the network interface belongs to Hostweave. The name wg0 is common, so there the address decides.
func ownLink(name string, addrs []net.Addr) bool {
	if name == "wg0" {
		return slices.ContainsFunc(addrs, func(a net.Addr) bool { return strings.HasPrefix(a.String(), "169.254.0.") })
	}
	return name == network.ClientDev || name == "mesh0" || strings.HasPrefix(name, "gre-h")
}

func Upgrade() error {
	if _, err := agent.Load(); err != nil {
		return err
	}
	v, down := api.View()
	if err := noMoves(v, down); err != nil {
		return err
	}
	if err := installServices(); err != nil {
		return err
	}
	fmt.Println(upgradeText(v.Status[v.Self].Version, version.String()))
	return nil
}

// upgradeText compares the version of the agent from before with this one.
func upgradeText(before, now string) string {
	switch before {
	case "": // it was not running
		return i18n.T("Installed version %s.", now)
	case now:
		return i18n.T("Version %s was already running; its files and services were set up again. To get another version, use the installer of that version.", now)
	}
	return i18n.T("Replaced version %s with %s.", before, now) // also with an older one
}

// noMoves refuses to stop the agent while it moves an instance: the copy would break off
// and nobody would start the instance again. An agent that does not answer moves nothing.
func noMoves(v mesh.View, err error) error {
	if err != nil {
		return nil
	}
	for _, j := range v.Status[v.Self].Jobs {
		if !j.Done {
			return fmt.Errorf("this host is moving an instance (%s); try again when it is done", j.Text)
		}
	}
	return nil
}

// lastPublic refuses to take away the host through which the others find each other. Those that are silent do not count:
// they have left as well, or this host was removed and they no longer talk to it.
func lastPublic(v mesh.View, err error) error {
	public := v.State.PublicHosts()
	if err != nil || len(public) != 1 || public[0].ID != v.Self {
		return nil
	}
	var others []string
	for _, h := range v.State.Active() {
		if h.ID != v.Self && !v.Stale(h.ID) {
			others = append(others, h.Name)
		}
	}
	if len(others) == 0 {
		return nil
	}
	return fmt.Errorf("this is the only public host, and without it these would lose the network: %s; give one of them a public address, or run hostweave leave there first and wait half a minute", strings.Join(others, ", "))
}

// InNetwork reports whether this host already belongs to a network.
func InNetwork() bool { return system.Exists(filepath.Join(system.StateDir, "local.json")) }

func prepare(name string) error {
	if InNetwork() {
		return errors.New("this host is already in a network; ./hostweave upgrade finishes an interrupted installation")
	}
	if !mesh.NameRE.MatchString(name) {
		return fmt.Errorf("invalid host name %q; use up to 40 letters a-z, digits, dots or hyphens, and start and end with a letter or digit", name)
	}
	return preflight()
}

// noIncoming refuses to leave while another host is moving an instance here: the copy would break off.
func noIncoming(v mesh.View, err error) error {
	if err != nil {
		return nil
	}
	for _, h := range v.State.Active() {
		if h.ID == v.Self || v.Stale(h.ID) {
			continue
		}
		for _, j := range v.Status[h.ID].Jobs {
			if !j.Done && strings.Contains(j.Text, " → "+v.State.Hosts[v.Self].Name+": ") {
				return fmt.Errorf("host %s is moving an instance to this host (%s); try again when it is done", h.Name, j.Text)
			}
		}
	}
	return nil
}

// Check finds what would stop Create, without changing anything.
func Check(name, endpoint string) error {
	if ep, err := mesh.NormEndpoint(endpoint); err != nil {
		return err
	} else if ep == "" {
		return errors.New("the first host needs a public address (--endpoint)")
	}
	return prepare(name)
}

func Init(name, endpoint string) error {
	if err := Create(name, endpoint); err != nil {
		return err
	}
	printDone(name, 1)
	return nil
}

func printDone(name string, id int) {
	fmt.Println(i18n.T("Done. This host is %s (%s).", name, mesh.HostIP(id)))
}

// Create starts a new network with this host as the first one.
func Create(name, endpoint string) error {
	if err := Check(name, endpoint); err != nil {
		return err
	}
	ep, _ := mesh.NormEndpoint(endpoint)
	priv, pub, err := network.GenKey()
	if err != nil {
		return err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	st := mesh.NewState()
	st.Hosts[1] = mesh.Host{ID: 1, Name: name, PubKey: pub, Endpoint: ep, Updated: mesh.Stamp(0)}
	return finish(network.Local{ID: 1, PrivateKey: priv, Secret: hex.EncodeToString(secret)}, st)
}

var install = installServices // a variable for tests

func finish(l network.Local, st mesh.State) error {
	for _, f := range []string{"acls.json", "web.json", "moves.json"} { // leftovers of a previous network
		_ = os.Remove(filepath.Join(system.StateDir, f))
	}
	if err := system.WriteJSON("state.json", st); err != nil {
		return err
	}
	if err := system.WriteJSON("local.json", l); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(system.StateDir, "join.json"))
	if err := install(); err != nil {
		exe, _ := os.Executable() // it may not have been copied into place yet
		return fmt.Errorf("the host is in the network, but the installation was not finished: %w\nFix the cause and run: sudo %s upgrade", err, exe)
	}
	return nil
}

// joinKey keeps the key until joining ends. If the inviter accepted us but the reply was lost,
// a retry with the same token completes it. Another token means another host, so it gets a new key.
func joinKey(t mesh.Token) (priv, pub string, err error) {
	var last struct{ Token, Private, Public string }
	if system.ReadJSON("join.json", &last) == nil && last.Token == t.Key {
		return last.Private, last.Public, nil
	}
	if priv, pub, err = network.GenKey(); err != nil {
		return "", "", err
	}
	last.Token, last.Private, last.Public = t.Key, priv, pub
	return priv, pub, system.WriteJSON("join.json", last)
}

func Join(token, name, endpoint string) (err error) {
	t, err := mesh.DecodeToken(token)
	if err != nil {
		return err
	}
	ep, err := mesh.NormEndpoint(endpoint)
	if err != nil {
		return err
	}
	if system.Exists(filepath.Join(system.StateDir, "join.json")) { // the previous attempt was interrupted while talking to the inviter
		if out, _ := system.Run("ip", "-4", "-o", "addr", "show", "dev", "wg0"); strings.Contains(out, " 169.254.0.") {
			_, _ = system.Run("ip", "link", "del", "wg0")
		}
	}
	if err := prepare(name); err != nil {
		return err
	}
	priv, pub, err := joinKey(t)
	if err != nil {
		return err
	}
	// Joining already goes through WireGuard, with the one-time key from the token.
	defer func() {
		if err != nil {
			_, _ = system.Run("ip", "link", "del", "wg0")
		}
	}()
	if err = network.EnsureWG(t.ID, t.Key); err != nil { // creates wg0
		return err
	}
	inviter, err := network.Resolve(t.Endpoint)
	if err != nil {
		return err
	}
	if err = network.EnsurePeer(t.Inviter, t.InviterKey, inviter, network.Peer{}); err != nil {
		return err
	}
	var r api.JoinResp
	for i := range 8 {
		// If the inviter accepted us but the reply was lost, it only knows the final key.
		if i > 0 {
			if err = network.EnsureWG(t.ID, []string{t.Key, priv}[i%2]); err != nil {
				return err
			}
		}
		if err = api.Peer(mesh.UnderlayIP(t.Inviter), "", "/join", api.JoinReq{Name: name, PubKey: pub, Endpoint: ep}, &r); err == nil {
			break
		}
		if !strings.Contains(err.Error(), "http") {
			return err // refused, retrying will not help
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return fmt.Errorf("inviting host %s is not responding, or the invite has expired or was already used: %w", t.Endpoint, err)
	}
	st := mesh.NewState()
	st.Merge(r.Snap.State)
	if err = network.EnsureWG(t.ID, priv); err != nil {
		return err
	}
	if err = finish(network.Local{ID: t.ID, PrivateKey: priv, Secret: r.Secret}, st); err == nil {
		printDone(name, t.ID)
	}
	return err
}
