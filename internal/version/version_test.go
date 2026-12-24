// SPDX-License-Identifier: AGPL-3.0-or-later

package version

import "testing"

func TestFormat(t *testing.T) {
	for _, c := range []struct{ number, commit, dirty, want string }{
		{"26.12.0-rc.1", "d1fee50", "", "26.12.0-rc.1 (d1fee50)"},
		{"26.12.0+14", "d1fee50", ".dirty", "26.12.0+14 (d1fee50.dirty)"},
		{"", "d1fee50", "", "d1fee50"},
		{"26.12.0", "", "", "26.12.0"},
		{"", "", "", "unknown"},
	} {
		if got := format(c.number, c.commit, c.dirty); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}
