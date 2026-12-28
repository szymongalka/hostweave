// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
)

func (m model) View() string {
	if m.w == 0 {
		return ""
	}
	return lipgloss.NewStyle().MaxWidth(m.w).MaxHeight(m.h).Render(m.screen())
}

func (m model) screen() string {
	if !m.loaded {
		if m.err != nil {
			return "\n  " + sBad.Render(cell(i18n.Text(m.err.Error()), m.w-4)) + "\n\n  " + sMuted.Render(i18n.T("q quit"))
		}
		return "\n  " + i18n.T("Connecting to the agent…")
	}
	if m.mode == "profile" {
		return m.profileView()
	}
	tabs := []string{i18n.T("Instances"), i18n.T("Clients"), i18n.T("Access"), i18n.T("Certificates"), i18n.T("Hosts"), "Firewall"}
	for i, t := range tabs {
		if i == m.tab {
			tabs[i] = sTitle.Underline(true).Render(t)
		} else {
			tabs[i] = sMuted.Render(t)
		}
	}
	self := m.v.State.Hosts[m.v.Self]
	top := sTitle.Render("Hostweave") + "  " + strings.Join(tabs, "  ") + "   " + sMuted.Render(cell(self.Name+" "+mesh.HostIP(self.ID), m.w-71))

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
	left := m.v.TrialLeft()
	if left == 0 {
		return nil
	}
	keys := ""
	if m.mode == "" {
		keys = "  " + i18n.T("p confirm  z revert now")
	}
	return []string{
		sTrial.Render(cell(" "+i18n.T("The access change is on trial and will be reverted in %d s.", left), m.w)),
		sTrial.Render(cell(" "+i18n.T("Check access over a new connection.")+keys, m.w)),
	}
}

// list draws the table of the current tab in the given number of rows.
func (m model) list(space int) []string {
	switch m.tab {
	case tabInstances:
		return m.table(m.instanceRows(), m.cur[m.tab], space, i18n.T("No instances. Create the first one in the Incus web UI."))
	case tabClients:
		return m.table(m.clientRows(), m.cur[m.tab], space, i18n.T("No clients. Press a to add the first one."))
	case tabAccess:
		return m.split(m.userRows(), m.groupRows(), space, i18n.T("No users. They appear once clients are added."))
	case tabCerts:
		return m.table(m.certRows(), m.cur[m.tab], space, i18n.T("No certificates. Press a to create the first one."))
	case tabHosts:
		return m.table(m.hostRows(), m.cur[m.tab], space, "")
	}
	return m.split(m.lockRows(), m.ruleRows(), space, "", m.fixedRule())
}

// split draws two tables with a shared cursor; fixed holds the constant rows at the start of the lower one.
func (m model) split(upper, lower [][]col, space int, empty string, fixed ...string) []string {
	n := len(upper) - 1
	top := max(1, min(n, (space-4)/2))
	out := append(m.table(upper, m.cur[m.tab], top+1, empty), "")
	low := m.table(lower, m.cur[m.tab]-n, space-top-2-len(fixed), "")
	return append(out, slices.Insert(low, 1, fixed...)...)
}

// table draws the header (rows[0]) and scrolled rows; sel out of range selects nothing.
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

// columns adds a last column that takes the rest of the window width.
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

func (m model) instanceRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{i18n.T("INSTANCE"), "HOST", i18n.T("STATE"), i18n.T("ADDRESS"), i18n.T("NOTES")}, 20+wide, 12, 10, 15+wide)
	rows := [][]col{head}
	for _, r := range m.v.Rows() {
		st, ss := strings.ToLower(m.v.InstanceState(r)), sGood
		if r.In.Status != "Running" {
			ss = sMuted
		}
		if m.v.Stale(r.Host) {
			ss = sWarn
		}
		rows = append(rows, cells(head, col{text: r.Label()}, col{text: m.v.State.Hosts[r.Host].Name}, col{text: i18n.Text(st), style: ss}, col{text: r.IPs()}, col{text: i18n.Text(r.Note()), style: sWarn}))
	}
	return rows
}

