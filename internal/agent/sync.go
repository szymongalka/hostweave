// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"encoding/json"
	"maps"
	"sync"
	"time"

	"hostweave/internal/mesh"
)

// snapshot returns a copy that is safe to use without the lock.
func (a *Agent) snapshot() mesh.Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return mesh.Snapshot{State: a.state.Clone(), Status: maps.Clone(a.status)}
}

func (a *Agent) absorb(s mesh.Snapshot) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.saved
	a.state.Merge(s.State)
	for id, st := range s.Status {
		if a.state.Hosts[id].Deleted {
			continue
		}
		if id == a.Local.ID && a.status[id].Seq == 0 { // after a restart: which clients were ours
			maps.Copy(a.clients, st.Clients)
		}
		if id != a.Local.ID && st.Seq > a.status[id].Seq {
			a.status[id] = st
			a.seen[id] = time.Now()
		}
	}
	a.save()
	if a.saved != old {
		a.poke() // apply changes from others at once
	}
}

func (a *Agent) gossip() {
	s := a.snapshot()
	self, known := s.Status[a.Local.ID]
	var wg sync.WaitGroup
	for _, h := range s.State.Active() {
		if h.ID == a.Local.ID {
			continue
		}
		addr := mesh.UnderlayIP(h.ID)
		if _, direct := self.Endpoints[h.ID]; known && !direct {
			addr = mesh.HostIP(h.ID) // through another host
		}
		wg.Go(func() {
			var r mesh.Snapshot
			if a.call(addr, "/sync", s, &r) == nil {
				a.absorb(r)
			}
		})
	}
	wg.Wait()
}

// news reports whether the other hosts should learn something right now.
func (a *Agent) news() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.status[a.Local.ID]
	st.Seq, st.Clients = 0, nil // they change all the time, and trackOnce reports client moves
	b, _ := json.Marshal(st)
	now := a.saved + string(b)
	if now == a.told && time.Since(a.toldAt) < mesh.Heartbeat {
		return false
	}
	a.told, a.toldAt = now, time.Now()
	return true
}

// poke makes both loops run now.
func (a *Agent) poke() {
	signal(a.kick)
	signal(a.incusKick)
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
