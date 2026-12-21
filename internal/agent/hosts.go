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
		return "", errors.New("zaproszenie może wystawić tylko host publiczny")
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
	if !h.Pending && !h.Deleted && h.PubKey == r.PubKey { // nasza pierwsza odpowiedź nie dotarła
		return api.JoinResp{Secret: a.Local.Secret, Snap: mesh.Snapshot{State: a.state.Clone()}}, nil
	}
	if !h.Pending || h.Deleted || h.Inviter != a.Local.ID || time.Now().Unix() > h.Expires {
		return api.JoinResp{}, errors.New("zaproszenie jest nieważne lub zostało już użyte")
	}
	if !mesh.NameRE.MatchString(r.Name) {
		return api.JoinResp{}, errors.New("niedozwolona nazwa hosta")
	}
	if err := mesh.ValidPeer(r.PubKey, r.Endpoint); err != nil {
		return api.JoinResp{}, err
	}
	for _, o := range a.state.Active() {
		if strings.EqualFold(o.Name, r.Name) {
			return api.JoinResp{}, fmt.Errorf("nazwa %s jest już zajęta", r.Name)
		}
	}
	a.state.Hosts[id] = mesh.Host{ID: id, Name: r.Name, PubKey: r.PubKey, Endpoint: r.Endpoint, Updated: mesh.Stamp(h.Updated)}
	a.save()
	time.AfterFunc(time.Second, a.poke) // odpowiedź musi wyjść, zanim zmienimy klucz
	return api.JoinResp{Secret: a.Local.Secret, Snap: mesh.Snapshot{State: a.state.Clone()}}, nil
}

func (a *Agent) removeHost(id int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	h, ok := a.state.Hosts[id]
	if !ok || h.Deleted {
		return errors.New("nie ma takiego hosta")
	}
	if id == a.Local.ID {
		return errors.New("nie można usunąć hosta, na którym działa to polecenie")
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
	errLastPublic = errors.New("to jedyny host publiczny; bez niego sieć się rozpadnie")
	errNoClient   = errors.New("nie ma takiego klienta")
)

func (a *Agent) setDNS(s mesh.Settings) error {
	for _, d := range s.DNS {
		if ip, err := netip.ParseAddr(d); err != nil || !ip.Is4() {
			return fmt.Errorf("%q nie jest adresem IPv4", d)
		}
	}
	for _, d := range s.Search {
		if !mesh.DomainRE.MatchString(d) {
			return fmt.Errorf("nieprawidłowa domena %q", d)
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
	h.Endpoint, h.Updated = ep, mesh.Stamp(h.Updated)
	a.state.Hosts[h.ID] = h
	a.save()
	a.poke()
	return nil
}
