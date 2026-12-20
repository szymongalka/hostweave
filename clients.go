// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"rsc.io/qr"
)

// Client to urządzenie użytkownika. Kluczem w rejestrze jest adres, więc nie powtórzy się w sieci.
type Client struct {
	IP, Name, User, PubKey string
	Keepalive              int
	Disabled, Deleted      bool
	Created, Updated       int64
}

// Settings to ustawienia wspólne dla całej sieci (wygrywa nowsze).
type Settings struct {
	DNS, Search []string
	Updated     int64
}

// ClientStat to stan klienta widziany przez jeden host.
// Claim rośnie, gdy klient przychodzi z innego hosta; trasę ogłasza host z najwyższym.
type ClientStat struct{ Claim, Handshake, Rx, Tx int64 }

type clientReq struct {
	Action, IP, Name, User, PubKey string
	External                       bool
	Keepalive                      int
}

const (
	clientDev   = "wgc0"
	clientProto = 201 // po tym BIRD poznaje trasy klientów
)

const (
	clientStale = 190 * time.Second
	internalNet = "100.96.0.0/12"
	externalNet = "100.112.0.0/12"
)

var (
	labelRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
	domainRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9-]{2,}$`)
)

var (
	errLastPublic = errors.New("to jedyny host publiczny; bez niego sieć się rozpadnie")
	errNoClient   = errors.New("nie ma takiego klienta")
)

func (c Client) label() string { return c.User + "/" + c.Name }

func (c Client) external() bool { return clientNet(c.IP) == externalNet }

func (c Client) group() string {
	if c.external() {
		return "zewnętrzny"
	}
	return "wewnętrzny"
}

func clientNet(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	for _, n := range []string{internalNet, externalNet} {
		if netip.MustParsePrefix(n).Contains(a) {
			return n
		}
	}
	return ""
}

func validClient(c Client) error {
	if clientNet(c.IP) == "" {
		return errors.New("adres klienta jest spoza puli")
	}
	if !labelRE.MatchString(c.Name) || !labelRE.MatchString(c.User) {
		return errors.New("nazwa klienta i użytkownika: małe litery bez polskich znaków, cyfry i myślniki")
	}
	if c.Keepalive < 0 || c.Keepalive > 600 {
		return errors.New("keepalive musi mieścić się w zakresie 0-600 s")
	}
	return validPeer(c.PubKey, "")
}

// mergeClient jest przemienne. O adres dwóch różnych klientów wygrywa starszy.
func mergeClient(a, b Client) Client {
	switch {
	case a.Created == b.Created && a.Deleted != b.Deleted: // usunięcia nie cofa równoczesna zmiana
		if a.Deleted {
			return a
		}
		return b
	case a.Created == b.Created || (a.Deleted && b.Deleted):
		return newer(a, b, a.Updated, b.Updated)
	case b.Deleted:
		return a
	case a.Deleted || b.Created < a.Created:
		return b
	}
	return a
}

func (s *State) allocClient(network string) (string, error) {
	p := netip.MustParsePrefix(network)
	lo := toU32(p.Addr())
	for range 10000 {
		v := lo + rand.Uint32N(1<<(32-p.Bits()))
		if v&255 == 0 || v&255 == 255 {
			continue
		}
		ip := netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}).String()
		if _, ok := s.Clients[ip]; !ok {
			return ip, nil
		}
	}
	return "", errors.New("brak wolnych adresów dla klientów")
}

func (s *State) clientList() []Client {
	var out []Client
	for _, c := range s.Clients {
		if !c.Deleted {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Client) int { return strings.Compare(a.label()+" "+a.IP, b.label()+" "+b.IP) })
	return out
}

func (s *State) publicHosts() []Host {
	return slices.DeleteFunc(s.active(), func(h Host) bool { return h.Endpoint == "" })
}

func (a *Agent) client(r clientReq) (Client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var c Client
	if (r.Action == "add" || r.Action == "rekey") && len(a.state.publicHosts()) == 0 {
		return c, errors.New("brak hosta publicznego, z którym klient mógłby się połączyć")
	}
	if r.Action == "add" {
		for _, o := range a.state.clientList() {
			if o.Name == r.Name && o.User == r.User {
				return c, fmt.Errorf("klient %s już istnieje", o.label())
			}
		}
		network, ip := internalNet, r.IP
		if r.External {
			network = externalNet
		}
		if ip == "" {
			var err error
			if ip, err = a.state.allocClient(network); err != nil {
				return c, err
			}
		}
		if clientNet(ip) != network {
			return c, fmt.Errorf("adres musi należeć do %s", network)
		}
		if old, ok := a.state.Clients[ip]; ok && old.Deleted {
			// Host, który nie zna jeszcze usunięcia, przywróciłby stare urządzenie.
			return c, fmt.Errorf("adres %s należał do usuniętego klienta %s i jest zablokowany; wybierz inny", ip, old.label())
		} else if ok {
			return c, fmt.Errorf("adres %s ma już klient %s", ip, old.label())
		}
		now := stamp(0)
		c = Client{IP: ip, Name: r.Name, User: r.User, PubKey: r.PubKey, Keepalive: r.Keepalive, Created: now, Updated: now}
	} else {
		var ok bool
		if c, ok = a.state.Clients[r.IP]; !ok || c.Deleted {
			return c, errNoClient
		}
		switch r.Action {
		case "remove":
			c.Deleted = true
		case "enable":
			c.Disabled = false
		case "disable":
			c.Disabled = true
		case "rekey":
			c.PubKey = r.PubKey
		default:
			return c, errors.New("nieznana akcja")
		}
		c.Updated = stamp(c.Updated)
	}
	if err := validClient(c); err != nil {
		return c, err
	}
	for _, o := range a.state.clientList() {
		if o.IP != c.IP && o.PubKey == c.PubKey {
			return c, errors.New("ten klucz ma już inny klient")
		}
	}
	a.state.Clients[c.IP] = c
	a.save()
	a.poke()
	return c, nil
}

func (a *Agent) setDNS(s Settings) error {
	for _, d := range s.DNS {
		if ip, err := netip.ParseAddr(d); err != nil || !ip.Is4() {
			return fmt.Errorf("%q nie jest adresem IPv4", d)
		}
	}
	for _, d := range s.Search {
		if !domainRE.MatchString(d) {
			return fmt.Errorf("nieprawidłowa domena %q", d)
		}
	}
	a.mu.Lock()
	s.Updated = stamp(a.state.Settings.Updated)
	a.state.Settings = s
	a.save()
	a.mu.Unlock()
	a.poke()
	return nil
}

func (a *Agent) setEndpoint(s string) error {
	if s == "none" {
		s = ""
	}
	ep, err := normEndpoint(s)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	h := a.state.Hosts[a.local.ID]
	if ep == "" && len(a.state.publicHosts()) == 1 && h.Endpoint != "" {
		return errLastPublic
	}
	h.Endpoint, h.Updated = ep, stamp(h.Updated)
	a.state.Hosts[h.ID] = h
	a.save()
	a.poke()
	return nil
}

// ensureClients utrzymuje interfejs klientów na hoście publicznym.
func ensureClients(l Local, st State) error {
	if h := st.Hosts[l.ID]; h.Endpoint == "" || h.Deleted {
		if linkExists(clientDev) {
			_, err := run("ip", "link", "del", clientDev)
			return err
		}
		return nil
	}
	if !linkExists(clientDev) {
		if _, err := run("ip", "link", "add", clientDev, "type", "wireguard"); err != nil {
			return err
		}
	}
	if !ready(clientDev, "") { // włączamy go na końcu, więc włączony jest już skonfigurowany
		if _, err := runIn(5*time.Second, l.PrivateKey+"\n", "wg", "set", clientDev, "listen-port", strconv.Itoa(clientPort), "private-key", "/dev/stdin"); err != nil {
			return err
		}
		if _, err := run("ip", "link", "set", clientDev, "mtu", strconv.Itoa(innerMTU), "up"); err != nil {
			return err
		}
	}
	cur, err := wgPeers(clientDev)
	if err != nil {
		return err
	}
	want := map[string]string{}
	for _, c := range st.clientList() {
		if !c.Disabled {
			want[c.PubKey] = c.IP + "/32"
		}
	}
	var errs []error
	for pub := range cur { // najpierw usuwanie: nowy klucz może przejmować adres starego
		if _, ok := want[pub]; !ok {
			_, err := run("wg", "set", clientDev, "peer", pub, "remove")
			errs = append(errs, err)
		}
	}
	for pub, ip := range want {
		if cur[pub].allowed != ip {
			_, err := run("wg", "set", clientDev, "peer", pub, "allowed-ips", ip)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// clientOwner zwraca host, przez który klient łączy się ostatnio, i jego deklarację.
func clientOwner(ip string, status map[int]Status) (owner int, claim int64) {
	for id, s := range status {
		c, ok := s.Clients[ip]
		if ok && c.Claim > 0 && (c.Claim > claim || (c.Claim == claim && id < owner)) {
			owner, claim = id, c.Claim
		}
	}
	return owner, claim
}

// observe aktualizuje deklaracje po odczycie WireGuarda. Zwraca prawdę, gdy klient do nas przeszedł.
func observe(self int, stats map[string]ClientStat, now map[string]ClientStat, status map[int]Status) bool {
	moved := false
	for ip, n := range now {
		old, known := stats[ip]
		n.Claim = old.Claim
		switch {
		case !known: // start agenta: bez zgadywania, liczy się czas ostatniego połączenia
			n.Claim = n.Handshake
		case n.Handshake > old.Handshake:
			owner, top := clientOwner(ip, status)
			if owner != self {
				n.Claim, moved = max(n.Handshake, top+1), true
			}
		}
		stats[ip] = n
	}
	for ip := range stats {
		if _, ok := now[ip]; !ok {
			delete(stats, ip)
		}
	}
	return moved
}

// trackClients ogłasza trasy klientów, którzy łączą się przez ten host.
func (a *Agent) trackClients() {
	for range time.Tick(time.Second) {
		a.setErr("klienci", a.trackOnce())
	}
}

func (a *Agent) trackOnce() error {
	now := map[string]ClientStat{}
	if linkExists(clientDev) {
		peers, err := wgPeers(clientDev)
		if err != nil {
			return err
		}
		for _, p := range peers {
			ip, _ := strings.CutSuffix(p.allowed, "/32")
			hs := int64(0)
			if !p.handshake.IsZero() {
				hs = p.handshake.Unix()
			}
			now[ip] = ClientStat{Handshake: hs, Rx: p.rx, Tx: p.tx}
		}
	}
	self := a.local.ID
	a.mu.Lock()
	moved := observe(self, a.clients, now, a.status)
	if st, ok := a.status[self]; ok && moved { // reszta sieci ma się dowiedzieć od razu
		st.Clients, st.Seq = maps.Clone(a.clients), stamp(st.Seq)
		a.status[self] = st
	}
	want := map[string]bool{}
	for ip, c := range a.clients {
		owner, _ := clientOwner(ip, a.status)
		if owner == self && time.Since(time.Unix(c.Handshake, 0)) < clientStale {
			want[ip] = true
		}
	}
	a.mu.Unlock()
	if moved {
		go a.gossip()
	}
	table, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return err
	}
	var errs []error
	for _, ip := range clientRoutes(string(table)) {
		if want[ip] {
			delete(want, ip)
			continue
		}
		_, err := run("ip", "route", "del", ip+"/32", "dev", clientDev)
		errs = append(errs, err)
	}
	for ip := range want {
		_, err := run("ip", "route", "replace", ip+"/32", "dev", clientDev, "src", hostIP(self), "proto", strconv.Itoa(clientProto))
		if err == nil {
			log.Printf("klient %s łączy się przez ten host", ip)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// clientRoutes wybiera z /proc/net/route trasy klientów; adres jest tam liczbą szesnastkową od końca.
func clientRoutes(table string) []string {
	var out []string
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != clientDev {
			continue
		}
		if v, err := strconv.ParseUint(f[1], 16, 32); err == nil {
			out = append(out, netip.AddrFrom4([4]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}).String())
		}
	}
	return out
}

// --- profile

func clientConfig(c Client, h Host, s Settings, priv string) string {
	host := netip.MustParseAddrPort(h.Endpoint).Addr()
	dns := ""
	if len(s.DNS) > 0 {
		dns = "DNS = " + strings.Join(append(slices.Clone(s.DNS), s.Search...), ", ") + "\n"
	}
	return fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
MTU = %d
%s
[Peer]
PublicKey = %s
Endpoint = %s
AllowedIPs = 100.64.0.0/10, 172.16.0.0/16
PersistentKeepalive = %d
`, priv, c.IP, innerMTU, dns, h.PubKey, netip.AddrPortFrom(host, clientPort), c.Keepalive)
}