func (m model) clientRows() [][]col {
	wide := max(0, m.w-80) / 4
	head := m.columns([]string{i18n.T("CLIENT"), i18n.T("ADDRESS"), i18n.T("TYPE"), i18n.T("STATE"), i18n.T("VIA"), i18n.T("CONNECTION")}, 14+2*wide, 15, 10, 12, 6+wide)
	users := m.v.Policy().Users
	rows := [][]col{head}
	for _, c := range m.v.State.ClientList() {
		st, via, seen := m.v.ClientState(c)
		ss := sMuted
		switch {
		case !c.Disabled && len(users[c.User]) == 0:
			st, ss = "no access", sWarn
		case st == "connected":
			ss = sGood
		case st == "unknown":
			ss = sWarn
		}
		rows = append(rows, cells(head, col{text: c.Label()}, col{text: c.IP}, col{text: i18n.Text(c.Group())}, col{text: i18n.Text(st), style: ss}, col{text: via}, col{text: i18n.Text(mesh.Ago(seen)), style: sMuted}))
	}
	return rows
}

func (m model) userRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{i18n.T("USER"), i18n.T("DEVICES"), i18n.T("GROUPS")}, 20+wide, 10)
	devices := map[string]int{}
	for _, c := range m.v.State.ClientList() {
		devices[c.User]++
	}
	rows := [][]col{head}
	for _, u := range m.v.UserNames() {
		groups := col{text: strings.Join(m.v.Policy().Users[u], ", ")}
		if groups.text == "" {
			groups = col{text: i18n.T("no access"), style: sWarn}
		}
		rows = append(rows, cells(head, col{text: u}, col{text: fmt.Sprint(devices[u])}, groups))
	}
	return rows
}

func (m model) groupRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{i18n.T("GROUP"), i18n.T("USERS"), i18n.T("ACCESS TO")}, 20+wide, 20+wide)
	p := m.v.Policy()
	rows := [][]col{head}
	for _, g := range p.GroupNames() {
		rows = append(rows, cells(head, col{text: g}, col{text: strings.Join(p.Members(g), ", ")}, col{text: placesText(p, g)}))
	}
	return rows
}

func placesText(p mesh.Policy, group string) string {
	if group == mesh.AdminGroup {
		return i18n.T("all (whole network, built in)")
	}
	return strings.Join(p.Groups[group], ", ")
}

func (m model) certRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("VALID UNTIL"), i18n.T("WAITING FOR"), i18n.T("FINGERPRINT")}, 20+wide, 13, 11, 16+wide)
	rows := [][]col{head}
	now := time.Now()
	for _, c := range m.v.CertList() {
		st, ss := m.v.CertState(c, now), sWarn
		switch st {
		case "active":
			ss = sGood
		case "expired":
			ss = sBad
		}
		waits := strings.Join(m.v.CertWaits(c), ", ")
		if st == "expired" {
			waits = ""
		}
		rows = append(rows, cells(head, col{text: c.Name}, col{text: i18n.Text(st), style: ss}, col{text: time.Unix(c.Expires, 0).Format(time.DateOnly)}, col{text: waits, style: sWarn}, col{text: c.Fingerprint, style: sMuted}))
	}
	return rows
}

func (m model) hostRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"HOST", i18n.T("ADDRESS"), i18n.T("PATH"), i18n.T("INSTANCES"), i18n.T("LAST SEEN")}, 14+wide, 12, 20+wide, 9)
	rows := [][]col{head}
	for _, h := range m.v.State.Active() {
		p, ps := m.v.PathText(h.ID), sGood
		if p == "unreachable" {
			ps = sBad
		} else if strings.HasPrefix(p, "via ") {
			ps = sWarn
		}

		rows = append(rows, cells(head, col{text: h.Name}, col{text: mesh.HostIP(h.ID)}, col{text: i18n.Text(p), style: ps}, col{text: fmt.Sprint(len(m.v.Status[h.ID].Instances))}, col{text: i18n.Text(m.v.LastSeen(h.ID)), style: sMuted}))
	}
	return rows
}

