// SPDX-License-Identifier: AGPL-3.0-or-later

// Package agent keeps the host in the network: it syncs state with other hosts and applies it locally.
package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/panel"
	"hostweave/internal/system"
)

type Agent struct {
	mu        sync.Mutex
	Local     network.Local
	state     mesh.State
	status    map[int]mesh.Status
	seen      map[int]time.Time
	jobs      []mesh.Job
	errs      map[string]string
	saved     string
	started   time.Time
	told      string // what was last sent to the other hosts
	toldAt    time.Time
	applied   int64 // applied access policy version
	netMu     sync.Mutex
	kick      chan struct{}
	incusKick chan struct{}
	insts     []mesh.Instance      // last list read from Incus
	certs     []string             // certificates from the registry found in Incus
	moves     []moving             // instances stopped for a move, saved in moves.json
	broken    map[moving]time.Time // moves that left the instance stopped, with the time of the first attempt to start it
	remoteMu  sync.Mutex           // one change of the Incus remotes at a time
	revoked   int                  // removed hosts that no longer have access to Incus; used only by the Incus loop
	clients   map[string]mesh.ClientStat
	acls      map[string]aclMark // used only by the Incus loop
	aclsSaved map[string]aclMark
	api       http.Handler // socket endpoints, shared with the panel
	view      http.Handler // all hosts as one Incus cluster, for the panel
	web       panel.Server // used only by the main loop
}

func Load() (*Agent, error) {
	a := &Agent{state: mesh.NewState(), status: map[int]mesh.Status{}, seen: map[int]time.Time{}, started: time.Now(), errs: map[string]string{}, clients: map[string]mesh.ClientStat{}, acls: map[string]aclMark{}, kick: make(chan struct{}, 1), incusKick: make(chan struct{}, 1)}
	if err := system.ReadJSON("local.json", &a.Local); err != nil {
		return nil, fmt.Errorf("this host is not in a network yet (hostweave init or join): %w", err)
	}
	if err := system.ReadJSON("state.json", &a.state); err != nil {
		return nil, err
	}
	if err := system.ReadJSON("acls.json", &a.acls); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := system.ReadJSON(movesFile, &a.moves); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	a.broken = map[moving]time.Time{}
	for _, m := range a.moves {
		a.broken[m] = time.Time{}
	}
	return a, nil
}

func (a *Agent) setErr(kind string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg := ""
	if err != nil {
		msg = kind + ": " + strings.ReplaceAll(err.Error(), "\n", "; ")
	}
	if a.errs[kind] != msg && msg != "" {
		log.Print(msg)
	}
	if msg == "" {
		delete(a.errs, kind)
	} else {
		a.errs[kind] = msg
	}
}

func (a *Agent) save() {
	b, _ := json.Marshal(a.state)
	if string(b) == a.saved {
		return
	}
	if err := system.WriteJSON("state.json", a.state); err != nil {
		log.Print("saving state: ", err)
		a.errs["save"] = "state not saved, changes will not survive a restart: " + err.Error()
		return
	}
	delete(a.errs, "save")
	a.saved = string(b)
}

func (a *Agent) network() {
	a.netMu.Lock()
	defer a.netMu.Unlock()
	a.settle()
	s := a.snapshot()
	a.setErr("network", network.Ensure(a.Local, s.State, s.Status))
	a.setErr("BIRD", network.KeepBird())
	a.mu.Lock()
	if a.applied != network.LastPolicy {
		a.applied = network.LastPolicy
		a.poke() // other hosts wait for this when confirming
	}
	a.mu.Unlock()
}

// call talks to the agent of another host.
func (a *Agent) call(addr, path string, in, out any) error {
	return api.Peer(addr, a.Local.Secret, path, in, out)
}

// incusPatience is how long the start waits for Incus. A healthy one makes it, a hung one must not hold up the network.
const incusPatience = 15 * time.Second

func (a *Agent) Run() error {
	a.network()
	configured, learned, listed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		a.configureIncus()
		close(configured)
		<-learned
		a.syncIncus()
		close(listed)
		a.incusLoop()
	}()
	waitUpTo(incusPatience, configured)
	if err := a.serve(); err != nil {
		return err
	}
	a.gossip() // learn the leases of others before assigning our own
	close(learned)
	go a.trackClients()
	waitUpTo(incusPatience, listed) // do not tell the others that this host has no instances
	tick := time.NewTicker(4 * time.Second)
	for {
		a.publish()
		if a.news() {
			a.gossip()
		}
		a.network()
		certs, removed := a.panelCerts()
		a.setErr("panel", a.web.Sync(mesh.HostIP(a.Local.ID), certs, removed, a.api, a.view))
		select {
		case <-tick.C:
		case <-a.kick:
		}
	}
}

func waitUpTo(d time.Duration, done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(d):
	}
}

// incusLoop runs beside the main loop, because Incus may take long to answer or not answer at all,
// and the network, the signs of life and reverting changes cannot wait for it.
func (a *Agent) incusLoop() {
	tick, slow := time.NewTicker(4*time.Second), time.NewTicker(time.Minute)
	for {
		select {
		case <-tick.C:
		case <-a.incusKick:
		case <-slow.C:
			a.configureIncus()
		}
		a.syncIncus()
	}
}

func (a *Agent) configureIncus() {
	a.setErr("incus-config", incus.EnsureNetworks(a.Local.ID, a.snapshot().State.Settings))
	a.revokeTrust() // again and again, because a request from before the removal may have finished after it
}

// revokeTrust takes the access used for moving instances away from removed hosts. Their numbers are never reused.
func (a *Agent) revokeTrust() {
	gone := removedHosts(a.snapshot().State)
	err := incus.RevokeTrust(gone)
	a.setErr("incus-trust", err)
	if err == nil {
		a.revoked = len(gone)
	}
}

func removedHosts(s mesh.State) []int {
	var out []int
	for id, h := range s.Hosts {
		if h.Deleted {
			out = append(out, id)
		}
	}
	return out
}

func (a *Agent) syncIncus() {
	if len(removedHosts(a.snapshot().State)) != a.revoked {
		a.revokeTrust()
	}
	a.mu.Lock()
	saved := a.saved
	a.mu.Unlock()
	a.setErr("ACL", a.syncACLs())
	a.setErr("certificates", a.syncCerts())
	a.setErr("missed changes", a.catchUp()) // after the ACLs, which networks may refer to
	insts := a.addresses()
	if insts != nil {
		a.setErr("moving", a.resumeMoves(insts))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	changed := a.saved != saved
	if insts != nil { // otherwise Incus did not answer: the last known list stays
		changed = changed || !reflect.DeepEqual(a.insts, insts)
		a.insts = insts
	}
	if changed {
		signal(a.kick) // the other hosts should know at once
	}
}

// NetUp brings the network up from the saved state before Incus and the agent start.
func (a *Agent) NetUp() error { return network.Ensure(a.Local, a.state, nil) }
