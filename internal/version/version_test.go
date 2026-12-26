// SPDX-License-Identifier: AGPL-3.0-or-later

package version

import "testing"

func TestJoinCommand(t *testing.T) {
	defer func() { url = "" }()
	if got := JoinCommand("abc"); got != "sudo ./hostweave join abc" {
		t.Error(got)
	}
	url = "https://example.com/26.12.0"
	if got := JoinCommand("abc"); got != "curl -fsSL https://example.com/26.12.0/install.sh | sudo sh -s -- join abc" {
		t.Error(got)
	}
}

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
