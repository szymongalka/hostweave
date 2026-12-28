// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"encoding/json"
	"maps"
	"sync"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/version"
)

// publish updates the status of this host.
func (a *Agent) publish() {
	peers, _ := network.Peers("wg0")
	st := mesh.Status{Endpoints: map[int]string{}, Paths: network.Paths(), Local: network.LocalEndpoint(), Version: version.String(), Names: true}
	a.Lock()
	defer a.Unlock()
	a.incus.Report(&st)
	for id, h := range a.State.Hosts {
		if p, ok := peers[h.PubKey]; ok && p.Alive() {
			st.Endpoints[id] = p.Endpoint
		}
	}
	st.Policy = a.applied
	st.Clients = maps.Clone(a.clients)
	st.Errors = a.Errors()
	st.Seq = mesh.Stamp(max(a.Status[a.Local.ID].Seq, a.lastSeq))
	a.Status[a.Local.ID] = st
	a.Seen[a.Local.ID] = time.Now()
}

// absorb takes over what another host knows.
func (a *Agent) absorb(s mesh.Snapshot) {
	a.Lock()
	defer a.Unlock()
	old := a.Saved()
	a.State.Merge(s.State)
	for id, st := range s.Status {
		if a.State.Hosts[id].Deleted {
			continue
		}
		if id == a.Local.ID && a.Status[id].Seq == 0 && st.Seq > a.lastSeq { // after a restart: which clients were ours
			maps.Copy(a.clients, st.Clients)
		}
		if id == a.Local.ID {
			a.lastSeq = max(a.lastSeq, st.Seq)
		}
		if id != a.Local.ID && st.Seq > a.Status[id].Seq {
			seen := time.Now()
			if sent := time.Unix(0, st.Seq); a.Status[id].Seq == 0 && sent.Before(seen) { // after a restart: it may have been off for days
				seen = sent
			}
			a.Status[id] = st
			a.Seen[id] = seen
		}
	}
	maps.DeleteFunc(a.Status, func(id int, _ mesh.Status) bool { return id != a.Local.ID && a.State.Hosts[id].Deleted })
	a.Save()
	if a.Saved() != old {
		a.Poke() // apply changes from others at once
	}
}

func (a *Agent) gossip() {
	s := a.Snapshot()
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
	a.Lock()
	defer a.Unlock()
	st := a.Status[a.Local.ID]
	st.Seq, st.Clients = 0, nil // they change all the time, and trackOnce reports client moves
	b, _ := json.Marshal(st)
	now := a.Saved() + string(b)
	if now == a.told && time.Since(a.toldAt) < mesh.Heartbeat {
		return false
	}
	a.told, a.toldAt = now, time.Now()
	return true
}
