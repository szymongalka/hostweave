// SPDX-License-Identifier: AGPL-3.0-or-later

package tui

import (
	"strings"
	"unicode"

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
	sTrial  = lipgloss.NewStyle().Bold(true).Reverse(true).Foreground(warn)
	sBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1)
)

// printable usuwa znaki sterujące, które rozbiłyby układ ekranu.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// cell docina i dopełnia tekst do szerokości kolumny.
func cell(s string, w int) string {
	if w < 1 {
		return ""
	}
	s = printable(s)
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

// window wybiera n wierszy tak, by zaznaczony był widoczny.
func window(rows []string, sel, n int) []string {
	start := max(0, min(sel-n/2, len(rows)-n))
	return rows[start:min(len(rows), start+n)]
}

func cells(head []col, vals ...col) []col {
	for i := range vals {
		vals[i].w = head[i].w
	}
	return vals
}
