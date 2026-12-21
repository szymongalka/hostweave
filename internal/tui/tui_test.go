// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"hostweave/internal/mesh"
	"hostweave/internal/profile"
)

func testView() mesh.View {
	now := time.Now().Unix()
	v := mesh.View{Self: 1, State: mesh.NewState(), Status: map[int]mesh.Status{}, Age: map[int]int{1: 0, 2: 3, 3: 90}}
	for i, name := range []string{"fra1", "waw1", "dom"} {
		id := i + 1
		h := mesh.Host{ID: id, Name: name, PubKey: strings.Repeat("A", 43) + "=", Endpoint: fmt.Sprintf("203.0.113.%d:51820", id)}
		if name == "dom" {
			h.Endpoint = ""
		}
		v.State.Hosts[id] = h
		st := mesh.Status{Paths: map[int]int{2: 2}, Clients: map[string]mesh.ClientStat{}}
		for n := range 20 {
			st.Instances = append(st.Instances, mesh.Instance{Name: fmt.Sprintf("app-%d-%02d", id, n), Project: "default", Status: "Running", Nics: []mesh.Nic{{IP: "100.80.0.5"}, {IP: "172.16.4.5"}}})
		}
		v.Status[id] = st
	}
	st := v.Status[1]
	st.Clients["100.96.0.5"] = mesh.ClientStat{Claim: now, Handshake: now}
	st.Jobs = []mesh.Job{{ID: "1", Text: "Kopiowanie\nżółtej instancji " + strings.Repeat("długi opis ", 20), Started: now}}
	v.Status[1] = st
	v.State.Clients["100.96.1.1"] = mesh.Client{IP: "100.96.1.1", Name: "tablet", User: "ola"}
	p := mesh.Policy{
		Locked: []int{1},
		Groups: map[string][]string{"serwis": {"100.80.0.5:443/tcp", "hosts:22/tcp"}, "stara": {"instances"}},
		Users:  map[string][]string{"jan": {"serwis"}},
	}
	for i := range 30 {
		ip := fmt.Sprintf("100.96.0.%d", i+5)
		v.State.Clients[ip] = mesh.Client{IP: ip, Name: fmt.Sprintf("laptop-%02d", i), User: "jan"}
		p.Rules = append(p.Rules, mesh.Rule{ID: fmt.Sprint(i + 1), Host: i % 3, Proto: "tcp", Ports: fmt.Sprint(8000 + i), From: "internet", Note: strings.Repeat("ż", 60)})
	}
	v.State.Access = mesh.Access{Cur: p, Updated: 1}
	v.State.Settings = mesh.Settings{DNS: []string{"100.96.0.53"}, Search: []string{"internal.example.com", "app.example.com"}}
	return v
}

// onTrial zwraca widok z rozpoczętą próbą, w której host 2 dostał zaporę.
func onTrial(left time.Duration) mesh.View {
	v := testView()
	prev := v.State.Access.Cur
	cur := prev.Clone()
	cur.Locked = []int{1, 2}
	v.State.Access = mesh.Access{Cur: cur, Prev: &prev, Until: time.Now().Add(left).UnixNano(), Updated: 100}
	return v
}

func testModel(w, h int) model {
	return send(model{}, tea.WindowSizeMsg{Width: w, Height: h}, viewMsg{v: testView()})
}

func send(m model, msgs ...tea.Msg) model {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	return m
}

func press(m model, keys ...string) model {
	special := map[string]tea.KeyType{"tab": tea.KeyTab, "enter": tea.KeyEnter, "esc": tea.KeyEsc, "left": tea.KeyLeft, "right": tea.KeyRight, "up": tea.KeyUp, "down": tea.KeyDown, "ctrl+c": tea.KeyCtrlC}
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		if t, ok := special[k]; ok {
			msg = tea.KeyMsg{Type: t}
		}
		m = send(m, msg)
	}
	return m
}

func testProfile(m model) model {
	hosts := m.v.State.PublicHosts()
	c := m.v.State.ClientList()[0]
	return send(m, doneMsg{text: "Dodano", profile: profileBox{client: c, key: strings.Repeat("K", 43) + "=", hosts: hosts, unsaved: hosts}})
}

