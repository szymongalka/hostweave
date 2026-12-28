// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"hostweave/internal/api"
	"hostweave/internal/cert"
	"hostweave/internal/i18n"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/panel"
	"hostweave/internal/profile"
	"hostweave/internal/setup"
	"hostweave/internal/system"
)

const setupDir = "hostweave-files" // for the user's device; not "hostweave", which may be the program itself

const (
	stepHost = iota
	stepAccess
	stepSummary
	stepRun
)

const (
	hostName = iota
	hostIP
)

const (
	accessUser = iota
	accessDevice
	accessVPN
	accessCert
	accessPanel
	accessPool
)

const (
	yes = iota
	no
)

type (
	checkedMsg struct {
		err     error
		hasPool bool
	}
	taskMsg struct{ err error }
)

type task struct {
	name string
	run  func(*plan) error
	hand string // how to do it later
	err  error
}

// handErr is an error of a step that got far enough to need another command than usual to finish it.
type handErr struct {
	error
	hand string
}

// plan is what the user chose and what came out of it.
type plan struct {
	name, ip, user, device string
	profiles               []string
	cert                   cert.File
	panel, vpn             bool
}

func (p plan) certName() string {
	if n := p.user + "-" + p.device; mesh.LabelRE.MatchString(n) {
		return n
	}
	return p.user
}

// wizard sets up the first host. Nothing changes until the summary is accepted.
type wizard struct {
	w, h  int
	step  int
	busy  bool
	forms [stepSummary]form
	plan  *plan
	tasks []task
	at    int
	quit  bool
}

func newWizard(name, ip, user string) wizard {
	yesNo := []string{i18n.T("yes"), i18n.T("no")}
	if !mesh.LabelRE.MatchString(user) || user == "root" {
		user = ""
	}
	return wizard{plan: &plan{}, forms: [stepSummary]form{
		{title: i18n.T("1/3  This host"), fields: []field{
			{label: i18n.T("Name"), hint: i18n.T("e.g. waw"), limit: 40, text: name},
			{label: i18n.T("Public address"), hint: i18n.T("e.g. 203.0.113.5 or host.example.com"), limit: 253, text: ip},
		}},
		{title: i18n.T("2/3  Your access"), fields: []field{
			{label: i18n.T("User"), hint: i18n.T("e.g. jan"), limit: 32, text: user},
			{label: i18n.T("Device"), hint: i18n.T("e.g. laptop"), limit: 32, text: "laptop"},
			{label: "VPN", opts: yesNo},
			{label: i18n.T("Certificate"), opts: yesNo},
			{label: i18n.T("Web panel"), opts: yesNo, pick: no},
			{label: i18n.T("Storage"), opts: []string{i18n.T("plain directory"), i18n.T("I will add it myself")}},
		}},
	}}
}

// publicIP returns the first public IPv4 address of this host, or nothing behind NAT.
func publicIP() string {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && mesh.IsPublic(p.Addr()) {
			return p.Addr().String()
		}
	}
	return ""
}

func (m wizard) Init() tea.Cmd { return nil }

func (m wizard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case checkedMsg:
		m.busy = false
		if msg.err != nil {
			m.forms[stepHost].err = i18n.Text(msg.err.Error())
			return m, nil
		}
		f := &m.forms[stepAccess]
		f.fields, f.err = slices.Clone(f.fields), "" // the error may be about the previous name of the host
		pool := &f.fields[accessPool]
		if pool.hidden = msg.hasPool; msg.hasPool {
			pool.pick = no
		}
		m.step = stepAccess
	case taskMsg:
		m.tasks = slices.Clone(m.tasks)
		m.tasks[m.at].err = msg.err
		m.at++
		if m.at == len(m.tasks) || (m.at == 1 && msg.err != nil) { // nothing else works without the network
			return m, tea.Quit
		}
		return m, m.runTask()
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m wizard) runTask() tea.Cmd {
	t, p := m.tasks[m.at], m.plan
	return func() tea.Msg { return taskMsg{t.run(p)} }
}

