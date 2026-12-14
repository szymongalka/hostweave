// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var (
	accent  = lipgloss.AdaptiveColor{Light: "#0B6E75", Dark: "#5FD7D7"}
	muted   = lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#8A8F98"}
	good    = lipgloss.AdaptiveColor{Light: "#1A7F37", Dark: "#6CD48A"}
	warn    = lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#E5B454"}
	bad     = lipgloss.AdaptiveColor{Light: "#B42318", Dark: "#FF7B72"}
	sTitle  = lipgloss.NewStyle().Bold(true).Foreground(accent)
	sMuted  = lipgloss.NewStyle().Foreground(muted)
	sGood   = lipgloss.NewStyle().Foreground(good)
	sWarn   = lipgloss.NewStyle().Foreground(warn)
	sBad    = lipgloss.NewStyle().Foreground(bad)
	sCursor = lipgloss.NewStyle().Bold(true).Reverse(true)
	sTrial  = lipgloss.NewStyle().Bold(true).Reverse(true).Foreground(warn)
	sBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1)
)

const (
	tabInstances = iota
	tabClients
	tabAccess
	tabHosts
	tabFirewall
	tabCount
)

type (
	viewMsg struct {
		v   View
		err error
	}
	tickMsg time.Time
	doneMsg struct {
		text, token string
		profile     profile
		err         error
	}
)

// question to okno potwierdzenia; run wykonuje się po naciśnięciu t.
type question struct {
	title, body, yes string
	run              tea.Cmd
}

// profile trzyma klucz prywatny tylko do zamknięcia ekranu.
type profile struct {
	client  Client
	key     string
	hosts   []Host
	unsaved []Host
	pick    int
	files   []string
	err     string
	closing bool
}

type model struct {
	v       View
	err     error
	loaded  bool
	tab     int
	cur     [tabCount]int
	w, h    int
	mode    string // "", "move", "ask", "token", "client", "rule", "group", "groups", "profile"
	busy    bool   // czekamy na odpowiedź agenta
	pick    int
	hosts   []Host // hosty do wyboru w otwartym oknie; stałe, żeby odświeżenie nie zmieniło celu
	subject row
	user    string   // użytkownik, którego grupy są edytowane
	groups  []string // grupy do wyboru, stałe jak hosts
	marked  []string
	ask     question
	form    form
	profile profile
	token   string
	note    string
	noteBad bool
}

func fetch() tea.Msg { v, err := view(); return viewMsg{v, err} }
func tick() tea.Cmd  { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

func (m model) Init() tea.Cmd { return tea.Batch(fetch, tick()) }

func do(text, path string, in any) tea.Cmd {
	return func() tea.Msg {
		var out any
		return doneMsg{text: text, err: localCall("POST", path, in, &out)}
	}
}

// propose wysyła zmianę polityki, która cofnie się sama, jeśli nikt jej nie zatwierdzi.
func propose(what string, q policyReq) tea.Cmd {
	return do("Czeka na zatwierdzenie: "+what, "/policy", q)
}

// trialEnd mówi, jak zakończyła się próba między dwoma odświeżeniami.
func trialEnd(old, now View) (text string, expired bool) {
	was := old.State.Access
	if was.Prev == nil {
		return "", false
	}
	_, ver := now.State.Access.at(time.Now())
	switch {
	case ver == was.Updated+1: // taki numer nadaje tylko samoczynne cofnięcie
		return "Zmiana dostępu nie została zatwierdzona na czas. Przywrócono poprzednią konfigurację.", true
	case now.State.Access.Prev != nil:
		return "", false
	case now.State.Access.Cur.equal(was.Cur):
		return "Zmiana dostępu została zatwierdzona.", false
	}
	return "Zmiana dostępu została cofnięta. Przywrócono poprzednią konfigurację.", false
}

func issue(text string, r clientReq, hosts []Host) tea.Cmd {
	return func() tea.Msg {
		c, key, err := issueClient(r)
		if err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: text, profile: profile{client: c, key: key, hosts: hosts, unsaved: hosts}}
	}
}

func (m model) ids(tab int) []string {
	var out []string
	switch tab {
	case tabInstances:
		for _, r := range m.v.rows() {
			out = append(out, fmt.Sprintf("%d/%s/%s", r.host, r.in.Project, r.in.Name))
		}
	case tabClients:
		for _, c := range m.v.State.clientList() {
			out = append(out, c.IP)
		}
	case tabAccess:
		for _, u := range m.v.userNames() {
			out = append(out, "użytkownik "+u)
		}
		for _, g := range m.v.policy().groupNames() {
			out = append(out, "grupa "+g)
		}
	default:
		for _, h := range m.v.State.active() {
			out = append(out, fmt.Sprint(h.ID))
		}
		if tab == tabFirewall {
			for _, r := range m.v.policy().ruleList() {
				out = append(out, "reguła "+r.ID)
			}
		}
	}
	return out
}

func (m model) selectedClient() (Client, bool) {
	cs := m.v.State.clientList()
	if m.tab != tabClients || len(cs) == 0 {
		return Client{}, false
	}
	return cs[m.cur[m.tab]], true
}

func (m model) selectedHost() (Host, bool) {
	hs := m.v.State.active()
	if m.tab < tabHosts || m.cur[m.tab] >= len(hs) {
		return Host{}, false
	}
	return hs[m.cur[m.tab]], true
}

func (m model) selectedRule() (Rule, bool) {
	i, rules := m.cur[tabFirewall]-len(m.v.State.active()), m.v.policy().ruleList()
	if m.tab != tabFirewall || i < 0 || i >= len(rules) {
		return Rule{}, false
	}
	return rules[i], true
}

