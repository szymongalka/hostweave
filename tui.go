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
	sBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1)
)

const (
	tabInstances = iota
	tabClients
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
	mode    string // "", "move", "ask", "token", "client", "rule", "profile"
	busy    bool   // czekamy na odpowiedź agenta
	pick    int
	hosts   []Host // hosty do wyboru w otwartym oknie; stałe, żeby odświeżenie nie zmieniło celu
	subject row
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
	default:
		for _, h := range m.v.State.active() {
			out = append(out, fmt.Sprint(h.ID))
		}
		if tab == tabFirewall {
			for _, r := range m.v.State.ruleList() {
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
	i, rules := m.cur[tabFirewall]-len(m.v.State.active()), m.v.State.ruleList()
	if m.tab != tabFirewall || i < 0 || i >= len(rules) {
		return Rule{}, false
	}
	return rules[i], true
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
		for tab := range tabCount {
			ids := m.ids(tab)
			if prev := old.ids(tab); m.cur[tab] < len(prev) {
				if i := slices.Index(ids, prev[m.cur[tab]]); i >= 0 {
					m.cur[tab] = i
				}
			}
			m.cur[tab] = max(0, min(m.cur[tab], len(ids)-1))
		}
	case doneMsg:
		m.busy = false
		if msg.err != nil && (m.mode == "client" || m.mode == "rule") {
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
	case m.mode == "client" || m.mode == "rule":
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
	default:
		switch m.tab {
		case tabInstances:
			return m.instanceKey(k)
		case tabClients:
			return m.clientKey(k)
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
		m.confirm("Usunąć klienta "+c.label()+"?", "Urządzenie straci dostęp do sieci, a adres "+c.IP+" zostanie zwolniony.", "usuń",
			do("Usunięto klienta "+c.label(), "/client", clientReq{Action: "remove", IP: c.IP}))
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
		m.confirm("Zamknąć port "+port+"?", "Host: "+m.v.ruleHost(r)+", dostęp z: "+r.from()+".", "zamknij",
			do("Zamknięto port "+port, "/rule", ruleReq{"remove", Rule{ID: r.ID}}))
	case "b":
		if !onHost {
			m.warn("Wybierz host z listy u góry.")
			return m, nil
		}
		if m.v.stale(h.ID) {
			m.warn("Stan zapory na " + h.Name + " jest nieznany, host nie odpowiada.")
			return m, nil
		}
		if m.v.Status[h.ID].Locked || m.trialLeft(h.ID) > 0 {
			m.confirm("Wyłączyć zaporę na "+h.Name+"?", "Usługi hosta staną się dostępne z internetu niezależnie od reguł.", "wyłącz",
				do("Zapora wyłączona: "+h.Name, "/lock", lockReq{h.ID, "off"}))
			return m, nil
		}
		m.confirm("Włączyć zaporę na "+h.Name+"?", "Z internetu dostępne będą tylko WireGuard i porty z reguł. SSH i webui będą działać przez VPN.\nTo próba na 2 minuty: bez potwierdzenia klawiszem p zapora sama się wyłączy.", "włącz",
			do("Rozpoczęto próbę zapory: "+h.Name, "/lock", lockReq{h.ID, "try"}))
	case "p":
		if !onHost || m.trialLeft(h.ID) == 0 {
			m.warn("Wybierz host, na którym trwa próba zapory.")
			return m, nil
		}
		return m.send(do("Zapora włączona na stałe: "+h.Name, "/lock", lockReq{h.ID, "confirm"}))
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
	clientGroup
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

func clientForm() form {
	return form{title: "Nowy klient", fields: []field{
		{label: "Nazwa", hint: "np. laptop", limit: 32},
		{label: "Użytkownik", hint: "np. jan", limit: 32},
		{label: "Grupa", opts: []string{"wewnętrzny", "zewnętrzny"}},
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
		{label: "Dostęp z", opts: []string{"internet", "klienci zewnętrzni", "własny adres lub sieć"}, pick: 1},
		{label: "Sieć", hint: "np. 203.0.113.0/24", limit: 43, hidden: true},
		{label: "Opis", hint: "opcjonalnie", limit: 60},
	}}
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
		External:  f.fields[clientGroup].pick == 1,
		Keepalive: keepalive,
	}
	if f.fields[clientKind].pick == 1 {
		r.Keepalive = phoneKeepalive
	}
	for i, s := range []string{r.Name, r.User} {
		if !labelRE.MatchString(s) {
			f.at = i
			return r, errors.New(f.fields[i].label + ": wpisz do 32 małych liter bez polskich znaków, cyfr lub myślników; myślnik nie może być na brzegu")
		}
	}
	return r, nil
}

func (f *form) rule(hosts []Host) (Rule, error) {
	r := Rule{
		Host:  hosts[f.fields[ruleHost].pick].ID,
		Proto: f.fields[ruleProto].opts[f.fields[ruleProto].pick],
		Ports: strings.ReplaceAll(f.fields[rulePort].text, " ", ""),
		From:  "internet",
		Note:  strings.TrimSpace(f.fields[ruleNote].text),
	}
	switch f.fields[ruleFrom].pick {
	case 1:
		r.From = "external"
	case 2:
		r.From = strings.TrimSpace(f.fields[ruleCIDR].text)
	}
	lo, hi, err := r.ports()
	if err != nil {
		f.at = rulePort
		return r, err
	}
	r.Ports = fmt.Sprintf("%d-%d", lo, hi)
	r = normRule(r)
	if f.fields[ruleFrom].pick == 2 {
		if _, err := netip.ParsePrefix(r.From); err != nil {
			f.at = ruleCIDR
			return r, errors.New("podaj adres albo sieć, np. 203.0.113.0/24")
		}
	}
	return r, validRule(r)
}

// public mówi, czy wybrane źródło wpuszcza cały internet.
func (f form) public() bool {
	from := f.fields[ruleFrom].pick
	return from == 0 || (from == 2 && strings.HasSuffix(strings.TrimSpace(f.fields[ruleCIDR].text), "/0"))
}

func (m model) formKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.form.fields = slices.Clone(m.form.fields)
	m.form.err = ""
	switch msg.Type {
	case tea.KeyEsc:
		m.closeDialog()
	case tea.KeyEnter:
		if m.mode == "client" {
			r, err := m.form.client()
			if err != nil {
				m.form.err = err.Error()
				return m, nil
			}
			return m.send(issue("Dodano klienta "+r.User+"/"+r.Name, r, m.v.State.publicHosts()))
		}
		r, err := m.form.rule(m.hosts)
		if err != nil {
			m.form.err = err.Error()
			return m, nil
		}
		return m.send(do("Otwarto port "+r.Ports+"/"+r.Proto, "/rule", ruleReq{"add", r}))
	default:
		m.form.press(msg)
		if m.mode == "rule" {
			m.form.fields[ruleCIDR].hidden = m.form.fields[ruleFrom].pick != 2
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
				p.err = "Plik " + profileName(p.client, p.unsaved[0]) + " już istnieje. Usuń go lub przenieś i naciśnij s."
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
	tabs := []string{"Instancje", "Klienci", "Hosty", "Firewall"}
	for i, t := range tabs {
		if i == m.tab {
			tabs[i] = sTitle.Underline(true).Render(t)
		} else {
			tabs[i] = sMuted.Render(t)
		}
	}
	self := m.v.State.Hosts[m.v.Self]
	top := sTitle.Render("Hostweave") + "  " + strings.Join(tabs, "  ") + "   " + sMuted.Render(cell(self.Name+" "+hostIP(self.ID), m.w-49))

	box := m.dialog()
	var foot []string
	space := m.h - 4
	if box != "" {
		space -= lipgloss.Height(box)
	} else {
		foot = m.footer()
		space -= len(foot)
	}
	out := append([]string{top, ""}, m.list(space)...)
	if box != "" {
		out = append(out, box)
	}
	out = append(out, "")
	out = append(out, foot...)
	return strings.Join(append(out, sMuted.Render(" "+m.keys())), "\n")
}

// list rysuje tabelę bieżącej zakładki w podanej liczbie wierszy.
func (m model) list(space int) []string {
	switch m.tab {
	case tabInstances:
		return m.table(m.instanceRows(), m.cur[m.tab], space, "Brak instancji. Utwórz pierwszą w webui Incusa.")
	case tabClients:
		return m.table(m.clientRows(), m.cur[m.tab], space, "Brak klientów. Naciśnij a, aby dodać pierwszego.")
	case tabHosts:
		return m.table(m.hostRows(), m.cur[m.tab], space, "")
	}
	hosts, rules := m.lockRows(), m.ruleRows()
	n := len(hosts) - 1
	top := min(n, max(1, (space-4)/2))
	fixed := line(rules[1], false)
	rules = slices.Delete(rules, 1, 2)
	out := append(m.table(hosts, m.cur[m.tab], top+1, ""), "")
	low := m.table(rules, m.cur[m.tab]-n, space-top-3, "")
	return append(out, slices.Insert(low, 1, fixed)...)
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
	head := m.columns([]string{"KLIENT", "ADRES", "GRUPA", "STAN", "PRZEZ", "POŁĄCZENIE"}, 13+2*wide, 15, 10, 10, 7+wide)
	rows := [][]col{head}
	for _, c := range m.v.State.clientList() {
		st, via, seen := m.v.clientState(c)
		ss := sMuted
		switch st {
		case "połączony":
			ss = sGood
		case "nieznany":
			ss = sWarn
		}
		rows = append(rows, cells(head, col{text: c.label()}, col{text: c.IP}, col{text: c.group()}, col{text: st, style: ss}, col{text: via}, col{text: ago(seen), style: sMuted}))
	}
	return rows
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
		st, ss, note := m.v.lockText(h.ID), sGood, ""
		switch {
		case m.v.stale(h.ID):
			st, ss, note = "nieznana", sWarn, "host nie odpowiada"
		case m.trialLeft(h.ID) > 0:
			ss, note = sWarn, "sprawdź VPN i naciśnij p"
		case !m.v.Status[h.ID].Locked:
			ss, note = sBad, "porty i tak dostępne z internetu"
			if h.Endpoint == "" {
				note = "porty bez ochrony, host za NAT"
			}
		}
		rows = append(rows, cells(head, col{text: h.Name}, col{text: st, style: ss}, col{text: note, style: sWarn}))
	}
	return rows
}

func (m model) ruleRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"HOST", "OTWARTY PORT", "DOSTĘP Z", "OPIS"}, 16+wide, 15, 18+wide)
	wg := fmt.Sprintf("%d-%d/udp", wgPort, clientPort)
	rows := [][]col{head, cells(head, col{text: "wszystkie", style: sMuted}, col{text: wg, style: sMuted}, col{text: "internet", style: sMuted}, col{text: "WireGuard, stała", style: sMuted})}
	for _, r := range m.v.State.ruleList() {
		from := lipgloss.NewStyle()
		if r.From == "internet" {
			from = sWarn
		}
		rows = append(rows, cells(head, col{text: m.v.ruleHost(r)}, col{text: r.Ports + "/" + r.Proto}, col{text: r.from(), style: from}, col{text: r.Note}))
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
	for _, h := range m.v.State.active() {
		if left := m.trialLeft(h.ID); left > 0 && m.tab != tabFirewall {
			add(sWarn, fmt.Sprintf("Próba zapory na %s skończy się za %d s. Potwierdź w zakładce Firewall.", h.Name, left))
		}
	}
	if m.err != nil {
		add(sBad, m.err.Error())
	} else if m.note != "" && m.noteBad {
		add(sBad, m.note)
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
	case tabHosts:
		s += "x usuń host  t zaproś host"
	case tabFirewall:
		s += "a otwórz port"
		if h, ok := m.selectedHost(); !ok {
			s += "  x zamknij port"
		} else if m.trialLeft(h.ID) > 0 {
			s += "  p potwierdź  b wyłącz"
		} else {
			s += "  b zapora"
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
	case "ask":
		return box.Render(sBad.Render(m.ask.title) + "\n" + m.ask.body + "\n" + sMuted.Render("t "+m.ask.yes+"  esc anuluj"))
	case "client", "rule":
		s := m.form.view(w - 2)
		if m.mode == "rule" && m.form.public() {
			s += sWarn.Render("Port będzie publiczny: połączy się z nim każdy w internecie.") + "\n"
		}
		if m.form.err != "" {
			s += sBad.Render(printable(m.form.err)) + "\n"
		}
		return box.Render(s + sMuted.Render("↑↓ pole  ←→ wybór  enter dodaj  esc anuluj"))
	case "token":
		return box.Render(sTitle.Render("Na nowym hoście wykonaj (ważne godzinę, jednorazowe):") + "\nhostweave join " + m.token + "\n" + sMuted.Render("Do skopiowania wygodniejsze jest polecenie: hostweave invite\nenter zamknij"))
	}
	return ""
}

func (m model) trialLeft(host int) int64 {
	return max(0, m.v.Status[host].LockTil-time.Now().Unix())
}

func runTUI() error {
	_, err := tea.NewProgram(model{}, tea.WithAltScreen()).Run()
	return err
}
