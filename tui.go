// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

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

type (
	viewMsg struct {
		v   View
		err error
	}
	tickMsg time.Time
	doneMsg struct {
		text, token string
		err         error
	}
)

type model struct {
	v       View
	err     error
	loaded  bool
	tab     int // 0 instancje, 1 hosty
	cur     [2]int
	w, h    int
	mode    string // "", "move", "remove", "token", "lock"
	pick    int
	subject row
	host    Host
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

func (m model) targets() []Host {
	var out []Host
	for _, h := range m.v.State.active() {
		if h.ID != m.subject.host {
			out = append(out, h)
		}
	}
	return out
}

func (m model) ids() []string {
	var out []string
	if m.tab == 0 {
		for _, r := range m.v.rows() {
			out = append(out, fmt.Sprintf("%d/%s/%s", r.host, r.in.Project, r.in.Name))
		}
	} else {
		for _, h := range m.v.State.active() {
			out = append(out, fmt.Sprint(h.ID))
		}
	}
	return out
}

func (m model) length() int {
	if m.tab == 0 {
		return len(m.v.rows())
	}
	return len(m.v.State.active())
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		return m, tea.Batch(fetch, tick())
	case viewMsg:
		m.err = msg.err
		if msg.err == nil {
			// Kursor zostaje na tej samej pozycji logicznej, nawet gdy lista się przesunie.
			var id string
			if ids := m.ids(); m.cur[m.tab] < len(ids) {
				id = ids[m.cur[m.tab]]
			}
			m.v, m.loaded = msg.v, true
			if i := slices.Index(m.ids(), id); i >= 0 {
				m.cur[m.tab] = i
			}
		}
		m.cur[m.tab] = max(0, min(m.cur[m.tab], m.length()-1))
	case doneMsg:
		m.note, m.noteBad = msg.text, msg.err != nil
		if msg.err != nil {
			m.note = msg.err.Error()
		} else if msg.token != "" {
			m.token, m.mode = msg.token, "token"
		}
		return m, fetch
	case tea.KeyMsg:
		return m.key(msg.String())
	}
	return m, nil
}

func (m model) key(k string) (tea.Model, tea.Cmd) {
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	if m.mode != "" {
		if k == "esc" || k == "q" || k == "n" {
			m.mode, m.token = "", ""
			return m, nil
		}
		switch m.mode {
		case "move":
			t := m.targets()
			switch k {
			case "up", "k":
				m.pick = max(0, m.pick-1)
			case "down", "j":
				m.pick = min(len(t)-1, m.pick+1)
			case "enter":
				if m.pick < 0 || m.pick >= len(t) {
					return m, nil
				}
				m.mode = ""
				r := m.subject
				return m, do("Rozpoczęto przenoszenie "+r.label(), "/move", moveReq{r.in.Name, r.in.Project, r.host, t[m.pick].ID})
			}
		case "remove":
			if k == "t" {
				m.mode = ""
				return m, do("Usunięto host "+m.host.Name, "/remove", m.host.ID)
			}
		case "lock":
			if k == "t" {
				m.mode = ""
				return m, do("Blokada działa próbnie przez 2 minuty. Sprawdź dostęp przez VPN i naciśnij P.", "/lock", lockReq{Action: "try"})
			}
		case "token":
			if k == "enter" {
				m.mode, m.token = "", ""
			}
		}
		return m, nil
	}
	switch k {
	case "q":
		return m, tea.Quit
	case "tab", "left", "right", "h", "l":
		m.tab = 1 - m.tab
		m.cur[m.tab] = max(0, min(m.cur[m.tab], m.length()-1))
	case "up", "k":
		m.cur[m.tab] = max(0, m.cur[m.tab]-1)
	case "down", "j":
		m.cur[m.tab] = max(0, min(m.length()-1, m.cur[m.tab]+1))
	case "m":
		if rows := m.v.rows(); m.tab == 0 && len(rows) > 0 {
			m.subject, m.pick = rows[m.cur[0]], 0
			if len(m.targets()) > 0 {
				m.mode = "move"
			}
		}
	case "x":
		if hs := m.v.State.active(); m.tab == 1 && len(hs) > 0 && hs[m.cur[1]].ID != m.v.Self {
			m.host, m.mode = hs[m.cur[1]], "remove"
		}
	case "t":
		return m, func() tea.Msg {
			var r inviteResp
			err := localCall("POST", "/invite", nil, &r)
			return doneMsg{text: "Utworzono zaproszenie", token: r.Token, err: err}
		}
	case "b":
		if m.v.Status[m.v.Self].Locked {
			return m, do("Blokada wyłączona", "/lock", lockReq{Action: "off"})
		}
		m.mode = "lock"
	case "p":
		if m.trialLeft() > 0 {
			return m, do("Blokada potwierdzona na stałe", "/lock", lockReq{Action: "confirm"})
		}
	}
	return m, nil
}

