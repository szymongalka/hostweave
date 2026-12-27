// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"

	"hostweave/internal/mesh"
)

func TestNewDNS(t *testing.T) {
	for _, c := range []struct{ args, search, want string }{
		{"192.0.2.53", "", "192.0.2.53 app.example.com"},
		{"192.0.2.53,192.0.2.54", "example.org", "192.0.2.53,192.0.2.54 example.org"},
		{"", "example.org", "100.80.0.5 example.org"},
		{"", "off", "100.80.0.5 "}, // only the domains
		{"192.0.2.53", "off", "192.0.2.53 "},
		{"off", "", " "},
	} {
		s := newDNS(mesh.Settings{DNS: []string{"100.80.0.5"}, Search: []string{"app.example.com"}}, strings.Fields(c.args), c.search)
		if got := strings.Join(s.DNS, ",") + " " + strings.Join(s.Search, ","); got != c.want {
			t.Errorf("%q --search %q: %q, want %q", c.args, c.search, got, c.want)
		}
	}
}
