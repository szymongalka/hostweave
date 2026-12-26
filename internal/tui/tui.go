// SPDX-License-Identifier: AGPL-3.0-or-later

// Package tui is the text interface.
package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"hostweave/internal/api"
	"hostweave/internal/cert"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
)

const (
	tabInstances = iota
	tabClients
	tabAccess
	tabCerts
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
		cert        cert.File
		err         error
	}
)

// question is a confirmation dialog; yes starts with the key that runs it.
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
	mode    string // "", "move", "ask", "token", "client", "rule", "group", "groups", "profile", "newcert", "cert"
	busy    bool   // waiting for the agent
	pick    int
	hosts   []mesh.Host // hosts offered in the open dialog; fixed, so that a refresh cannot change the target
	subject mesh.Row
	user    string   // user whose groups are being edited
	groups  []string // groups offered, fixed like hosts
	marked  []string
	ask     question
	form    form
	profile profileBox
	cert    cert.File // with the password, until the dialog is closed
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

// propose sends a policy change that reverts itself unless someone confirms it.
func propose(what string, q mesh.Change) tea.Cmd {
	return do(i18n.T("Waiting for confirmation: %s", what), "/policy", q)
}

// trialEnd says how a trial ended between two refreshes.
func trialEnd(old, now mesh.View) (text string, expired bool) {
	was := old.State.Access
	if was.Prev == nil {
		return "", false
	}
	_, ver := now.State.Access.At(time.Now())
	switch {
	case ver == was.Updated+1: // only an automatic revert gives this number
		return i18n.T("The access change was not confirmed in time. Previous configuration restored."), true
	case now.State.Access.Prev != nil:
		return "", false
	case now.State.Access.Cur.Equal(was.Cur):
		return i18n.T("The access change was confirmed."), false
	}
	return i18n.T("The access change was reverted. Previous configuration restored."), false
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

func issueCert(name string) tea.Cmd {
	return func() tea.Msg {
		f, err := cert.Issue(name, "")
		return doneMsg{text: i18n.T("Created certificate %s", name), cert: f, err: err}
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
			out = append(out, "user "+u)
		}
		for _, g := range m.v.Policy().GroupNames() {
			out = append(out, "group "+g)
		}
	case tabCerts:
		for _, c := range m.v.CertList() {
			out = append(out, c.Fingerprint)
		}
	default:
		for _, h := range m.v.State.Active() {
			out = append(out, fmt.Sprint(h.ID))
		}
		if tab == tabFirewall {
			for _, r := range m.v.Policy().RuleList() {
				out = append(out, "rule "+r.ID)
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
		// The cursor stays on the same item even when the list shifts.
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
			m.form.err = i18n.Text(msg.err.Error())
			return m, fetch
		}
		m.closeDialog()
		m.note, m.noteBad = msg.text, msg.err != nil
		switch {
		case msg.err != nil:
			m.note = i18n.Text(msg.err.Error())
		case msg.token != "":
			m.token, m.mode = msg.token, "token"
		case msg.cert.Path != "":
			m.cert, m.mode = msg.cert, "cert"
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
	m.cert = cert.File{}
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
			m.warn(i18n.T("No change is waiting for confirmation."))
			return m, nil
		}
		if k == "p" {
			return m.send(do(i18n.T("The access change was confirmed."), "/policy", mesh.Change{Action: "confirm"}))
		}
		m.confirm(i18n.T("Revert the access change?"), i18n.T("All hosts will return at once to the last confirmed configuration."), i18n.T("y revert"),
			do(i18n.T("The access change was reverted. Previous configuration restored."), "/policy", mesh.Change{Action: "revert"}))
	default:
		switch m.tab {
		case tabInstances:
			return m.instanceKey(k)
		case tabClients:
			return m.clientKey(k)
		case tabAccess:
			return m.accessKey(k)
		case tabCerts:
			return m.certKey(k)
		case tabHosts:
			return m.hostKey(k)
		case tabFirewall:
			return m.firewallKey(k)
		}
	}
	return m, nil
}

func (m model) dialogKey(k string) (tea.Model, tea.Cmd) {
	if m.mode == "cert" { // the password is shown only once, so only enter closes it
		if k == "enter" {
			m.closeDialog()
		}
		return m, nil
	}
	if k == "esc" || k == "q" || k == "n" || (m.mode == "token" && k == "enter") {
		m.closeDialog()
		return m, nil
	}
	switch m.mode {
	case "ask":
		if k == "y" || strings.HasPrefix(m.ask.yes, k+" ") {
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
			return m.send(do(i18n.T("Started moving %s", r.Label()), "/move", api.MoveReq{Name: r.In.Name, Project: r.In.Project, From: r.Host, To: m.hosts[m.pick].ID}))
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
			return m.send(propose(i18n.T("groups of user %s", m.user), mesh.Change{Action: "user", Name: m.user, List: m.marked}))
		}
	}
	return m, nil
}

func (m model) invite() (tea.Model, tea.Cmd) {
	return m.send(func() tea.Msg {
		var r api.InviteResp
		err := api.Local("POST", "/invite", nil, &r)
		return doneMsg{text: i18n.T("Invite created"), token: r.Command, err: err}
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
			m.warn(i18n.T("There is no other host to move the instance to."))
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
			m.warn(i18n.T("This host can only be removed from another host of the network."))
			return m, nil
		}
		m.confirm(i18n.T("Remove host %s from the network?", h.Name), i18n.T("Its instances will lose contact with the rest and their addresses will be released."), i18n.T("y remove"),
			do(i18n.T("Removed host %s", h.Name), "/remove", h.ID))
	case "t":
		return m.invite()
	}
	return m, nil
}

func (m model) clientKey(k string) (tea.Model, tea.Cmd) {
	hosts := m.v.State.PublicHosts()
	if (k == "a" || k == "r") && len(hosts) == 0 {
		m.warn(i18n.T("There is no public host for the client to connect to."))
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
			return m.send(do(i18n.T("Enabled client %s", c.Label()), "/client", api.ClientReq{Action: "enable", IP: c.IP}))
		}
		return m.send(do(i18n.T("Disabled client %s", c.Label()), "/client", api.ClientReq{Action: "disable", IP: c.IP}))
	case "r":
		m.confirm(i18n.T("Replace the key of client %s?", c.Label()), i18n.T("The current profiles of this device will stop working at once."), i18n.T("y replace"),
			issue(i18n.T("Replaced the key of client %s", c.Label()), api.ClientReq{Action: "rekey", IP: c.IP}, hosts))
	case "x":
		m.confirm(i18n.T("Remove client %s?", c.Label()), i18n.T("The device will lose access to the network and address %s will stay blocked.", c.IP), i18n.T("y remove"),
			do(i18n.T("Removed client %s", c.Label()), "/client", api.ClientReq{Action: "remove", IP: c.IP}))
	}
	return m, nil
}

