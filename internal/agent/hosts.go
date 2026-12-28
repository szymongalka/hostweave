// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
)

const inviteFor = time.Hour

func (a *Agent) invite() (string, error) {
	a.Lock()
	defer a.Unlock()
	me := a.State.Hosts[a.Local.ID]
	if me.Endpoint == "" || me.Deleted {
		return "", errors.New("this host is behind NAT and no public host is responding, so nobody can issue an invite; hostweave status shows the hosts")
	}
	id, err := a.State.FreeID(me.ID)
	if err != nil {
		return "", err
	}
	priv, pub, err := network.GenKey()
	if err != nil {
		return "", err
	}
	a.State.Hosts[id] = mesh.Host{ID: id, PubKey: pub, Pending: true, Inviter: me.ID, Expires: time.Now().Add(inviteFor).Unix(), Updated: mesh.Stamp(a.State.Hosts[id].Updated)}
	a.Save()
	a.Poke()
	return mesh.EncodeToken(mesh.Token{ID: id, Key: priv, Inviter: me.ID, InviterKey: me.PubKey, Endpoint: me.Endpoint}), nil
}

func (a *Agent) join(id int, r api.JoinReq) (api.JoinResp, error) {
	a.Lock()
	defer a.Unlock()
	h, known := a.State.Hosts[id]
	if !known || id == a.Local.ID {
		return api.JoinResp{}, errInvite // a connection from this host or from outside the network
	}
	// Our first reply was lost. Only for a while, because the key is public and any user of that host could ask.
	if !h.Pending && !h.Deleted && h.PubKey == r.PubKey && time.Since(time.Unix(0, h.Updated)) < inviteFor {
		return api.JoinResp{Secret: a.Local.Secret, Snap: mesh.Snapshot{State: a.State.Clone()}}, nil
	}
	if !h.Pending || h.Deleted || h.Inviter != a.Local.ID || time.Now().Unix() > h.Expires {
		return api.JoinResp{}, errInvite
	}
	if !mesh.NameRE.MatchString(r.Name) {
		return api.JoinResp{}, errors.New("host name is not allowed")
	}
	if err := mesh.ValidPeer(r.PubKey, r.Endpoint); err != nil {
		return api.JoinResp{}, err
	}
	if err := a.canUse(r.Endpoint); err != nil {
		return api.JoinResp{}, err
	}
	if err := a.notTaken(r.Endpoint, id); err != nil {
		return api.JoinResp{}, err
	}
	for _, o := range a.State.Active() {
		if strings.EqualFold(o.Name, r.Name) {
			return api.JoinResp{}, fmt.Errorf("name %s is already taken", r.Name)
		}
	}
	a.State.Hosts[id] = mesh.Host{ID: id, Name: r.Name, PubKey: r.PubKey, Endpoint: r.Endpoint, Updated: mesh.Stamp(h.Updated)}
	a.Save()
	time.AfterFunc(time.Second, a.Poke) // the reply must leave before the key changes
	return api.JoinResp{Secret: a.Local.Secret, Snap: mesh.Snapshot{State: a.State.Clone()}}, nil
}

func (a *Agent) removeHost(id int) error {
	a.Lock()
	defer a.Unlock()
	h, ok := a.State.Hosts[id]
	if !ok || h.Deleted {
		return errors.New("no such host")
	}
	if id == a.Local.ID {
		return errors.New("cannot remove the host this command runs on")
	}
	if h.Endpoint != "" && len(a.State.PublicHosts()) == 1 {
		return errLastPublic
	}
	h.Deleted, h.Updated = true, mesh.Stamp(h.Updated)
	a.State.Hosts[id] = h
	for ip, l := range a.State.Leases {
		if l.Host == id && !l.Deleted {
			l.Deleted, l.Updated = true, mesh.Stamp(l.Updated)
			a.State.Leases[ip] = l
		}
	}
	a.State.Access.DropHost(id)
	delete(a.Status, id)
	a.Save()
	a.Poke()
	return nil
}

var (
	errLastPublic = errors.New("this is the only public host; the network would fall apart without it")
	errInvite     = errors.New("the invite is invalid or has already been used")
	errNoClient   = errors.New("no such client")
)

// unique leaves out repeated values and keeps the order, which matters for DNS servers.
func unique(list []string) []string {
	var out []string
	for _, s := range list {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (a *Agent) setDNS(s mesh.Settings) error {
	s.DNS = unique(s.DNS)
	for i, d := range s.Search {
		s.Search[i] = strings.ToLower(strings.TrimSuffix(d, "."))
	}
	s.Search = unique(s.Search)
	for _, d := range s.DNS {
		if ip, err := netip.ParseAddr(d); err != nil || !ip.Is4() {
			return fmt.Errorf("%q is not an IPv4 address", d)
		}
	}
	for _, d := range s.Search {
		if !mesh.DomainRE.MatchString(d) {
			return fmt.Errorf("invalid domain %q", d)
		}
	}
	a.Lock()
	s.Updated = mesh.Stamp(a.State.Settings.Updated)
	a.State.Settings = s
	a.Save()
	a.Unlock()
	a.Poke()
	return nil
}

// canUse protects hosts on versions before 26.12.6, which expect an address in every endpoint. It needs the lock.
func (a *Agent) canUse(endpoint string) error {
	if !mesh.IsName(endpoint) {
		return nil
	}
	for _, h := range a.State.Active() {
		if h.ID != a.Local.ID && a.Status[h.ID].Local == "" {
			return fmt.Errorf("host %s must be running a version that supports domain names; upgrade it first or give an IP address", h.Name)
		}
	}
	return nil
}

// notTaken reports a public address that another host has, since packets sent there reach only one. It needs the lock.
func (a *Agent) notTaken(endpoint string, id int) error {
	for _, h := range a.State.PublicHosts() {
		if h.ID != id && h.Endpoint == endpoint {
			return fmt.Errorf("address %s already belongs to host %s; give another one, or remove that host first", endpoint, h.Name)
		}
	}
	return nil
}

func (a *Agent) setEndpoint(s string) error {
	if s == "none" {
		s = ""
	}
	ep, err := mesh.NormEndpoint(s)
	if err != nil {
		return err
	}
	a.Lock()
	defer a.Unlock()
	h := a.State.Hosts[a.Local.ID]
	if ep == "" && len(a.State.PublicHosts()) == 1 && h.Endpoint != "" {
		return errLastPublic
	}
	if err := a.canUse(ep); err != nil {
		return err
	}
	if err := a.notTaken(ep, h.ID); err != nil {
		return err
	}
	h.Endpoint, h.Updated = ep, mesh.Stamp(h.Updated)
	a.State.Hosts[h.ID] = h
	a.Save()
	a.Poke()
	return nil
}
