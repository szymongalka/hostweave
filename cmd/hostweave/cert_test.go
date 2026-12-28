// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"

	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/panel"
	"hostweave/internal/system"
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

// Browsers and openssl show a fingerprint in capital letters, with colons.
func TestFingerprintFormat(t *testing.T) {
	stateDirForTest(t)
	for name, v := range map[string]any{"state.json": mesh.NewState(), "local.json": network.Local{ID: 1}} {
		if err := system.WriteJSON(name, v); err != nil {
			t.Fatal(err)
		}
	}
	fp := strings.Repeat("0a1b2c3d", 8)
	shown := "0A:1B:2C:3D" + strings.Repeat(":0A:1B:2C:3D", 7)
	v := mesh.View{State: mesh.NewState()}
	v.State.Certs[fp] = mesh.Cert{Fingerprint: fp, Name: "laptop"}
	if c, err := certToRemove(v, shown); err != nil || c.Name != "laptop" {
		t.Error("hostweave cert remove:", err)
	}
	if err := system.WriteJSON("web.json", panel.Config{Certs: []panel.Cert{{Name: "laptop", Fingerprint: fp}}}); err != nil {
		t.Fatal(err)
	}
	if err := cmdWeb([]string{"cert", "remove", shown}, panel.OIDC{}, ""); err != nil {
		t.Error("hostweave web cert remove:", err)
	}
}
