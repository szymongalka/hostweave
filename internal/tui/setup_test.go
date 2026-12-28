// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"hostweave/internal/cert"
	"hostweave/internal/system"
)

func wizardSend(m wizard, msgs ...tea.Msg) wizard {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(wizard)
	}
	return m
}

func wizardPress(m wizard, keys ...tea.KeyType) wizard {
	for _, k := range keys {
		m = wizardSend(m, tea.KeyMsg{Type: k})
	}
	return m
}

func testWizard(w, h int) wizard {
	return wizardSend(newWizard("waw", "203.0.113.5", "jan"), tea.WindowSizeMsg{Width: w, Height: h})
}

func TestSetupWizard(t *testing.T) {
	t.Chdir(t.TempDir())
	if m := wizardPress(wizardSend(newWizard("waw", "", "jan"), tea.WindowSizeMsg{Width: 80, Height: 24}), tea.KeyEnter); m.busy || m.forms[stepHost].at != hostIP || strings.Contains(m.View(), "--endpoint") {
		t.Fatal("a missing address must be asked for in words of the wizard")
	}
	m := wizardPress(testWizard(80, 24), tea.KeyEnter)
	if !m.busy || m.step != stepHost {
		t.Fatal("the host was not checked")
	}
	if bad := wizardSend(m, checkedMsg{err: errors.New("cannot install")}); bad.step != stepHost || bad.busy || !strings.Contains(bad.View(), "cannot install") {
		t.Fatal("a failed check must keep the user on the first screen")
	}
	if n := len(wizardSend(m, checkedMsg{hasPool: true}).choose()); n != 4 {
		t.Fatal("an existing storage pool must stay alone", n)
	}
	m = wizardSend(m, checkedMsg{})
	if m = wizardPress(m, tea.KeyEnter); m.step != stepSummary || len(m.tasks) != 0 {
		t.Fatal("something started before the summary was accepted")
	}
	for _, s := range m.choose() {
		if s.hand != "" && !strings.HasPrefix(s.hand, "sudo ") {
			t.Fatal("the user is not root after the setup", s.hand)
		}
		if strings.Contains(s.hand, "confirm") && !strings.Contains(s.hand, "sleep 10 && sudo hostweave confirm") {
			t.Fatal("confirm is refused until the agent has applied the change", s.hand)
		}
	}
	if n := len(m.choose()); n != 6 {
		t.Fatal(n)
	}

	back := wizardPress(m, tea.KeyEsc, tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyRight, tea.KeyDown, tea.KeyRight, tea.KeyEnter)
	if back.step != stepAccess || !strings.Contains(back.forms[stepAccess].err, "needs a certificate") {
		t.Fatal("a panel nobody can log in to", back.forms[stepAccess].err)
	}
	if err := os.WriteFile(setupDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if blocked := wizardPress(m, tea.KeyEsc, tea.KeyEnter); blocked.step != stepAccess || !strings.Contains(blocked.forms[stepAccess].err, "not a directory") {
		t.Fatal("a file in place of the directory would lose the new key")
	}
	if err := os.Remove(setupDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(setupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(setupDir, "jan-laptop.p12"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if again := wizardPress(m, tea.KeyEsc, tea.KeyEnter); again.step != stepAccess || !strings.Contains(again.forms[stepAccess].err, "already exists") {
		t.Fatal("the new key would have nowhere to go")
	}

	m = wizardPress(m, tea.KeyEnter)
	if m.step != stepRun || wizardPress(m, tea.KeyCtrlC, tea.KeyEsc).quit {
		t.Fatal("the installation can be interrupted halfway")
	}
	if _, cmd := m.Update(taskMsg{errors.New("no")}); cmd == nil || cmd() != tea.Quit() {
		t.Fatal("went on without a network")
	}
	if out := wizardSend(m, taskMsg{errors.New("no")}).report("/home/jan", "jan"); strings.Contains(out, "1. ") || !strings.Contains(out, "- Create the VPN") {
		t.Fatal(out)
	}

	m = wizardSend(m, taskMsg{}, taskMsg{errors.New("disk full")}, taskMsg{errors.New("no pool")}, taskMsg{handErr{errors.New("not saved"), "sudo hostweave client rekey jan/laptop"}}, taskMsg{}, taskMsg{})
	m.plan.profiles, m.plan.cert = []string{setupDir + "/jan/laptop/waw.conf"}, cert.File{Path: setupDir + "/jan-laptop.p12", Password: "SECRET"}
	out := m.report("/home/jan", "jan")
	if strings.Contains(out, "client add") {
		t.Error("adding the client again would fail")
	}
	for _, want := range []string{"✗ Create a storage pool", "disk full", "incus storage create default dir", "incus profile device add default root", "not saved", "run: sudo hostweave client rekey jan/laptop", "scp -r 'jan@203.0.113.5:/home/jan/hostweave-files' .", "SECRET", "https://100.64.0.1:8443", "hostweave invite"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// An error of the second screen may be about the host name, which the user goes back to change.
func TestSetupErrorAfterGoingBack(t *testing.T) {
	t.Chdir(t.TempDir())
	m := wizardSend(wizardPress(testWizard(80, 24), tea.KeyEnter), checkedMsg{hasPool: true})
	m.forms[stepAccess].err = "file waw.conf already exists"
	m = wizardPress(m, tea.KeyEsc)
	if m.step != stepHost {
		t.Fatal(m.step)
	}
	if m = wizardSend(wizardPress(m, tea.KeyEnter), checkedMsg{hasPool: true}); m.step != stepAccess || strings.Contains(m.View(), "already exists") {
		t.Fatal("the old error is still there", m.step)
	}
}

func TestSetupReport(t *testing.T) {
	t.Chdir(t.TempDir())
	m := wizardSend(wizardPress(testWizard(80, 24), tea.KeyEnter), checkedMsg{hasPool: true})
	noVPN := wizardPress(m, tea.KeyDown, tea.KeyDown, tea.KeyRight, tea.KeyEnter, tea.KeyEnter)
	if noVPN.step != stepRun || noVPN.plan.vpn {
		t.Fatal(noVPN.step, noVPN.plan)
	}
	if out := wizardSend(noVPN, taskMsg{}, taskMsg{}).report("/home/jan", "jan"); strings.Contains(out, "https://") {
		t.Fatal("told to open an address that cannot be reached without the VPN", out)
	}
	noCert := wizardPress(m, tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyRight, tea.KeyEnter, tea.KeyEnter)
	if noCert.step != stepRun || !noCert.plan.vpn || len(noCert.tasks) != 3 {
		t.Fatal(noCert.step, noCert.plan, noCert.tasks)
	}
	if out := wizardSend(noCert, taskMsg{}, taskMsg{}, taskMsg{}).report("/home/jan", "jan"); strings.Contains(out, "https://") {
		t.Fatal("told to open the web UI, which needs a certificate", out)
	}
	if got, _ := exec.Command("sh", "-c", "printf %s "+quote("jan@[2001:db8::1]:/srv/Jan's files")).Output(); string(got) != "jan@[2001:db8::1]:/srv/Jan's files" {
		t.Fatalf("the shell changed the path: %s", got)
	}
	for cwd, want := range map[string]string{"/root": "/home/jan", "/root/x": "/home/jan", "/rootless": "/rootless", "/srv": "/srv"} {
		if got := filesDir(cwd, "/home/jan"); got != want {
			t.Fatal(cwd, got)
		}
	}
}

func TestSetupWizardFits(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, size := range [][2]int{{80, 24}, {120, 45}} {
		m := testWizard(size[0], size[1])
		private := m
		private.forms[stepHost].fields = append([]field{}, m.forms[stepHost].fields...)
		private.forms[stepHost].fields[hostIP].text = "192.168.1.5"
		access := wizardSend(m, checkedMsg{})
		screens := map[string]wizard{
			"host": m, "error": wizardSend(private, checkedMsg{err: errors.New("cannot install:\n" + strings.Repeat("  - a long reason for the refusal\n", 20))}),
			"summary": wizardPress(access, tea.KeyEnter), "running": wizardPress(access, tea.KeyEnter, tea.KeyEnter),
		}
		for i := range 6 {
			screens["access "+string(rune('0'+i))] = access
			access = wizardPress(access, tea.KeyDown)
		}
		for name, s := range screens {
			if raw := s.screen(); lipgloss.Width(raw) > size[0] || lipgloss.Height(raw) > size[1] {
				t.Errorf("%s: %dx%d does not fit in %v\n%s", name, lipgloss.Width(raw), lipgloss.Height(raw), size, raw)
			}
		}
	}
	if scpHost("[2001:db8::1]:51820") != "[2001:db8::1]" || scpHost("203.0.113.5:51820") != "203.0.113.5" {
		t.Fatal("wrong address for scp")
	}
}

// After a broken connection the agent may not run yet, so hostweave alone cannot help.
func TestSetupInterrupted(t *testing.T) {
	old := system.StateDir
	system.StateDir = t.TempDir()
	defer func() { system.StateDir = old }()
	if err := system.WriteJSON("local.json", struct{}{}); err != nil {
		t.Fatal(err)
	}
	if err := Setup(); err == nil || !strings.Contains(err.Error(), "hostweave upgrade") {
		t.Fatal(err)
	}
}

func TestScpHost(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.5": "203.0.113.5", "203.0.113.5:7": "203.0.113.5", "2001:db8::1": "[2001:db8::1]", "[2001:db8::1]:7": "[2001:db8::1]",
		"home.example.com": "home.example.com", "home.example.com:7": "home.example.com",
	} {
		if got := scpHost(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestSummaryPromisesOnlyRealFiles(t *testing.T) {
	m := testWizard(80, 24)
	m.step = stepSummary
	for _, c := range []struct{ vpn, cert, files bool }{{true, true, true}, {true, false, true}, {false, true, true}, {false, false, false}} {
		pick := map[bool]int{true: yes, false: no}
		m.forms[stepAccess].fields[accessVPN].pick, m.forms[stepAccess].fields[accessCert].pick = pick[c.vpn], pick[c.cert]
		if got := strings.Contains(m.View(), setupDir); got != c.files {
			t.Errorf("VPN %v, certificate %v: files promised: %v", c.vpn, c.cert, got)
		}
	}
}