func (m model) selectedUser() (string, bool) {
	users := m.v.userNames()
	if m.tab != tabAccess || m.cur[m.tab] >= len(users) {
		return "", false
	}
	return users[m.cur[m.tab]], true
}

func (m model) selectedGroup() (string, bool) {
	i, groups := m.cur[tabAccess]-len(m.v.userNames()), m.v.policy().groupNames()
	if m.tab != tabAccess || i < 0 || i >= len(groups) {
		return "", false
	}
	return groups[i], true
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		return m, tea.Batch(fetch, tick())
	case viewMsg:
		m.err = msg.err
		if msg.err != nil {
			return m, nil
		}
		// Kursor zostaje na tym samym elemencie, nawet gdy lista się przesunie.
		old := m
		m.v, m.loaded = msg.v, true
		if text, expired := trialEnd(old.v, m.v); text != "" {
			m.note, m.noteBad = text, expired
		}
		for tab := range tabCount {
			ids := m.ids(tab)
			if prev := old.ids(tab); old.loaded && m.cur[tab] < len(prev) {
				if i := slices.Index(ids, prev[m.cur[tab]]); i >= 0 {
					m.cur[tab] = i
				}
			}
			m.cur[tab] = max(0, min(m.cur[tab], len(ids)-1))
		}
	case doneMsg:
		m.busy = false
		if msg.err != nil && m.form.fields != nil {
			m.form.err = msg.err.Error()
			return m, fetch
		}
		m.closeDialog()
		m.note, m.noteBad = msg.text, msg.err != nil
		switch {
		case msg.err != nil:
			m.note = msg.err.Error()
		case msg.token != "":
			m.token, m.mode = msg.token, "token"
		case msg.profile.key != "":
			m.profile, m.mode = msg.profile, "profile"
		}
		return m, fetch
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m *model) closeDialog() {
	m.mode, m.token, m.hosts = "", "", nil
	m.user, m.groups, m.marked = "", nil, nil
	m.ask, m.form, m.profile = question{}, form{}, profile{}
}

func (m *model) warn(text string) { m.note, m.noteBad = text, true }

func (m *model) confirm(title, body, yes string, run tea.Cmd) {
	m.mode, m.ask = "ask", question{title, body, yes, run}
}

func (m model) send(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	m.busy, m.note = true, ""
	return m, cmd
}

func (m model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	switch {
	case m.mode == "profile":
		m.profile.press(k, m.v.State.Settings)
		if m.profile.key == "" {
			m.closeDialog()
		}
		return m, nil
	case k == "ctrl+c":
		return m, tea.Quit
	case m.busy:
		return m, nil
	case m.form.fields != nil:
		return m.formKey(msg)
	case m.mode != "":
		return m.dialogKey(k)
	case k == "q":
		return m, tea.Quit
	case !m.loaded:
		return m, nil
	}
	switch k {
	case "tab", "right", "l":
		m.tab = (m.tab + 1) % tabCount
	case "shift+tab", "left", "h":
		m.tab = (m.tab + tabCount - 1) % tabCount
	case "up", "k":
		m.cur[m.tab] = max(0, m.cur[m.tab]-1)
	case "down", "j":
		m.cur[m.tab] = max(0, min(len(m.ids(m.tab))-1, m.cur[m.tab]+1))
	case "p", "z":
		if m.v.trialLeft() == 0 {
			m.warn("Żadna zmiana nie czeka na zatwierdzenie.")
			return m, nil
		}
		if k == "p" {
			return m.send(do("Zmiana dostępu została zatwierdzona.", "/policy", policyReq{Action: "confirm"}))
		}
		m.confirm("Cofnąć zmianę dostępu?", "Wszystkie hosty od razu wrócą do ostatniej zatwierdzonej konfiguracji.", "cofnij",
			do("Zmiana dostępu została cofnięta. Przywrócono poprzednią konfigurację.", "/policy", policyReq{Action: "revert"}))
	default:
		switch m.tab {
		case tabInstances:
			return m.instanceKey(k)
		case tabClients:
			return m.clientKey(k)
		case tabAccess:
			return m.accessKey(k)
		case tabHosts:
			return m.hostKey(k)
		case tabFirewall:
			return m.firewallKey(k)
		}
	}
	return m, nil
}

func (m model) dialogKey(k string) (tea.Model, tea.Cmd) {
	if k == "esc" || k == "q" || k == "n" || (m.mode == "token" && k == "enter") {
		m.closeDialog()
		return m, nil
	}
	switch m.mode {
	case "ask":
		if k == "t" {
			return m.send(m.ask.run)
		}
	case "move":
		switch k {
		case "up", "k":
			m.pick = max(0, m.pick-1)
		case "down", "j":
			m.pick = min(len(m.hosts)-1, m.pick+1)
		case "enter":
			r := m.subject
			return m.send(do("Rozpoczęto przenoszenie "+r.label(), "/move", moveReq{r.in.Name, r.in.Project, r.host, m.hosts[m.pick].ID}))
		}
	case "groups":
		switch k {
		case "up", "k":
			m.pick = max(0, m.pick-1)
		case "down", "j":
			m.pick = min(len(m.groups)-1, m.pick+1)
		case " ":
			g := m.groups[m.pick]
			if slices.Contains(m.marked, g) {
				m.marked = slices.DeleteFunc(slices.Clone(m.marked), func(o string) bool { return o == g })
			} else {
				m.marked = append(slices.Clone(m.marked), g)
			}
		case "enter":
			return m.send(propose("grupy użytkownika "+m.user, policyReq{Action: "user", Name: m.user, List: m.marked}))
		}
	}
	return m, nil
}

func (m model) invite() (tea.Model, tea.Cmd) {
	return m.send(func() tea.Msg {
		var r inviteResp
		err := localCall("POST", "/invite", nil, &r)
		return doneMsg{text: "Utworzono zaproszenie", token: r.Token, err: err}
	})
}

