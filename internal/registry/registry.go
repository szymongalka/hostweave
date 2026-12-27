// SPDX-License-Identifier: AGPL-3.0-or-later

// Package registry holds what this host knows about the network: the state shared by all hosts and what each of them
// has said about itself. The parts of the agent work beside each other and meet only here.
package registry

import (
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

const file = "state.json"

// Registry is locked by its user. Hold the lock briefly: never while running a command or waiting for Incus
// or another host, because the network loop needs it too.
type Registry struct {
	sync.Mutex
	Self   int
	State  mesh.State          // replicated; call Save after a change
	Status map[int]mesh.Status // published by each host
	Seen   map[int]time.Time   // when the host last sent anything

	Kick      chan struct{} // wakes the network loop
	IncusKick chan struct{} // wakes the Incus loop

	errs  map[string]string
	saved string
}

func New(self int) *Registry {
	return &Registry{Self: self, State: mesh.NewState(), Status: map[int]mesh.Status{}, Seen: map[int]time.Time{}, errs: map[string]string{},
		Kick: make(chan struct{}, 1), IncusKick: make(chan struct{}, 1)}
}

func Load(self int) (*Registry, error) {
	r := New(self)
	return r, system.ReadJSON(file, &r.State)
}

// Snapshot returns a copy that is safe to use without the lock.
func (r *Registry) Snapshot() mesh.Snapshot {
	r.Lock()
	defer r.Unlock()
	return mesh.Snapshot{State: r.State.Clone(), Status: maps.Clone(r.Status)}
}

// Save writes the state if it has changed. It needs the lock.
func (r *Registry) Save() {
	b, _ := json.Marshal(r.State)
	if string(b) == r.saved {
		return
	}
	if err := system.WriteJSON(file, r.State); err != nil {
		log.Print("saving state: ", err)
		r.errs["save"] = "state not saved, changes will not survive a restart: " + err.Error()
		return
	}
	delete(r.errs, "save")
	r.saved = string(b)
}

// Saved returns the state as last written, to notice changes. It needs the lock.
func (r *Registry) Saved() string { return r.saved }

// SetErr shows the error in the status of this host until the next call without one.
func (r *Registry) SetErr(kind string, err error) {
	r.Lock()
	defer r.Unlock()
	msg := ""
	if err != nil {
		msg = kind + ": " + strings.ReplaceAll(err.Error(), "\n", "; ")
	}
	if r.errs[kind] != msg && msg != "" {
		log.Print(msg)
	}
	if msg == "" {
		delete(r.errs, kind)
	} else {
		r.errs[kind] = msg
	}
}

// Err returns the message of an error that lasts. It needs the lock.
func (r *Registry) Err(kind string) string { return r.errs[kind] }

// Errors lists all errors that last. It needs the lock.
func (r *Registry) Errors() []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(r.errs)) {
		out = append(out, r.errs[k])
	}
	return out
}

// Poke makes both loops run now.
func (r *Registry) Poke() {
	Signal(r.Kick)
	Signal(r.IncusKick)
}

func Signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
