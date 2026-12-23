// SPDX-License-Identifier: AGPL-3.0-or-later

package setup

import (
	"testing"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

func TestJoinKey(t *testing.T) {
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
	key := func(token string) string {
		_, pub, err := joinKey(mesh.Token{Key: token})
		if err != nil {
			t.Fatal(err)
		}
		return pub
	}
	first := key("a")
	if key("a") != first {
		t.Fatal("ponowienie z tym samym tokenem zmieniło klucz")
	}
	if key("b") == first {
		t.Fatal("dwa zaproszenia dostały ten sam klucz hosta")
	}
}
