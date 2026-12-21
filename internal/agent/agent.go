// SPDX-License-Identifier: AGPL-3.0-or-later

// Package agent utrzymuje host w sieci: uzgadnia stan z innymi hostami i wdraża go lokalnie.
package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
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
	told      string // co ostatnio wysłano pozostałym hostom
	toldAt    time.Time
	applied   int64 // wdrożona wersja konfiguracji dostępu
	netMu     sync.Mutex
	kick      chan struct{}
	clients   map[string]mesh.ClientStat
	acls      map[string]aclMark // używa ich tylko główna pętla
	aclsSaved map[string]aclMark
	api       http.Handler // endpointy gniazda, wspólne z panelem
	web       panel.Server // używa go tylko główna pętla
}

func Load() (*Agent, error) {
	a := &Agent{state: mesh.NewState(), status: map[int]mesh.Status{}, seen: map[int]time.Time{}, started: time.Now(), errs: map[string]string{}, clients: map[string]mesh.ClientStat{}, acls: map[string]aclMark{}, kick: make(chan struct{}, 1)}
	if err := system.ReadJSON("local.json", &a.Local); err != nil {
		return nil, fmt.Errorf("ten host nie należy jeszcze do sieci (hostweave init lub join): %w", err)
	}
	if err := system.ReadJSON("state.json", &a.state); err != nil {
		return nil, err
	}
	if err := system.ReadJSON("acls.json", &a.acls); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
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
		log.Print("zapis stanu: ", err)
		a.errs["zapis"] = "zapis stanu, zmiany nie przetrwają restartu: " + err.Error()
		return
	}
	delete(a.errs, "zapis")
	a.saved = string(b)
}

func (a *Agent) network() {
	a.netMu.Lock()
	defer a.netMu.Unlock()
	a.settle()
	s := a.snapshot()
	a.setErr("sieć", network.Ensure(a.Local, s.State, s.Status))
	a.mu.Lock()
	if a.applied != network.LastPolicy {
		a.applied = network.LastPolicy
		a.poke() // pozostałe hosty czekają na to przy zatwierdzaniu
	}
	a.mu.Unlock()
}

// call rozmawia z agentem innego hosta.
func (a *Agent) call(addr, path string, in, out any) error {
	return api.Peer(addr, a.Local.Secret, path, in, out)
}

func (a *Agent) Run() error {
	a.network()
	a.setErr("incus-konfiguracja", incus.EnsureNetworks(a.Local.ID, a.snapshot().State.Settings))
	if err := a.serve(); err != nil {
		return err
	}
	a.gossip() // najpierw poznajemy rezerwacje innych, potem przydzielamy własne
	go a.trackClients()
	tick, slow := time.NewTicker(4*time.Second), time.NewTicker(time.Minute)
	for {
		a.setErr("ACL", a.syncACLs())
		a.publish(a.addresses())
		if a.news() {
			a.gossip()
		}
		a.network()
		a.setErr("panel", a.web.Sync(mesh.HostIP(a.Local.ID), a.api))
		select {
		case <-tick.C:
		case <-a.kick:
		case <-slow.C:
			a.setErr("incus-konfiguracja", incus.EnsureNetworks(a.Local.ID, a.snapshot().State.Settings))
		}
	}
}

// NetUp zestawia sieć z zapisanego stanu, zanim wystartuje Incus i agent.
func (a *Agent) NetUp() error { return network.Ensure(a.Local, a.state, nil) }
