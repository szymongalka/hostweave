// SPDX-License-Identifier: AGPL-3.0-or-later

package system

import (
	"os"
	"testing"
)

func TestLinkReplacesFile(t *testing.T) {
	path := t.TempDir() + "/bird.conf"
	if err := os.WriteFile(path, []byte("stara"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/a", "/b", "/b"} {
		if err := Link(target, path); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.Readlink(path); got != target {
			t.Fatal(got)
		}
	}
}
