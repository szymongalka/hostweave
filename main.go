// SPDX-License-Identifier: AGPL-3.0-or-later

// hostweave łączy samodzielne hosty Incus w jedną sieć: WireGuard, GRE, eBGP i wspólne adresy.
package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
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
  ./hostweave upgrade                    zainstaluj tę wersję programu na hoście
  hostweave web                          panel WWW na tym hoście
  hostweave web on|off
  hostweave web cert PLIK.crt            wpuszczaj z tym certyfikatem klienta
  hostweave web cert remove ODCISK
  hostweave web oidc --issuer URL --client-id ID --user SUB|E-MAIL --url URL [--secret-file PLIK|-]
  hostweave web oidc off
`

type Token struct {
	ID         int    `json:"i"`
	Key        string `json:"k"`
	Inviter    int    `json:"n"`
	InviterKey string `json:"p"`
	Endpoint   string `json:"e"`
}

func encodeToken(t Token) string {
	b, _ := json.Marshal(t)
	return "hostweave1." + base64.RawURLEncoding.EncodeToString(b)
}

func decodeToken(s string) (t Token, err error) {
	bad := errors.New("nieprawidłowy token")
	raw, ok := strings.CutPrefix(strings.TrimSpace(s), "hostweave1.")
	b, e := base64.RawURLEncoding.DecodeString(raw)
	if !ok || e != nil || json.Unmarshal(b, &t) != nil || t.ID < 1 || t.ID > maxHosts || t.Inviter < 1 || t.Inviter > maxHosts || t.Endpoint == "" {
		return t, bad
	}
	if validPeer(t.InviterKey, t.Endpoint) != nil {
		return t, bad
	}
	return t, nil
}

func validPeer(pub, endpoint string) error {
	if b, err := base64.StdEncoding.DecodeString(pub); err != nil || len(b) != 32 {
		return errors.New("nieprawidłowy klucz publiczny")
	}
	if endpoint != "" {
		if _, err := netip.ParseAddrPort(endpoint); err != nil {
			return errors.New("nieprawidłowy adres publiczny " + endpoint)
		}
	}
	return nil
}

func normEndpoint(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if a, err := netip.ParseAddr(s); err == nil {
		s = netip.AddrPortFrom(a, wgPort).String()
	}
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return "", errors.New("podaj publiczny adres IP, np. --endpoint 203.0.113.5")
	}
	return ap.String(), nil
}

const netUnit = `[Unit]
Description=hostweave: interfejsy sieci (przed Incusem i BIRD)
Wants=network-online.target
After=network-online.target
Before=incus.service incus-startup.service bird.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + root + `/bin/hostweave net-up

[Install]
WantedBy=multi-user.target
`

const agentUnit = `[Unit]
Description=hostweave: agent
After=hostweave-net.service incus.service bird.service
Wants=hostweave-net.service

[Service]
ExecStart=` + root + `/bin/hostweave agent
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
`

// Incus nie wstaje, gdy nie może nasłuchiwać na adresie mesh. Awaria Hostweave nie może zatrzymać instancji.
const sysctlConf = "net.ipv4.ip_nonlocal_bind = 1\n"

// installFiles kopiuje uruchomiony program na miejsce i zakłada katalogi. BIRD czyta z nich bez praw roota.
func installFiles() error {
	for _, d := range []string{root, root + "/bin", root + "/etc", root + "/systemd"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil {
			return err
		}
	}
	bin := root + "/bin/hostweave"
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe != bin {
		data, err := os.ReadFile(exe)
		if err != nil {
			return err
		}
		if err := writeFile(bin, data, 0o755); err != nil {
			return err
		}
	}
	return link(bin, "/usr/local/bin/hostweave")
}

func installServices() error {
	if err := installFiles(); err != nil {
		return err
	}
	for _, f := range []struct{ file, link, body string }{
		{"/systemd/hostweave-net.service", "/etc/systemd/system/hostweave-net.service", netUnit},
		{"/systemd/hostweave.service", "/etc/systemd/system/hostweave.service", agentUnit},
		{"/etc/sysctl.conf", "/etc/sysctl.d/99-hostweave.conf", sysctlConf},
	} {
		if err := writeFile(root+f.file, []byte(f.body), 0o644); err != nil {
			return err
		}
		if err := link(root+f.file, f.link); err != nil {
			return err
		}
	}
	if err := sysctl("net.ipv4.ip_nonlocal_bind", "1"); err != nil {
		return err
	}
	if _, err := run("sync"); err != nil { // linki też mają przetrwać utratę zasilania
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "hostweave-net", "hostweave", "bird"}, {"restart", "hostweave-net"}, {"start", "bird"}, {"restart", "hostweave"}} {
		if _, err := runIn(time.Minute, "", "systemctl", args...); err != nil {
			return err
		}
	}
	return nil
}

