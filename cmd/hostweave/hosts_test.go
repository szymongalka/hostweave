// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import "testing"

func TestEndpointText(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.5":      "The public address of this host is now 203.0.113.5:51820.",
		"Home.example.com": "The public address of this host is now home.example.com:51820.",
		"none":             "This host no longer has a public address.",
	} {
		if got := endpointText(in); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}
