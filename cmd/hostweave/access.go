// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"strings"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
)

const firewallUsage = `użycie:
  hostweave firewall                      zapora i otwarte porty wszystkich hostów
  hostweave firewall on|off [HOST]
  hostweave firewall open PORT[/udp] [--host HOST|all] [--from internet|SIEĆ] [--note OPIS]
  hostweave firewall close NR`

func cmdFirewall(args []string, host, from, note string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		w := newTable()
		fmt.Fprintln(w, "HOST\tZAPORA OD INTERNETU")
		for _, h := range v.State.Active() {
			fmt.Fprintf(w, "%s\t%s\n", h.Name, v.LockText(h.ID))
		}
		fmt.Fprintln(w, "\nNR\tHOST\tPORT\tDOSTĘP Z\tOPIS")
		fmt.Fprintf(w, "-\twszystkie\t%d-%d/udp\tinternet\tWireGuard, na stałe\n", mesh.WGPort, mesh.ClientPort)
		for _, r := range v.Policy().RuleList() {
			fmt.Fprintf(w, "%s\t%s\t%s/%s\t%s\t%s\n", r.ID, v.RuleHost(r), r.Ports, r.Proto, r.From, r.Note)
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
			return change(mesh.Change{Action: "lock", Host: id}, "Włączono zaporę: "+name)
		}
		return change(mesh.Change{Action: "unlock", Host: id}, "Wyłączono zaporę: "+name)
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
		return change(mesh.Change{Action: "open", Rule: r}, fmt.Sprintf("Otwarto %s/%s, host: %s, dostęp z: %s", r.Ports, r.Proto, v.RuleHost(r), r.From))
	case "close":
		if len(args) == 2 {
			return change(mesh.Change{Action: "close", Rule: mesh.Rule{ID: args[1]}}, "Zamknięto port z reguły nr "+args[1])
		}
	}
	return errors.New(firewallUsage)
}

// change wysyła zmianę i mówi, co z nią dalej.
func change(q mesh.Change, done string) error {
	var r mesh.ChangeResult
	if err := api.Local("POST", "/policy", q, &r); err != nil {
		return err
	}
	if r.ID != "" {
		done += " (nr " + r.ID + ")"
	}
	fmt.Println(done)
	if r.Until != 0 {
		fmt.Println("Zmiana działa próbnie przez 2 minuty. Sprawdź dostęp w nowym połączeniu i wykonaj: hostweave confirm")
		fmt.Println("Bez potwierdzenia każdy host sam wróci do poprzedniej konfiguracji.")
	}
	if v, err := api.View(); err == nil {
		for _, h := range v.State.Active() {
			if v.Stale(h.ID) {
				fmt.Printf("Uwaga: %s nie odpowiada i dostanie tę zmianę dopiero po powrocie.\n", h.Name)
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
		fmt.Fprintln(w, "GRUPA\tDOSTĘP DO\tUŻYTKOWNICY")
		for _, g := range p.GroupNames() {
			list := p.Groups[g]
			if g == mesh.AdminGroup {
				list = []string{"all"}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", g, strings.Join(list, ", "), strings.Join(p.Members(g), ", "))
		}
		return w.Flush()
	case args[0] == "set" && len(args) > 2:
		return change(mesh.Change{Action: "group", Name: args[1], List: mesh.SplitList(strings.Join(args[2:], ","))}, "Zapisano grupę "+args[1])
	case args[0] == "remove" && len(args) == 2:
		return change(mesh.Change{Action: "group-remove", Name: args[1]}, "Usunięto grupę "+args[1])
	}
	return errors.New("użycie: hostweave group [set NAZWA MIEJSCE... | remove NAZWA]")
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
		fmt.Fprintln(w, "UŻYTKOWNIK\tGRUPY\tURZĄDZENIA")
		for _, u := range v.UserNames() {
			var devs []string
			for _, c := range v.State.ClientList() {
				if c.User == u {
					devs = append(devs, c.Name)
				}
			}
			groups := strings.Join(p.Users[u], ", ")
			if groups == "" {
				groups = "brak dostępu"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", u, groups, strings.Join(devs, ", "))
		}
		return w.Flush()
	case args[0] == "set" && len(args) > 2:
		groups := mesh.SplitList(strings.Join(args[2:], ","))
		if len(groups) == 1 && groups[0] == "none" {
			groups = nil
		}
		return change(mesh.Change{Action: "user", Name: args[1], List: groups}, "Zapisano grupy użytkownika "+args[1])
	}
	return errors.New("użycie: hostweave user [set UŻYTKOWNIK GRUPA... | set UŻYTKOWNIK none]")
}