func TestTUINavigation(t *testing.T) {
	m := testModel(80, 24)
	for _, want := range []int{tabClients, tabAccess, tabHosts, tabFirewall, tabInstances} {
		if m = press(m, "tab"); m.tab != want {
			t.Fatalf("zakładka %d, oczekiwano %d", m.tab, want)
		}
	}
	if m = press(m, "left"); m.tab != tabFirewall {
		t.Fatal("strzałka w lewo nie zawija do ostatniej zakładki")
	}

	m = press(m, "right", "right", "down", "down")
	want, _ := m.selectedClient()
	v := testView()
	delete(v.State.Clients, "100.96.0.5")
	m = send(press(m, "right"), viewMsg{v: v})
	if got, _ := press(m, "left").selectedClient(); got.IP != want.IP {
		t.Fatalf("kursor przeskoczył z %s na %s", want.IP, got.IP)
	}
	m = send(m, viewMsg{v: mesh.View{State: mesh.NewState()}})
	for range tabCount {
		m = press(m, "tab", "down", "x", "b", "p", "z", "g", "e", "w", "r", "m", "esc")
		_ = m.View()
	}
}

func TestTUIClientForm(t *testing.T) {
	m := press(testModel(80, 24), "right", "a", "q", "n", "h", "k", "tab", "t", "x")
	if m.mode != "client" || m.form.fields[clientName].text != "qnhk" || m.form.fields[clientUser].text != "tx" {
		t.Fatalf("litery nie trafiły do pól: %+v", m.form.fields)
	}
	m = press(m, "tab", "right", "tab", "right")
	r, err := m.form.client()
	if err != nil || r.Action != "add" || r.Name != "qnhk" || r.User != "tx" || !r.External || r.Keepalive != mesh.PhoneKeepalive {
		t.Fatal(r, err)
	}
	bad := press(m, "up", "up", "Ż", "enter")
	if bad.busy || bad.form.err == "" || bad.form.at != clientUser {
		t.Fatal("przyjęto błędną nazwę użytkownika")
	}
	m = press(m, "enter")
	if !m.busy || press(m, "esc").mode != "client" {
		t.Fatal("formularz powinien czekać na odpowiedź agenta")
	}
	m = send(m, doneMsg{err: errors.New("klient już istnieje")})
	if m.busy || m.mode != "client" || m.form.err != "klient już istnieje" {
		t.Fatal("błąd agenta powinien zostać w formularzu")
	}
	if m = press(m, "esc"); m.mode != "" || m.form.fields != nil {
		t.Fatal("esc nie zamknął formularza")
	}
}

func TestTUIRuleForm(t *testing.T) {
	m := press(testModel(80, 24), "left", "down", "a", "0443", "tab", "tab", "tab", "203.0.113.7", "up")
	r, err := m.form.rule(m.hosts)
	if err != nil || r.Host != 2 || r.Ports != "443" || r.Proto != "tcp" || r.From != "203.0.113.7/32" {
		t.Fatal(r, err)
	}
	if strings.Contains(m.View(), "publiczny") || !strings.Contains(press(m, "right").View(), "publiczny") {
		t.Fatal("ostrzeżenie o publicznym porcie nie zależy od źródła")
	}
	open := press(m, "right")
	if pub, err := open.form.rule(open.hosts); err != nil || pub.From != "internet" {
		t.Fatal(pub, err)
	}
	m.form.fields[ruleCIDR].text = "internet"
	if bad := press(m, "enter"); bad.busy || bad.form.err == "" {
		t.Fatal("słowo internet przeszło jako własna sieć")
	}
	m.form.fields[ruleCIDR].text = "203.0.113.7/24"
	if r, err = m.form.rule(m.hosts); err != nil || r.From != "203.0.113.0/24" {
		t.Fatal(r, err)
	}
	m.form.fields[ruleCIDR].text = "100.112.0.0/12"
	if bad := press(m, "enter"); bad.busy || bad.form.err == "" {
		t.Fatal("reguła zapory przyjęła adresy klientów")
	}
	m.form.fields[ruleCIDR].text = "203.0.113.0/24"
	if !press(m, "enter").busy {
		t.Fatal("nie wysłano poprawnej reguły")
	}
	m.form.fields[rulePort].text = "7946"
	if m = press(m, "enter"); m.busy || m.form.err == "" {
		t.Fatal("przyjęto port zarezerwowany")
	}
}

