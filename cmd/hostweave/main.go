// SPDX-License-Identifier: AGPL-3.0-or-later

// Hostweave joins standalone Incus hosts into one network: WireGuard, GRE, eBGP and shared addresses.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"

	"hostweave/internal/agent"
	"hostweave/internal/api"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
	"hostweave/internal/panel"
	"hostweave/internal/setup"
	"hostweave/internal/tui"
	"hostweave/internal/version"
)

const usage = `hostweave - a shared network for standalone Incus hosts

  hostweave                              text interface (TUI)
  hostweave setup                        guided setup of the first host
  hostweave init --name N --endpoint IP|DOMAIN
                                       create the network on the first, public host
  hostweave invite                       print the command that joins a new host (valid for one hour)
  hostweave join TOKEN --name N [--endpoint IP|DOMAIN]
                                       join this host; --endpoint only for a public host
  hostweave status [--json]              network state
  hostweave move [FROM_HOST:]INSTANCE HOST [--project P]
                                       move an instance and keep its address
  hostweave remove HOST                  remove a host from the network
  hostweave client                       list of WireGuard clients
  hostweave client add NAME --user U     add a client and save a profile for each public host
      [--external] [--phone] [--ip ADDRESS] [--out DIR] [--qr]
  hostweave client rekey|enable|disable|remove CLIENT
  hostweave cert                         certificates for logging in to Incus on all hosts and to the panel
  hostweave cert add NAME [--out DIR]    create one and save it for the browser
  hostweave cert add NAME --file FILE.crt
                                       add an existing one
  hostweave cert remove NAME
  hostweave dns [SERVERS|off] [--search DOMAINS]
                                       DNS written to client profiles
  hostweave endpoint IP|DOMAIN|none      change the public address of this host
  hostweave firewall                     firewall and open ports of all hosts
  hostweave firewall on|off [HOST]       close everything except WireGuard to the internet
  hostweave firewall open PORT[/udp] [--host HOST|all] [--from internet|NETWORK] [--note NOTE]
  hostweave firewall close NO
  hostweave group                        access groups
  hostweave group set NAME TARGET...     e.g. all, hosts:22, instances, 100.80.0.5:443
  hostweave group remove NAME
  hostweave user                         users and their groups
  hostweave user set USER GROUP... | none
  hostweave confirm | revert             confirm or revert an access change
  hostweave leave                        disconnect this host and remove its keys
  hostweave version                      program version
  ./hostweave upgrade                    install this version of the program on the host
  hostweave web                          web panel on this host
  hostweave web on|off
  hostweave web cert FILE.crt            let in clients with this certificate
  hostweave web cert remove FINGERPRINT
  hostweave web oidc --issuer URL --client-id ID --user SUB|E-MAIL --url URL [--secret-file FILE|-]
  hostweave web oidc off
`

// alone lists the commands without arguments. An extra one is a mistake: "leave HOST" would disconnect this host.
var alone = map[string]bool{"invite": true, "status": true, "version": true, "leave": true, "upgrade": true, "confirm": true, "revert": true}

// options lists the options of each command. Any other is a mistake: "leave --host HOST" would disconnect this host.
var options = map[string][]string{
	"init":     {"name", "endpoint"},
	"join":     {"name", "endpoint"},
	"status":   {"json"},
	"move":     {"project"},
	"client":   {"user", "external", "phone", "ip", "out", "qr"},
	"cert":     {"out", "file"},
	"dns":      {"search"},
	"firewall": {"host", "from", "note"},
	"web":      {"issuer", "client-id", "user", "url", "secret-file"},
}

// only keeps the options of the command.
func only(all *flag.FlagSet, cmd string) *flag.FlagSet {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	for _, name := range options[cmd] {
		f := all.Lookup(name)
		fs.Var(f.Value, f.Name, f.Usage)
	}
	if len(options[cmd]) == 0 {
		fs.Usage = func() { fmt.Fprint(os.Stderr, i18n.T(usage)) }
	}
	return fs
}

