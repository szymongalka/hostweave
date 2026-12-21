// SPDX-License-Identifier: AGPL-3.0-or-later

// Package tui to interfejs tekstowy.
package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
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
		v   mesh.View
		err error
	}
	tickMsg time.Time
	doneMsg struct {
		text, token string
		profile     profileBox
		err         error
	}
)

// question to okno potwierdzenia; run wykonuje się po naciśnięciu t.
type question struct {
	title, body, yes string
	run              tea.Cmd
}

type model struct {
	v       mesh.View
	err     error
	loaded  bool
	tab     int
	cur     [tabCount]int
	w, h    int
	mode    string // "", "move", "ask", "token", "client", "rule", "group", "groups", "profile"
	busy    bool   // czekamy na odpowiedź agenta
	pick    int
	hosts   []mesh.Host // hosty do wyboru w otwartym oknie; stałe, żeby odświeżenie nie zmieniło celu
	subject mesh.Row
	user    string   // użytkownik, którego grupy są edytowane
	groups  []string // grupy do wyboru, stałe jak hosts
	marked  []string
	ask     question
	form    form
	profile profileBox
	token   string
	note    string
	noteBad bool
}

func fetch() tea.Msg { v, err := api.View(); return viewMsg{v, err} }

func tick() tea.Cmd { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

func (m model) Init() tea.Cmd { return tea.Batch(fetch, tick()) }

func do(text, path string, in any) tea.Cmd {
	return func() tea.Msg {
		var out any
		return doneMsg{text: text, err: api.Local("POST", path, in, &out)}
	}
}

// propose wysyła zmianę polityki, która cofnie się sama, jeśli nikt jej nie zatwierdzi.
func propose(what string, q mesh.Change) tea.Cmd {
	return do("Czeka na zatwierdzenie: "+what, "/policy", q)
}

// trialEnd mówi, jak zakończyła się próba między dwoma odświeżeniami.
func trialEnd(old, now mesh.View) (text string, expired bool) {
	was := old.State.Access
	if was.Prev == nil {
		return "", false
	}
	_, ver := now.State.Access.At(time.Now())
	switch {
	case ver == was.Updated+1: // taki numer nadaje tylko samoczynne cofnięcie
		return "Zmiana dostępu nie została zatwierdzona na czas. Przywrócono poprzednią konfigurację.", true
	case now.State.Access.Prev != nil:
		return "", false
	case now.State.Access.Cur.Equal(was.Cur):
		return "Zmiana dostępu została zatwierdzona.", false
	}
	return "Zmiana dostępu została cofnięta. Przywrócono poprzednią konfigurację.", false
}

func issue(text string, r api.ClientReq, hosts []mesh.Host) tea.Cmd {
	return func() tea.Msg {
		c, key, err := api.IssueClient(r)
		if err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: text, profile: profileBox{client: c, key: key, hosts: hosts, unsaved: hosts}}
	}
}

func (m model) ids(tab int) []string {
	var out []string
	switch tab {
	case tabInstances:
		for _, r := range m.v.Rows() {
			out = append(out, fmt.Sprintf("%d/%s/%s", r.Host, r.In.Project, r.In.Name))
		}
	case tabClients:
		for _, c := range m.v.State.ClientList() {
			out = append(out, c.IP)
		}
	case tabAccess:
		for _, u := range m.v.UserNames() {
			out = append(out, "użytkownik "+u)
		}
		for _, g := range m.v.Policy().GroupNames() {
			out = append(out, "grupa "+g)
		}
	default:
		for _, h := range m.v.State.Active() {
			out = append(out, fmt.Sprint(h.ID))
		}
		if tab == tabFirewall {
			for _, r := range m.v.Policy().RuleList() {
				out = append(out, "reguła "+r.ID)
			}
		}
	}
	return out
}

func (m model) selectedClient() (mesh.Client, bool) {
	cs := m.v.State.ClientList()
	if m.tab != tabClients || len(cs) == 0 {
		return mesh.Client{}, false
	}
	return cs[m.cur[m.tab]], true
}

func (m model) selectedHost() (mesh.Host, bool) {
	hs := m.v.State.Active()
	if m.tab < tabHosts || m.cur[m.tab] >= len(hs) {
		return mesh.Host{}, false
	}
	return hs[m.cur[m.tab]], true
}

func (m model) selectedRule() (mesh.Rule, bool) {
	i, rules := m.cur[tabFirewall]-len(m.v.State.Active()), m.v.Policy().RuleList()
	if m.tab != tabFirewall || i < 0 || i >= len(rules) {
		return mesh.Rule{}, false
	}
	return rules[i], true
}

func (m model) selectedUser() (string, bool) {
	users := m.v.UserNames()
	if m.tab != tabAccess || m.cur[m.tab] >= len(users) {
		return "", false
	}
	return users[m.cur[m.tab]], true
}