func TestTUIFirewall(t *testing.T) {
	m := testModel(80, 24)
	for id, st := range m.v.Status {
		st.Policy = 1
		m.v.Status[id] = st
	}
	m = press(m, "left")
	if a := press(m, "b"); a.mode != "ask" || a.ask.yes != "wyłącz" {
		t.Fatal("włączona zapora powinna dać się wyłączyć")
	}
	m = press(m, "down")
	if !strings.Contains(m.View(), "porty i tak dostępne z internetu") {
		t.Fatal("brak ostrzeżenia o wyłączonej zaporze")
	}
	a := press(m, "b")
	if a.mode != "ask" || a.ask.yes != "włącz" || a.busy || !press(a, "t").busy {
		t.Fatal("włączenie zapory wymaga potwierdzenia")
	}
	if a := press(m, "down", "b"); a.mode != "" || !a.noteBad {
		t.Fatal("zapory hosta bez łączności nie da się sprawdzić")
	}
	if a := press(m, "down", "down", "x"); a.mode != "ask" || a.ask.yes != "zamknij" {
		t.Fatal("zamknięcie portu wymaga potwierdzenia")
	}
	if press(press(m, "tab"), "b").mode != "" {
		t.Fatal("klawisze zapory działają poza jej zakładką")
	}
}

func TestTUIAccess(t *testing.T) {
	m := press(testModel(80, 24), "right", "right")
	if out := m.View(); !strings.Contains(out, "brak dostępu") || !strings.Contains(out, "serwis") || !strings.Contains(out, "wbudowana") {
		t.Fatal("brak użytkowników albo grup:\n" + out)
	}
	g := press(m, "g")
	if g.mode != "groups" || g.user != "jan" || !slices.Equal(g.marked, []string{"serwis"}) {
		t.Fatal(g.mode, g.user, g.marked)
	}
	if on := press(g, " "); !slices.Equal(on.marked, []string{"serwis", mesh.AdminGroup}) || !slices.Equal(press(on, " ").marked, g.marked) || !press(on, "enter").busy {
		t.Fatal("spacja nie przełącza grupy", on.marked)
	}

	admin := press(m, "down", "down")
	for _, k := range []string{"e", "x", "g"} {
		if a := press(admin, k); a.mode != "" || !a.noteBad {
			t.Fatalf("klawisz %s działa na wbudowanej grupie", k)
		}
	}
	used := press(admin, "down")
	if a := press(used, "x"); a.mode != "" || !strings.Contains(a.note, "jan") {
		t.Fatal("usunięto używaną grupę")
	}
	if a := press(used, "down", "x"); a.mode != "ask" || !press(a, "t").busy {
		t.Fatal("usunięcie wolnej grupy wymaga potwierdzenia")
	}
	e := press(used, "e", "tab", ", clients")
	if q, err := e.form.group(e.v.Policy()); err != nil || q.Name != "serwis" || !slices.Equal(q.List, []string{"100.80.0.5:443/tcp", "clients", "hosts:22/tcp"}) {
		t.Fatal(q, err)
	}
}

func TestTUIGroupForm(t *testing.T) {
	m := press(testModel(80, 24), "right", "right", "a")
	for _, c := range []struct {
		name, places string
		at           int
	}{
		{"Zła", "hosts", groupName}, {"serwis", "hosts", groupName}, {"admin", "hosts", groupName},
		{"nowa", "", groupPlaces}, {"nowa", "8.8.8.8", groupPlaces}, {"nowa", "hosts:0", groupPlaces},
	} {
		if bad := press(m, c.name, "tab", c.places, "enter"); bad.busy || bad.form.err == "" || bad.form.at != c.at {
			t.Errorf("przyjęto grupę %q z miejscami %q", c.name, c.places)
		}
	}
	ok := press(m, "nowa", "tab", "hosts:22, 100.80.0.5:443")
	if q, err := ok.form.group(ok.v.Policy()); err != nil || !slices.Equal(q.List, []string{"100.80.0.5:443/tcp", "hosts:22/tcp"}) || !press(ok, "enter").busy {
		t.Fatal(q, err)
	}
}