func (m model) instanceKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "m":
		rows := m.v.rows()
		if len(rows) == 0 {
			return m, nil
		}
		m.subject, m.pick = rows[m.cur[m.tab]], 0
		m.hosts = slices.DeleteFunc(m.v.State.active(), func(h Host) bool { return h.ID == m.subject.host })
		if len(m.hosts) == 0 {
			m.warn("Nie ma innego hosta, na który można przenieść instancję.")
			return m, nil
		}
		m.mode = "move"
	case "t":
		return m.invite()
	}
	return m, nil
}

func (m model) hostKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "x":
		h, ok := m.selectedHost()
		if !ok {
			return m, nil
		}
		if h.ID == m.v.Self {
			m.warn("Tego hosta można usunąć tylko z innego hosta sieci.")
			return m, nil
		}
		m.confirm("Usunąć host "+h.Name+" z sieci?", "Jego instancje stracą łączność z resztą, a ich adresy zostaną zwolnione.", "usuń",
			do("Usunięto host "+h.Name, "/remove", h.ID))
	case "t":
		return m.invite()
	}
	return m, nil
}

func (m model) clientKey(k string) (tea.Model, tea.Cmd) {
	hosts := m.v.State.publicHosts()
	if (k == "a" || k == "r") && len(hosts) == 0 {
		m.warn("Brak hosta publicznego, z którym klient mógłby się połączyć.")
		return m, nil
	}
	if k == "a" {
		m.mode, m.form = "client", clientForm()
		return m, nil
	}
	c, ok := m.selectedClient()
	if !ok {
		return m, nil
	}
	switch k {
	case "w":
		if c.Disabled {
			return m.send(do("Włączono klienta "+c.label(), "/client", clientReq{Action: "enable", IP: c.IP}))
		}
		return m.send(do("Wyłączono klienta "+c.label(), "/client", clientReq{Action: "disable", IP: c.IP}))
	case "r":
		m.confirm("Wydać nowy klucz klientowi "+c.label()+"?", "Dotychczasowe profile tego urządzenia od razu przestaną działać.", "wydaj",
			issue("Wydano nowy klucz klientowi "+c.label(), clientReq{Action: "rekey", IP: c.IP}, hosts))
	case "x":
		m.confirm("Usunąć klienta "+c.label()+"?", "Urządzenie straci dostęp do sieci, a adres "+c.IP+" pozostanie zablokowany.", "usuń",
			do("Usunięto klienta "+c.label(), "/client", clientReq{Action: "remove", IP: c.IP}))
	}
	return m, nil
}

func (m model) accessKey(k string) (tea.Model, tea.Cmd) {
	p := m.v.policy()
	switch k {
	case "g":
		u, ok := m.selectedUser()
		if !ok {
			m.warn("Wybierz użytkownika z listy u góry.")
			return m, nil
		}
		m.mode, m.pick, m.user = "groups", 0, u
		m.groups, m.marked = p.groupNames(), slices.Clone(p.Users[u])
	case "a":
		m.mode, m.form = "group", groupForm("", nil)
	case "e", "x":
		g, ok := m.selectedGroup()
		switch {
		case !ok:
			m.warn("Wybierz grupę z listy na dole.")
		case g == adminGroup:
			m.warn("Grupa " + adminGroup + " jest wbudowana i zawsze obejmuje całą sieć.")
		case k == "e":
			m.mode, m.form = "group", groupForm(g, p.Groups[g])
		case len(p.members(g)) > 0:
			m.warn("Najpierw odbierz grupę " + g + " użytkownikom: " + strings.Join(p.members(g), ", "))
		default:
			m.confirm("Usunąć grupę "+g+"?", "Żaden użytkownik jej nie ma, więc nikt nie straci dostępu.", "usuń",
				propose("usunięcie grupy "+g, policyReq{Action: "group-remove", Name: g}))
		}
	}
	return m, nil
}

func (m model) firewallKey(k string) (tea.Model, tea.Cmd) {
	h, onHost := m.selectedHost()
	switch k {
	case "a":
		if !onHost {
			h = m.v.State.Hosts[m.v.Self]
		}
		m.hosts = append([]Host{{Name: "wszystkie"}}, m.v.State.active()...)
		m.mode, m.form = "rule", ruleForm(m.hosts, h.ID)
	case "x":
		r, ok := m.selectedRule()
		if !ok {
			m.warn("Wybierz regułę z listy portów.")
			return m, nil
		}
		port := r.Ports + "/" + r.Proto
		m.confirm("Zamknąć port "+port+"?", "Host: "+m.v.ruleHost(r)+", dostęp z: "+r.From+".", "zamknij",
			propose("zamknięcie portu "+port, policyReq{Action: "close", Rule: Rule{ID: r.ID}}))
	case "b":
		if !onHost {
			m.warn("Wybierz host z listy u góry.")
			return m, nil
		}
		if m.v.stale(h.ID) {
			m.warn("Host " + h.Name + " nie odpowiada, więc zmiany nie da się sprawdzić.")
			return m, nil
		}
		if m.v.policy().locked(h.ID) {
			m.confirm("Wyłączyć zaporę na "+h.Name+"?", "Usługi hosta staną się dostępne z internetu niezależnie od reguł.", "wyłącz",
				propose("wyłączenie zapory na "+h.Name, policyReq{Action: "unlock", Host: h.ID}))
			return m, nil
		}
		m.confirm("Włączyć zaporę na "+h.Name+"?", "Z internetu dostępne będą tylko WireGuard i porty z reguł. SSH i webui będą działać przez VPN.\nBez zatwierdzenia w ciągu 2 minut zmiana sama się cofnie.", "włącz",
			propose("włączenie zapory na "+h.Name, policyReq{Action: "lock", Host: h.ID}))
	}
	return m, nil
}

