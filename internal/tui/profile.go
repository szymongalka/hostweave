// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"hostweave/internal/mesh"
	"hostweave/internal/profile"
)

// profileBox trzyma klucz prywatny tylko do zamknięcia ekranu.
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
		for len(p.unsaved) > 0 { // po usunięciu przeszkody zapis rusza od brakującego pliku
			files, err := profile.Write("", p.client, p.unsaved[:1], s, p.key)
			if errors.Is(err, os.ErrExist) {
				p.err = "Plik " + profile.Path(p.client, p.unsaved[0]) + " już istnieje. Usuń go lub przenieś i naciśnij s."
				return
			} else if err != nil {
				p.err = "Nie zapisano profilu: " + err.Error()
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
		status = append(status, sGood.Render(cell("Zapisano w "+dir+": "+strings.Join(p.files, ", "), m.w-2)))
	}
	if p.err != "" {
		status = append(status, sBad.Render(cell(p.err, m.w-2)))
	}
	if p.closing {
		status = append(status, sWarn.Render(cell("Nie wszystkie profile zapisano. Enter jeszcze raz zamknie ekran.", m.w-2)))
	}
	if left := m.v.TrialLeft(); left > 0 {
		status = append(status, sTrial.Render(cell(fmt.Sprintf("Zmiana dostępu cofnie się za %d s. Zamknij ekran i naciśnij p.", left), m.w-2)))
	}
	head := []string{
		sTitle.Render(cell("Profil "+p.client.Label()+"  "+p.client.IP, m.w-2)),
		sWarn.Render(cell("Klucza prywatnego nie da się odzyskać. Zeskanuj kod lub zapisz pliki.", m.w-2)),
		cell(fmt.Sprintf("Host: ‹ %s ›  %d z %d", h.Name, p.pick+1, len(p.hosts)), m.w-2),
		"",
	}
	keys := sMuted.Render("←→ host  s zapisz pliki  enter zamknij")

	code, err := profile.QR(profile.Text(p.client, h, m.v.State.Settings, p.key))
	code = strings.TrimSuffix(code, "\n")
	w, height := lipgloss.Width(code)+1, lipgloss.Height(code)+len(head)+len(status)+2
	if err != nil {
		code = sBad.Render(cell("Nie udało się utworzyć kodu QR. Naciśnij s, aby zapisać pliki.", m.w-2))
	} else if w > m.w || height > m.h {
		code = fmt.Sprintf("Okno %d×%d jest za małe na kod QR, potrzeba %d×%d.\nPowiększ okno albo naciśnij s, aby zapisać pliki profili.", m.w, m.h, w, height)
	}
	out := append(head, strings.Split(code, "\n")...)
	out = append(append(append(out, ""), status...), keys)
	return " " + strings.Join(out, "\n ")
}
