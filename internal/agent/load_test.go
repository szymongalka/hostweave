// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hostweave/internal/system"
)

// Only a missing file means that the host has not joined. Otherwise the advice to join again would do harm.
func TestLoadTellsWhatIsWrong(t *testing.T) {
	for name, c := range map[string]struct {
		file, want string
		mode       os.FileMode
	}{
		"missing":     {"", "not in a network yet", 0},
		"broken":      {`{"ID":1,`, "local.json", 0o600},
		"not allowed": {`{"ID":1}`, "run as root", 0o000},
	} {
		if name == "not allowed" && os.Geteuid() == 0 {
			continue // root can read everything
		}
		stateDirForTest(t)
		if c.file != "" {
			if err := os.WriteFile(filepath.Join(system.StateDir, "local.json"), []byte(c.file), c.mode); err != nil {
				t.Fatal(err)
			}
		}
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), c.want) || c.want != "not in a network yet" && strings.Contains(err.Error(), "not in a network yet") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
