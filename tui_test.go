// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func testView() View {
	now := time.Now().Unix()
	v := View{Self: 1, State: newState(), Status: map[int]Status{}, Age: map[int]int{1: 0, 2: 3, 3: 90}}
	for i, name := range []string{"fra1", "waw1", "dom"} {
		id := i + 1
		h := Host{ID: id, Name: name, PubKey: strings.Repeat("A", 43) + "=", Endpoint: fmt.Sprintf("203.0.113.%d:51820", id)}
		if name == "dom" {
			h.Endpoint = ""
		}
		v.State.Hosts[id] = h
		st := Status{Paths: map[int]int{2: 2}, Clients: map[string]ClientStat{}}
		for n := range 20 {
			st.Instances = append(st.Instances, Instance{Name: fmt.Sprintf("app-%d-%02d", id, n), Project: "default", Status: "Running", Nics: []Nic{{IP: "100.80.0.5"}, {IP: "172.16.4.5"}}})
		}
		v.Status[id] = st
	}
	st := v.Status[1]
	st.Locked = true
	st.Clients["100.96.0.5"] = ClientStat{Claim: now, Handshake: now}
	st.Jobs = []Job{{ID: "1", Text: "Kopiowanie\nżółtej instancji " + strings.Repeat("długi opis ", 20), Started: now}}
	v.Status[1] = st
	for i := range 30 {
		ip := fmt.Sprintf("100.96.0.%d", i+5)
		v.State.Clients[ip] = Client{IP: ip, Name: fmt.Sprintf("laptop-%02d", i), User: "jan"}
		id := fmt.Sprintf("1-%02d", i)
		v.State.Rules[id] = Rule{ID: id, Host: i % 3, Proto: "tcp", Ports: fmt.Sprint(8000 + i), From: "internet", Note: strings.Repeat("ż", 60)}
	}
	v.State.Settings = Settings{DNS: []string{"100.96.0.53"}, Search: []string{"internal.example.com", "app.example.com"}}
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
	hosts := m.v.State.publicHosts()
	c := m.v.State.clientList()[0]
	return send(m, doneMsg{text: "Dodano", profile: profile{client: c, key: strings.Repeat("K", 43) + "=", hosts: hosts, unsaved: hosts}})
}

func TestTUINavigation(t *testing.T) {
	m := testModel(80, 24)
	for _, want := range []int{tabClients, tabHosts, tabFirewall, tabInstances} {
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
	m = send(m, viewMsg{v: View{State: newState()}})
	for range tabCount {
		m = press(m, "tab", "down", "x", "b", "p", "w", "r", "m")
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
	if err != nil || r.Action != "add" || r.Name != "qnhk" || r.User != "tx" || !r.External || r.Keepalive != phoneKeepalive {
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
	m := press(testModel(80, 24), "left", "down", "a", "0443", "tab", "tab")
	r, err := m.form.rule(m.hosts)
	if err != nil || r.Host != 2 || r.Ports != "443" || r.Proto != "tcp" || r.From != "external" {
		t.Fatal(r, err)
	}
	if strings.Contains(m.View(), "publiczny") || !strings.Contains(press(m, "left").View(), "publiczny") {
		t.Fatal("ostrzeżenie o publicznym porcie nie zależy od źródła")
	}
	m = press(m, "right", "tab", "internet")
	if bad := press(m, "enter"); bad.busy || bad.form.err == "" {
		t.Fatal("słowo internet przeszło jako własna sieć")
	}
	m.form.fields[ruleCIDR].text = "203.0.113.7/24"
	if r, err = m.form.rule(m.hosts); err != nil || r.From != "203.0.113.0/24" {
		t.Fatal(r, err)
	}
	m.form.fields[rulePort].text = "7946"
	if m = press(m, "enter"); m.busy || m.form.err == "" {
		t.Fatal("przyjęto port zarezerwowany")
	}
}

func TestTUIFirewall(t *testing.T) {
	m := press(testModel(80, 24), "left")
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
	if press(m, "p").busy {
		t.Fatal("potwierdzono próbę, której nie ma")
	}
	st := m.v.Status[2]
	st.LockTil = time.Now().Unix() + 100
	m.v.Status[2] = st
	if !press(m, "p").busy {
		t.Fatal("nie można potwierdzić próby")
	}
	if a := press(m, "down", "b"); a.mode != "" || !a.noteBad {
		t.Fatal("zapora hosta bez łączności ma nieznany stan")
	}
	if a := press(m, "down", "down", "x"); a.mode != "ask" || a.ask.yes != "zamknij" {
		t.Fatal("zamknięcie portu wymaga potwierdzenia")
	}
	if press(press(m, "tab"), "b", "p").mode != "" {
		t.Fatal("klawisze zapory działają poza jej zakładką")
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
	second := profileName(m.profile.client, m.profile.hosts[1])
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

func TestTUIFits(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 45}} {
		w, h := size[0], size[1]
		m := testModel(w, h)
		m.warn("Błąd: " + strings.Repeat("ż", 200))
		fw := press(m, "left")
		screens := map[string]model{
			"instancje": m, "klienci": press(m, "tab"), "hosty": press(m, "tab", "tab"), "firewall": fw,
			"koniec reguł": press(fw, strings.Split(strings.Repeat("down ", 40), " ")[:40]...),
			"przenoszenie": press(m, "m"), "nowy klient": press(m, "tab", "a", "enter"), "klucz": press(m, "tab", "r"),
			"reguła": press(fw, "a", "tab", "tab", "right", "tab", strings.Repeat("9", 43), "tab", strings.Repeat("w", 60), "enter"),
			"zapora": press(fw, "down", "b"), "profil": press(testProfile(m), "enter"),
			"token": send(m, doneMsg{token: strings.Repeat("x", 230)}),
		}
		for name, s := range screens {
			raw := s.screen()
			if lipgloss.Width(raw) > w || lipgloss.Height(raw) > h {
				t.Errorf("%s: %dx%d nie mieści się w %dx%d", name, lipgloss.Width(raw), lipgloss.Height(raw), w, h)
			}
		}
	}
}