// cmdLeave usuwa Hostweave z tego hosta. Sieci Incusa zostają, bo korzystają z nich instancje.
func cmdLeave() error {
	if os.Geteuid() != 0 {
		return errors.New("uruchom jako root")
	}
	var err error
	if exists("/etc/systemd/system/hostweave.service") {
		_, err = run("systemctl", "disable", "--now", "hostweave", "hostweave-net")
	}
	links, _ := net.Interfaces()
	for _, l := range links {
		if l.Name == "wg0" || l.Name == clientDev || l.Name == "mesh0" || strings.HasPrefix(l.Name, "gre-h") {
			_, e := run("ip", "link", "del", l.Name)
			err = errors.Join(err, e)
		}
	}
	_, _ = run("nft", "delete", "table", "inet", "hostweave")
	if bak := birdLink + ".przed-hostweave"; exists(bak) {
		err = errors.Join(err, os.Rename(bak, birdLink))
		_, _ = run("birdc", "configure")
	}
	if err = errors.Join(err, os.RemoveAll(stateDir)); err != nil {
		return err
	}
	fmt.Println("Ten host nie należy już do sieci. Jeśli jest nadal na liście, wykonaj na innym: hostweave remove NAZWA")
	return nil
}

func cmdUpgrade() error {
	if _, err := loadAgent(); err != nil {
		return err
	}
	if err := installServices(); err != nil {
		return err
	}
	fmt.Println("Zaktualizowano.")
	return nil
}

func prepare(name string) error {
	if _, err := os.Stat(stateDir + "/local.json"); err == nil {
		return errors.New("ten host już należy do sieci")
	}
	if !nameRE.MatchString(name) {
		return errors.New("nazwa może zawierać litery bez polskich znaków, cyfry, kropkę i myślnik")
	}
	return preflight()
}

func cmdInit(name, endpoint string) error {
	ep, err := normEndpoint(endpoint)
	if err != nil {
		return err
	}
	if ep == "" {
		return errors.New("pierwszy host musi mieć publiczny adres (--endpoint)")
	}
	if err := prepare(name); err != nil {
		return err
	}
	priv, pub, err := genKey()
	if err != nil {
		return err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	st := newState()
	st.Hosts[1] = Host{ID: 1, Name: name, PubKey: pub, Endpoint: ep, Updated: stamp(0)}
	return finish(Local{ID: 1, PrivateKey: priv, Secret: hex.EncodeToString(secret)}, st)
}

func finish(l Local, st State) error {
	for _, f := range []string{"acls.json", "web.json"} { // pozostałości po poprzedniej sieci
		_ = os.Remove(filepath.Join(stateDir, f))
	}
	if err := writeJSON("state.json", st); err != nil {
		return err
	}
	if err := writeJSON("local.json", l); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(stateDir, "join.json"))
	if err := installServices(); err != nil {
		return fmt.Errorf("host należy już do sieci, ale usługi nie ruszyły: %w\nUsuń przyczynę i wykonaj: systemctl restart hostweave-net bird hostweave", err)
	}
	fmt.Printf("Gotowe. Ten host to %s (%s).\n", st.Hosts[l.ID].Name, hostIP(l.ID))
	return nil
}

// joinKey zapamiętuje klucz do końca dołączania. Gdy zapraszający już nas przyjął, a odpowiedź zginęła,
// ponowienie z tym samym tokenem dokończy sprawę.
func joinKey() (priv, pub string, err error) {
	var k [2]string
	if readJSON("join.json", &k) == nil {
		return k[0], k[1], nil
	}
	if priv, pub, err = genKey(); err != nil {
		return "", "", err
	}
	return priv, pub, writeJSON("join.json", [2]string{priv, pub})
}