// profilePath nazywa plik od hosta, bo na urządzeniu to nazwa połączenia; w Linuksie ma do 15 znaków.
func profilePath(c Client, h Host) string {
	host := strings.ToLower(h.Name)
	if len(host) > 15 {
		host = fmt.Sprintf("h%d", h.ID)
	}
	return filepath.Join(c.User, c.Name, host+".conf")
}

func writeProfiles(dir string, c Client, hosts []Host, s Settings, priv string) ([]string, error) {
	var out []string
	for _, h := range hosts {
		p := filepath.Join(dir, profilePath(c, h))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return out, err
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // nie nadpisujemy cudzych plików
		if err != nil {
			return out, err
		}
		_, err = f.WriteString(clientConfig(c, h, s, priv))
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(p)
			return out, err
		}
		out = append(out, p)
	}
	return out, nil
}

// qrText rysuje kod w terminalu, dwa rzędy modułów w jednym wierszu.
func qrText(text string) (string, error) {
	c, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for y := -2; y < c.Size+2; y += 2 {
		b.WriteString("\x1b[30;107m")
		for x := -2; x < c.Size+2; x++ {
			switch top, bot := c.Black(x, y), c.Black(x, y+1); {
			case top && bot:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bot:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String(), nil
}

// --- polecenia

func (v View) clientByName(name string) (Client, error) {
	var found []Client
	for _, c := range v.State.clientList() {
		if c.label() == name || c.Name == name || c.IP == name {
			found = append(found, c)
		}
	}
	switch len(found) {
	case 0:
		return Client{}, fmt.Errorf("nie ma klienta %s", name)
	case 1:
		return found[0], nil
	}
	return Client{}, fmt.Errorf("%s ma kilku użytkowników; podaj UŻYTKOWNIK/NAZWA", name)
}

// clientState opisuje, czy i przez który host klient jest połączony.
func (v View) clientState(c Client) (state, via string, seen int64) {
	for _, s := range v.Status {
		seen = max(seen, s.Clients[c.IP].Handshake)
	}
	id, _ := clientOwner(c.IP, v.Status)
	switch {
	case c.Disabled:
		return "wyłączony", "", seen
	case id == 0:
		return "nigdy", "", 0
	case v.stale(id):
		return "nieznany", v.State.Hosts[id].Name, seen
	case time.Since(time.Unix(v.Status[id].Clients[c.IP].Handshake, 0)) < clientStale:
		return "połączony", v.State.Hosts[id].Name, seen
	}
	return "rozłączony", v.State.Hosts[id].Name, seen
}

func ago(t int64) string {
	if t == 0 {
		return "nigdy"
	}
	d := time.Since(time.Unix(t, 0))
	switch {
	case d < 2*time.Minute:
		return fmt.Sprintf("%d s temu", max(0, int(d.Seconds())))
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min temu", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d godz. temu", int(d.Hours()))
	}
	return fmt.Sprintf("%d dni temu", int(d.Hours()/24))
}

// issueClient tworzy klucz lokalnie; do agenta trafia tylko część publiczna.
func issueClient(r clientReq) (Client, string, error) {
	var c Client
	priv, pub, err := genKey()
	if err != nil {
		return c, "", err
	}
	r.PubKey = pub
	err = localCall("POST", "/client", r, &c)
	return c, priv, err
}

func cmdClient(args []string, user, ip, out string, external, phone, asQR bool) error {
	v, err := view()
	if err != nil {
		return err
	}
	if len(args) == 0 || (len(args) == 1 && args[0] == "list") {
		w := newTable()
		fmt.Fprintln(w, "KLIENT\tADRES\tTYP\tSTAN\tPRZEZ\tPOŁĄCZENIE")
		for _, c := range v.State.clientList() {
			state, via, seen := v.clientState(c)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.label(), c.IP, c.group(), state, via, ago(seen))
		}
		return w.Flush()
	}
	if len(args) != 2 {
		return errors.New("użycie: hostweave client [list | add NAZWA --user U | rekey K | enable K | disable K | remove K]")
	}
	req := clientReq{Action: args[0]}
	if req.Action == "add" {
		req.Name, req.User, req.IP, req.External, req.Keepalive = args[1], user, ip, external, keepalive
		if phone {
			req.Keepalive = phoneKeepalive
		}
		if user == "" {
			return errors.New("podaj właściciela urządzenia: --user NAZWA")
		}
	} else {
		c, err := v.clientByName(args[1])
		if err != nil {
			return err
		}
		req.IP = c.IP
	}
	if req.Action != "add" && req.Action != "rekey" {
		var c Client
		if err := localCall("POST", "/client", req, &c); err != nil {
			return err
		}
		fmt.Println("Gotowe:", c.label())
		return nil
	}
	hosts := v.State.publicHosts()
	if !asQR { // sprawdzamy przed wydaniem klucza, żeby go nie stracić
		dev := Client{Name: args[1], User: user}
		if req.Action == "rekey" {
			dev = v.State.Clients[req.IP]
		}
		for _, h := range hosts {
			p := filepath.Join(out, profilePath(dev, h))
			if _, err := os.Stat(p); err == nil {
				return fmt.Errorf("plik %s już istnieje; usuń go albo podaj inny katalog: --out", p)
			}
		}
	}
	c, priv, err := issueClient(req)
	if err != nil {
		return err
	}
	if len(v.policy().Users[c.User]) == 0 {
		fmt.Printf("Użytkownik %s nie ma jeszcze dostępu do niczego. Nadaj go: hostweave user set %s GRUPA\n", c.User, c.User)
	}
	fmt.Printf("%s ma adres %s. Klucz prywatny jest tylko w profilach poniżej i nie da się go odzyskać.\n", c.label(), c.IP)
	if asQR {
		for _, h := range hosts {
			q, err := qrText(clientConfig(c, h, v.State.Settings, priv))
			if err != nil {
				return err
			}
			fmt.Printf("\n%s\n%s", h.Name, q)
		}
		return nil
	}
	files, err := writeProfiles(out, c, hosts, v.State.Settings, priv)
	for _, f := range files {
		fmt.Println("  " + f)
	}
	if err != nil {
		return fmt.Errorf("klient istnieje, ale nie zapisano wszystkich profili: %w (usuń przeszkodę i wykonaj: hostweave client rekey %s)", err, c.label())
	}
	return nil
}

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func cmdDNS(args []string, search string) error {
	v, err := view()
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
		s = Settings{}
	} else if len(args) > 0 {
		s.DNS = splitList(strings.Join(args, ","))
	}
	if search != "" {
		s.Search = splitList(search)
	}
	var ok bool
	if err := localCall("POST", "/dns", s, &ok); err != nil {
		return err
	}
	fmt.Println("Zapisano. Nowe ustawienia trafią do nowych profili; w już wydanych trzeba zmienić linię DNS ręcznie.")
	return nil
}