func (m model) lockRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"HOST", i18n.T("FIREWALL"), i18n.T("NOTES")}, 16+wide, 26)
	rows := [][]col{head}
	for _, h := range m.v.State.Active() {
		st, ss, note := m.v.LockText(h.ID), sWarn, ""
		switch {
		case m.v.Stale(h.ID):
			st, note = "state unknown", i18n.T("host not responding")
		case st == "on":
			ss = sGood
		case st == "off":
			ss, note = sBad, i18n.T("ports still open to the internet")
			if h.Endpoint == "" {
				note = i18n.T("ports unprotected, behind NAT")
			}
		}
		rows = append(rows, cells(head, col{text: h.Name}, col{text: i18n.Text(st), style: ss}, col{text: note, style: sWarn}))
	}
	return rows
}

func (m model) ruleHost(r mesh.Rule) string {
	if r.Host == 0 {
		return i18n.T("all")
	}
	return m.v.RuleHost(r)
}

func (m model) ruleHead() []col {
	wide := max(0, m.w-80) / 3
	return m.columns([]string{"HOST", i18n.T("OPEN PORT"), i18n.T("ACCESS FROM"), i18n.T("DESCRIPTION")}, 16+wide, 15, 18+wide)
}

func (m model) fixedRule() string {
	wg := fmt.Sprintf("%d-%d/udp", mesh.WGPort, mesh.ClientPort)
	return line(cells(m.ruleHead(), col{text: i18n.T("all"), style: sMuted}, col{text: wg, style: sMuted}, col{text: "internet", style: sMuted}, col{text: i18n.T("WireGuard, permanent"), style: sMuted}), false)
}

func (m model) ruleRows() [][]col {
	head := m.ruleHead()
	rows := [][]col{head}
	for _, r := range m.v.Policy().RuleList() {
		from := lipgloss.NewStyle()
		if r.From == "internet" {
			from = sWarn
		}
		rows = append(rows, cells(head, col{text: m.ruleHost(r)}, col{text: r.Ports + "/" + r.Proto}, col{text: r.From, style: from}, col{text: r.Note}))
	}
	return rows
}

func (m model) footer() []string {
	var foot []string
	add := func(s lipgloss.Style, text string) { foot = append(foot, " "+s.Render(cell(text, m.w-2))) }
	for _, h := range m.v.State.Active() {
		for _, j := range m.v.Status[h.ID].Jobs {
			switch {
			case j.Error:
				add(sBad, "✗ "+i18n.Text(j.Text))
			case !j.Done && m.v.Stale(h.ID): // an old report, nobody knows how the move goes
				add(sWarn, "? "+h.Name+": "+i18n.T("host not responding")+": "+i18n.Text(j.Text))
			case !j.Done:
				add(sWarn, "… "+i18n.Text(j.Text))
			case time.Now().Unix()-j.Finished() < 300:
				add(sGood, "✓ "+i18n.Text(j.Text))
			}
		}
		for _, e := range m.v.Status[h.ID].Errors {
			add(sBad, "! "+h.Name+": "+i18n.Text(e))
		}
	}
	if m.v.Mixed() {
		add(sWarn, "! "+i18n.T("Hosts run different versions of the program: hostweave status"))
	}
	if len(foot) > 6 {
		hidden := len(foot) - 5
		foot = foot[hidden:]
		add(sWarn, i18n.T("… and %d more, see hostweave status", hidden))
	}
	if m.err != nil {
		add(sBad, i18n.Text(m.err.Error()))
	} else if m.note != "" && m.noteBad {
		lines := strings.Split(lipgloss.NewStyle().Width(m.w-2).Render(printable(m.note)), "\n")
		if most := 6; len(lines) > most { // the beginning and the end, where the cause is
			lines = append(append(slices.Clone(lines[:most-2]), "…"), lines[len(lines)-1])
		}
		for _, l := range lines {
			add(sBad, l)
		}
	} else if m.note != "" {
		add(sMuted, m.note)
	}
	return foot
}