func (m wizard) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case m.step == stepRun: // stopping halfway would leave a broken installation
		return m, nil
	case msg.Type == tea.KeyCtrlC:
		m.quit = true
		return m, tea.Quit
	case m.busy:
		return m, nil
	case msg.Type == tea.KeyEsc:
		if m.step == stepHost {
			m.quit = true
			return m, tea.Quit
		}
		m.step--
		return m, nil
	case m.step == stepSummary:
		if msg.Type == tea.KeyEnter {
			m.step, m.tasks = stepRun, m.choose()
			return m, m.runTask()
		}
		return m, nil
	}
	f := &m.forms[m.step]
	f.fields, f.err = slices.Clone(f.fields), ""
	if msg.Type != tea.KeyEnter {
		f.press(msg)
		return m, nil
	}
	if m.step == stepHost {
		name, ip := strings.TrimSpace(f.fields[hostName].text), strings.TrimSpace(f.fields[hostIP].text)
		if ip == "" {
			f.at, f.err = hostIP, i18n.T("Enter the public address of this host.")
			return m, nil
		}
		m.plan.name, m.plan.ip, m.busy = name, ip, true
		return m, func() tea.Msg {
			if err := setup.Check(name, ip); err != nil {
				return checkedMsg{err: err}
			}
			has, err := incus.HasPool()
			return checkedMsg{err, has}
		}
	}
	if err := m.readAccess(f); err != nil {
		f.err = i18n.Text(err.Error())
		return m, nil
	}
	m.step = stepSummary
	return m, nil
}

func (m wizard) readAccess(f *form) error {
	p := m.plan
	p.user, p.device = strings.TrimSpace(f.fields[accessUser].text), strings.TrimSpace(f.fields[accessDevice].text)
	p.panel = f.fields[accessPanel].pick == yes
	vpn, crt := f.fields[accessVPN].pick == yes, f.fields[accessCert].pick == yes
	if p.panel && !crt {
		f.at = accessCert
		return errors.New("logging in to the panel needs a certificate")
	}
	p.vpn = vpn
	if !vpn && !crt {
		return nil
	}
	for _, i := range []int{accessUser, accessDevice} {
		if err := f.checkLabel(i); err != nil {
			return err
		}
	}
	// Checked now, because a key that cannot be saved is lost.
	if st, err := os.Stat(setupDir); err == nil && !st.IsDir() {
		return fmt.Errorf("%s is not a directory; move it or run the setup elsewhere", setupDir)
	}
	var files []string
	if vpn {
		files = append(files, profile.Path(mesh.Client{User: p.user, Name: p.device}, mesh.Host{ID: 1, Name: p.name}))
	}
	if crt {
		files = append(files, p.certName()+".p12")
	}
	for _, n := range files {
		if path := filepath.Join(setupDir, n); system.Exists(path) {
			return fmt.Errorf("file %s already exists; move it or choose another name", path)
		}
	}
	return nil
}

// choose lists the steps for the options selected in the form.
func (m wizard) choose() []task {
	f, p := m.forms[stepAccess].fields, m.plan
	out := []task{{name: i18n.T("Create the network, host %s with address %s", p.name, p.ip), run: func(p *plan) error { return setup.Create(p.name, p.ip) }}}
	if f[accessPool].pick == yes {
		out = append(out, task{name: i18n.T("Create a storage pool for instances"), run: func(*plan) error { return incus.CreatePool() }, hand: "sudo incus storage create default dir"},
			task{name: i18n.T("Use this pool for new instances"), run: func(*plan) error { return incus.UsePool() }, hand: "sudo incus profile device add default root disk path=/ pool=default"})
	}
	if f[accessVPN].pick == yes {
		out = append(out, task{name: i18n.T("Create the VPN profile %s/%s", p.user, p.device), run: addVPN, hand: "sudo hostweave client add " + p.device + " --user " + p.user},
			task{name: i18n.T("Give user %s access to the whole network", p.user), run: grantAll, hand: "sudo hostweave user set " + p.user + " " + mesh.AdminGroup + " && sleep 10 && sudo hostweave confirm"})
	}
	if f[accessCert].pick == yes {
		out = append(out, task{name: i18n.T("Create certificate %s for the Incus web UI", p.certName()), run: addCert, hand: "sudo hostweave cert add " + p.certName()})
	}
	if p.panel {
		out = append(out, task{name: i18n.T("Turn on the web panel"), run: turnOnPanel, hand: "sudo hostweave web on"})
	}
	return out
}