// parse also accepts options after the arguments.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for {
		_ = fs.Parse(args)
		if fs.NArg() == 0 {
			if name := emptyOption(fs); name != "" {
				fmt.Fprintln(os.Stderr, i18n.T("Error:"), i18n.T("option --%s is empty", name))
				os.Exit(2)
			}
			return pos
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// emptyOption returns an option given without a value, usually an unset variable in a script. Left out, "--host" means
// this host, so it must not mean the same when it is empty. Only a description may be empty.
func emptyOption(fs *flag.FlagSet) (name string) {
	fs.Visit(func(f *flag.Flag) {
		if f.Value.String() == "" && f.Name != "note" {
			name = f.Name
		}
	})
	return name
}

func main() {
	log.SetFlags(0)
	cmd := "tui"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	host, _ := os.Hostname()
	name := fs.String("name", host, i18n.T("host name"))
	endpoint := fs.String("endpoint", "", i18n.T("public IP address or domain name"))
	project := fs.String("project", "default", i18n.T("Incus project"))
	asJSON := fs.Bool("json", false, i18n.T("output in JSON"))
	user := fs.String("user", "", i18n.T("owner of the device; for OIDC the sub or e-mail of the administrator"))
	ip := fs.String("ip", "", i18n.T("fixed client address"))
	out := fs.String("out", "", i18n.T("directory for profiles and certificates"))
	onHost := fs.String("host", "", i18n.T("host of the rule, or all"))
	from := fs.String("from", "internet", i18n.T("where connections are allowed from"))
	note := fs.String("note", "", i18n.T("rule description"))
	search := fs.String("search", "", i18n.T("search domains"))
	external := fs.Bool("external", false, i18n.T("external client"))
	phone := fs.Bool("phone", false, i18n.T("phone: less frequent keepalive"))
	asQR := fs.Bool("qr", false, i18n.T("show QR codes instead of saving files"))
	issuer := fs.String("issuer", "", i18n.T("OIDC issuer"))
	clientID := fs.String("client-id", "", i18n.T("client ID of the panel at the OIDC issuer"))
	panelURL := fs.String("url", "", i18n.T("panel address in the browser, e.g. https://panel.example.com"))
	secretFile := fs.String("secret-file", "", i18n.T("file with the OIDC secret; - means standard input"))
	certFile := fs.String("file", "", i18n.T("existing certificate in PEM format"))
	var args []string
	if len(os.Args) > 2 {
		args = parse(only(fs, cmd), os.Args[2:])
	}
	// Usually an unset variable in a script. For many commands nothing means "remove" or "this host".
	if slices.ContainsFunc(args, func(a string) bool { return strings.TrimSpace(a) == "" }) {
		fmt.Fprintln(os.Stderr, i18n.T("Error:"), i18n.T("an argument is empty"))
		os.Exit(2)
	}
	need := func(n int) {
		if len(args) != n {
			fmt.Fprint(os.Stderr, i18n.T(usage))
			os.Exit(2)
		}
	}
	if alone[cmd] {
		need(0)
	}
	var err error
	switch cmd {
	case "tui":
		if os.Geteuid() == 0 && !setup.InNetwork() {
			err = tui.Setup()
		} else {
			err = tui.Run()
		}
	case "setup":
		need(0)
		err = tui.Setup()
	case "init":
		need(0)
		err = setup.Init(*name, *endpoint)
	case "join":
		if len(args) == 1 && args[0] == "-" { // a token from stdin stays out of the shell history
			b, _ := io.ReadAll(os.Stdin)
			args[0] = string(b)
		}
		need(1)
		err = setup.Join(args[0], *name, *endpoint)
	case "invite":
		var r api.InviteResp
		if err = api.Local("POST", "/invite", nil, &r); err == nil {
			fmt.Fprintln(os.Stderr, i18n.T("Run on the new host (valid for one hour, one use):")+"\n"+r.Command)
			fmt.Println(r.Token)
		}
	case "status":
		err = cmdStatus(*asJSON)
	case "move":
		need(2)
		err = cmdMove(args[0], args[1], *project)
	case "remove":
		need(1)
		err = cmdRemove(args[0])
	case "client":
		err = cmdClient(args, *user, *ip, *out, *external, *phone, *asQR)
	case "cert":
		err = cmdCert(args, *out, *certFile)
	case "dns":
		err = cmdDNS(args, *search)
	case "endpoint":
		need(1)
		err = cmdEndpoint(args[0])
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
		err = change(mesh.Change{Action: cmd}, i18n.T("Change confirmed."))
	case "revert":
		err = change(mesh.Change{Action: cmd}, i18n.T("Previous configuration restored."))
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
		fmt.Print(i18n.T(usage))
		if cmd != "help" && cmd != "--help" && cmd != "-h" {
			os.Exit(2)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.T("Error:"), i18n.Text(err.Error()))
		os.Exit(1)
	}
}