func (m model) keys() string {
	if m.busy {
		return i18n.T("Waiting for the agent…")
	}
	if m.mode != "" {
		return ""
	}
	s := i18n.T("tab view  ↑↓ select") + "  "
	switch m.tab {
	case tabInstances:
		s += i18n.T("m move  t invite host")
	case tabClients:
		s += i18n.T("a add  w enable/disable  r replace key  x remove")
	case tabAccess:
		if _, ok := m.selectedUser(); ok {
			s += i18n.T("g user groups  a new group")
		} else {
			s += i18n.T("a new group  e edit  x remove")
		}
	case tabCerts:
		s += i18n.T("a new certificate  x remove")
	case tabHosts:
		s += i18n.T("x remove host  t invite host")
	case tabFirewall:
		s += i18n.T("a open port")
		if _, ok := m.selectedHost(); ok {
			s += "  " + i18n.T("b firewall")
		} else {
			s += "  " + i18n.T("x close port")
		}
	}
	return s + "  " + i18n.T("q quit")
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
			hosts = append(hosts, mark+h.Name+"  "+sMuted.Render(i18n.Text(m.v.PathText(h.ID))))
		}
		return box.Render(sTitle.Render(i18n.T("Move %s from %s to:", m.subject.Label(), m.v.State.Hosts[m.subject.Host].Name)) + "\n" +
			strings.Join(window(hosts, m.pick, max(3, m.h-16)), "\n") + "\n" +
			sMuted.Render(i18n.T("The address stays the same. The instance is stopped during the copy.\nenter move  esc cancel")))
	case "groups":
		var list []string
		wide := 20
		for _, g := range m.groups {
			wide = max(wide, lipgloss.Width(g))
		}
		for i, g := range m.groups {
			mark, check := "  ", "[ ] "
			if i == m.pick {
				mark = sTitle.Render("› ")
			}
			if slices.Contains(m.marked, g) {
				check = "[x] "
			}
			name := cell(g, wide)
			list = append(list, mark+check+name+"  "+sMuted.Render(cell(placesText(m.v.Policy(), g), w-wide-10)))
		}
		return box.Render(sTitle.Render(i18n.T("Groups of user %s", m.user)) + "\n" +
			strings.Join(window(list, m.pick, max(3, m.h-18)), "\n") + "\n" +
			sMuted.Render(i18n.T("Without any group the user has no access to anything.\nspace select  enter save  esc cancel")))
	case "ask":
		return box.Render(sBad.Render(m.ask.title) + "\n" + m.ask.body + "\n" + sMuted.Render(m.ask.yes+"  "+i18n.T("esc cancel")))
	case "client", "rule", "group", "newcert":
		s := m.form.view(w - 2)
		if m.mode == "rule" && m.form.fields[ruleFrom].pick == fromInternet {
			s += sWarn.Render(i18n.T("The port will be public: anyone on the internet can connect to it.")) + "\n"
		}
		keys := i18n.T("↑↓ field  ←→ choice  enter add  esc cancel")
		if m.mode == "group" {
			keys = i18n.T("↑↓ field  enter save  esc cancel")
			s += sMuted.Render(i18n.T("Targets: all, hosts, instances, isolated, clients or a network address.\nPort after a colon: 100.80.0.5:443, hosts:22/tcp. No port means all.")) + "\n"
		}
		if m.mode == "newcert" {
			s += sWarn.Render(i18n.T("It gives full control over Incus on every host, and so over the hosts themselves.")) + "\n"
		}
		if m.form.err != "" {
			s += sBad.Render(strings.TrimRight(cell(m.form.err, 3*(w-2)), " ")) + "\n"
		}
		return box.Render(s + sMuted.Render(keys))
	case "cert":
		return box.Render(sTitle.Render(i18n.T("Certificate %s", m.cert.Cert.Name)) + "\n" + i18n.T("File: %s", absolute(m.cert.Path)) + "\n" + i18n.T("Password: %s", m.cert.Password) + "\n" +
			sWarn.Render(i18n.T("The password will not be shown again.")) + "\n" + i18n.T("Copy the file to your device, import it into the browser and delete it here.\nThen open the Incus web UI: https://%s:8443", mesh.HostIP(m.v.Self)) + "\n" + sMuted.Render(i18n.T("enter close")))
	case "token":
		return box.Render(sTitle.Render(i18n.T("Run on the new host (valid for one hour, one use):")) + "\n" + m.token + "\n" + sMuted.Render(i18n.T("For copying, this command is easier: hostweave invite")+"\n"+i18n.T("enter close")))
	}
	return ""
}

func absolute(path string) string {
	if p, err := filepath.Abs(path); err == nil {
		return p
	}
	return path
}
