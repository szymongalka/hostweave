// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"hostweave/internal/api"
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
		fmt.Fprintln(w, "KLIENT\tADRES\tTYP\tSTAN\tPRZEZ\tPOŁĄCZENIE")
		for _, c := range v.State.ClientList() {
			state, via, seen := v.ClientState(c)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Label(), c.IP, c.Group(), state, via, mesh.Ago(seen))
		}
		return w.Flush()
	}
	if len(args) != 2 {
		return errors.New("użycie: hostweave client [list | add NAZWA --user U | rekey K | enable K | disable K | remove K]")
	}
	req := api.ClientReq{Action: args[0]}
	if req.Action == "add" {
		req.Name, req.User, req.IP, req.External, req.Keepalive = args[1], user, ip, external, mesh.Keepalive
		if phone {
			req.Keepalive = mesh.PhoneKeepalive
		}
		if user == "" {
			return errors.New("podaj właściciela urządzenia: --user NAZWA")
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
		fmt.Println("Gotowe:", c.Label())
		return nil
	}
	hosts := v.State.PublicHosts()
	if !asQR { // sprawdzamy przed wydaniem klucza, żeby go nie stracić
		dev := mesh.Client{Name: args[1], User: user}
		if req.Action == "rekey" {
			dev = v.State.Clients[req.IP]
		}
		for _, h := range hosts {
			p := filepath.Join(out, profile.Path(dev, h))
			if _, err := os.Stat(p); err == nil {
				return fmt.Errorf("plik %s już istnieje; usuń go albo podaj inny katalog: --out", p)
			}
		}
	}
	c, priv, err := api.IssueClient(req)
	if err != nil {
		return err
	}
	if len(v.Policy().Users[c.User]) == 0 {
		fmt.Printf("Użytkownik %s nie ma jeszcze dostępu do niczego. Nadaj go: hostweave user set %s GRUPA\n", c.User, c.User)
	}
	fmt.Printf("%s ma adres %s. Klucz prywatny jest tylko w profilach poniżej i nie da się go odzyskać.\n", c.Label(), c.IP)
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
		return fmt.Errorf("klient istnieje, ale nie zapisano wszystkich profili: %w (usuń przeszkodę i wykonaj: hostweave client rekey %s)", err, c.Label())
	}
	return nil
}

func cmdDNS(args []string, search string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	s := v.State.Settings
	if len(args) == 0 && search == "" {
		if len(s.DNS) == 0 {
			fmt.Println("Serwery DNS: nieustawione")
		} else {
			fmt.Println("Serwery DNS:", strings.Join(s.DNS, ", "))
		}
		fmt.Println("Domeny wyszukiwania:", strings.Join(s.Search, ", "))
		return nil
	}
	if len(args) == 1 && args[0] == "off" {
		s = mesh.Settings{}
	} else if len(args) > 0 {
		s.DNS = mesh.SplitList(strings.Join(args, ","))
	}
	if search != "" {
		s.Search = mesh.SplitList(search)
	}
	var ok bool
	if err := api.Local("POST", "/dns", s, &ok); err != nil {
		return err
	}
	fmt.Println("Zapisano. Nowe ustawienia trafią do nowych profili; w już wydanych trzeba zmienić linię DNS ręcznie.")
	return nil
}
