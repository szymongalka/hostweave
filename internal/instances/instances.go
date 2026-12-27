// SPDX-License-Identifier: AGPL-3.0-or-later

// Package instances keeps Incus on this host in line with the network: addresses of instances, shared ACLs,
// certificates and moves to other hosts. It shares nothing with the network loop except the registry.
package instances

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/registry"
	"hostweave/internal/system"
)

type Keeper struct {
	*registry.Registry
	call func(host int, path string, in, out any) error // asks the agent of another host

	// These need the lock of the registry.
	insts    []mesh.Instance // last list read from Incus
	accepted []string        // certificates from the registry found in Incus
	jobs     []mesh.Job
	moves    []moving             // instances stopped for a move, saved in moves.json
	broken   map[moving]time.Time // moves that left the instance stopped, with the time of the first attempt to start it

	remoteMu sync.Mutex // one change of the Incus remotes at a time

	// These belong to the loop.
	revoked   int // removed hosts that no longer have access to Incus
	acls      map[string]aclMark
	aclsSaved map[string]aclMark
}

func New(r *registry.Registry, call func(host int, path string, in, out any) error) *Keeper {
	return &Keeper{Registry: r, call: call, broken: map[moving]time.Time{}, acls: map[string]aclMark{}}
}

// Load reads what the previous agent left.
func (k *Keeper) Load() error {
	if err := system.ReadJSON(aclsFile, &k.acls); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := system.ReadJSON(movesFile, &k.moves); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, m := range k.moves {
		k.broken[m] = time.Time{}
	}
	return nil
}

// Start runs the loop. Incus is configured at once, but instances get addresses only after this host has learned
// those used elsewhere.
func (k *Keeper) Start(learned <-chan struct{}) (configured, listed <-chan struct{}) {
	c, l := make(chan struct{}), make(chan struct{})
	go func() {
		k.guarded(k.configure)
		close(c)
		<-learned
		k.guarded(k.Sync)
		close(l)
		k.loop()
	}()
	return c, l
}

// guarded reports a bug instead of ending the program, which would take the network loop with it.
func (k *Keeper) guarded(f func()) {
	k.SetErr("instances", system.Guard(func() error { f(); return nil }))
}

// Report fills in the status of this host. It needs the lock.
func (k *Keeper) Report(st *mesh.Status) {
	k.jobs = slices.DeleteFunc(k.jobs, func(j mesh.Job) bool { return j.Done && time.Now().Unix()-j.Finished() > 3600 })
	st.Instances, st.Certs, st.Jobs = k.insts, k.accepted, slices.Clone(k.jobs)
}

// loop runs beside the main loop, because Incus may take long to answer or not answer at all,
// and the network, the signs of life and reverting changes cannot wait for it.
func (k *Keeper) loop() {
	tick, slow := time.NewTicker(4*time.Second), time.NewTicker(time.Minute)
	for {
		select {
		case <-tick.C:
		case <-k.IncusKick:
		case <-slow.C:
			k.guarded(k.configure)
		}
		k.guarded(k.Sync)
	}
}

func (k *Keeper) configure() {
	k.SetErr("incus-config", incus.EnsureNetworks(k.Self, k.Snapshot().State.Settings))
	k.revokeTrust() // again and again, because a request from before the removal may have finished after it
}

// revokeTrust takes the access used for moving instances away from removed hosts. Their numbers are never reused.
func (k *Keeper) revokeTrust() {
	gone := removedHosts(k.Snapshot().State)
	err := incus.RevokeTrust(gone)
	k.SetErr("incus-trust", err)
	if err == nil {
		k.revoked = len(gone)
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

// Sync does everything that Incus on this host needs, once.
func (k *Keeper) Sync() {
	if len(removedHosts(k.Snapshot().State)) != k.revoked {
		k.revokeTrust()
	}
	k.Lock()
	saved := k.Saved()
	k.Unlock()
	k.SetErr("ACL", k.syncACLs())
	k.SetErr("certificates", k.syncCerts())
	k.SetErr("missed changes", k.catchUp()) // after the ACLs, which networks may refer to
	insts := k.addresses()
	if insts != nil {
		k.SetErr("moving", k.resumeMoves(insts))
	}
	k.Lock()
	defer k.Unlock()
	changed := k.Saved() != saved
	if insts != nil { // otherwise Incus did not answer: the last known list stays
		changed = changed || !reflect.DeepEqual(k.insts, insts)
		k.insts = insts
	}
	if changed {
		registry.Signal(k.Kick) // the other hosts should know at once
	}
}
