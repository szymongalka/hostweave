// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"hostweave/internal/mesh"
)

var statusPL = map[string]string{"Running": "działa", "Stopped": "zatrzymana", "Frozen": "wstrzymana", "Error": "błąd"}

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
	top := sTitle.Render("Hostweave") + "  " + strings.Join(tabs, "  ") + "   " + sMuted.Render(cell(self.Name+" "+mesh.HostIP(self.ID), m.w-57))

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

func (m model) instanceRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"INSTANCJA", "HOST", "STAN", "ADRES", "UWAGI"}, 20+wide, 12, 10, 15+wide)
	rows := [][]col{head}
	for _, r := range m.v.Rows() {
		st, ss := statusPL[r.In.Status], sGood
		if st == "" {
			st = r.In.Status
		}
		if r.In.Status != "Running" {
			ss = sMuted
		}
		if m.v.Stale(r.Host) {
			st, ss = "nieznany", sWarn
		}
		rows = append(rows, cells(head, col{text: r.Label()}, col{text: m.v.State.Hosts[r.Host].Name}, col{text: st, style: ss}, col{text: r.IPs()}, col{text: r.Note(), style: sWarn}))
	}
	return rows
}

func (m model) clientRows() [][]col {
	wide := max(0, m.w-80) / 4
	head := m.columns([]string{"KLIENT", "ADRES", "TYP", "STAN", "PRZEZ", "POŁĄCZENIE"}, 14+2*wide, 15, 10, 12, 6+wide)
	users := m.v.Policy().Users
	rows := [][]col{head}
	for _, c := range m.v.State.ClientList() {
		st, via, seen := m.v.ClientState(c)
		ss := sMuted
		switch {
		case !c.Disabled && len(users[c.User]) == 0:
			st, ss = "brak dostępu", sWarn
		case st == "połączony":
			ss = sGood
		case st == "nieznany":
			ss = sWarn
		}
		rows = append(rows, cells(head, col{text: c.Label()}, col{text: c.IP}, col{text: c.Group()}, col{text: st, style: ss}, col{text: via}, col{text: mesh.Ago(seen), style: sMuted}))
	}
	return rows
}

func (m model) userRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"UŻYTKOWNIK", "URZĄDZENIA", "GRUPY"}, 20+wide, 10)
	devices := map[string]int{}
	for _, c := range m.v.State.ClientList() {
		devices[c.User]++
	}
	rows := [][]col{head}
	for _, u := range m.v.UserNames() {
		groups := col{text: strings.Join(m.v.Policy().Users[u], ", ")}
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
	p := m.v.Policy()
	rows := [][]col{head}
	for _, g := range p.GroupNames() {
		rows = append(rows, cells(head, col{text: g}, col{text: strings.Join(p.Members(g), ", ")}, col{text: placesText(p, g)}))
	}
	return rows
}

func placesText(p mesh.Policy, group string) string {
	if group == mesh.AdminGroup {
		return "all (cała sieć, wbudowana)"
	}
	return strings.Join(p.Groups[group], ", ")
}

func (m model) hostRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"HOST", "ADRES", "TRASA", "INSTANCJE", "WIDZIANY"}, 14+wide, 12, 20+wide, 9)
	rows := [][]col{head}
	for _, h := range m.v.State.Active() {
		p, ps := m.v.PathText(h.ID), sGood
		if p == "brak łączności" {
			ps = sBad
		} else if strings.HasPrefix(p, "przez ") {
			ps = sWarn
		}
		seen := "nigdy"
		if a, ok := m.v.Age[h.ID]; ok {
			seen = fmt.Sprintf("%d s temu", a)
		}
		rows = append(rows, cells(head, col{text: h.Name}, col{text: mesh.HostIP(h.ID)}, col{text: p, style: ps}, col{text: fmt.Sprint(len(m.v.Status[h.ID].Instances))}, col{text: seen, style: sMuted}))
	}
	return rows
}

func (m model) lockRows() [][]col {
	wide := max(0, m.w-80) / 3
	head := m.columns([]string{"HOST", "ZAPORA", "UWAGI"}, 16+wide, 26)
	rows := [][]col{head}
	for _, h := range m.v.State.Active() {
		st, ss, note := m.v.LockText(h.ID), sWarn, ""
		switch {
		case m.v.Stale(h.ID):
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
	wg := fmt.Sprintf("%d-%d/udp", mesh.WGPort, mesh.ClientPort)
	return line(cells(m.ruleHead(), col{text: "wszystkie", style: sMuted}, col{text: wg, style: sMuted}, col{text: "internet", style: sMuted}, col{text: "WireGuard, stała", style: sMuted}), false)
}

func (m model) ruleRows() [][]col {
	head := m.ruleHead()
	rows := [][]col{head}
	for _, r := range m.v.Policy().RuleList() {
		from := lipgloss.NewStyle()
		if r.From == "internet" {
			from = sWarn
		}
		rows = append(rows, cells(head, col{text: m.v.RuleHost(r)}, col{text: r.Ports + "/" + r.Proto}, col{text: r.From, style: from}, col{text: r.Note}))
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
	if m.v.Mixed() {
		add(sWarn, "! Hosty mają różne wersje programu: hostweave status")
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
			hosts = append(hosts, mark+h.Name+"  "+sMuted.Render(m.v.PathText(h.ID)))
		}
		return box.Render(sTitle.Render("Przenieś "+m.subject.Label()+" z "+m.v.State.Hosts[m.subject.Host].Name+" na:") + "\n" +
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
			list = append(list, mark+check+name+"  "+sMuted.Render(cell(placesText(m.v.Policy(), g), w-30)))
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
