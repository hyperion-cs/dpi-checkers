package primitives

import (
	"strings"
	"unicode"

	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const DotChar = " · "

var (
	DangerStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	OkStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("82"))
	WarningStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("226"))
	SelectedStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("212"))
	ActiveRowStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Background(lipgloss.Color("57"))
	InfoStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("75"))
	SubtleStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	MainStyle      = lipgloss.NewStyle().MarginLeft(2)
)

func Hyperlink(url, label string) string {
	return ansi.SetHyperlink(url) + label + ansi.ResetHyperlink()
}

func NewSpinner() spinner.Model {
	model := spinner.New()
	model.Spinner = spinner.Line
	model.Style = SelectedStyle
	return model
}

func TerminalText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(s))
}

func CountryIsoToFlagEmoji(iso string) string {
	if len(iso) != 2 {
		return ""
	}

	runes := []rune(iso)
	for i, c := range runes {
		if c >= 'a' && c <= 'z' {
			c -= 32
		}
		if c < 'A' || c > 'Z' {
			return ""
		}
		runes[i] = rune(0x1F1E6 + (c - 'A'))
	}

	return string(runes)
}
