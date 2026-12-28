// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"hostweave/internal/api"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
	"hostweave/internal/profile"
)

func cmdClient(args []string, user, ip, out string, external, phone, asQR bool) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	if len(args) == 0 || (len(args) == 1 && args[0] == "list") {
		w := newTable()
		fmt.Fprintln(w, i18n.T("CLIENT\tADDRESS\tTYPE\tSTATE\tVIA\tCONNECTION"))
		for _, c := range v.State.ClientList() {
			state, via, seen := v.ClientState(c)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Label(), c.IP, i18n.Text(c.Group()), i18n.Text(state), via, i18n.Text(mesh.Ago(seen)))
		}
		return w.Flush()
	}
	if len(args) != 2 {
		return errors.New("usage: hostweave client [list | add NAME --user U | rekey K | enable K | disable K | remove K]")
	}
	req := api.ClientReq{Action: args[0]}
	if req.Action == "add" {
		req.Name, req.User, req.IP, req.External, req.Keepalive = args[1], user, ip, external, mesh.Keepalive
		if phone {
			req.Keepalive = mesh.PhoneKeepalive
		}
		if user == "" {
			return errors.New("give the owner of the device: --user NAME")
		}
	} else {
		c, err := v.ClientByName(args[1])
		if err != nil {
			return err
		}
		req.IP = c.IP
	}
	if req.Action != "add" && req.Action != "rekey" {
		var c mesh.Client
		if err := api.Local("POST", "/client", req, &c); err != nil {
			return err
		}
		fmt.Println(i18n.T("Done:"), c.Label())
		return nil
	}
	hosts := v.State.PublicHosts()
	if !asQR { // checked before the key is issued, so that it is not lost
		dev := mesh.Client{Name: args[1], User: user}
		if req.Action == "rekey" {
			dev = v.State.Clients[req.IP]
		}
		for _, h := range hosts {
			p := filepath.Join(out, profile.Path(dev, h))
			if _, err := os.Stat(p); err == nil {
				return fmt.Errorf("file %s already exists; remove it or give another directory: --out", p)
			}
		}
	}
	c, priv, err := api.IssueClient(req)
	if err != nil {
		return err
	}
	if len(v.Policy().Users[c.User]) == 0 {
		fmt.Println(i18n.T("User %s has no access to anything yet. Grant it: hostweave user set %s GROUP", c.User, c.User))
	}
	fmt.Println(i18n.T("%s has address %s. The private key is only in the profiles below and cannot be recovered.", c.Label(), c.IP))
	if asQR {
		for _, h := range hosts {
			q, err := profile.QR(profile.Text(c, h, v.State.Settings, priv))
			if err != nil {
				return err
			}
			fmt.Printf("\n%s\n%s", h.Name, q)
		}
		return nil
	}
	files, err := profile.Write(out, c, hosts, v.State.Settings, priv)
	for _, f := range files {
		fmt.Println("  " + f)
	}
	if err != nil {
		return fmt.Errorf("the client exists, but not all profiles were saved: %w (fix the cause and run: hostweave client rekey %s)", err, c.Label())
	}
	return nil
}

// newDNS changes only what the user gave.
func newDNS(s mesh.Settings, args []string, search string) mesh.Settings {
	if len(args) == 1 && args[0] == "off" {
		s = mesh.Settings{}
	} else if len(args) > 0 {
		s.DNS = mesh.SplitList(strings.Join(args, ","))
	}
	if search == "off" {
		s.Search = nil
	} else if search != "" {
		s.Search = mesh.SplitList(search)
	}
	return s
}

func cmdDNS(args []string, search string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	s := v.State.Settings
	if len(args) == 0 && search == "" {
		if len(s.DNS) == 0 {
			fmt.Println(i18n.T("DNS servers: not set"))
		} else {
			fmt.Println(i18n.T("DNS servers:"), strings.Join(s.DNS, ", "))
		}
		fmt.Println(i18n.T("Search domains:"), strings.Join(s.Search, ", "))
		return nil
	}
	var ok bool
	s = newDNS(s, args, search)
	if err := api.Local("POST", "/dns", s, &ok); err != nil {
		return err
	}
	fmt.Println(dnsSavedText(s))
	return nil
}

func dnsSavedText(s mesh.Settings) string {
	text := i18n.T("Saved. New profiles will use the new settings; in profiles already issued, change the DNS line by hand.")
	if len(s.DNS) == 0 && len(s.Search) > 0 {
		text += "\n" + i18n.T("Note: search domains are written to profiles only together with DNS servers: hostweave dns SERVERS")
	}
	return text
}
