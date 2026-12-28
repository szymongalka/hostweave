// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"testing"

	"hostweave/internal/mesh"
)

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