func cmdJoin(token, name, endpoint string) (err error) {
	t, err := decodeToken(token)
	if err != nil {
		return err
	}
	ep, err := normEndpoint(endpoint)
	if err != nil {
		return err
	}
	if err := prepare(name); err != nil {
		return err
	}
	priv, pub, err := joinKey()
	if err != nil {
		return err
	}
	// Rozmowa o dołączeniu idzie już przez WireGuard, na jednorazowym kluczu z tokenu.
	defer func() {
		if err != nil {
			_, _ = run("ip", "link", "del", "wg0")
		}
	}()
	if err = ensureWG(t.ID, t.Key); err != nil { // tworzy wg0
		return err
	}
	if err = ensurePeer(t.Inviter, t.InviterKey, t.Endpoint, wgPeer{}); err != nil {
		return err
	}
	var r joinResp
	tmp := &Agent{}
	for i := range 8 {
		// Gdy zapraszający nas przyjął, ale odpowiedź zginęła, zna już tylko docelowy klucz.
		if i > 0 {
			if err = ensureWG(t.ID, []string{t.Key, priv}[i%2]); err != nil {
				return err
			}
		}
		if err = tmp.call(underlayIP(t.Inviter), "/join", joinReq{name, pub, ep}, &r); err == nil {
			break
		}
		if !strings.Contains(err.Error(), "http") {
			return err // odpowiedź odmowna, ponawianie nic nie da
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return fmt.Errorf("host zapraszający %s nie odpowiada albo zaproszenie wygasło lub zostało już użyte: %w", t.Endpoint, err)
	}
	st := newState()
	st.merge(r.Snap.State)
	if err = ensureWG(t.ID, priv); err != nil {
		return err
	}
	return finish(Local{ID: t.ID, PrivateKey: priv, Secret: r.Secret}, st)
}

func view() (View, error) {
	var v View
	err := localCall("GET", "/view", nil, &v)
	return v, err
}

func (v View) hostByName(name string) (int, error) {
	for _, h := range v.State.active() {
		if strings.EqualFold(h.Name, name) || name == strconv.Itoa(h.ID) {
			return h.ID, nil
		}
	}
	return 0, fmt.Errorf("nie ma hosta %s", name)
}

func (v View) pathText(id int) string {
	if id == v.Self {
		return "ten host"
	}
	via, ok := v.Status[v.Self].Paths[id]
	switch {
	case !ok:
		return "brak łączności"
	case via == id:
		return "bezpośrednio"
	default:
		return "przez " + v.State.Hosts[via].Name
	}
}

func (v View) stale(id int) bool { age, ok := v.Age[id]; return !ok || age > int(silence.Seconds()) }

func newTable() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0) }

func cmdStatus(asJSON bool) error {
	v, err := view()
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(v)
	}
	w := newTable()
	fmt.Fprintln(w, "HOST\tADRES\tTRASA\tINSTANCJE\tWIDZIANY")
	for _, h := range v.State.active() {
		age := "nigdy"
		if a, ok := v.Age[h.ID]; ok {
			age = fmt.Sprintf("%d s temu", a)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", h.Name, hostIP(h.ID), v.pathText(h.ID), len(v.Status[h.ID].Instances), age)
	}
	fmt.Fprintln(w, "\nINSTANCJA\tHOST\tSTAN\tADRES\tUWAGI")
	for _, r := range v.rows() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.label(), v.State.Hosts[r.host].Name, r.in.Status, r.ips(), r.note())
	}
	_ = w.Flush()
	for _, h := range v.State.active() {
		for _, e := range v.Status[h.ID].Errors {
			fmt.Printf("! %s: %s\n", h.Name, e)
		}
	}
	if left := v.trialLeft(); left > 0 {
		fmt.Printf("! Zmiana dostępu cofnie się za %d s. Aby ją zostawić: hostweave confirm\n", left)
	}
	return nil
}

type row struct {
	host int
	in   Instance
}

func (r row) label() string {
	if r.in.Project != "default" {
		return r.in.Project + "/" + r.in.Name
	}
	return r.in.Name
}

func (r row) ips() string {
	var s []string
	for _, n := range r.in.Nics {
		if n.IP != "" {
			s = append(s, n.IP)
		}
	}
	return strings.Join(s, ", ")
}

func (r row) note() string {
	for _, n := range r.in.Nics {
		if n.Current != "" && n.IP != n.Current {
			return "nowy adres po restarcie instancji"
		}
	}
	if len(r.in.Nics) == 0 {
		return "poza wspólną siecią"
	}
	return ""
}