func addVPN(p *plan) error {
	c, key, err := api.IssueClient(api.ClientReq{Action: "add", Name: p.device, User: p.user, Keepalive: mesh.Keepalive})
	if err != nil {
		return err
	}
	v, err := api.View()
	if err == nil {
		p.profiles, err = profile.Write(setupDir, c, v.State.PublicHosts(), v.State.Settings, key)
	}
	if err != nil { // the client exists, but its key is lost
		p.profiles = nil
		return handErr{err, "sudo hostweave client rekey " + c.Label()}
	}
	return nil
}

func grantAll(p *plan) error {
	var r mesh.ChangeResult
	if err := api.Local("POST", "/policy", mesh.Change{Action: "user", Name: p.user, List: []string{mesh.AdminGroup}}, &r); err != nil {
		return err
	}
	// Confirmed at once: in a new network this change cannot cut anybody off.
	var err error
	for range 15 {
		if err = api.Local("POST", "/policy", mesh.Change{Action: "confirm"}, &r); err == nil {
			return nil
		}
		time.Sleep(2 * time.Second) // the agent has not applied it yet
	}
	return err
}

func addCert(p *plan) (err error) {
	p.cert, err = cert.Issue(p.certName(), setupDir)
	return err
}

func turnOnPanel(*plan) error {
	if _, err := panel.ServerCert(mesh.HostIP(1)); err != nil {
		return err
	}
	return system.WriteJSON("web.json", panel.Config{On: true})
}

func (m wizard) View() string {
	if m.w == 0 {
		return ""
	}
	return lipgloss.NewStyle().MaxWidth(m.w).MaxHeight(m.h).Render(m.screen())
}

func (m wizard) screen() string {
	w := max(20, min(m.w-4, 90))
	text := lipgloss.NewStyle().Width(w - 2)
	help := func(s string) string { return sMuted.Render(text.Render(s)) }
	body, keys := "", ""
	switch m.step {
	case stepHost, stepAccess:
		f := m.forms[m.step]
		body = f.view(w-2) + "\n"
		if m.step == stepHost {
			body += help(i18n.T("Hosts and clients connect to this address. UDP ports 51820 and 51821 must be open to the internet."))
			if a, err := netip.ParseAddr(strings.TrimSpace(f.fields[hostIP].text)); err == nil && !mesh.IsPublic(a) {
				body += "\n" + sWarn.Render(text.Render(i18n.T("This address is not public, so it will work only within the local network.")))
			}
			body += "\n" + help(i18n.T("To join an existing network instead, run there: hostweave invite"))
			keys = i18n.T("↑↓ field  enter next  esc quit")
		} else {
			switch f.at {
			case accessUser, accessDevice:
				body += help(i18n.T("Names for your profile and certificate."))
			case accessVPN:
				body += help(i18n.T("A WireGuard profile for this device, with access to the whole network. The Incus web UI is reachable only over the VPN."))
			case accessCert:
				body += help(i18n.T("Lets the browser into the Incus web UI on every host. It gives full control over the hosts."))
			case accessPanel:
				body += help(i18n.T("Hostweave in the browser. You log in with the same certificate."))
			case accessPool:
				body += help(i18n.T("Works on every disk. ZFS or Btrfs is faster, but you have to prepare it yourself."))
			}
			keys = i18n.T("↑↓ field  ←→ choice  enter next  esc back")
		}
		if m.busy {
			keys = i18n.T("Checking this host…")
		}
		if f.err != "" {
			body += "\n" + sBad.Render(text.MaxHeight(max(3, m.h-16)).Render(f.err))
		}
	default:
		title := i18n.T("3/3  This will be done")
		keys = i18n.T("enter start  esc back")
		tasks := m.tasks
		if m.step == stepSummary {
			tasks = m.choose()
		} else {
			title, keys = i18n.T("Setting up…"), i18n.T("This takes up to a minute. Do not turn off the host.")
		}
		body = sTitle.Render(title) + "\n"
		for i, t := range tasks {
			mark := "• "
			if m.step == stepRun {
				switch {
				case i > m.at:
					mark = "  "
				case i == m.at:
					mark = sWarn.Render("… ")
				case t.err != nil:
					mark = sBad.Render("✗ ")
				default:
					mark = sGood.Render("✓ ")
				}
			}
			body += mark + cell(t.name, w-4) + "\n"
		}
		if f := m.forms[stepAccess].fields; m.step == stepSummary && (f[accessVPN].pick == yes || f[accessCert].pick == yes) {
			dir, _ := os.Getwd()
			body += "\n" + help(i18n.T("Files for your device will be saved in %s.", filepath.Join(dir, setupDir)))
		}
	}
	return "\n " + sTitle.Render("Hostweave") + "  " + i18n.T("First host of a new network") + "\n\n" + sBox.Width(w).Render(strings.TrimRight(body, "\n")) + "\n\n " + sMuted.Render(keys)
}

