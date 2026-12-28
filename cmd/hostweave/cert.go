// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/cert"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
)

const certUsage = `usage:
  hostweave cert                          certificates and hosts they are missing on
  hostweave cert add NAME [--out DIR]     create one and save it for the browser
  hostweave cert add NAME --file FILE.crt add an existing one
  hostweave cert remove NAME`

func cmdCert(args []string, out, file string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		w := newTable()
		fmt.Fprintln(w, i18n.T("NAME\tSTATE\tVALID UNTIL\tWAITING FOR\tFINGERPRINT"))
		for _, c := range v.CertList() {
			st := v.CertState(c, time.Now())
			waits := strings.Join(v.CertWaits(c), ", ")
			if st == "expired" {
				waits = ""
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.Name, i18n.Text(st), time.Unix(c.Expires, 0).Format(time.DateOnly), waits, c.Fingerprint)
		}
		return w.Flush()
	case len(args) == 2 && args[0] == "add" && file != "":
		der, err := cert.Read(file)
		if err != nil {
			return err
		}
		var c mesh.Cert
		if err := api.Local("POST", "/cert", api.CertReq{Action: "add", Name: args[1], Data: der}, &c); err != nil {
			return err
		}
		fmt.Println(i18n.T("Added certificate %s", c.Name))
	case len(args) == 2 && args[0] == "add":
		f, err := cert.Issue(args[1], out)
		if err != nil {
			return err
		}
		fmt.Println(i18n.T("Created certificate %s", f.Cert.Name))
		fmt.Println(i18n.T("File: %s", f.Path))
		fmt.Println(i18n.T("Password: %s", f.Password))
		fmt.Println(i18n.T("Copy the file to your device, import it into the browser and delete it here.\nThen open the Incus web UI: https://%s:8443", mesh.HostIP(v.Self)))
	case len(args) == 2 && args[0] == "remove":
		c, err := certToRemove(v, args[1])
		if err != nil {
			return err
		}
		if err := api.Local("POST", "/cert", api.CertReq{Action: "remove", Fingerprint: c.Fingerprint}, &c); err != nil {
			return err
		}
		fmt.Println(i18n.T("Removed certificate %s", c.Name))
		for _, h := range v.State.Active() {
			if v.Stale(h.ID) {
				fmt.Println(i18n.T("Note: %s is not responding and will get this change once it is back.", h.Name))
			}
		}
	default:
		return errors.New(certUsage)
	}
	return nil
}

// certToRemove finds a certificate by its name or fingerprint.
func certToRemove(v mesh.View, key string) (mesh.Cert, error) {
	err := errors.New("no such certificate")
	for _, c := range v.CertList() {
		switch {
		case c.Name != key && c.Fingerprint != plainFingerprint(key):
		case c.Deleted: // but there may be a new one with the same name
			err = fmt.Errorf("certificate %s is already being removed; waiting for: %s", c.Name, strings.Join(v.CertWaits(c), ", "))
		default:
			return c, nil
		}
	}
	return mesh.Cert{}, err
}

// plainFingerprint accepts the way browsers and openssl show it: AB:CD:EF.
func plainFingerprint(s string) string { return strings.ToLower(strings.ReplaceAll(s, ":", "")) }