// --- formularze

// field to pole tekstowe albo, gdy ma opts, wybór strzałkami.
type field struct {
	label, hint, text string
	limit             int
	opts              []string
	pick              int
	hidden            bool
}

type form struct {
	title  string
	fields []field
	at     int
	err    string
}

const (
	clientName = iota
	clientUser
	clientType
	clientKind
)

const (
	ruleHost = iota
	rulePort
	ruleProto
	ruleFrom
	ruleCIDR
	ruleNote
)

const (
	fromNet = iota
	fromInternet
)

const (
	groupName = iota
	groupPlaces
)

func clientForm() form {
	return form{title: "Nowy klient", fields: []field{
		{label: "Nazwa", hint: "np. laptop", limit: 32},
		{label: "Użytkownik", hint: "np. jan", limit: 32},
		{label: "Typ", opts: []string{"wewnętrzny", "zewnętrzny"}},
		{label: "Urządzenie", opts: []string{"komputer", "telefon"}},
	}}
}

func ruleForm(hosts []Host, id int) form {
	var names []string
	for _, h := range hosts {
		names = append(names, h.Name)
	}
	return form{title: "Nowa reguła", at: rulePort, fields: []field{
		{label: "Host", opts: names, pick: max(0, slices.IndexFunc(hosts, func(h Host) bool { return h.ID == id }))},
		{label: "Port", hint: "np. 443 albo 8000-8100", limit: 11},
		{label: "Protokół", opts: []string{"tcp", "udp"}},
		{label: "Dostęp z", opts: []string{"własny adres lub sieć", "internet"}},
		{label: "Sieć", hint: "np. 203.0.113.0/24", limit: 43},
		{label: "Opis", hint: "opcjonalnie", limit: 60},
	}}
}

// groupForm z pustą nazwą tworzy nową grupę, a z nazwą zmienia istniejącą.
func groupForm(name string, places []string) form {
	f := form{title: "Nowa grupa", fields: []field{
		{label: "Nazwa", hint: "np. serwis", limit: 32},
		{label: "Miejsca", hint: "np. instances, hosts:22/tcp", limit: 1000},
	}}
	if name != "" {
		f.title, f.at = "Grupa "+name, groupPlaces
		f.fields[groupName].text, f.fields[groupName].hidden = name, true
		f.fields[groupPlaces].text = strings.Join(places, ", ")
	}
	return f
}

func (f *form) press(msg tea.KeyMsg) {
	cur := &f.fields[f.at]
	step := 0
	switch msg.Type {
	case tea.KeyTab, tea.KeyDown:
		step = 1
	case tea.KeyShiftTab, tea.KeyUp:
		step = len(f.fields) - 1
	case tea.KeyRight, tea.KeyLeft, tea.KeySpace:
		if n := len(cur.opts); n > 0 {
			if msg.Type == tea.KeyLeft {
				cur.pick += n - 2
			}
			cur.pick = (cur.pick + 1) % n
		} else if msg.Type == tea.KeySpace {
			cur.add(" ")
		}
	case tea.KeyBackspace:
		if r := []rune(cur.text); len(r) > 0 {
			cur.text = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		cur.text = ""
	case tea.KeyRunes:
		if !msg.Alt {
			cur.add(string(msg.Runes))
		}
	}
	for step > 0 {
		f.at = (f.at + step) % len(f.fields)
		if !f.fields[f.at].hidden {
			break
		}
	}
}

func (f *field) add(s string) {
	if len(f.opts) > 0 {
		return
	}
	r := append([]rune(f.text), []rune(printable(s))...)
	f.text = string(r[:min(len(r), f.limit)])
}

func (f *form) client() (clientReq, error) {
	r := clientReq{
		Action:    "add",
		Name:      strings.TrimSpace(f.fields[clientName].text),
		User:      strings.TrimSpace(f.fields[clientUser].text),
		External:  f.fields[clientType].pick == 1,
		Keepalive: keepalive,
	}
	if f.fields[clientKind].pick == 1 {
		r.Keepalive = phoneKeepalive
	}
	if err := f.checkLabel(clientName); err != nil {
		return r, err
	}
	return r, f.checkLabel(clientUser)
}

func (f *form) checkLabel(i int) error {
	if labelRE.MatchString(strings.TrimSpace(f.fields[i].text)) {
		return nil
	}
	f.at = i
	return errors.New(f.fields[i].label + ": wpisz do 32 małych liter bez polskich znaków, cyfr lub myślników; myślnik nie może być na brzegu")
}

func (f *form) group(p Policy) (policyReq, error) {
	q := policyReq{Action: "group", Name: strings.TrimSpace(f.fields[groupName].text)}
	if !f.fields[groupName].hidden {
		if err := f.checkLabel(groupName); err != nil {
			return q, err
		}
		if slices.Contains(p.groupNames(), q.Name) {
			f.at = groupName
			return q, errors.New("grupa " + q.Name + " już istnieje")
		}
	}
	f.at = groupPlaces
	list, err := normTargets(splitList(f.fields[groupPlaces].text))
	if err == nil && len(list) == 0 {
		err = errors.New("podaj co najmniej jedno miejsce")
	}
	q.List = list
	return q, err
}

func (f *form) rule(hosts []Host) (Rule, error) {
	r := Rule{
		Host:  hosts[f.fields[ruleHost].pick].ID,
		Proto: f.fields[ruleProto].opts[f.fields[ruleProto].pick],
		Ports: strings.ReplaceAll(f.fields[rulePort].text, " ", ""),
		From:  "internet",
		Note:  strings.TrimSpace(f.fields[ruleNote].text),
	}
	own := f.fields[ruleFrom].pick == fromNet
	if own {
		r.From = strings.TrimSpace(f.fields[ruleCIDR].text)
	}
	if _, _, err := r.ports(); err != nil {
		f.at = rulePort
		return r, err
	}
	r = normRule(r)
	if own {
		if _, err := netip.ParsePrefix(r.From); err != nil {
			f.at = ruleCIDR
			return r, errors.New("podaj adres albo sieć, np. 203.0.113.0/24")
		}
	}
	return r, validRule(r)
}

func (m model) formKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.form.fields = slices.Clone(m.form.fields)
	m.form.err = ""
	switch msg.Type {
	case tea.KeyEsc:
		m.closeDialog()
	case tea.KeyEnter:
		var err error
		var cmd tea.Cmd
		switch m.mode {
		case "client":
			var r clientReq
			r, err = m.form.client()
			if err == nil && len(m.v.State.publicHosts()) == 0 {
				err = errors.New("brak hosta publicznego, z którym klient mógłby się połączyć")
			}
			text := "Dodano klienta " + r.User + "/" + r.Name + "."
			if len(m.v.policy().Users[r.User]) == 0 {
				text += " Nadaj użytkownikowi grupę w zakładce Dostęp."
			}
			cmd = issue(text, r, m.v.State.publicHosts())
		case "rule":
			var r Rule
			r, err = m.form.rule(m.hosts)
			cmd = propose("otwarcie portu "+r.Ports+"/"+r.Proto, policyReq{Action: "open", Rule: r})
		case "group":
			var q policyReq
			q, err = m.form.group(m.v.policy())
			cmd = propose("grupa "+q.Name, q)
		}
		if err != nil {
			m.form.err = err.Error()
			return m, nil
		}
		return m.send(cmd)
	default:
		m.form.press(msg)
		if m.mode == "rule" {
			m.form.fields[ruleCIDR].hidden = m.form.fields[ruleFrom].pick != fromNet
		}
	}
	return m, nil
}

