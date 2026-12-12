package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	boldStyle   = lipgloss.NewStyle().Bold(true)
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	cyanStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("51"))
	greenStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	yellowStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("178"))
	redStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	selStyle    = lipgloss.NewStyle().Background(lipgloss.Color("237"))

	barGreen  = lipgloss.NewStyle().Foreground(lipgloss.Color("40"))
	barYellow = lipgloss.NewStyle().Foreground(lipgloss.Color("178"))
	barRed    = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))

	latGreen  = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	latYellow = lipgloss.NewStyle().Foreground(lipgloss.Color("178"))
	latRed    = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))

	typeSS       = lipgloss.NewStyle().Foreground(lipgloss.Color("81"))
	typeVMess    = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	typeTrojan   = lipgloss.NewStyle().Foreground(lipgloss.Color("176"))
	typeVLess    = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	typeHysteria = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	typeSSR      = lipgloss.NewStyle().Foreground(lipgloss.Color("204"))

	boxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("238")).
			Padding(0, 2, 1, 2).
			Background(lipgloss.Color("236"))

	ruleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))

	barStyle    = lipgloss.NewStyle().Background(lipgloss.Color("236"))
	barKeyStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("213")).
			Background(lipgloss.Color("238")).Padding(0, 1, 0, 1)
	barLabelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	statusStyle   = lipgloss.NewStyle().Background(lipgloss.Color("235"))

	statusMsgStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

	subtleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
)

func padRight(s string, w int) string {
	gap := w - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

func padLeft(s string, w int) string {
	gap := w - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	return strings.Repeat(" ", gap) + s
}

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	var b strings.Builder
	cw := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if cw+rw > w-1 {
			break
		}
		b.WriteRune(r)
		cw += rw
	}
	return b.String() + "…"
}