// cell docina i dopełnia tekst do szerokości kolumny.
func cell(s string, w int) string {
	if w < 1 {
		return ""
	}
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

func (m model) View() string {
	if m.w == 0 {
		return ""
	}
	if !m.loaded {
		if m.err != nil {
			return "\n  " + sBad.Render(m.err.Error()) + "\n\n  " + sMuted.Render("q wyjście")
		}
		return "\n  Łączenie z agentem…"
	}
	plain := lipgloss.NewStyle()
	var b strings.Builder
	tabs := []string{"Instancje", "Hosty"}
	for i, t := range tabs {
		if i == m.tab {
			tabs[i] = sTitle.Underline(true).Render(t)
		} else {
			tabs[i] = sMuted.Render(t)
		}
	}
	self := m.v.State.Hosts[m.v.Self]
	fmt.Fprintf(&b, "%s  %s   %s\n\n", sTitle.Render("Hostweave"), strings.Join(tabs, "  "), sMuted.Render(self.Name+" "+hostIP(self.ID)))

	var head []col
	var rows [][]col
	if m.tab == 0 {
		name, note := 22, max(8, m.w-22-14-11-17-14)
		head = []col{{"INSTANCJA", name, sMuted}, {"HOST", 14, sMuted}, {"STAN", 11, sMuted}, {"ADRES", 17, sMuted}, {"UWAGI", note, sMuted}}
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
			rows = append(rows, []col{{r.label(), name, plain}, {m.v.State.Hosts[r.host].Name, 14, plain}, {st, 11, ss}, {r.ips(), 17, plain}, {r.note(), note, sWarn}})
		}
	} else {
		note := max(8, m.w-16-14-22-11-14-14)
		head = []col{{"HOST", 16, sMuted}, {"ADRES", 14, sMuted}, {"TRASA", 22, sMuted}, {"INSTANCJE", 11, sMuted}, {"INTERNET", 14, sMuted}, {"WIDZIANY", note, sMuted}}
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
			lock := "otwarty"
			if m.v.Status[h.ID].Locked {
				lock = "tylko VPN"
			}
			rows = append(rows, []col{{h.Name, 16, plain}, {hostIP(h.ID), 14, plain}, {p, 22, ps}, {fmt.Sprint(len(m.v.Status[h.ID].Instances)), 11, plain}, {lock, 14, plain}, {seen, note, sMuted}})
		}
	}

	var foot []string
	for _, h := range m.v.State.active() {
		for _, j := range m.v.Status[h.ID].Jobs {
			switch {
			case j.Error:
				foot = append(foot, sBad.Render(cell("✗ "+j.Text, m.w-2)))
			case !j.Done:
				foot = append(foot, sWarn.Render(cell("… "+j.Text, m.w-2)))
			case time.Now().Unix()-j.Started < 300:
				foot = append(foot, sGood.Render(cell("✓ "+j.Text, m.w-2)))
			}
		}
		for _, e := range m.v.Status[h.ID].Errors {
			foot = append(foot, sBad.Render(cell("! "+h.Name+": "+e, m.w-2)))
		}
	}
	if len(foot) > 6 {
		foot = foot[len(foot)-6:]
	}
	if m.trialLeft() > 0 {
		foot = append(foot, sWarn.Render(fmt.Sprintf("Próbna blokada: cofnie się za %d s. Naciśnij p, aby ją zachować.", m.trialLeft())))
	}
	if m.err != nil {
		foot = append(foot, sBad.Render(cell(m.err.Error(), m.w-2)))
	} else if m.note != "" {
		s := sMuted
		if m.noteBad {
			s = sBad
		}
		foot = append(foot, s.Render(cell(m.note, m.w-2)))
	}

	b.WriteString(line(head, false) + "\n")
	space := max(3, m.h-6-len(foot))
	box := m.dialog()
	if box != "" {
		space = max(3, space-lipgloss.Height(box))
	}
	start := max(0, min(m.cur[m.tab]-space/2, len(rows)-space))
	for i := start; i < min(len(rows), start+space); i++ {
		b.WriteString(line(rows[i], i == m.cur[m.tab]) + "\n")
	}
	if len(rows) == 0 {
		b.WriteString(sMuted.Render("  Brak instancji. Utwórz pierwszą w webui Incusa.") + "\n")
	}
	if box != "" {
		b.WriteString(box + "\n")
	}
	b.WriteString("\n")
	for _, f := range foot {
		b.WriteString(" " + f + "\n")
	}
	keys := "tab widok  ↑↓ wybór  m przenieś  t zaproś host  b blokada  q wyjście"
	if m.tab == 1 {
		keys = "tab widok  ↑↓ wybór  x usuń host  t zaproś host  b blokada  q wyjście"
	}
	b.WriteString(sMuted.Render(" " + keys))
	return b.String()
}