func (f form) view(w int) string {
	s := sTitle.Render(f.title) + "\n"
	for i, e := range f.fields {
		if e.hidden {
			continue
		}
		mark, val := "  ", e.text
		if len(e.opts) > 0 {
			val = e.opts[e.pick]
		}
		if i == f.at {
			mark = sTitle.Render("› ")
		}
		switch room := w - 16; {
		case len(e.opts) > 0 && i == f.at:
			val = sTitle.Render("‹ " + val + " ›")
		case len(e.opts) > 0:
			val = "  " + val
		default:
			if r := []rune(val); len(r) > room {
				val = "…" + string(r[len(r)-room+1:])
			}
			if i == f.at {
				val += sCursor.Render(" ")
			}
			if e.text == "" {
				val += sMuted.Render(" " + e.hint)
			}
			val = "  " + val
		}
		s += mark + cell(e.label, 11) + val + "\n"
	}
	return s
}

// --- profil klienta

func (p *profile) press(k string, s Settings) {
	closing := p.closing
	p.closing = false
	switch k {
	case "left", "up":
		p.pick = (p.pick + len(p.hosts) - 1) % len(p.hosts)
	case "right", "down":
		p.pick = (p.pick + 1) % len(p.hosts)
	case "s":
		p.err = ""
		for len(p.unsaved) > 0 { // po usunięciu przeszkody zapis rusza od brakującego pliku
			files, err := writeProfiles("", p.client, p.unsaved[:1], s, p.key)
			if errors.Is(err, os.ErrExist) {
				p.err = "Plik " + profilePath(p.client, p.unsaved[0]) + " już istnieje. Usuń go lub przenieś i naciśnij s."
				return
			} else if err != nil {
				p.err = "Nie zapisano profilu: " + err.Error()
				return
			}
			p.files, p.unsaved = append(p.files, files...), p.unsaved[1:]
		}
	case "enter":
		if len(p.unsaved) > 0 && !closing {
			p.closing = true
			return
		}
		*p = profile{}
	}
}

func (m model) profileView() string {
	p := m.profile
	h := p.hosts[p.pick]
	var status []string
	if len(p.files) > 0 {
		dir, _ := os.Getwd()
		status = append(status, sGood.Render(cell("Zapisano w "+dir+": "+strings.Join(p.files, ", "), m.w-2)))
	}
	if p.err != "" {
		status = append(status, sBad.Render(cell(p.err, m.w-2)))
	}
	if p.closing {
		status = append(status, sWarn.Render(cell("Nie wszystkie profile zapisano. Enter jeszcze raz zamknie ekran.", m.w-2)))
	}
	if left := m.v.trialLeft(); left > 0 {
		status = append(status, sTrial.Render(cell(fmt.Sprintf("Zmiana dostępu cofnie się za %d s. Zamknij ekran i naciśnij p.", left), m.w-2)))
	}
	head := []string{
		sTitle.Render(cell("Profil "+p.client.label()+"  "+p.client.IP, m.w-2)),
		sWarn.Render(cell("Klucza prywatnego nie da się odzyskać. Zeskanuj kod lub zapisz pliki.", m.w-2)),
		cell(fmt.Sprintf("Host: ‹ %s ›  %d z %d", h.Name, p.pick+1, len(p.hosts)), m.w-2),
		"",
	}
	keys := sMuted.Render("←→ host  s zapisz pliki  enter zamknij")

	code, err := qrText(clientConfig(p.client, h, m.v.State.Settings, p.key))
	code = strings.TrimSuffix(code, "\n")
	w, height := lipgloss.Width(code)+1, lipgloss.Height(code)+len(head)+len(status)+2
	if err != nil {
		code = sBad.Render(cell("Nie udało się utworzyć kodu QR. Naciśnij s, aby zapisać pliki.", m.w-2))
	} else if w > m.w || height > m.h {
		code = fmt.Sprintf("Okno %d×%d jest za małe na kod QR, potrzeba %d×%d.\nPowiększ okno albo naciśnij s, aby zapisać pliki profili.", m.w, m.h, w, height)
	}
	out := append(head, strings.Split(code, "\n")...)
	out = append(append(append(out, ""), status...), keys)
	return " " + strings.Join(out, "\n ")
}