func TestTUITrial(t *testing.T) {
	plain := testModel(80, 24)
	if a := press(plain, "p"); a.busy || !a.noteBad {
		t.Fatal("zatwierdzono próbę, której nie ma")
	}
	m := send(plain, viewMsg{v: onTrial(time.Minute)})
	for range tabCount {
		m = press(m, "tab")
		if !strings.Contains(m.View(), "cofnie się za") || !press(m, "p").busy {
			t.Fatalf("zakładka %d nie pozwala zatwierdzić próby", m.tab)
		}
		if a := press(m, "z"); a.mode != "ask" || a.busy || !press(a, "t").busy {
			t.Fatal("cofnięcie wymaga potwierdzenia")
		}
	}

	trial := onTrial(time.Minute).State.Access
	for name, c := range map[string]struct {
		access  mesh.Access
		note    string
		expired bool
	}{
		"termin minął":        {mesh.Access{Cur: *trial.Prev, Updated: 101}, "nie została zatwierdzona", true},
		"agent jeszcze czeka": {mesh.Access{Cur: trial.Cur, Prev: trial.Prev, Until: 1, Updated: 100}, "nie została zatwierdzona", true},
		"zatwierdzona":        {mesh.Access{Cur: trial.Cur, Updated: 200}, "została zatwierdzona", false},
		"cofnięta ręcznie":    {mesh.Access{Cur: *trial.Prev, Updated: 200}, "została cofnięta", false},
		"kolejna zmiana trwa": {mesh.Access{Cur: trial.Cur, Prev: trial.Prev, Until: trial.Until, Updated: 200}, "", false},
	} {
		v := testView()
		v.State.Access = c.access
		a := send(m, viewMsg{v: v})
		if a.noteBad != c.expired || !strings.Contains(a.note, c.note) || (c.note == "") != (a.note == "") {
			t.Errorf("%s: %q", name, a.note)
		}
	}
}

func TestTUIClientWithoutGroups(t *testing.T) {
	m := testModel(80, 24)
	for _, r := range m.clientRows()[1:] {
		if (r[3].text == "brak dostępu") != strings.HasPrefix(r[0].text, "ola/") {
			t.Fatal(r[0].text, r[3].text)
		}
	}
}