func (v View) rows() []row {
	var out []row
	for _, h := range v.State.active() {
		for _, in := range v.Status[h.ID].Instances {
			out = append(out, row{h.ID, in})
		}
	}
	slices.SortStableFunc(out, func(a, b row) int { return strings.Compare(a.label(), b.label()) })
	return out
}

func cmdMove(name, host, project string) error {
	v, err := view()
	if err != nil {
		return err
	}
	to, err := v.hostByName(host)
	if err != nil {
		return err
	}
	from := 0
	if h, n, ok := strings.Cut(name, ":"); ok {
		if from, err = v.hostByName(h); err != nil {
			return err
		}
		name = n
	}
	var found []row
	for _, r := range v.rows() {
		if r.in.Name == name && r.in.Project == project && (from == 0 || r.host == from) {
			found = append(found, r)
		}
	}
	if len(found) == 0 {
		return fmt.Errorf("nie ma instancji %s w projekcie %s", name, project)
	}
	if len(found) > 1 {
		return fmt.Errorf("instancja %s jest na kilku hostach; podaj HOST:%s", name, name)
	}
	var job Job
	if err := localCall("POST", "/move", moveReq{name, project, found[0].host, to}, &job); err != nil {
		return err
	}
	last, misses := "", 0
	for {
		time.Sleep(700 * time.Millisecond)
		v, err := view()
		if err != nil {
			if misses++; misses > 20 {
				return err
			}
			continue
		}
		if misses++; misses > 45 {
			return errors.New("host przerwał przenoszenie; sprawdź hostweave status i stan instancji w Incusie")
		}
		for _, j := range v.Status[found[0].host].Jobs {
			if j.ID != job.ID {
				continue
			}
			misses = 0
			if j.Text != last {
				fmt.Println(j.Text)
				last = j.Text
			}
			if j.Error {
				return errors.New("przenoszenie nie powiodło się")
			}
			if j.Done {
				return waitVisible(to, name, project)
			}
		}
	}
}

// waitVisible czeka, aż host docelowy ogłosi instancję, żeby kolejne polecenie już ją widziało.
func waitVisible(host int, name, project string) error {
	for range 30 {
		if v, err := view(); err == nil {
			for _, in := range v.Status[host].Instances {
				if in.Name == name && in.Project == project {
					return nil
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return nil // przeniesienie się udało; status dotrze później
}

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
		err = runTUI()
	case "init":
		need(0)
		err = cmdInit(*name, *endpoint)
	case "join":
		if len(args) == 1 && args[0] == "-" { // token ze stdin nie trafia do historii powłoki
			b, _ := io.ReadAll(os.Stdin)
			args[0] = string(b)
		}
		need(1)
		err = cmdJoin(args[0], *name, *endpoint)
	case "invite":
		var r inviteResp
		if err = localCall("POST", "/invite", nil, &r); err == nil {
			fmt.Println(r.Token)
		}
	case "status":
		err = cmdStatus(*asJSON)
	case "move":
		need(2)
		err = cmdMove(args[0], args[1], *project)
	case "remove":
		need(1)
		var v View
		if v, err = view(); err == nil {
			var id int
			if id, err = v.hostByName(args[0]); err == nil {
				var ok bool
				err = localCall("POST", "/remove", id, &ok)
			}
		}
	case "client":
		err = cmdClient(args, *user, *ip, *out, *external, *phone, *asQR)
	case "dns":
		err = cmdDNS(args, *search)
	case "endpoint":
		need(1)
		var ok bool
		err = localCall("POST", "/endpoint", args[0], &ok)
	case "firewall":
		err = cmdFirewall(args, *onHost, *from, *note)
	case "group":
		err = cmdGroup(args)
	case "user":
		err = cmdUser(args)
	case "leave":
		err = cmdLeave()
	case "upgrade":
		err = cmdUpgrade()
	case "web":
		err = cmdWeb(args, webOIDC{Issuer: *issuer, ClientID: *clientID, User: *user, URL: *panelURL}, *secretFile)
	case "confirm":
		err = change(policyReq{Action: cmd}, "Zmiana zatwierdzona.")
	case "revert":
		err = change(policyReq{Action: cmd}, "Przywrócono poprzednią konfigurację.")
	case "agent", "net-up":
		var a *Agent
		if a, err = loadAgent(); err == nil {
			if cmd == "agent" {
				err = a.run()
			} else {
				err = ensureNetwork(a.local, a.state, nil)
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