// report says in the terminal what was done and what to do next, so that it can be copied.
func (m wizard) report(dir, sudoUser string) string {
	var b strings.Builder
	say := func(s string) { b.WriteString(s + "\n") }
	for i, t := range m.tasks {
		switch {
		case i >= m.at:
			say("- " + t.name)
		case t.err != nil:
			say("✗ " + t.name + "\n  " + i18n.Text(t.err.Error()))
			hand := t.hand
			if e, ok := errors.AsType[handErr](t.err); ok {
				hand = e.hand
			}
			if hand != "" {
				say("  " + i18n.T("Fix the cause and run: %s", hand))
			}
		default:
			say("✓ " + t.name)
		}
	}
	if m.at == 0 || m.tasks[0].err != nil {
		return b.String()
	}
	p, n := m.plan, 0
	step := func(s string) { n++; say(fmt.Sprintf("%d. %s", n, s)) }
	say("")
	if len(p.profiles) > 0 || p.cert.Path != "" {
		user := sudoUser
		if user == "" {
			user = "root"
		}
		step(i18n.T("On your device, copy the files:") + "\n   scp -r " + quote(user+"@"+scpHost(p.ip)+":"+filepath.Join(dir, setupDir)) + " .")
	}
	if len(p.profiles) > 0 {
		step(i18n.T("Import %s into the WireGuard app and turn it on.", strings.Join(p.profiles, ", ")))
	}
	if p.cert.Path != "" {
		step(i18n.T("Import %s into the browser. Password (shown only now): %s", p.cert.Path, p.cert.Password))
	}
	if p.vpn && m.forms[stepAccess].fields[accessCert].pick == yes { // without them the web UI cannot be reached or does not let anybody in
		step(i18n.T("Open the Incus web UI: https://%s:8443 (the browser will warn about a self-signed certificate).", mesh.HostIP(1)))
	}
	if p.vpn && p.panel && !slices.ContainsFunc(m.tasks, func(t task) bool { return t.hand == "sudo hostweave web on" && t.err != nil }) {
		step(i18n.T("Open the panel: https://%s:%d", mesh.HostIP(1), panel.WebPort))
	}
	if len(p.profiles) > 0 || p.cert.Path != "" {
		step(i18n.T("Delete the directory %s from this host.", filepath.Join(dir, setupDir)))
	}
	say("")
	say(i18n.T("Add the next host: sudo hostweave invite"))
	return b.String()
}

// quote keeps spaces in a path and the brackets of an IPv6 address, which are a pattern in zsh, away from the shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// scpHost leaves out the port, which is the one of WireGuard.
func scpHost(endpoint string) string {
	ep, _ := mesh.NormEndpoint(endpoint)
	host, _, _ := net.SplitHostPort(ep)
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// filesDir avoids the home directory of root, as after sudo -i: the user could not copy the files from there.
func filesDir(cwd, home string) string {
	if cwd == "/root" || strings.HasPrefix(cwd, "/root/") {
		return home
	}
	return cwd
}

// Setup runs the wizard for the first host.
func Setup() error {
	if setup.InNetwork() {
		return errors.New("this host is already in a network; run hostweave to manage it, or ./hostweave upgrade to finish an interrupted installation")
	}
	if os.Geteuid() != 0 {
		return errors.New("run as root")
	}
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	sudoUser := os.Getenv("SUDO_USER")
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if u, err := user.Lookup(sudoUser); err == nil {
		if dir = filesDir(dir, u.HomeDir); os.Chdir(dir) != nil {
			return fmt.Errorf("cannot enter %s", dir)
		}
	}
	last, err := tea.NewProgram(newWizard(name, publicIP(), sudoUser), tea.WithAltScreen()).Run()
	m, _ := last.(wizard)
	if len(m.tasks) > 0 { // also after an error: the password is nowhere else
		fmt.Print(m.report(dir, sudoUser))
	}
	if err != nil || m.quit || len(m.tasks) == 0 {
		return err
	}
	if slices.ContainsFunc(m.tasks, func(t task) bool { return t.err != nil }) {
		return errors.New("not everything succeeded")
	}
	return nil
}