// --- widok

// printable usuwa znaki sterujące, które rozbiłyby układ ekranu.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// cell docina i dopełnia tekst do szerokości kolumny.
func cell(s string, w int) string {
	if w < 1 {
		return ""
	}
	s = printable(s)
	if lipgloss.Width(s) > w {
		r := []rune(s)
		for len(r) > 0 && lipgloss.Width(string(r))+1 > w {
			r = r[:len(r)-1]
		}
		s = string(r) + "…"
	}
	return s + strings.Repeat(" ", w-lipgloss.Width(s))
}

type col struct {
	text  string
	w     int
	style lipgloss.Style
}

func line(cols []col, selected bool) string {
	var parts []string
	for _, c := range cols {
		t := cell(c.text, c.w)
		if !selected {
			t = c.style.Render(t)
		}
		parts = append(parts, t)
	}
	if selected {
		return sCursor.Render("› " + strings.Join(parts, "  "))
	}
	return "  " + strings.Join(parts, "  ")
}

var statusPL = map[string]string{"Running": "działa", "Stopped": "zatrzymana", "Frozen": "wstrzymana", "Error": "błąd"}

// window wybiera n wierszy tak, by zaznaczony był widoczny.
func window(rows []string, sel, n int) []string {
	start := max(0, min(sel-n/2, len(rows)-n))
	return rows[start:min(len(rows), start+n)]
}

func (m model) View() string {
	if m.w == 0 {
		return ""
	}
	return lipgloss.NewStyle().MaxWidth(m.w).MaxHeight(m.h).Render(m.screen())
}

func (m model) screen() string {
	if !m.loaded {
		if m.err != nil {
			return "\n  " + sBad.Render(cell(m.err.Error(), m.w-4)) + "\n\n  " + sMuted.Render("q wyjście")
		}
		return "\n  Łączenie z agentem…"
	}
	if m.mode == "profile" {
		return m.profileView()
	}
	tabs := []string{"Instancje", "Klienci", "Dostęp", "Hosty", "Firewall"}
	for i, t := range tabs {
		if i == m.tab {
			tabs[i] = sTitle.Underline(true).Render(t)
		} else {
			tabs[i] = sMuted.Render(t)
		}
	}
	self := m.v.State.Hosts[m.v.Self]
	top := sTitle.Render("Hostweave") + "  " + strings.Join(tabs, "  ") + "   " + sMuted.Render(cell(self.Name+" "+hostIP(self.ID), m.w-57))

	box := m.dialog()
	var foot []string
	bar := m.trialBar()
	space := m.h - 4 - len(bar)
	if box != "" {
		space -= lipgloss.Height(box)
	} else {
		foot = m.footer()
		space -= len(foot)
	}
	out := append(append([]string{top}, bar...), "")
	out = append(out, m.list(space)...)
	if box != "" {
		out = append(out, box)
	}
	out = append(out, "")
	out = append(out, foot...)
	return strings.Join(append(out, sMuted.Render(" "+m.keys())), "\n")
}

func (m model) trialBar() []string {
	left := m.v.trialLeft()
	if left == 0 {
		return nil
	}
	keys := ""
	if m.mode == "" {
		keys = "  p zatwierdź  z cofnij teraz"
	}
	return []string{
		sTrial.Render(cell(fmt.Sprintf(" Zmiana dostępu działa próbnie, cofnie się za %d s.", left), m.w)),
		sTrial.Render(cell(" Sprawdź dostęp w nowym połączeniu."+keys, m.w)),
	}
}

// list rysuje tabelę bieżącej zakładki w podanej liczbie wierszy.
func (m model) list(space int) []string {
	switch m.tab {
	case tabInstances:
		return m.table(m.instanceRows(), m.cur[m.tab], space, "Brak instancji. Utwórz pierwszą w webui Incusa.")
	case tabClients:
		return m.table(m.clientRows(), m.cur[m.tab], space, "Brak klientów. Naciśnij a, aby dodać pierwszego.")
	case tabAccess:
		return m.split(m.userRows(), m.groupRows(), space, "Brak użytkowników. Pojawią się po dodaniu klientów.")
	case tabHosts:
		return m.table(m.hostRows(), m.cur[m.tab], space, "")
	}
	return m.split(m.lockRows(), m.ruleRows(), space, "", m.fixedRule())
}

// split rysuje dwie tabele ze wspólnym kursorem; fixed to stałe wiersze na początku dolnej.
func (m model) split(upper, lower [][]col, space int, empty string, fixed ...string) []string {
	n := len(upper) - 1
	top := max(1, min(n, (space-4)/2))
	out := append(m.table(upper, m.cur[m.tab], top+1, empty), "")
	low := m.table(lower, m.cur[m.tab]-n, space-top-2-len(fixed), "")
	return append(out, slices.Insert(low, 1, fixed...)...)
}

// table rysuje nagłówek (rows[0]) i przewijane wiersze; sel spoza zakresu niczego nie zaznacza.
func (m model) table(rows [][]col, sel, space int, empty string) []string {
	var body []string
	for i, r := range rows[1:] {
		body = append(body, line(r, i == sel))
	}
	if len(body) == 0 && empty != "" {
		body = []string{sMuted.Render("  " + empty)}
	}
	return append([]string{line(rows[0], false)}, window(body, max(0, sel), max(1, space-1))...)
}

