// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"hostweave/internal/api"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
)

const firewallUsage = `usage:
  hostweave firewall                      firewall and open ports of all hosts
  hostweave firewall on|off [HOST]
  hostweave firewall open PORT[/udp] [--host HOST|all] [--from internet|NETWORK] [--note NOTE]
  hostweave firewall close NO`

func cmdFirewall(args []string, host, from, note string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		w := newTable()
		fmt.Fprintln(w, i18n.T("HOST\tINTERNET FIREWALL"))
		for _, h := range v.State.Active() {
			fmt.Fprintf(w, "%s\t%s\n", h.Name, i18n.Text(v.LockText(h.ID)))
		}
		fmt.Fprintln(w, "\n"+i18n.T("NO.\tHOST\tPORT\tACCESS FROM\tDESCRIPTION"))
		fmt.Fprintf(w, "-\t%s\t%d-%d/udp\tinternet\t%s\n", i18n.T("all"), mesh.WGPort, mesh.ClientPort, i18n.T("WireGuard, permanent"))
		for _, r := range v.Policy().RuleList() {
			fmt.Fprintf(w, "%s\t%s\t%s/%s\t%s\t%s\n", r.ID, ruleHost(v, r), r.Ports, r.Proto, r.From, r.Note)
		}
		return w.Flush()
	}
	switch args[0] {
	case "on", "off":
		if len(args) == 2 && host == "" {
			host = args[1]
		} else if len(args) > 1 {
			return errors.New(firewallUsage)
		}
		id := v.Self
		if host != "" {
			if id, err = v.HostByName(host); err != nil {
				return err
			}
		}
		name := v.State.Hosts[id].Name
		if args[0] == "on" {
			return change(mesh.Change{Action: "lock", Host: id}, i18n.T("Firewall turned on: %s", name))
		}
		return change(mesh.Change{Action: "unlock", Host: id}, i18n.T("Firewall turned off: %s", name))
	case "open":
		if len(args) != 2 {
			return errors.New(firewallUsage)
		}
		r := mesh.Rule{Host: v.Self, Proto: "tcp", Ports: args[1], From: from, Note: note}
		if p, proto, ok := strings.Cut(args[1], "/"); ok {
			r.Ports, r.Proto = p, proto
		}
		if host == "all" {
			r.Host = 0
		} else if host != "" {
			if r.Host, err = v.HostByName(host); err != nil {
				return err
			}
		}
		return change(mesh.Change{Action: "open", Rule: r}, openedText(v, r))
	case "close":
		if len(args) == 2 {
			return change(mesh.Change{Action: "close", Rule: mesh.Rule{ID: args[1]}}, i18n.T("Closed the port of rule no. %s", args[1]))
		}
	}
	return errors.New(firewallUsage)
}

// openedText shows the rule the way it was saved: with the whole network that gets access.
func openedText(v mesh.View, r mesh.Rule) string {
	r = mesh.NormRule(r)
	return i18n.T("Opened %s/%s, host: %s, access from: %s", r.Ports, r.Proto, ruleHost(v, r), r.From)
}

func ruleHost(v mesh.View, r mesh.Rule) string {
	if r.Host == 0 {
		return i18n.T("all")
	}
	return v.RuleHost(r)
}

// change sends the change and says what happens next.
func change(q mesh.Change, done string) error {
	var r mesh.ChangeResult
	if err := api.Local("POST", "/policy", q, &r); err != nil {
		return err
	}
	if r.ID != "" {
		done += " " + i18n.T("(no. %s)", r.ID)
	}
	fmt.Println(done)
	if r.Until != 0 {
		fmt.Println(i18n.T("The change is on trial for 2 minutes. Check access over a new connection and run: hostweave confirm"))
		fmt.Println(i18n.T("Without confirmation every host returns to the previous configuration on its own."))
	}
	if v, err := api.View(); err == nil {
		for _, h := range v.State.Active() {
			if v.Stale(h.ID) {
				fmt.Println(i18n.T("Note: %s is not responding and will get this change once it is back.", h.Name))
			}
		}
	}
	return nil
}

func cmdGroup(args []string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	p := v.Policy()
	switch {
	case len(args) == 0:
		w := newTable()
		fmt.Fprintln(w, i18n.T("GROUP\tACCESS TO\tUSERS"))
		for _, g := range p.GroupNames() {
			list := p.Groups[g]
			if g == mesh.AdminGroup {
				list = []string{"all"}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", g, strings.Join(list, ", "), strings.Join(p.Members(g), ", "))
		}
		return w.Flush()
	case args[0] == "set" && len(args) > 2:
		return change(mesh.Change{Action: "group", Name: args[1], List: mesh.SplitList(strings.Join(args[2:], ","))}, i18n.T("Saved group %s", args[1]))
	case args[0] == "remove" && len(args) == 2:
		return change(mesh.Change{Action: "group-remove", Name: args[1]}, i18n.T("Removed group %s", args[1]))
	}
	return errors.New("usage: hostweave group [set NAME TARGET... | remove NAME]")
}

func cmdUser(args []string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		p := v.Policy()
		w := newTable()
		fmt.Fprintln(w, i18n.T("USER\tGROUPS\tDEVICES"))
		for _, u := range v.UserNames() {
			var devs []string
			for _, c := range v.State.ClientList() {
				if c.User == u {
					devs = append(devs, c.Name)
				}
			}
			groups := strings.Join(p.Users[u], ", ")
			if groups == "" {
				groups = i18n.T("no access")
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", u, groups, strings.Join(devs, ", "))
		}
		return w.Flush()
	case args[0] == "set" && len(args) > 2:
		q, err := userChange(v, args[1], args[2:])
		if err != nil {
			return err
		}
		return change(q, i18n.T("Saved groups of user %s", args[1]))
	}
	return errors.New("usage: hostweave user [set USER GROUP... | set USER none]")
}

func userChange(v mesh.View, user string, args []string) (mesh.Change, error) {
	groups := mesh.SplitList(strings.Join(args, ","))
	if len(groups) == 1 && groups[0] == "none" {
		groups = nil
		if !slices.Contains(v.UserNames(), user) { // a misspelled name would look like access taken away
			return mesh.Change{}, fmt.Errorf("no such user: %s", user)
		}
	}
	return mesh.Change{Action: "user", Name: user, List: groups}, nil
}
