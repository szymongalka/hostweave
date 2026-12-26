// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// What an Edit does. EditAdd creates the definition only when the host does not have it.
const (
	EditSet    = "set"
	EditUnset  = "unset"
	EditCreate = "create"
	EditAdd    = "add"
	EditDelete = "delete"
)

// Edit is a change of a definition shared by all Incus hosts, such as a profile, that one host has missed.
// All hosts keep it, so that this one learns about it from whichever it meets first. It holds a single field:
// of two changes of the same field the newer one wins, and those of different fields do not disturb each other.
type Edit struct {
	Host                int
	Op                  string
	Kind, Project, Name string          // Kind is empty for the settings of Incus itself
	Path                []string        // the field, for example config, limits.cpu
	Value               json.RawMessage `json:",omitempty"`
	Replace             bool            `json:",omitempty"` // EditCreate after a removal that the host has missed as well
	Updated             int64
	Done                bool // set by the host after making the change; the value is no longer needed
}

func (e Edit) Key() string {
	slot := "object"
	switch e.Op {
	case EditSet, EditUnset:
		slot = "field"
	case EditAdd:
		slot = "add"
	}
	b, _ := json.Marshal(append([]string{fmt.Sprint(e.Host), e.Kind, e.Project, e.Name, slot}, e.Path...))
	return string(b)
}

func mergeEdit(a, b Edit) Edit {
	if a.Updated == b.Updated && a.Done != b.Done {
		if a.Done {
			return a
		}
		return b
	}
	return newer(a, b, a.Updated, b.Updated)
}

// Record adds changes in the order they were made.
func (s *State) Record(edits []Edit) {
	now := time.Now().UnixNano()
	for _, e := range s.Edits { // also after those made on a host whose clock is ahead
		now = max(now, e.Updated+1)
	}
	for i, e := range edits {
		e.Updated, e.Done = now+int64(i), false
		if old, ok := s.Edits[e.Key()]; ok && !old.Done && e.Op == EditCreate {
			e.Replace = old.Op == EditDelete || old.Replace
		}
		s.Edits[e.Key()] = e
	}
}

// Missed returns the changes waiting for the host, oldest first; 0 = for any host.
func (s *State) Missed(host int) []Edit {
	var out []Edit
	for _, e := range s.Edits {
		if !e.Done && (host == 0 || e.Host == host) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Edit) int { return cmp.Or(cmp.Compare(a.Updated, b.Updated), cmp.Compare(a.Key(), b.Key())) })
	return out
}

// Made marks changes as done, except those replaced by newer ones in the meantime.
func (s *State) Made(edits []Edit) {
	for _, e := range edits {
		if cur, ok := s.Edits[e.Key()]; ok && cur.Updated == e.Updated {
			cur.Done, cur.Value = true, nil
			s.Edits[e.Key()] = cur
		}
	}
}