// columns dodaje ostatnią kolumnę na resztę szerokości okna.
func (m model) columns(names []string, widths ...int) []col {
	rest := m.w - 2
	for _, w := range widths {
		rest -= w + 2
	}
	var out []col
	for i, w := range append(widths, max(8, rest)) {
		out = append(out, col{names[i], w, sMuted})
	}
	return out
}

func cells(head []col, vals ...col) []col {
	for i := range vals {
		vals[i].w = head[i].w
	}
	return vals
}

func (m model) instanceRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"INSTANCJA", "HOST", "STAN", "ADRES", "UWAGI"}, 20+wide, 12, 10, 15+wide)
	rows := [][]col{head}
	for _, r := range m.v.rows() {
		st, ss := statusPL[r.in.Status], sGood
		if st == "" {
			st = r.in.Status
		}
		if r.in.Status != "Running" {
			ss = sMuted
		}
		if m.v.stale(r.host) {
			st, ss = "nieznany", sWarn
		}
		rows = append(rows, cells(head, col{text: r.label()}, col{text: m.v.State.Hosts[r.host].Name}, col{text: st, style: ss}, col{text: r.ips()}, col{text: r.note(), style: sWarn}))
	}
	return rows
}

func (m model) clientRows() [][]col {
	wide := max(0, m.w-80) / 4
	head := m.columns([]string{"KLIENT", "ADRES", "TYP", "STAN", "PRZEZ", "POŁĄCZENIE"}, 14+2*wide, 15, 10, 12, 6+wide)
	users := m.v.policy().Users
	rows := [][]col{head}
	for _, c := range m.v.State.clientList() {
		st, via, seen := m.v.clientState(c)
		ss := sMuted
		switch {
		case !c.Disabled && len(users[c.User]) == 0:
			st, ss = "brak dostępu", sWarn
		case st == "połączony":
			ss = sGood
		case st == "nieznany":
			ss = sWarn
		}
		rows = append(rows, cells(head, col{text: c.label()}, col{text: c.IP}, col{text: c.group()}, col{text: st, style: ss}, col{text: via}, col{text: ago(seen), style: sMuted}))
	}
	return rows
}

func (m model) userRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"UŻYTKOWNIK", "URZĄDZENIA", "GRUPY"}, 20+wide, 10)
	devices := map[string]int{}
	for _, c := range m.v.State.clientList() {
		devices[c.User]++
	}
	rows := [][]col{head}
	for _, u := range m.v.userNames() {
		groups := col{text: strings.Join(m.v.policy().Users[u], ", ")}
		if groups.text == "" {
			groups = col{text: "brak dostępu", style: sWarn}
		}
		rows = append(rows, cells(head, col{text: u}, col{text: fmt.Sprint(devices[u])}, groups))
	}
	return rows
}

func (m model) groupRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"GRUPA", "UŻYTKOWNICY", "DOSTĘP DO"}, 20+wide, 20+wide)
	p := m.v.policy()
	rows := [][]col{head}
	for _, g := range p.groupNames() {
		rows = append(rows, cells(head, col{text: g}, col{text: strings.Join(p.members(g), ", ")}, col{text: placesText(p, g)}))
	}
	return rows
}

func placesText(p Policy, group string) string {
	if group == adminGroup {
		return "all (cała sieć, wbudowana)"
	}
	return strings.Join(p.Groups[group], ", ")
}

func (m model) hostRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"HOST", "ADRES", "TRASA", "INSTANCJE", "WIDZIANY"}, 14+wide, 12, 20+wide, 9)
	rows := [][]col{head}
	for _, h := range m.v.State.active() {
		p, ps := m.v.pathText(h.ID), sGood
		if p == "brak łączności" {
			ps = sBad
		} else if strings.HasPrefix(p, "przez ") {
			ps = sWarn
		}
		seen := "nigdy"
		if a, ok := m.v.Age[h.ID]; ok {
			seen = fmt.Sprintf("%d s temu", a)
		}
		rows = append(rows, cells(head, col{text: h.Name}, col{text: hostIP(h.ID)}, col{text: p, style: ps}, col{text: fmt.Sprint(len(m.v.Status[h.ID].Instances))}, col{text: seen, style: sMuted}))
	}
	return rows
}

func (m model) lockRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"HOST", "ZAPORA", "UWAGI"}, 16+wide, 26)
	rows := [][]col{head}
	for _, h := range m.v.State.active() {
		st, ss, note := m.v.lockText(h.ID), sWarn, ""
		switch {
		case m.v.stale(h.ID):
			st, note = "nieznana", "host nie odpowiada"
		case st == "włączona":
			ss = sGood
		case st == "wyłączona":
			ss, note = sBad, "porty i tak dostępne z internetu"
			if h.Endpoint == "" {
				note = "porty bez ochrony, host za NAT"
			}
		}
		rows = append(rows, cells(head, col{text: h.Name}, col{text: st, style: ss}, col{text: note, style: sWarn}))
	}
	return rows
}

func (m model) ruleHead() []col {
	wide := max(0, m.w-80) / 3
	return m.columns([]string{"HOST", "OTWARTY PORT", "DOSTĘP Z", "OPIS"}, 16+wide, 15, 18+wide)
}

func (m model) fixedRule() string {
	wg := fmt.Sprintf("%d-%d/udp", wgPort, clientPort)
	return line(cells(m.ruleHead(), col{text: "wszystkie", style: sMuted}, col{text: wg, style: sMuted}, col{text: "internet", style: sMuted}, col{text: "WireGuard, stała", style: sMuted}), false)
}

