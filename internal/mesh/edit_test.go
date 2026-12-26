// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestMissedEdits(t *testing.T) {
	set := func(field, v string) Edit {
		return Edit{Host: 2, Op: EditSet, Kind: "profiles", Project: "default", Name: "web", Path: []string{"config", field}, Value: json.RawMessage(`"` + v + `"`)}
	}
	a, b := NewState(), NewState()
	a.Hosts[2] = Host{ID: 2}
	b.Hosts[2] = Host{ID: 2}
	a.Record([]Edit{set("cpu", "1"), set("memory", "1GiB")})
	b.Merge(a)
	b.Record([]Edit{set("cpu", "2")})
	old := a.Clone()
	a.Merge(b)
	got := a.Missed(2)
	if len(got) != 2 || string(got[0].Value) != `"1GiB"` || string(got[1].Value) != `"2"` {
		t.Fatal("the newest value of every field should win", got)
	}
	a.Made(append(got, old.Missed(2)...))
	if len(a.Missed(0)) != 0 {
		t.Fatal(a.Missed(0))
	}
	for _, e := range a.Edits {
		if e.Value != nil {
			t.Fatal("a value stays although nobody needs it", e)
		}
	}
	// A host that was away meanwhile does not bring them back.
	x, y := a.Clone(), b.Clone()
	x.Merge(b)
	y.Merge(a)
	x.Merge(old)
	if len(x.Missed(0)) != 0 || !reflect.DeepEqual(x.Edits, y.Edits) {
		t.Fatal(x.Edits, y.Edits)
	}
	// A change made after that is waiting again, also with a clock that is behind.
	x.Record([]Edit{set("cpu", "3")})
	x.Merge(a)
	if len(x.Missed(2)) != 1 {
		t.Fatal(x.Edits)
	}
	x.Hosts[2] = Host{ID: 2, Deleted: true}
	x.Prune(time.Now())
	x.Merge(b)
	if len(x.Edits) != 0 {
		t.Fatal("changes for a removed host stay")
	}
}

func TestReplaceAfterDelete(t *testing.T) {
	s := NewState()
	edit := func(op string) Edit { return Edit{Host: 2, Op: op, Kind: "profiles", Name: "web"} }
	for _, c := range []struct {
		op   string
		want bool
	}{{EditCreate, false}, {EditDelete, false}, {EditCreate, true}, {EditCreate, true}} {
		s.Record([]Edit{edit(c.op)})
		if got := s.Missed(2); len(got) != 1 || got[0].Replace != c.want {
			t.Fatal(c.op, got)
		}
	}
	s.Made(s.Missed(2))
	s.Record([]Edit{edit(EditCreate)})
	if s.Missed(2)[0].Replace {
		t.Fatal("replaces after the host has caught up")
	}
}