func (m model) accessKey(k string) (tea.Model, tea.Cmd) {
	p := m.v.Policy()
	switch k {
	case "g":
		u, ok := m.selectedUser()
		if !ok {
			m.warn(i18n.T("Select a user from the list at the top."))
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
			m.warn(i18n.T("Select a group from the list at the bottom."))
		case g == mesh.AdminGroup:
			m.warn(i18n.T("Group %s is built in and always covers the whole network.", mesh.AdminGroup))
		case k == "e":
			m.mode, m.form = "group", groupForm(g, p.Groups[g])
		case len(p.Members(g)) > 0:
			m.warn(i18n.T("First take group %s away from these users: %s", g, strings.Join(p.Members(g), ", ")))
		default:
			m.confirm(i18n.T("Remove group %s?", g), i18n.T("No user has it, so nobody will lose access."), i18n.T("y remove"),
				propose(i18n.T("removing group %s", g), mesh.Change{Action: "group-remove", Name: g}))
		}
	}
	return m, nil
}

func (m model) certKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "a":
		m.mode, m.form = "newcert", certForm()
	case "x":
		certs := m.v.CertList()
		if len(certs) == 0 {
			return m, nil
		}
		c := certs[m.cur[tabCerts]]
		if c.Deleted {
			m.warn(i18n.T("Certificate %s is already being removed. Waiting for: %s", c.Name, strings.Join(m.v.CertWaits(c), ", ")))
			return m, nil
		}
		m.confirm(i18n.T("Remove certificate %s?", c.Name), i18n.T("It will stop working in Incus on all hosts and in the panel. It cannot be added again."), i18n.T("y remove"),
			do(i18n.T("Removed certificate %s", c.Name), "/cert", api.CertReq{Action: "remove", Fingerprint: c.Fingerprint}))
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
		m.hosts = append([]mesh.Host{{Name: i18n.T("all")}}, m.v.State.Active()...)
		m.mode, m.form = "rule", ruleForm(m.hosts, h.ID)
	case "x":
		r, ok := m.selectedRule()
		if !ok {
			m.warn(i18n.T("Select a rule from the list of ports."))
			return m, nil
		}
		port := r.Ports + "/" + r.Proto
		m.confirm(i18n.T("Close port %s?", port), i18n.T("Host: %s, access from: %s.", m.ruleHost(r), r.From), i18n.T("y close"),
			propose(i18n.T("closing port %s", port), mesh.Change{Action: "close", Rule: mesh.Rule{ID: r.ID}}))
	case "b":
		if !onHost {
			m.warn(i18n.T("Select a host from the list at the top."))
			return m, nil
		}
		if m.v.Stale(h.ID) {
			m.warn(i18n.T("Host %s is not responding, so the change cannot be checked.", h.Name))
			return m, nil
		}
		if m.v.Policy().IsLocked(h.ID) {
			m.confirm(i18n.T("Turn off the firewall on %s?", h.Name), i18n.T("Services of the host will be reachable from the internet regardless of the rules."), i18n.T("y turn off"),
				propose(i18n.T("turning off the firewall on %s", h.Name), mesh.Change{Action: "unlock", Host: h.ID}))
			return m, nil
		}
		m.confirm(i18n.T("Turn on the firewall on %s?", h.Name), i18n.T("Only WireGuard and the ports in the rules will be reachable from the internet. SSH and the Incus web UI will work over the VPN.\nUnless confirmed within 2 minutes, the change reverts on its own."), i18n.T("y turn on"),
			propose(i18n.T("turning on the firewall on %s", h.Name), mesh.Change{Action: "lock", Host: h.ID}))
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
