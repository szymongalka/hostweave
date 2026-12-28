// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"

	"hostweave/internal/mesh"
	"hostweave/internal/profile"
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

// A profile gets the search domains only together with the servers.
func TestDNSSavedText(t *testing.T) {
	const note = "search domains are written to profiles only together with DNS servers"
	for _, c := range []struct {
		dns, search string
		note        bool
	}{
		{"192.0.2.53", "example.org", false}, {"192.0.2.53", "", false}, {"", "", false}, {"", "example.org", true},
	} {
		s := mesh.Settings{DNS: strings.Fields(c.dns), Search: strings.Fields(c.search)}
		inProfile := c.search != "" && strings.Contains(profile.Text(mesh.Client{}, mesh.Host{}, s, ""), c.search)
		if c.search != "" && inProfile == c.note {
			t.Fatalf("%+v: the profile has changed, and this note with it", s)
		}
		if got := dnsSavedText(s); strings.Contains(got, note) != c.note {
			t.Errorf("%+v: %s", s, got)
		}
	}
}
