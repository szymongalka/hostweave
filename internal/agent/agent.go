// SPDX-License-Identifier: AGPL-3.0-or-later

// Package agent keeps the host in the network: it syncs state with other hosts and applies it locally.
package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"sync"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/instances"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/panel"
	"hostweave/internal/registry"
	"hostweave/internal/system"
)

// Agent is the network loop and everything users change through it. Instances and Incus have their own loop
// in package instances, which can hang or fail without stopping this one.
type Agent struct {
	*registry.Registry
	Local   network.Local
	incus   *instances.Keeper
	started time.Time
	told    string // what was last sent to the other hosts
	toldAt  time.Time
	lastSeq int64 // newest status of this host that another one has, maybe from before a restart
	applied int64 // applied access policy version
	netMu   sync.Mutex
	clients map[string]mesh.ClientStat
	api     http.Handler // socket endpoints, shared with the panel
	view    http.Handler // all hosts as one Incus cluster, for the panel
	web     panel.Server // used only by the main loop
}

func Load() (*Agent, error) {
	var l network.Local
	switch err := system.ReadJSON("local.json", &l); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("this host is not in a network yet (hostweave init or join): %w", err)
	case errors.Is(err, fs.ErrPermission):
		return nil, errors.New("run as root")
	case err != nil:
		return nil, fmt.Errorf("cannot read local.json with the keys of this host: %w", err)
	}
	r, err := registry.Load(l.ID)
	if err != nil {
		return nil, err
	}
	a := newAgent(l, r)
	return a, a.incus.Load()
}

func newAgent(l network.Local, r *registry.Registry) *Agent {
	a := &Agent{Registry: r, Local: l, started: time.Now(), clients: map[string]mesh.ClientStat{}}
	a.incus = instances.New(r, func(host int, path string, in, out any) error { return a.call(mesh.HostIP(host), path, in, out) })
	return a
}

func (a *Agent) network() {
	a.netMu.Lock()
	defer a.netMu.Unlock()
	a.settle()
	s := a.Snapshot()
	a.SetErr("network", network.Ensure(a.Local, s.State, s.Status))
	a.SetErr("BIRD", network.KeepBird())
	a.Lock()
	if a.applied != network.LastPolicy {
		a.applied = network.LastPolicy
		a.Poke() // other hosts wait for this when confirming
	}
	a.Unlock()
}

// call talks to the agent of another host.
func (a *Agent) call(addr, path string, in, out any) error {
	return api.Peer(addr, a.Local.Secret, path, in, out)
}

// IncusPatience is how long the start waits for Incus. A healthy one makes it, a hung one must not hold up the network.
const IncusPatience = 15 * time.Second

func (a *Agent) Run() error {
	a.network()
	learned := make(chan struct{})
	configured, listed := a.incus.Start(learned)
	waitUpTo(IncusPatience, configured)
	if err := a.serve(); err != nil {
		return err
	}
	a.gossip() // learn the leases of others before assigning our own
	close(learned)
	go a.trackClients()
	waitUpTo(IncusPatience, listed) // do not tell the others that this host has no instances
	tick := time.NewTicker(4 * time.Second)
	for {
		a.publish()
		if a.news() {
			a.gossip()
		}
		a.network()
		a.SetErr("panel", system.Guard(a.syncPanel))
		select {
		case <-tick.C:
		case <-a.Kick:
		}
	}
}

func waitUpTo(d time.Duration, done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(d):
	}
}

// syncPanel lets the people with a certificate into the panel as well: full access to Incus already means control over the hosts.
func (a *Agent) syncPanel() error {
	valid, removed := a.incus.Certs()
	var certs []panel.Cert
	for _, c := range valid {
		certs = append(certs, panel.Cert{Name: c.Name, Fingerprint: c.Fingerprint})
	}
	return a.web.Sync(mesh.HostIP(a.Local.ID), certs, removed, a.api, a.view)
}

// NetUp brings the network up from the saved state before Incus and the agent start.
func (a *Agent) NetUp() error { return network.Ensure(a.Local, a.State, nil) }
