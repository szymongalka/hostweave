// SPDX-License-Identifier: AGPL-3.0-or-later

package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hostweave/internal/mesh"
)

func TestProfile(t *testing.T) {
	c := mesh.Client{IP: "100.96.0.5", Name: "very-long-laptop", User: "anna", Keepalive: 25}
	h := mesh.Host{ID: 7, Name: "frankfurt-am-main", PubKey: testKey, Endpoint: "203.0.113.5:51820"}
	if n := strings.TrimSuffix(filepath.Base(Path(c, h)), ".conf"); len(n) > 15 {
		t.Fatal(n)
	}
	plain := Text(c, h, mesh.Settings{Search: []string{"app.example.com"}}, testKey)
	if strings.Contains(plain, "DNS") || !strings.Contains(plain, "Endpoint = 203.0.113.5:51821\n") {
		t.Fatal(plain)
	}
	if s := Text(c, h, mesh.Settings{DNS: []string{"100.80.0.5"}, Search: []string{"app.example.com"}}, testKey); !strings.Contains(s, "\nDNS = 100.80.0.5, app.example.com\n") {
		t.Fatal(s)
	}
	named := h
	named.Endpoint = "fra.example.com:7"
	if s := Text(c, named, mesh.Settings{}, testKey); !strings.Contains(s, "Endpoint = fra.example.com:51821\n") {
		t.Fatal(s)
	}
	dir := t.TempDir()
	files, err := Write(dir, c, []mesh.Host{h}, mesh.Settings{}, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(files[0]); st.Mode().Perm() != 0o600 {
		t.Fatal(st.Mode())
	}
	if _, err := Write(dir, c, []mesh.Host{h}, mesh.Settings{}, testKey); err == nil {
		t.Fatal("overwrote an existing profile")
	}
}

// A host may be named h3, and one with a long name may have the number 3.
func TestProfileNamesDiffer(t *testing.T) {
	c := mesh.Client{Name: "laptop", User: "anna"}
	if a, b := Path(c, mesh.Host{ID: 3, Name: "frankfurt-am-main"}), Path(c, mesh.Host{ID: 5, Name: "h3"}); a == b {
		t.Fatal("both hosts have the profile", a)
	}
}

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
