// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeepBird(t *testing.T) {
	dir := t.TempDir()
	running, broken := filepath.Join(dir, "running"), filepath.Join(dir, "broken")
	script := `#!/bin/sh
case $1 in
is-active) [ -e "` + running + `" ] ;;
start) [ ! -e "` + broken + `" ] && : >"` + running + `" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if KeepBird() == nil {
		t.Fatal("a BIRD that does not start must be reported")
	}
	_ = os.Remove(broken)
	if err := KeepBird(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(running); err != nil {
		t.Fatal("stopped BIRD was not started")
	}
}
