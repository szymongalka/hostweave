// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"testing"

	"hostweave/internal/mesh"
)

// The agent saves the whole network, so a message with a single address would hide who gets access.
func TestOpenedText(t *testing.T) {
	v := mesh.View{Self: 1, State: mesh.NewState()}
	v.State.Hosts[1] = mesh.Host{ID: 1, Name: "waw"}
	for _, c := range []struct {
		rule mesh.Rule
		want string
	}{
		{mesh.Rule{Host: 1, Proto: "tcp", Ports: "443", From: "internet"}, "Opened 443/tcp, host: waw, access from: internet"},
		{mesh.Rule{Proto: "TCP", Ports: "0443", From: "203.0.113.7/24"}, "Opened 443/tcp, host: all, access from: 203.0.113.0/24"},
		{mesh.Rule{Host: 1, Proto: "udp", Ports: "53", From: "203.0.113.7"}, "Opened 53/udp, host: waw, access from: 203.0.113.7/32"},
	} {
		if got := openedText(v, c.rule); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// A misspelled name must not look like access taken away.
func TestTakeAccessFromUnknownUser(t *testing.T) {
	v := mesh.View{State: mesh.NewState()}
	v.State.Access.Cur.Users = map[string][]string{"alice": {"admin"}}
	v.State.Clients["100.96.0.5"] = mesh.Client{IP: "100.96.0.5", Name: "phone", User: "jan"}
	for _, c := range []struct {
		user, group string
		ok          bool
	}{{"alice", "none", true}, {"jan", "none", true}, {"alcie", "none", false}, {"", "none", false}, {"new", "admin", true}} {
		if _, err := userChange(v, c.user, []string{c.group}); (err == nil) != c.ok {
			t.Errorf("%q %s: %v", c.user, c.group, err)
		}
	}
}
