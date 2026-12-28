// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/panel"
	"hostweave/internal/system"
)

func TestPanelConfig(t *testing.T) {
	stateDirForTest(t)
	for name, v := range map[string]any{"state.json": mesh.NewState(), "local.json": network.Local{ID: 1}} {
		if err := system.WriteJSON(name, v); err != nil {
			t.Fatal(err)
		}
	}
	cert, err := panel.ServerCert(mesh.HostIP(1))
	if err != nil {
		t.Fatal(err)
	}
	pem := filepath.Join(system.StateDir, "web.pem")
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("hidden\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := panel.OIDC{Issuer: "https://sso.example.com", ClientID: "hostweave", User: "123", URL: "https://Panel.example.com:443/"}
	steps := []struct {
		args string
		oidc panel.OIDC
		ok   bool
	}{
		{"cert " + pem, panel.OIDC{}, true},
		{"cert " + pem, panel.OIDC{}, false},
		{"cert " + secret, panel.OIDC{}, false},
		{"oidc", good, true},
		{"oidc", panel.OIDC{Issuer: "http://sso.example.com", ClientID: "hostweave", User: "123", URL: good.URL}, false},
		{"oidc", panel.OIDC{Issuer: good.Issuer, ClientID: "hostweave", URL: good.URL}, false},
		{"oidc", panel.OIDC{Issuer: good.Issuer, ClientID: "hostweave", User: "123", URL: "https://panel.example.com/a"}, false},
		{"on", panel.OIDC{}, true},
		{"on now", panel.OIDC{}, false},
	}
	for _, s := range steps {
		if err := cmdWeb(strings.Fields(s.args), s.oidc, secret); (err == nil) != s.ok {
			t.Error(s.args, err)
		}
	}
	c, err := panel.LoadConfig()
	if err != nil || !c.On || len(c.Certs) != 1 || c.Certs[0].Fingerprint != panel.Fingerprint(cert.Leaf) || c.OIDC.Secret != "hidden" || c.OIDC.URL != "https://panel.example.com" {
		t.Fatal(c, err)
	}
	for _, f := range []string{"web.json", "web.pem"} {
		if st, err := os.Stat(filepath.Join(system.StateDir, f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Error(f, st, err)
		}
	}
	if again, _ := panel.ServerCert(mesh.HostIP(1)); panel.Fingerprint(again.Leaf) != panel.Fingerprint(cert.Leaf) {
		t.Error("the certificate changed for no reason")
	}
	for _, args := range []string{"cert remove " + c.Certs[0].Fingerprint, "oidc off", "off"} {
		if err := cmdWeb(strings.Fields(args), panel.OIDC{}, ""); err != nil {
			t.Error(args, err)
		}
	}
	if c, _ := panel.LoadConfig(); c.On || len(c.Certs) != 0 || c.OIDC != nil {
		t.Error(c)
	}
}

func TestWhoCanLogIn(t *testing.T) {
	now := time.Unix(1000, 0)
	view := func(certs ...mesh.Cert) mesh.View {
		v := mesh.View{State: mesh.NewState()}
		for _, c := range certs {
			v.State.Certs[c.Fingerprint] = c
		}
		return v
	}
	good := mesh.Cert{Fingerprint: "aa", Name: "jan", Expires: 2000}
	const nobody = "Nobody can log in"
	for name, c := range map[string]struct {
		view mesh.View
		err  error
		conf panel.Config
		want string
		not  string
	}{
		"a good one":              {view: view(good), want: "whole network: 1", not: nobody},
		"only an expired":         {view: view(mesh.Cert{Fingerprint: "bb", Name: "old", Expires: 900}), want: nobody, not: "whole network"},
		"only a removed":          {view: view(mesh.Cert{Fingerprint: "cc", Name: "gone", Expires: 2000, Deleted: true}), want: nobody, not: "whole network"},
		"the agent is down":       {err: errors.New("agent is down"), want: "agent is not responding", not: nobody},
		"one of this host":        {view: view(), conf: panel.Config{Certs: []panel.Cert{{Fingerprint: "dd"}}}, not: nobody},
		"an expired of this host": {view: view(), conf: panel.Config{Certs: []panel.Cert{{Fingerprint: "ee", Expires: 900}}}, want: nobody},
		"a good one of this host": {view: view(), conf: panel.Config{Certs: []panel.Cert{{Fingerprint: "ee", Expires: 900}, {Fingerprint: "ff", Expires: 2000}}}, not: nobody},
	} {
		got := loginText(c.conf, c.view, c.err, now)
		if !strings.Contains(got, c.want) || c.not != "" && strings.Contains(got, c.not) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// The whole usage does not say which option is wrong.
func TestOIDCAddressError(t *testing.T) {
	stateDirForTest(t)
	for name, v := range map[string]any{"state.json": mesh.NewState(), "local.json": network.Local{ID: 1}} {
		if err := system.WriteJSON(name, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, url := range []string{"http://panel.example.com", "panel.example.com", "https://panel.example.com/a"} {
		err := cmdWeb([]string{"oidc"}, panel.OIDC{Issuer: "https://sso.example.com", ClientID: "hostweave", User: "123", URL: url}, "")
		if err == nil || !strings.Contains(err.Error(), url) || strings.Contains(err.Error(), "usage") {
			t.Errorf("%s: %v", url, err)
		}
	}
	if err := cmdWeb([]string{"oidc"}, panel.OIDC{}, ""); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Error("without any option the usage helps the most:", err)
	}
}

// "remove" is not the name of a certificate file.
func TestRemoveWithoutFingerprint(t *testing.T) {
	stateDirForTest(t)
	for name, v := range map[string]any{"state.json": mesh.NewState(), "local.json": network.Local{ID: 1}} {
		if err := system.WriteJSON(name, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmdWeb([]string{"cert", "remove"}, panel.OIDC{}, ""); err == nil || !strings.Contains(err.Error(), "FINGERPRINT") {
		t.Fatal(err)
	}
}

func stateDirForTest(t *testing.T) {
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
}