func TestTUIProfile(t *testing.T) {
	t.Chdir(t.TempDir())
	m := press(testProfile(testModel(120, 45)), "esc", "q", "ctrl+c", "right")
	if m.mode != "profile" || m.profile.pick != 1 || !strings.Contains(m.View(), "▀") {
		t.Fatal("ekran profilu zamknął się albo nie pokazuje kodu QR")
	}
	if !strings.Contains(testProfile(testModel(80, 24)).View(), "za małe na kod QR") {
		t.Fatal("brak informacji o za małym oknie")
	}
	if press(m, "enter").mode != "profile" || press(m, "enter", "enter").profile.key != "" {
		t.Fatal("zamknięcie bez zapisu wymaga drugiego enter i czyści klucz")
	}
	second := profile.Path(m.profile.client, m.profile.hosts[1])
	if err := os.MkdirAll(filepath.Dir(second), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if m = press(m, "s"); len(m.profile.files) != 1 || m.profile.err == "" {
		t.Fatal("nadpisano istniejący plik", m.profile.files)
	}
	_ = os.Remove(second)
	if m = press(m, "s"); len(m.profile.files) != 2 || m.profile.err != "" {
		t.Fatal(m.profile.files, m.profile.err)
	}
	if m = press(m, "enter"); m.mode != "" || m.profile.key != "" {
		t.Fatal("klucz został w pamięci modelu")
	}
}

// longView ma najdłuższe dozwolone nazwy i tyle elementów, że każda lista musi się przewijać.
func longView() mesh.View {
	v := onTrial(2 * time.Minute)
	acc := &v.State.Access
	for i := range 30 {
		h := mesh.Host{ID: i + 1, Name: fmt.Sprintf("h%02d-%s", i, strings.Repeat("w", 36)), PubKey: strings.Repeat("A", 43) + "=", Endpoint: "203.0.113.9:51820"}
		v.State.Hosts[h.ID] = h
		st := v.Status[h.ID]
		st.Errors = []string{strings.Repeat("błąd ", 30)}
		st.Instances = []mesh.Instance{{Name: strings.Repeat("i", 63), Project: strings.Repeat("p", 63), Status: "Running"}}
		v.Status[h.ID] = st
		name := fmt.Sprintf("n%02d-%s", i, strings.Repeat("m", 28))
		ip := fmt.Sprintf("100.96.2.%d", i+1)
		v.State.Clients[ip] = mesh.Client{IP: ip, Name: name, User: name}
		acc.Cur.Groups[name] = []string{"100.80.0.5:443/tcp", "hosts:22/tcp", "instances", "isolated"}
		acc.Cur.Users[name] = []string{name}
	}
	return v
}

func TestTUIFits(t *testing.T) {
	empty := mesh.View{Self: 1, State: mesh.NewState()}
	empty.State.Hosts[1] = mesh.Host{ID: 1, Name: "fra1"}
	calm := longView()
	calm.State.Access.Prev = nil
	views := map[string]mesh.View{"puste": empty, "zwykłe": testView(), "długie": calm, "długie z próbą": longView()}
	for _, size := range [][2]int{{80, 24}, {120, 45}} {
		w, h := size[0], size[1]
		for data, v := range views {
			base := send(testModel(w, h), viewMsg{v: v})
			noisy := base
			noisy.warn("Błąd: " + strings.Repeat("żółw ", 40))
			screens := map[string]model{
				"przenoszenie": press(base, "m", "down", "down"), "klucz": press(base, "tab", "r"), "usuwanie klienta": press(base, "tab", "x"),
				"nowy klient": press(base, "tab", "a", "enter"), "cofnięcie": press(base, "z"),
				"token": send(base, doneMsg{token: strings.Repeat("x", 230)}), "czekanie": press(base, "t"),
			}
			for tab := range tabCount {
				noisy.tab, base.tab = tab, tab
				last := press(noisy, strings.Split(strings.Repeat("down ", 80), " ")[:80]...)
				screens[fmt.Sprint("zakładka ", tab)], screens[fmt.Sprint("zakładka z błędem ", tab)] = base, noisy
				screens[fmt.Sprint("koniec zakładki ", tab)] = last
				for _, k := range []string{"a", "b", "e", "g", "x"} {
					screens[fmt.Sprint("okno ", k, tab)], screens[fmt.Sprint("okno z końca ", k, tab)] = press(base, k), press(last, k)
				}
			}
			base.tab = tabFirewall
			screens["reguła"] = press(base, "a", "tab", "tab", "tab", strings.Repeat("9", 43), "tab", strings.Repeat("w", 60), "enter")
			base.tab = tabAccess
			screens["nowa grupa"] = press(base, "a", strings.Repeat("g", 32), "tab", strings.Repeat("hosts:22, ", 30)+"zły", "enter")
			screens["błąd grupy"] = press(base, "a", "nowa", "tab", strings.Repeat("z", 1000), "enter")
			if len(v.State.PublicHosts()) > 0 && len(v.State.ClientList()) > 0 {
				screens["profil"] = press(testProfile(base), "enter")
			}
			for name, s := range screens {
				raw := s.screen()
				if lipgloss.Width(raw) > w || lipgloss.Height(raw) > h {
					t.Errorf("%s, dane %s: %dx%d nie mieści się w %dx%d", name, data, lipgloss.Width(raw), lipgloss.Height(raw), w, h)
				}
				keys, lists := "q wyjście", len(s.ids(s.tab)) > 0
				switch {
				case s.mode == "profile":
					keys, lists = "enter zamknij", false
				case s.mode == "token":
					keys, lists = "enter zamknij", false
				case s.mode != "":
					keys, lists = "esc anuluj", s.mode != "ask"
				case s.busy:
					keys = "Czekam na odpowiedź"
				}
				if out := s.View(); !strings.Contains(out, keys) || lists && !strings.Contains(out, "› ") {
					t.Errorf("%s, dane %s, %dx%d: brak podpowiedzi klawiszy albo zaznaczenia:\n%s", name, data, w, h, out)
				}
			}
		}
	}
}

func TestTUIProfileWithoutPublicHosts(t *testing.T) {
	m := press(testModel(80, 24), "tab", "a", "laptop", "tab", "jan")
	v := testView()
	for id, h := range v.State.Hosts {
		h.Endpoint = ""
		v.State.Hosts[id] = h
	}
	if m = press(send(m, viewMsg{v: v}), "enter"); m.busy || !strings.Contains(m.form.err, "publicznego") {
		t.Fatal("wydano profil bez hosta publicznego", m.form.err)
	}
}
