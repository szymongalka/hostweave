// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"errors"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
	"hostweave/internal/profile"
)

// profileBox holds the private key only until the screen is closed.
type profileBox struct {
	client  mesh.Client
	key     string
	hosts   []mesh.Host
	unsaved []mesh.Host
	pick    int
	files   []string
	err     string
	closing bool
}

func (p *profileBox) press(k string, s mesh.Settings) {
	closing := p.closing
	p.closing = false
	switch k {
	case "left", "up":
		p.pick = (p.pick + len(p.hosts) - 1) % len(p.hosts)
	case "right", "down":
		p.pick = (p.pick + 1) % len(p.hosts)
	case "s":
		p.err = ""
		for len(p.unsaved) > 0 { // once the cause is fixed, saving resumes at the missing file
			files, err := profile.Write("", p.client, p.unsaved[:1], s, p.key)
			if errors.Is(err, os.ErrExist) {
				p.err = i18n.T("File %s already exists. Remove or move it and press s.", profile.Path(p.client, p.unsaved[0]))
				return
			} else if err != nil {
				p.err = i18n.T("Profile not saved: %s", i18n.Text(err.Error()))
				return
			}
			p.files, p.unsaved = append(p.files, files...), p.unsaved[1:]
		}
	case "enter":
		if len(p.unsaved) > 0 && !closing {
			p.closing = true
			return
		}
		*p = profileBox{}
	}
}

func (m model) profileView() string {
	p := m.profile
	h := p.hosts[p.pick]
	var status []string
	if len(p.files) > 0 {
		dir, _ := os.Getwd()
		status = append(status, sGood.Render(cell(i18n.T("Saved in %s: %s", dir, strings.Join(p.files, ", ")), m.w-2)))
	}
	if p.err != "" {
		status = append(status, sBad.Render(cell(p.err, m.w-2)))
	}
	if p.closing {
		status = append(status, sWarn.Render(cell(i18n.T("Not all profiles are saved. Press enter again to close the screen."), m.w-2)))
	}
	if left := m.v.TrialLeft(); left > 0 {
		status = append(status, sTrial.Render(cell(i18n.T("The access change will be reverted in %d s. Close the screen and press p.", left), m.w-2)))
	}
	head := []string{
		sTitle.Render(cell(i18n.T("Profile %s  %s", p.client.Label(), p.client.IP), m.w-2)),
		sWarn.Render(cell(i18n.T("The private key cannot be recovered. Scan the code or save the files."), m.w-2)),
		cell(i18n.T("Host: ‹ %s ›  %d of %d", h.Name, p.pick+1, len(p.hosts)), m.w-2),
		"",
	}
	keys := sMuted.Render(i18n.T("←→ host  s save files") + "  " + i18n.T("enter close"))

	code, err := profile.QR(profile.Text(p.client, h, m.v.State.Settings, p.key))
	code = strings.TrimSuffix(code, "\n")
	w, height := lipgloss.Width(code)+1, lipgloss.Height(code)+len(head)+len(status)+2
	if err != nil {
		code = sBad.Render(cell(i18n.T("Could not create the QR code. Press s to save the files."), m.w-2))
	} else if w > m.w || height > m.h {
		code = i18n.T("The %d×%d window is too small for the QR code, it needs %d×%d.\nEnlarge the window or press s to save the profile files.", m.w, m.h, w, height)
	}
	out := append(head, strings.Split(code, "\n")...)
	out = append(append(append(out, ""), status...), keys)
	return " " + strings.Join(out, "\n ")
}