func (m model) ruleRows() [][]col {
	head := m.ruleHead()
	rows := [][]col{head}
	for _, r := range m.v.policy().ruleList() {
		from := lipgloss.NewStyle()
		if r.From == "internet" {
			from = sWarn
		}
		rows = append(rows, cells(head, col{text: m.v.ruleHost(r)}, col{text: r.Ports + "/" + r.Proto}, col{text: r.From, style: from}, col{text: r.Note}))
	}
	return rows
}

func (m model) footer() []string {
	var foot []string
	add := func(s lipgloss.Style, text string) { foot = append(foot, " "+s.Render(cell(text, m.w-2))) }
	for _, h := range m.v.State.active() {
		for _, j := range m.v.Status[h.ID].Jobs {
			switch {
			case j.Error:
				add(sBad, "✗ "+j.Text)
			case !j.Done:
				add(sWarn, "… "+j.Text)
			case time.Now().Unix()-j.Started < 300:
				add(sGood, "✓ "+j.Text)
			}
		}
		for _, e := range m.v.Status[h.ID].Errors {
			add(sBad, "! "+h.Name+": "+e)
		}
	}
	if len(foot) > 6 {
		foot = foot[len(foot)-6:]
	}
	if m.err != nil {
		add(sBad, m.err.Error())
	} else if m.note != "" && m.noteBad {
		text := lipgloss.NewStyle().Width(m.w - 2).Render(printable(m.note))
		first, rest, _ := strings.Cut(text, "\n")
		add(sBad, first)
		if rest != "" {
			add(sBad, rest)
		}
	} else if m.note != "" {
		add(sMuted, m.note)
	}
	return foot
}

func (m model) keys() string {
	if m.busy {
		return "Czekam na odpowiedź agenta…"
	}
	if m.mode != "" {
		return ""
	}
	s := "tab widok  ↑↓ wybór  "
	switch m.tab {
	case tabInstances:
		s += "m przenieś  t zaproś host"
	case tabClients:
		s += "a dodaj  w włącz/wyłącz  r nowy klucz  x usuń"
	case tabAccess:
		if _, ok := m.selectedUser(); ok {
			s += "g grupy użytkownika  a nowa grupa"
		} else {
			s += "a nowa grupa  e edytuj  x usuń"
		}
	case tabHosts:
		s += "x usuń host  t zaproś host"
	case tabFirewall:
		s += "a otwórz port"
		if _, ok := m.selectedHost(); ok {
			s += "  b zapora"
		} else {
			s += "  x zamknij port"
		}
	}
	return s + "  q wyjście"
}

func (m model) dialog() string {
	w := max(20, min(m.w-4, 100))
	box := sBox.Width(w)
	switch m.mode {
	case "move":
		var hosts []string
		for i, h := range m.hosts {
			mark := "  "
			if i == m.pick {
				mark = sTitle.Render("› ")
			}
			hosts = append(hosts, mark+h.Name+"  "+sMuted.Render(m.v.pathText(h.ID)))
		}
		return box.Render(sTitle.Render("Przenieś "+m.subject.label()+" z "+m.v.State.Hosts[m.subject.host].Name+" na:") + "\n" +
			strings.Join(window(hosts, m.pick, max(3, m.h-16)), "\n") + "\n" +
			sMuted.Render("Adres zostaje bez zmian. Instancja zatrzyma się na czas kopiowania.\nenter przenieś  esc anuluj"))
	case "groups":
		var list []string
		for i, g := range m.groups {
			mark, check := "  ", "[ ] "
			if i == m.pick {
				mark = sTitle.Render("› ")
			}
			if slices.Contains(m.marked, g) {
				check = "[x] "
			}
			name := cell(g, 20)
			list = append(list, mark+check+name+"  "+sMuted.Render(cell(placesText(m.v.policy(), g), w-30)))
		}
		return box.Render(sTitle.Render("Grupy użytkownika "+m.user) + "\n" +
			strings.Join(window(list, m.pick, max(3, m.h-18)), "\n") + "\n" +
			sMuted.Render("Bez żadnej grupy użytkownik nie ma dostępu do niczego.\nspacja zaznacz  enter zapisz  esc anuluj"))
	case "ask":
		return box.Render(sBad.Render(m.ask.title) + "\n" + m.ask.body + "\n" + sMuted.Render("t "+m.ask.yes+"  esc anuluj"))
	case "client", "rule", "group":
		s := m.form.view(w - 2)
		if m.mode == "rule" && m.form.fields[ruleFrom].pick == fromInternet {
			s += sWarn.Render("Port będzie publiczny: połączy się z nim każdy w internecie.") + "\n"
		}
		keys := "↑↓ pole  ←→ wybór  enter dodaj  esc anuluj"
		if m.mode == "group" {
			keys = "↑↓ pole  enter zapisz  esc anuluj"
			s += sMuted.Render("Miejsca: all, hosts, instances, isolated, clients albo adres w sieci.\nPort po dwukropku: 100.80.0.5:443, hosts:22/tcp. Bez portu wszystkie.") + "\n"
		}
		if m.form.err != "" {
			s += sBad.Render(strings.TrimRight(cell(m.form.err, 3*(w-2)), " ")) + "\n"
		}
		return box.Render(s + sMuted.Render(keys))
	case "token":
		return box.Render(sTitle.Render("Na nowym hoście wykonaj (ważne godzinę, jednorazowe):") + "\nhostweave join " + m.token + "\n" + sMuted.Render("Do skopiowania wygodniejsze jest polecenie: hostweave invite\nenter zamknij"))
	}
	return ""
}

func runTUI() error {
	_, err := tea.NewProgram(model{}, tea.WithAltScreen()).Run()
	return err
}
