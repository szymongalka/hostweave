// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
)

func (a *Agent) invite() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	me := a.state.Hosts[a.Local.ID]
	if me.Endpoint == "" || me.Deleted {
		return "", errors.New("only a public host can issue an invite")
	}
	id, err := a.state.FreeID(me.ID)
	if err != nil {
		return "", err
	}
	priv, pub, err := network.GenKey()
	if err != nil {
		return "", err
	}
	a.state.Hosts[id] = mesh.Host{ID: id, PubKey: pub, Pending: true, Inviter: me.ID, Expires: time.Now().Add(time.Hour).Unix(), Updated: mesh.Stamp(a.state.Hosts[id].Updated)}
	a.save()
	a.poke()
	return mesh.EncodeToken(mesh.Token{ID: id, Key: priv, Inviter: me.ID, InviterKey: me.PubKey, Endpoint: me.Endpoint}), nil
}

func (a *Agent) join(id int, r api.JoinReq) (api.JoinResp, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	h := a.state.Hosts[id]
	if !h.Pending && !h.Deleted && h.PubKey == r.PubKey { // our first reply was lost
		return api.JoinResp{Secret: a.Local.Secret, Snap: mesh.Snapshot{State: a.state.Clone()}}, nil
	}
	if !h.Pending || h.Deleted || h.Inviter != a.Local.ID || time.Now().Unix() > h.Expires {
		return api.JoinResp{}, errors.New("the invite is invalid or has already been used")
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
	for _, o := range a.state.Active() {
		if strings.EqualFold(o.Name, r.Name) {
			return api.JoinResp{}, fmt.Errorf("name %s is already taken", r.Name)
		}
	}
	a.state.Hosts[id] = mesh.Host{ID: id, Name: r.Name, PubKey: r.PubKey, Endpoint: r.Endpoint, Updated: mesh.Stamp(h.Updated)}
	a.save()
	time.AfterFunc(time.Second, a.poke) // the reply must leave before the key changes
	return api.JoinResp{Secret: a.Local.Secret, Snap: mesh.Snapshot{State: a.state.Clone()}}, nil
}

func (a *Agent) removeHost(id int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	h, ok := a.state.Hosts[id]
	if !ok || h.Deleted {
		return errors.New("no such host")
	}
	if id == a.Local.ID {
		return errors.New("cannot remove the host this command runs on")
	}
	if h.Endpoint != "" && len(a.state.PublicHosts()) == 1 {
		return errLastPublic
	}
	h.Deleted, h.Updated = true, mesh.Stamp(h.Updated)
	a.state.Hosts[id] = h
	for ip, l := range a.state.Leases {
		if l.Host == id && !l.Deleted {
			l.Deleted, l.Updated = true, mesh.Stamp(l.Updated)
			a.state.Leases[ip] = l
		}
	}
	a.state.Access.DropHost(id)
	delete(a.status, id)
	a.save()
	a.poke()
	return nil
}

var (
	errLastPublic = errors.New("this is the only public host; the network would fall apart without it")
	errNoClient   = errors.New("no such client")
)

func (a *Agent) setDNS(s mesh.Settings) error {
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
	a.mu.Lock()
	s.Updated = mesh.Stamp(a.state.Settings.Updated)
	a.state.Settings = s
	a.save()
	a.mu.Unlock()
	a.poke()
	return nil
}

// canUse protects hosts on versions before 26.12.6, which expect an address in every endpoint. It needs a.mu.
func (a *Agent) canUse(endpoint string) error {
	if !mesh.IsName(endpoint) {
		return nil
	}
	for _, h := range a.state.Active() {
		if h.ID != a.Local.ID && a.status[h.ID].Local == "" {
			return fmt.Errorf("host %s must be running a version that supports domain names; upgrade it first or give an IP address", h.Name)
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
	a.mu.Lock()
	defer a.mu.Unlock()
	h := a.state.Hosts[a.Local.ID]
	if ep == "" && len(a.state.PublicHosts()) == 1 && h.Endpoint != "" {
		return errLastPublic
	}
	if err := a.canUse(ep); err != nil {
		return err
	}
	h.Endpoint, h.Updated = ep, mesh.Stamp(h.Updated)
	a.state.Hosts[h.ID] = h
	a.save()
	a.poke()
	return nil
}
