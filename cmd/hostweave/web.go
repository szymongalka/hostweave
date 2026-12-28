// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"hostweave/internal/agent"
	"hostweave/internal/api"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
	"hostweave/internal/panel"
	"hostweave/internal/system"
)

const webUsage = `usage:
  hostweave web                           panel state
  hostweave web on|off
  hostweave web cert FILE.crt             let in clients with this certificate
  hostweave web cert remove FINGERPRINT
  hostweave web oidc --issuer URL --client-id ID --user SUB|E-MAIL --url URL [--secret-file FILE|-]
  hostweave web oidc off`

func printWeb(c panel.Config, ip string) error {
	if c.On {
		cert, err := panel.ServerCert(ip)
		if err != nil {
			return err
		}
		fmt.Println(i18n.T("Panel: on, https://%s:%d\nSHA-256 fingerprint of the panel certificate: %s", ip, panel.WebPort, panel.Fingerprint(cert.Leaf)))
	} else {
		fmt.Println(i18n.T("Panel: off"))
	}
	for _, k := range c.Certs {
		fmt.Println(i18n.T("Client certificate: %s  %s", k.Fingerprint, k.Name))
	}
	if o := c.OIDC; o != nil {
		fmt.Println(i18n.T("OIDC: %s, user %s, panel address %s", o.Issuer, o.User, o.URL))
	}
	v, err := api.View()
	fmt.Print(loginText(c, v, err, time.Now()))
	return nil
}

// loginText tells about the certificates of the whole network, which work without any setting here, and whether anybody can log in.
func loginText(c panel.Config, v mesh.View, down error, now time.Time) string {
	if down != nil {
		return i18n.T("The certificates of the whole network are not known, because the agent is not responding.") + "\n"
	}
	shared := 0
	for _, k := range v.State.CertList() {
		if !k.Deleted && !k.Expired(now) {
			shared++
		}
	}
	switch {
	case shared > 0:
		return i18n.T("Certificates of the whole network: %d, see hostweave cert", shared) + "\n"
	case !slices.ContainsFunc(c.Certs, func(k panel.Cert) bool { return k.Expires == 0 || now.Unix() < k.Expires }) && c.OIDC == nil:
		return i18n.T("Nobody can log in until you add a client certificate or OIDC.") + "\n"
	}
	return ""
}

// cmdWeb only changes a file on this host; the agent notices the change itself.
func cmdWeb(args []string, o panel.OIDC, secretFile string) error {
	a, err := agent.Load()
	if err != nil {
		return err
	}
	var c panel.Config // an invalid configuration must be fixable too
	if err := system.ReadJSON("web.json", &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ip := mesh.HostIP(a.Local.ID)
	switch cmd := strings.Join(args, " "); {
	case cmd == "":
		return printWeb(c, ip)
	case cmd == "on", cmd == "off":
		if c.On = cmd == "on"; c.On { // the certificate is created before the agent sees the change
			if _, err := panel.ServerCert(ip); err != nil {
				return err
			}
		}
	case cmd == "oidc off":
		c.OIDC = nil
	case cmd == "oidc":
		if o.URL == "" {
			return errors.New(webUsage)
		}
		origin, err := panel.Origin(o.URL)
		if err != nil {
			return fmt.Errorf("invalid panel address %s; use https:// and the host name only, for example https://panel.example.com", o.URL)
		}
		o.URL = origin
		if o.Secret, err = panel.ReadSecret(secretFile); err != nil {
			return err
		}
		c.OIDC = &o
	case len(args) == 2 && args[0] == "cert" && args[1] != "remove": // without a fingerprint
		k, err := panel.ReadCert(args[1])
		if err != nil {
			return err
		}
		if slices.ContainsFunc(c.Certs, func(x panel.Cert) bool { return x.Fingerprint == k.Fingerprint }) {
			return errors.New("this certificate is already added")
		}
		c.Certs = append(c.Certs, k)
	case len(args) == 3 && args[0] == "cert" && args[1] == "remove":
		n := len(c.Certs)
		c.Certs = slices.DeleteFunc(c.Certs, func(x panel.Cert) bool { return x.Fingerprint == plainFingerprint(args[2]) })
		if len(c.Certs) == n {
			return errors.New("no certificate with this fingerprint; hostweave web shows the full fingerprints")
		}
	default:
		return errors.New(webUsage)
	}
	if err := c.Valid(); err != nil {
		return err
	}
	if err := system.WriteJSON("web.json", c); err != nil {
		return err
	}
	fmt.Println(i18n.T("Saved. The agent will apply the change within a few seconds and end open panel sessions."))
	return printWeb(c, ip)
}
