// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"testing"

	"hostweave/internal/mesh"
)

// hostweave status shows an instance of another project as PROJECT/NAME.
func TestFindInstance(t *testing.T) {
	v := mesh.View{State: mesh.NewState(), Status: map[int]mesh.Status{
		1: {Instances: []mesh.Instance{{Name: "web", Project: "default"}, {Name: "web", Project: "shop"}}},
		2: {Instances: []mesh.Instance{{Name: "web", Project: "shop"}, {Name: "db", Project: "shop"}}},
	}}
	v.State.Hosts[1], v.State.Hosts[2] = mesh.Host{ID: 1, Name: "waw"}, mesh.Host{ID: 2, Name: "krk"}
	for _, c := range []struct{ name, project, want string }{
		{"web", "default", "1 web"},
		{"krk:web", "shop", "2 shop/web"},
		{"db", "shop", "2 shop/db"},
		{"shop/db", "default", "2 shop/db"},
		{"krk:shop/web", "default", "2 shop/web"},
		{"db", "default", "no instance db in project default"},
		{"shop/web", "default", "instance shop/web is on several hosts; use HOST:shop/web"},
		{"web", "shop", "instance web is on several hosts; use HOST:web"},
	} {
		r, err := findInstance(v, c.name, c.project)
		got := fmt.Sprint(r.Host, " ", r.Label())
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s in %s: got %q, want %q", c.name, c.project, got, c.want)
		}
	}
}

// A host that went away in the middle of a move leaves a report that the move goes on.
func TestMoveReport(t *testing.T) {
	v := mesh.View{State: mesh.NewState(), Status: map[int]mesh.Status{2: {Jobs: []mesh.Job{{ID: "a"}, {ID: "b", Text: "copying data"}}}}, Age: map[int]int{2: 1}}
	if j, ok := moveReport(v, 2, "b"); !ok || j.Text != "copying data" {
		t.Fatal(j, ok)
	}
	if _, ok := moveReport(v, 2, "c"); ok {
		t.Fatal("found a move that the host does not report")
	}
	v.Age[2] = 600
	if _, ok := moveReport(v, 2, "b"); ok {
		t.Fatal("believed an old report")
	}
}
