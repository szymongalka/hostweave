// SPDX-License-Identifier: AGPL-3.0-or-later

// Hostweave łączy samodzielne hosty Incus w jedną sieć: WireGuard, GRE, eBGP i wspólne adresy.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"

	"hostweave/internal/agent"
	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/panel"
	"hostweave/internal/setup"
	"hostweave/internal/tui"
	"hostweave/internal/version"
)

const usage = `hostweave - wspólna sieć dla samodzielnych hostów Incus

  hostweave                              interfejs tekstowy (TUI)
  hostweave init --name N --endpoint IP  utwórz sieć na pierwszym, publicznym hoście
  hostweave invite                       wypisz jednorazowy token dla nowego hosta (ważny godzinę)
  hostweave join TOKEN --name N [--endpoint IP]
                                       dołącz ten host; --endpoint tylko dla hosta publicznego
  hostweave status [--json]              stan sieci
  hostweave move [Z_HOSTA:]INSTANCJA HOST [--project P]
                                       przenieś instancję z zachowaniem adresu
  hostweave remove HOST                  usuń host z sieci
  hostweave client                       lista klientów WireGuard
  hostweave client add NAZWA --user U    dodaj klienta i zapisz profil dla każdego hosta publicznego
      [--external] [--phone] [--ip ADRES] [--out KATALOG] [--qr]
  hostweave client rekey|enable|disable|remove KLIENT
  hostweave dns [SERWERY|off] [--search DOMENY]
                                       DNS wpisywany do profili klientów
  hostweave endpoint IP|none             zmień publiczny adres tego hosta
  hostweave firewall                     zapora i otwarte porty wszystkich hostów
  hostweave firewall on|off [HOST]       zamknij od strony internetu wszystko poza WireGuard
  hostweave firewall open PORT[/udp] [--host HOST|all] [--from internet|SIEĆ] [--note OPIS]
  hostweave firewall close NR
  hostweave group                        grupy dostępu
  hostweave group set NAZWA MIEJSCE...   np. all, hosts:22, instances, 100.80.0.5:443
  hostweave group remove NAZWA
  hostweave user                         użytkownicy i ich grupy
  hostweave user set UŻYTKOWNIK GRUPA... | none
  hostweave confirm | revert             zatwierdź albo cofnij zmianę dostępu
  hostweave leave                        odłącz ten host i usuń jego klucze
  hostweave version                      wersja programu
  ./hostweave upgrade                    zainstaluj tę wersję programu na hoście
  hostweave web                          panel WWW na tym hoście
  hostweave web on|off
  hostweave web cert PLIK.crt            wpuszczaj z tym certyfikatem klienta
  hostweave web cert remove ODCISK
  hostweave web oidc --issuer URL --client-id ID --user SUB|E-MAIL --url URL [--secret-file PLIK|-]
  hostweave web oidc off
`

// parse pozwala podawać opcje także po argumentach.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for {
		_ = fs.Parse(args)
		if fs.NArg() == 0 {
			return pos
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func main() {
	log.SetFlags(0)
	cmd := "tui"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	host, _ := os.Hostname()
	name := fs.String("name", host, "nazwa hosta")
	endpoint := fs.String("endpoint", "", "publiczny adres IP")
	project := fs.String("project", "default", "projekt Incusa")
	asJSON := fs.Bool("json", false, "wynik w JSON")
	user := fs.String("user", "", "właściciel urządzenia; w OIDC sub albo e-mail administratora")
	ip := fs.String("ip", "", "stały adres klienta")
	out := fs.String("out", "", "katalog na profile")
	onHost := fs.String("host", "", "host reguły albo all")
	from := fs.String("from", "internet", "skąd wolno się łączyć")
	note := fs.String("note", "", "opis reguły")
	search := fs.String("search", "", "domeny wyszukiwania")
	external := fs.Bool("external", false, "klient zewnętrzny")
	phone := fs.Bool("phone", false, "telefon: rzadsze podtrzymywanie połączenia")
	asQR := fs.Bool("qr", false, "pokaż kody QR zamiast zapisywać pliki")
	issuer := fs.String("issuer", "", "wystawca OIDC")
	clientID := fs.String("client-id", "", "identyfikator panelu u wystawcy OIDC")
	panelURL := fs.String("url", "", "adres panelu w przeglądarce, np. https://panel.example.com")
	secretFile := fs.String("secret-file", "", "plik z sekretem OIDC; - oznacza standardowe wejście")
	var args []string
	if len(os.Args) > 2 {
		args = parse(fs, os.Args[2:])
	}
	need := func(n int) {
		if len(args) != n {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
	}
	var err error
	switch cmd {
	case "tui":
		err = tui.Run()
	case "init":
		need(0)
		err = setup.Init(*name, *endpoint)
	case "join":
		if len(args) == 1 && args[0] == "-" { // token ze stdin nie trafia do historii powłoki
			b, _ := io.ReadAll(os.Stdin)
			args[0] = string(b)
		}
		need(1)
		err = setup.Join(args[0], *name, *endpoint)
	case "invite":
		var r api.InviteResp
		if err = api.Local("POST", "/invite", nil, &r); err == nil {
			fmt.Println(r.Token)
		}
	case "status":
		err = cmdStatus(*asJSON)
	case "move":
		need(2)
		err = cmdMove(args[0], args[1], *project)
	case "remove":
		need(1)
		var v mesh.View
		if v, err = api.View(); err == nil {
			var id int
			if id, err = v.HostByName(args[0]); err == nil {
				var ok bool
				err = api.Local("POST", "/remove", id, &ok)
			}
		}
	case "client":
		err = cmdClient(args, *user, *ip, *out, *external, *phone, *asQR)
	case "dns":
		err = cmdDNS(args, *search)
	case "endpoint":
		need(1)
		var ok bool
		err = api.Local("POST", "/endpoint", args[0], &ok)
	case "firewall":
		err = cmdFirewall(args, *onHost, *from, *note)
	case "group":
		err = cmdGroup(args)
	case "user":
		err = cmdUser(args)
	case "version":
		fmt.Println(version.String())
	case "leave":
		err = setup.Leave()
	case "upgrade":
		err = setup.Upgrade()
	case "web":
		err = cmdWeb(args, panel.OIDC{Issuer: *issuer, ClientID: *clientID, User: *user, URL: *panelURL}, *secretFile)
	case "confirm":
		err = change(mesh.Change{Action: cmd}, "Zmiana zatwierdzona.")
	case "revert":
		err = change(mesh.Change{Action: cmd}, "Przywrócono poprzednią konfigurację.")
	case "agent", "net-up":
		var a *agent.Agent
		if a, err = agent.Load(); err == nil {
			if cmd == "agent" {
				err = a.Run()
			} else {
				err = a.NetUp()
			}
		}
	default:
		fmt.Print(usage)
		if cmd != "help" && cmd != "--help" && cmd != "-h" {
			os.Exit(2)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Błąd:", err)
		os.Exit(1)
	}
}