func (m model) selectedGroup() (string, bool) {
	i, groups := m.cur[tabAccess]-len(m.v.UserNames()), m.v.Policy().GroupNames()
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
	m.ask, m.form, m.profile = question{}, form{}, profileBox{}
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
		if m.v.TrialLeft() == 0 {
			m.warn("Żadna zmiana nie czeka na zatwierdzenie.")
			return m, nil
		}
		if k == "p" {
			return m.send(do("Zmiana dostępu została zatwierdzona.", "/policy", mesh.Change{Action: "confirm"}))
		}
		m.confirm("Cofnąć zmianę dostępu?", "Wszystkie hosty od razu wrócą do ostatniej zatwierdzonej konfiguracji.", "cofnij",
			do("Zmiana dostępu została cofnięta. Przywrócono poprzednią konfigurację.", "/policy", mesh.Change{Action: "revert"}))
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
			return m.send(do("Rozpoczęto przenoszenie "+r.Label(), "/move", api.MoveReq{Name: r.In.Name, Project: r.In.Project, From: r.Host, To: m.hosts[m.pick].ID}))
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
			return m.send(propose("grupy użytkownika "+m.user, mesh.Change{Action: "user", Name: m.user, List: m.marked}))
		}
	}
	return m, nil
}

func (m model) invite() (tea.Model, tea.Cmd) {
	return m.send(func() tea.Msg {
		var r api.InviteResp
		err := api.Local("POST", "/invite", nil, &r)
		return doneMsg{text: "Utworzono zaproszenie", token: r.Token, err: err}
	})
}

func (m model) instanceKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "m":
		rows := m.v.Rows()
		if len(rows) == 0 {
			return m, nil
		}
		m.subject, m.pick = rows[m.cur[m.tab]], 0
		m.hosts = slices.DeleteFunc(m.v.State.Active(), func(h mesh.Host) bool { return h.ID == m.subject.Host })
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
	hosts := m.v.State.PublicHosts()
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
			return m.send(do("Włączono klienta "+c.Label(), "/client", api.ClientReq{Action: "enable", IP: c.IP}))
		}
		return m.send(do("Wyłączono klienta "+c.Label(), "/client", api.ClientReq{Action: "disable", IP: c.IP}))
	case "r":
		m.confirm("Wydać nowy klucz klientowi "+c.Label()+"?", "Dotychczasowe profile tego urządzenia od razu przestaną działać.", "wydaj",
			issue("Wydano nowy klucz klientowi "+c.Label(), api.ClientReq{Action: "rekey", IP: c.IP}, hosts))
	case "x":
		m.confirm("Usunąć klienta "+c.Label()+"?", "Urządzenie straci dostęp do sieci, a adres "+c.IP+" pozostanie zablokowany.", "usuń",
			do("Usunięto klienta "+c.Label(), "/client", api.ClientReq{Action: "remove", IP: c.IP}))
	}
	return m, nil
}

func (m model) accessKey(k string) (tea.Model, tea.Cmd) {
	p := m.v.Policy()
	switch k {
	case "g":
		u, ok := m.selectedUser()
		if !ok {
			m.warn("Wybierz użytkownika z listy u góry.")
			return m, nil
		}
		m.mode, m.pick, m.user = "groups", 0, u
		m.groups, m.marked = p.GroupNames(), slices.Clone(p.Users[u])
	case "a":
		m.mode, m.form = "group", groupForm("", nil)
	case "e", "x":
		g, ok := m.selectedGroup()
		switch {
		case !ok:
			m.warn("Wybierz grupę z listy na dole.")
		case g == mesh.AdminGroup:
			m.warn("Grupa " + mesh.AdminGroup + " jest wbudowana i zawsze obejmuje całą sieć.")
		case k == "e":
			m.mode, m.form = "group", groupForm(g, p.Groups[g])
		case len(p.Members(g)) > 0:
			m.warn("Najpierw odbierz grupę " + g + " użytkownikom: " + strings.Join(p.Members(g), ", "))
		default:
			m.confirm("Usunąć grupę "+g+"?", "Żaden użytkownik jej nie ma, więc nikt nie straci dostępu.", "usuń",
				propose("usunięcie grupy "+g, mesh.Change{Action: "group-remove", Name: g}))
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
		m.hosts = append([]mesh.Host{{Name: "wszystkie"}}, m.v.State.Active()...)
		m.mode, m.form = "rule", ruleForm(m.hosts, h.ID)
	case "x":
		r, ok := m.selectedRule()
		if !ok {
			m.warn("Wybierz regułę z listy portów.")
			return m, nil
		}
		port := r.Ports + "/" + r.Proto
		m.confirm("Zamknąć port "+port+"?", "Host: "+m.v.RuleHost(r)+", dostęp z: "+r.From+".", "zamknij",
			propose("zamknięcie portu "+port, mesh.Change{Action: "close", Rule: mesh.Rule{ID: r.ID}}))
	case "b":
		if !onHost {
			m.warn("Wybierz host z listy u góry.")
			return m, nil
		}
		if m.v.Stale(h.ID) {
			m.warn("Host " + h.Name + " nie odpowiada, więc zmiany nie da się sprawdzić.")
			return m, nil
		}
		if m.v.Policy().IsLocked(h.ID) {
			m.confirm("Wyłączyć zaporę na "+h.Name+"?", "Usługi hosta staną się dostępne z internetu niezależnie od reguł.", "wyłącz",
				propose("wyłączenie zapory na "+h.Name, mesh.Change{Action: "unlock", Host: h.ID}))
			return m, nil
		}
		m.confirm("Włączyć zaporę na "+h.Name+"?", "Z internetu dostępne będą tylko WireGuard i porty z reguł. SSH i webui będą działać przez VPN.\nBez zatwierdzenia w ciągu 2 minut zmiana sama się cofnie.", "włącz",
			propose("włączenie zapory na "+h.Name, mesh.Change{Action: "lock", Host: h.ID}))
	}
	return m, nil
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

func Run() error {
	_, err := tea.NewProgram(model{}, tea.WithAltScreen()).Run()
	return err
}
