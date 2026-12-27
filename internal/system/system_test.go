// SPDX-License-Identifier: AGPL-3.0-or-later

package system

import (
	"strings"
	"testing"
	"time"
)

func TestRunIn(t *testing.T) {
	for _, c := range []struct{ script, want string }{
		{"exec sleep 5", "sh: no answer within 100ms"},
		{"echo still trying >&2; exec sleep 5", "sh: no answer within 100ms: still trying"},
	} {
		if _, err := RunIn(100*time.Millisecond, "", "sh", "-c", c.script); err == nil || err.Error() != c.want {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
	if _, err := RunIn(5*time.Second, "", "sh", "-c", "echo no such device >&2; exit 1"); err == nil || err.Error() != "sh: no such device" {
		t.Error(err)
	}
	if out, err := RunIn(5*time.Second, "in", "cat"); err != nil || strings.TrimSpace(out) != "in" {
		t.Error(out, err)
	}
}
