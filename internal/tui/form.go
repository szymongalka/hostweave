// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"errors"
	"net/netip"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
)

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

func clientForm() form {
	return form{title: "Nowy klient", fields: []field{
		{label: "Nazwa", hint: "np. laptop", limit: 32},
		{label: "Użytkownik", hint: "np. jan", limit: 32},
		{label: "Typ", opts: []string{"wewnętrzny", "zewnętrzny"}},
		{label: "Urządzenie", opts: []string{"komputer", "telefon"}},
	}}
}

func ruleForm(hosts []mesh.Host, id int) form {
	var names []string
	for _, h := range hosts {
		names = append(names, h.Name)
	}
	return form{title: "Nowa reguła", at: rulePort, fields: []field{
		{label: "Host", opts: names, pick: max(0, slices.IndexFunc(hosts, func(h mesh.Host) bool { return h.ID == id }))},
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

func (f *form) client() (api.ClientReq, error) {
	r := api.ClientReq{
		Action:    "add",
		Name:      strings.TrimSpace(f.fields[clientName].text),
		User:      strings.TrimSpace(f.fields[clientUser].text),
		External:  f.fields[clientType].pick == 1,
		Keepalive: mesh.Keepalive,
	}
	if f.fields[clientKind].pick == 1 {
		r.Keepalive = mesh.PhoneKeepalive
	}
	if err := f.checkLabel(clientName); err != nil {
		return r, err
	}
	return r, f.checkLabel(clientUser)
}

func (f *form) checkLabel(i int) error {
	if mesh.LabelRE.MatchString(strings.TrimSpace(f.fields[i].text)) {
		return nil
	}
	f.at = i
	return errors.New(f.fields[i].label + ": wpisz do 32 małych liter bez polskich znaków, cyfr lub myślników; myślnik nie może być na brzegu")
}

func (f *form) group(p mesh.Policy) (mesh.Change, error) {
	q := mesh.Change{Action: "group", Name: strings.TrimSpace(f.fields[groupName].text)}
	if !f.fields[groupName].hidden {
		if err := f.checkLabel(groupName); err != nil {
			return q, err
		}
		if slices.Contains(p.GroupNames(), q.Name) {
			f.at = groupName
			return q, errors.New("grupa " + q.Name + " już istnieje")
		}
	}
	f.at = groupPlaces
	list, err := mesh.NormTargets(mesh.SplitList(f.fields[groupPlaces].text))
	if err == nil && len(list) == 0 {
		err = errors.New("podaj co najmniej jedno miejsce")
	}
	q.List = list
	return q, err
}

func (f *form) rule(hosts []mesh.Host) (mesh.Rule, error) {
	r := mesh.Rule{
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
	if _, _, err := r.PortRange(); err != nil {
		f.at = rulePort
		return r, err
	}
	r = mesh.NormRule(r)
	if own {
		if _, err := netip.ParsePrefix(r.From); err != nil {
			f.at = ruleCIDR
			return r, errors.New("podaj adres albo sieć, np. 203.0.113.0/24")
		}
	}
	return r, mesh.ValidRule(r)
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
			var r api.ClientReq
			r, err = m.form.client()
			if err == nil && len(m.v.State.PublicHosts()) == 0 {
				err = errors.New("brak hosta publicznego, z którym klient mógłby się połączyć")
			}
			text := "Dodano klienta " + r.User + "/" + r.Name + "."
			if len(m.v.Policy().Users[r.User]) == 0 {
				text += " Nadaj użytkownikowi grupę w zakładce Dostęp."
			}
			cmd = issue(text, r, m.v.State.PublicHosts())
		case "rule":
			var r mesh.Rule
			r, err = m.form.rule(m.hosts)
			cmd = propose("otwarcie portu "+r.Ports+"/"+r.Proto, mesh.Change{Action: "open", Rule: r})
		case "group":
			var q mesh.Change
			q, err = m.form.group(m.v.Policy())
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
