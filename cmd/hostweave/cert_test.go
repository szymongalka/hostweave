// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"

	"hostweave/internal/mesh"
)

func TestCertToRemove(t *testing.T) {
	v := mesh.View{State: mesh.NewState(), Status: map[int]mesh.Status{1: {Certs: []string{"a", "c"}}}}
	v.State.Hosts[1] = mesh.Host{ID: 1, Name: "waw"}
	for _, c := range []mesh.Cert{{Fingerprint: "a", Name: "laptop", Deleted: true}, {Fingerprint: "b", Name: "laptop"}, {Fingerprint: "c", Name: "tablet", Deleted: true}} {
		v.State.Certs[c.Fingerprint] = c
	}
	for _, key := range []string{"laptop", "b"} {
		if c, err := certToRemove(v, key); err != nil || c.Fingerprint != "b" {
			t.Fatal("the certificate in use must win over the removed one", key, c, err)
		}
	}
	if _, err := certToRemove(v, "tablet"); err == nil || !strings.Contains(err.Error(), "already being removed; waiting for: waw") {
		t.Fatal("a certificate still on the list was called missing", err)
	}
	if _, err := certToRemove(v, "phone"); err == nil || err.Error() != "no such certificate" {
		t.Fatal(err)
	}
}
