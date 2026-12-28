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

	"hostweave/internal/cert"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
	"hostweave/internal/profile"
)

func testView() mesh.View {
	now := time.Now().Unix()
	v := mesh.View{Self: 1, State: mesh.NewState(), Status: map[int]mesh.Status{}, Age: map[int]int{1: 0, 2: 3, 3: 90}}
	for i, name := range []string{"fra1", "waw1", "home"} {
		id := i + 1
		h := mesh.Host{ID: id, Name: name, PubKey: strings.Repeat("A", 43) + "=", Endpoint: fmt.Sprintf("203.0.113.%d:51820", id)}
		if name == "home" {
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
	st.Jobs = []mesh.Job{{ID: "1", Text: "Copying\nthe café instance " + strings.Repeat("long text ", 20), Started: now}}
	v.Status[1] = st
	v.State.Clients["100.96.1.1"] = mesh.Client{IP: "100.96.1.1", Name: "tablet", User: "ola"}
	p := mesh.Policy{
		Locked: []int{1},
		Groups: map[string][]string{"service": {"100.80.0.5:443/tcp", "hosts:22/tcp"}, "unused": {"instances"}},
		Users:  map[string][]string{"jan": {"service"}},
	}
	for i := range 30 {
		ip := fmt.Sprintf("100.96.0.%d", i+5)
		v.State.Clients[ip] = mesh.Client{IP: ip, Name: fmt.Sprintf("laptop-%02d", i), User: "jan"}
		p.Rules = append(p.Rules, mesh.Rule{ID: fmt.Sprint(i + 1), Host: i % 3, Proto: "tcp", Ports: fmt.Sprint(8000 + i), From: "internet", Note: strings.Repeat("é", 60)})
	}
	v.State.Access = mesh.Access{Cur: p, Updated: 1}
	for i, c := range []mesh.Cert{{Name: "jan-laptop"}, {Name: "ola-tablet"}, {Name: "old", Deleted: true}} {
		c.Fingerprint, c.Expires = strings.Repeat(fmt.Sprint(i), 64), now+90*86400
		v.State.Certs[c.Fingerprint] = c
		for id, st := range v.Status {
			if i == 0 || id == 1 {
				st.Certs = append(st.Certs, c.Fingerprint)
				v.Status[id] = st
			}
		}
	}
	v.State.Settings = mesh.Settings{DNS: []string{"100.96.0.53"}, Search: []string{"internal.example.com", "app.example.com"}}
	return v
}

// onTrial returns a view with a running trial in which host 2 got a firewall.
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
	return send(m, doneMsg{text: "Added", profile: profileBox{client: c, key: strings.Repeat("K", 43) + "=", hosts: hosts, unsaved: hosts}})
}

func TestTUINavigation(t *testing.T) {
	m := testModel(80, 24)
	for _, want := range []int{tabClients, tabAccess, tabCerts, tabHosts, tabFirewall, tabInstances} {
		if m = press(m, "tab"); m.tab != want {
			t.Fatalf("tab %d, want %d", m.tab, want)
		}
	}
	if m = press(m, "left"); m.tab != tabFirewall {
		t.Fatal("the left arrow does not wrap to the last tab")
	}

	m = press(m, "right", "right", "down", "down")
	want, _ := m.selectedClient()
	v := testView()
	delete(v.State.Clients, "100.96.0.5")
	m = send(press(m, "right"), viewMsg{v: v})
	if got, _ := press(m, "left").selectedClient(); got.IP != want.IP {
		t.Fatalf("the cursor jumped from %s to %s", want.IP, got.IP)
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
		t.Fatalf("letters did not reach the fields: %+v", m.form.fields)
	}
	m = press(m, "tab", "right", "tab", "right")
	r, err := m.form.client()
	if err != nil || r.Action != "add" || r.Name != "qnhk" || r.User != "tx" || !r.External || r.Keepalive != mesh.PhoneKeepalive {
		t.Fatal(r, err)
	}
	bad := press(m, "up", "up", "É", "enter")
	if bad.busy || bad.form.err == "" || bad.form.at != clientUser {
		t.Fatal("accepted an invalid user name")
	}
	m = press(m, "enter")
	if !m.busy || press(m, "esc").mode != "client" {
		t.Fatal("the form should wait for the agent")
	}
	m = send(m, doneMsg{err: errors.New("client already exists")})
	if m.busy || m.mode != "client" || m.form.err != "client already exists" {
		t.Fatal("an agent error should stay in the form")
	}
	if m = press(m, "esc"); m.mode != "" || m.form.fields != nil {
		t.Fatal("esc did not close the form")
	}
}

func TestTUITwoPorts(t *testing.T) {
	m := press(testModel(80, 24), "left", "down", "a")
	m.form.fields[ruleCIDR].text = "203.0.113.7"
	for ports, want := range map[string]string{"80 81": "", " 8000 - 8100 ": "8000-8100"} {
		m.form.fields[rulePort].text = ports
		if r, err := m.form.rule(m.hosts); (err == nil) != (want != "") || err == nil && r.Ports != want {
			t.Errorf("%q opens the port %s; %v", ports, r.Ports, err)
		}
	}
}

func TestTUIRuleForm(t *testing.T) {
	m := press(testModel(80, 24), "left", "down", "a", "0443", "tab", "tab", "tab", "203.0.113.7", "up")
	r, err := m.form.rule(m.hosts)
	if err != nil || r.Host != 2 || r.Ports != "443" || r.Proto != "tcp" || r.From != "203.0.113.7/32" {
		t.Fatal(r, err)
	}
	if strings.Contains(m.View(), "will be public") || !strings.Contains(press(m, "right").View(), "will be public") {
		t.Fatal("the public port warning does not depend on the source")
	}
	open := press(m, "right")
	if pub, err := open.form.rule(open.hosts); err != nil || pub.From != "internet" {
		t.Fatal(pub, err)
	}
	m.form.fields[ruleCIDR].text = "internet"
	if bad := press(m, "enter"); bad.busy || bad.form.err == "" {
		t.Fatal("the word internet passed as an own network")
	}
	m.form.fields[ruleCIDR].text = "203.0.113.7/24"
	if r, err = m.form.rule(m.hosts); err != nil || r.From != "203.0.113.0/24" {
		t.Fatal(r, err)
	}
	m.form.fields[ruleCIDR].text = "100.112.0.0/12"
	if bad := press(m, "enter"); bad.busy || bad.form.err == "" {
		t.Fatal("the firewall rule accepted client addresses")
	}
	m.form.fields[ruleCIDR].text = "203.0.113.0/24"
	if !press(m, "enter").busy {
		t.Fatal("a valid rule was not sent")
	}
	m.form.fields[rulePort].text = "7946"
	if m = press(m, "enter"); m.busy || m.form.err == "" {
		t.Fatal("accepted a reserved port")
	}
}

func TestTUIFirewall(t *testing.T) {
	m := testModel(80, 24)
	for id, st := range m.v.Status {
		st.Policy = 1
		m.v.Status[id] = st
	}
	m = press(m, "left")
	if a := press(m, "b"); a.mode != "ask" || a.ask.yes != "y turn off" {
		t.Fatal("it should be possible to turn off an active firewall")
	}
	m = press(m, "down")
	if !strings.Contains(m.View(), "ports still open to the internet") {
		t.Fatal("no warning about a firewall that is off")
	}
	a := press(m, "b")
	if a.mode != "ask" || a.ask.yes != "y turn on" || a.busy || !press(a, "y").busy {
		t.Fatal("turning on the firewall requires confirmation")
	}
	if a := press(m, "down", "b"); a.mode != "" || !a.noteBad {
		t.Fatal("the firewall of an unreachable host cannot be checked")
	}
	if a := press(m, "down", "down", "x"); a.mode != "ask" || a.ask.yes != "y close" {
		t.Fatal("closing a port requires confirmation")
	}
	if press(press(m, "tab"), "b").mode != "" {
		t.Fatal("firewall keys work outside their tab")
	}
}

func TestTUIAccess(t *testing.T) {
	m := press(testModel(80, 24), "right", "right")
	if out := m.View(); !strings.Contains(out, "no access") || !strings.Contains(out, "service") || !strings.Contains(out, "built in") {
		t.Fatal("users or groups missing:\n" + out)
	}
	g := press(m, "g")
	if g.mode != "groups" || g.user != "jan" || !slices.Equal(g.marked, []string{"service"}) {
		t.Fatal(g.mode, g.user, g.marked)
	}
	if on := press(g, " "); !slices.Equal(on.marked, []string{"service", mesh.AdminGroup}) || !slices.Equal(press(on, " ").marked, g.marked) || !press(on, "enter").busy {
		t.Fatal("space does not toggle a group", on.marked)
	}

	admin := press(m, "down", "down")
	for _, k := range []string{"e", "x", "g"} {
		if a := press(admin, k); a.mode != "" || !a.noteBad {
			t.Fatalf("key %s works on the built-in group", k)
		}
	}
	used := press(admin, "down")
	if a := press(used, "x"); a.mode != "" || !strings.Contains(a.note, "jan") {
		t.Fatal("removed a group in use")
	}
	if a := press(used, "down", "x"); a.mode != "ask" || !press(a, "y").busy {
		t.Fatal("removing an unused group requires confirmation")
	}
	e := press(used, "e", "tab", ", clients")
	if q, err := e.form.group(e.v.Policy()); err != nil || q.Name != "service" || !slices.Equal(q.List, []string{"100.80.0.5:443/tcp", "clients", "hosts:22/tcp"}) {
		t.Fatal(q, err)
	}
}

func TestTUIGroupForm(t *testing.T) {
	m := press(testModel(80, 24), "right", "right", "a")
	for _, c := range []struct {
		name, places string
		at           int
	}{
		{"Café", "hosts", groupName}, {"service", "hosts", groupName}, {"admin", "hosts", groupName},
		{"new", "", groupPlaces}, {"new", "8.8.8.8", groupPlaces}, {"new", "hosts:0", groupPlaces},
	} {
		if bad := press(m, c.name, "tab", c.places, "enter"); bad.busy || bad.form.err == "" || bad.form.at != c.at {
			t.Errorf("accepted group %q with targets %q", c.name, c.places)
		}
	}
	ok := press(m, "new", "tab", "hosts:22, 100.80.0.5:443")
	if q, err := ok.form.group(ok.v.Policy()); err != nil || !slices.Equal(q.List, []string{"100.80.0.5:443/tcp", "hosts:22/tcp"}) || !press(ok, "enter").busy {
		t.Fatal(q, err)
	}
}

// A target cut in the middle may still be valid: "100.80.0.146:443/tcp" became "100.80.0.1", another address and every port.
func TestTUILongGroup(t *testing.T) {
	var places []string
	for i := range 60 {
		places = append(places, fmt.Sprintf("100.80.0.%d:443/tcp", i+101))
	}
	v := testView()
	v.State.Access.Cur.Groups["service"] = places
	edit := press(send(testModel(80, 24), viewMsg{v: v}), "right", "right", "down", "down", "down", "e", ", hosts:22/tcp")
	created := press(testModel(80, 24), "right", "right", "a", "new", "tab", strings.Join(places, ", ")+", hosts:22/tcp")
	for name, m := range map[string]model{"edited": edit, "pasted": created} {
		q, err := m.form.group(m.v.Policy())
		if err != nil || len(q.List) != 61 {
			t.Errorf("%s: %d targets instead of 61, the last one %v, %v", name, len(q.List), q.List[max(0, len(q.List)-1):], err)
		}
	}
}

// Names may have 32 characters. When they are cut, two groups can look the same.
func TestTUISimilarGroups(t *testing.T) {
	v := testView()
	v.State.Access.Cur.Groups["team-frontend-application-01"] = []string{"hosts"}
	v.State.Access.Cur.Groups["team-frontend-application-02"] = []string{"net0"}
	for _, w := range []int{60, 80, 200} {
		m := press(send(testModel(w, 40), viewMsg{v: v}), "right", "right", "g")
		if m.mode != "groups" {
			t.Fatal(m.mode, m.note)
		}
		for _, l := range strings.Split(m.View(), "\n") {
			if lipgloss.Width(l) > w {
				t.Errorf("%d: the line is too wide: %s", w, l)
			}
		}
		for _, g := range []string{"team-frontend-application-01", "team-frontend-application-02"} {
			if !strings.Contains(m.View(), "[ ] "+g) {
				t.Errorf("%d: %s is cut:\n%s", w, g, m.View())
			}
		}
	}
}

func TestTUITrial(t *testing.T) {
	plain := testModel(80, 24)
	if a := press(plain, "p"); a.busy || !a.noteBad {
		t.Fatal("confirmed a trial that does not exist")
	}
	m := send(plain, viewMsg{v: onTrial(time.Minute)})
	for range tabCount {
		m = press(m, "tab")
		if !strings.Contains(m.View(), "will be reverted in") || !press(m, "p").busy {
			t.Fatalf("tab %d does not allow confirming the trial", m.tab)
		}
		if a := press(m, "z"); a.mode != "ask" || a.busy || !press(a, "y").busy {
			t.Fatal("reverting requires confirmation")
		}
	}

	trial := onTrial(time.Minute).State.Access
	for name, c := range map[string]struct {
		access  mesh.Access
		note    string
		expired bool
	}{
		"deadline passed":        {mesh.Access{Cur: *trial.Prev, Updated: 101}, "was not confirmed", true},
		"agent still waiting":    {mesh.Access{Cur: trial.Cur, Prev: trial.Prev, Until: 1, Updated: 100}, "was not confirmed", true},
		"confirmed":              {mesh.Access{Cur: trial.Cur, Updated: 200}, "was confirmed", false},
		"reverted by hand":       {mesh.Access{Cur: *trial.Prev, Updated: 200}, "was reverted", false},
		"another change running": {mesh.Access{Cur: trial.Cur, Prev: trial.Prev, Until: trial.Until, Updated: 200}, "", false},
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
		if (r[3].text == "no access") != strings.HasPrefix(r[0].text, "ola/") {
			t.Fatal(r[0].text, r[3].text)
		}
	}
}

func TestTUIProfile(t *testing.T) {
	t.Chdir(t.TempDir())
	m := press(testProfile(testModel(120, 45)), "esc", "q", "ctrl+c", "right")
	if m.mode != "profile" || m.profile.pick != 1 || !strings.Contains(m.View(), "▀") {
		t.Fatal("the profile screen closed or shows no QR code")
	}
	if !strings.Contains(testProfile(testModel(80, 24)).View(), "too small for the QR code") {
		t.Fatal("no message about the window being too small")
	}
	if press(m, "enter").mode != "profile" || press(m, "enter", "enter").profile.key != "" {
		t.Fatal("closing without saving requires a second enter and clears the key")
	}
	second := profile.Path(m.profile.client, m.profile.hosts[1])
	if err := os.MkdirAll(filepath.Dir(second), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if m = press(m, "s"); len(m.profile.files) != 1 || m.profile.err == "" {
		t.Fatal("overwrote an existing file", m.profile.files)
	}
	_ = os.Remove(second)
	if m = press(m, "s"); len(m.profile.files) != 2 || m.profile.err != "" {
		t.Fatal(m.profile.files, m.profile.err)
	}
	if m = press(m, "enter"); m.mode != "" || m.profile.key != "" {
		t.Fatal("the key stayed in the model")
	}
}

// longView has the longest allowed names and enough items to make every list scroll.
func longView() mesh.View {
	v := onTrial(2 * time.Minute)
	acc := &v.State.Access
	for i := range 30 {
		h := mesh.Host{ID: i + 1, Name: fmt.Sprintf("h%02d-%s", i, strings.Repeat("w", 36)), PubKey: strings.Repeat("A", 43) + "=", Endpoint: "203.0.113.9:51820"}
		v.State.Hosts[h.ID] = h
		st := v.Status[h.ID]
		st.Errors = []string{strings.Repeat("error ", 30)}
		st.Instances = []mesh.Instance{{Name: strings.Repeat("i", 63), Project: strings.Repeat("p", 63), Status: "Running"}}
		v.Status[h.ID] = st
		name := fmt.Sprintf("n%02d-%s", i, strings.Repeat("m", 28))
		ip := fmt.Sprintf("100.96.2.%d", i+1)
		v.State.Clients[ip] = mesh.Client{IP: ip, Name: name, User: name}
		f := fmt.Sprintf("%064d", i)
		v.State.Certs[f] = mesh.Cert{Fingerprint: f, Name: name}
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
	views := map[string]mesh.View{"empty": empty, "normal": testView(), "long": calm, "long with trial": longView()}
	for _, size := range [][2]int{{80, 24}, {120, 45}} {
		w, h := size[0], size[1]
		for data, v := range views {
			base := send(testModel(w, h), viewMsg{v: v})
			noisy := base
			noisy.warn("Error: " + strings.Repeat("café ", 40))
			screens := map[string]model{
				"move": press(base, "m", "down", "down"), "key": press(base, "tab", "r"), "client removal": press(base, "tab", "x"),
				"new client": press(base, "tab", "a", "enter"), "revert": press(base, "z"),
				"cert":  send(base, doneMsg{cert: cert.File{Cert: mesh.Cert{Name: strings.Repeat("c", 32)}, Path: strings.Repeat("p", 150), Password: strings.Repeat("P", 26)}}),
				"token": send(base, doneMsg{token: strings.Repeat("x", 350)}), "waiting": press(base, "t"),
			}
			for tab := range tabCount {
				noisy.tab, base.tab = tab, tab
				last := press(noisy, strings.Split(strings.Repeat("down ", 80), " ")[:80]...)
				screens[fmt.Sprint("tab ", tab)], screens[fmt.Sprint("tab with error ", tab)] = base, noisy
				screens[fmt.Sprint("end of tab ", tab)] = last
				for _, k := range []string{"a", "b", "e", "g", "x"} {
					screens[fmt.Sprint("dialog ", k, tab)], screens[fmt.Sprint("dialog from end ", k, tab)] = press(base, k), press(last, k)
				}
			}
			base.tab = tabFirewall
			screens["rule"] = press(base, "a", "tab", "tab", "tab", strings.Repeat("9", 43), "tab", strings.Repeat("w", 60), "enter")
			base.tab = tabAccess
			screens["new group"] = press(base, "a", strings.Repeat("g", 32), "tab", strings.Repeat("hosts:22, ", 30)+"bad", "enter")
			screens["group error"] = press(base, "a", "new", "tab", strings.Repeat("z", 1000), "enter")
			if len(v.State.PublicHosts()) > 0 && len(v.State.ClientList()) > 0 {
				screens["profile"] = press(testProfile(base), "enter")
			}
			for name, s := range screens {
				raw := s.screen()
				if lipgloss.Width(raw) > w || lipgloss.Height(raw) > h {
					t.Errorf("%s, data %s: %dx%d does not fit in %dx%d", name, data, lipgloss.Width(raw), lipgloss.Height(raw), w, h)
				}
				keys, lists := i18n.T("q quit"), len(s.ids(s.tab)) > 0
				switch {
				case s.mode == "profile":
					keys, lists = i18n.T("enter close"), false
				case s.mode == "token", s.mode == "cert":
					keys, lists = i18n.T("enter close"), false
				case s.mode != "":
					keys, lists = i18n.T("esc cancel"), s.mode != "ask"
				case s.busy:
					keys = i18n.T("Waiting for the agent…")
				}
				if out := s.View(); !strings.Contains(out, keys) || lists && !strings.Contains(out, "› ") {
					t.Errorf("%s, data %s, %dx%d: key hints or selection missing:\n%s", name, data, w, h, out)
				}
			}
		}
	}
}

// The footer has little room. What does not fit must not vanish without a word.
func TestTUIManyErrors(t *testing.T) {
	v := testView()
	st := v.Status[1]
	st.Jobs = nil
	for i := range 9 {
		st.Errors = append(st.Errors, fmt.Sprintf("problem-%d", i))
	}
	v.Status[1] = st
	m := send(testModel(100, 40), viewMsg{v: v})
	foot := m.footer()
	if len(foot) != 6 {
		t.Fatalf("%d lines", len(foot))
	}
	shown := 0
	for _, l := range foot {
		if strings.Contains(l, "problem-") {
			shown++
		}
	}
	if text := strings.Join(foot, "\n"); !strings.Contains(text, fmt.Sprint(9-shown)+" more") {
		t.Fatalf("%d errors shown, and nothing about the others:\n%s", shown, text)
	}
}

// The last report of a host that went away in the middle of a move says that the move goes on.
func TestTUIMoveOnSilentHost(t *testing.T) {
	v := testView()
	for id, text := range map[int]string{2: "copying web", 3: "copying db"} { // host 3 is silent
		st := v.Status[id]
		st.Jobs = []mesh.Job{{ID: text, Text: text, Started: time.Now().Unix()}}
		v.Status[id] = st
	}
	foot := strings.Join(send(testModel(100, 40), viewMsg{v: v}).footer(), "\n")
	if !strings.Contains(foot, "… copying web") || strings.Contains(foot, "… copying db") || !strings.Contains(foot, "? home: host not responding: copying db") {
		t.Fatal("\n" + foot)
	}
}

func TestTUIProfileWithoutPublicHosts(t *testing.T) {
	m := press(testModel(80, 24), "tab", "a", "laptop", "tab", "jan")
	v := testView()
	for id, h := range v.State.Hosts {
		h.Endpoint = ""
		v.State.Hosts[id] = h
	}
	if m = press(send(m, viewMsg{v: v}), "enter"); m.busy || !strings.Contains(m.form.err, "public host") {
		t.Fatal("issued a profile without a public host", m.form.err)
	}
}

func TestTUICerts(t *testing.T) {
	m := press(testModel(120, 30), "right", "right", "right")
	for _, want := range []string{"jan-laptop", "active", "being added", "waw1, home", "being removed"} {
		if !strings.Contains(m.View(), want) {
			t.Fatalf("missing %q:\n%s", want, m.View())
		}
	}
	if a := press(m, "x"); a.mode != "ask" || a.busy || !press(a, "y").busy {
		t.Fatal("removing a certificate requires confirmation")
	}
	if a := press(m, "down", "down", "x"); a.mode != "" || !strings.Contains(a.note, "fra1") {
		t.Fatal("a certificate that is being removed can be removed again", a.note)
	}
	if bad := press(m, "a", "Bad name", "enter"); bad.busy || bad.form.err == "" {
		t.Fatal("accepted an invalid name")
	}
	m = press(m, "a", "new", "enter")
	if !m.busy {
		t.Fatal("the certificate was not created")
	}
	m = send(m, doneMsg{cert: cert.File{Cert: mesh.Cert{Name: "new"}, Path: "new.p12", Password: "SECRET"}})
	if m = press(m, "esc", "q", "n"); !strings.Contains(m.View(), "SECRET") {
		t.Fatal("the password disappeared before it was read")
	}
	if m = press(m, "enter"); m.mode != "" || m.cert.Password != "" {
		t.Fatal("the password stayed in the model")
	}
}

// The cause is at the end of a message, and there is no other place to read it.
func TestTUILongError(t *testing.T) {
	m := testModel(60, 40)
	m.warn(strings.Repeat("the change was refused by one of the hosts ", 4) + "because the disk is full")
	if foot := strings.Join(m.footer(), "\n"); !strings.Contains(foot, "disk is full") {
		t.Fatal("\n" + foot)
	}
	m.warn(strings.Repeat("very long ", 500))
	if view := m.View(); lipgloss.Height(view) > 40 {
		t.Fatal("does not fit:", lipgloss.Height(view))
	}
}