func (m model) dialog() string {
	w := max(20, min(m.w-4, 100))
	box := sBox.Width(w)
	switch m.mode {
	case "move":
		s := sTitle.Render("Przenieś "+m.subject.label()+" z "+m.v.State.Hosts[m.subject.host].Name+" na:") + "\n"
		for i, h := range m.targets() {
			mark, t := "  ", h.Name+"  "+sMuted.Render(m.v.pathText(h.ID))
			if i == m.pick {
				mark = sTitle.Render("› ")
			}
			s += mark + t + "\n"
		}
		return box.Render(s + sMuted.Render("Adres zostaje bez zmian. Instancja zatrzyma się na czas kopiowania.\nenter przenieś  esc anuluj"))
	case "remove":
		return box.Render(sBad.Render("Usunąć host "+m.host.Name+" z sieci?") + "\nJego instancje stracą łączność z resztą, a ich adresy zostaną zwolnione.\n" + sMuted.Render("t usuń  esc anuluj"))
	case "lock":
		return box.Render(sTitle.Render("Zamknąć ten host od strony internetu?") + "\nDostępny zostanie tylko WireGuard. SSH i webui będą działać przez VPN.\nBlokada cofnie się sama po 2 minutach, jeśli jej nie potwierdzisz.\n" + sMuted.Render("t zamknij  esc anuluj"))
	case "token":
		return box.Render(sTitle.Render("Na nowym hoście wykonaj (ważne godzinę, jednorazowe):") + "\nhostweave join " + m.token + "\n" + sMuted.Render("Do skopiowania wygodniejsze jest polecenie: hostweave invite\nenter zamknij"))
	}
	return ""
}

func (m model) trialLeft() int64 {
	return max(0, m.v.Status[m.v.Self].LockTil-time.Now().Unix())
}

func runTUI() error {
	_, err := tea.NewProgram(model{}, tea.WithAltScreen()).Run()
	return err
}
