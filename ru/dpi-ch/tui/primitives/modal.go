package primitives

import (
	"fmt"
	"math"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	modalCloseHint  = "esc, enter, backspace: close"
	modalRowHint    = "←/→: row"
	modalScrollText = "↑/↓: scroll"
	modalScrollHint = modalScrollText + DotChar + modalCloseHint
	modalMaxOuterW  = 88
	modalMinInnerW  = 40
	modalMaxBodyH   = 24
	modalBorderPadW = 4 // left+right normal border (2) + horizontal padding (2)
)

// DetailContent supplies the title and body lines rendered inside a detail modal.
type DetailContent struct {
	Title string
	Body  string
}

// DetailFunc builds detail content for the currently selected item.
type DetailFunc func() (DetailContent, bool)

// StepFunc moves the parent selection by delta rows and returns the new detail source.
type StepFunc func(delta int) DetailFunc

// Modal renders a compact, scrollable overlay box centered over the TUI viewport.
type Modal struct {
	open       bool
	source     DetailFunc
	step       StepFunc
	title      string
	rawBody    string
	vp         viewport.Model
	termW      int
	termH      int
	innerW     int
	boxW       int
	scrollable bool
}

// IsOpen reports whether the modal overlay is currently visible.
func (m *Modal) IsOpen() bool { return m.open }

// Open populates and displays the modal using source within the given terminal bounds.
func (m *Modal) Open(source DetailFunc, step StepFunc, termW, termH int) bool {
	m.vp = viewport.New()
	m.vp.SoftWrap = false
	m.vp.FillHeight = false
	m.step = step
	m.termW, m.termH = max(1, termW), max(1, termH)
	if !m.switchSource(source) {
		m.step = nil
		return false
	}
	m.open = true
	return true
}

// Close hides the modal and releases its data source.
func (m *Modal) Close() {
	m.open = false
	m.source = nil
	m.step = nil
	m.title = ""
	m.rawBody = ""
}

// SetBounds updates the terminal dimensions and relayouts an open modal.
func (m *Modal) SetBounds(termW, termH int) {
	m.termW, m.termH = max(1, termW), max(1, termH)
	if m.open {
		m.layout()
	}
}

// Refresh re-evaluates the detail source while preserving scroll position.
func (m *Modal) Refresh() {
	if !m.open || m.source == nil {
		return
	}
	content, ok := m.source()
	if !ok {
		m.Close()
		return
	}
	m.setContent(m.source, content)
}

// UpdateKey handles keyboard input while the modal is open and reports whether it closed.
func (m *Modal) UpdateKey(msg tea.KeyPressMsg) (closed bool) {
	if !m.open {
		return false
	}
	switch NormKey(msg.String()) {
	case "esc", "enter", "backspace", "q", "й":
		m.Close()
		return true
	case "w":
		m.vp.ScrollUp(3)
	case "s":
		m.vp.ScrollDown(3)
	case "pgup", "b", "ctrl+u":
		m.vp.HalfPageUp()
	case "pgdown", "f", "ctrl+d":
		m.vp.HalfPageDown()
	case "home", "g":
		m.vp.GotoTop()
	case "end", "G":
		m.vp.GotoBottom()
	case "left":
		m.stepBy(-1)
	case "right":
		m.stepBy(1)
	case "up":
		m.vp.ScrollUp(1)
	case "down":
		m.vp.ScrollDown(1)
	}
	return false
}

// View renders the modal box sized cleanly within its bounds.
func (m *Modal) View() string {
	if !m.open {
		return ""
	}
	innerW := max(1, m.innerW)
	header := SelectedStyle.Bold(true).Render(ansi.Truncate(m.title, innerW, "…"))
	divider := SubtleStyle.Render(strings.Repeat("─", innerW))
	footer := SubtleStyle.Render(m.footerHint(innerW))
	content := strings.Join([]string{header, divider, m.vp.View(), divider, footer}, "\n")
	return lipgloss.NewStyle().
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("212")).
		Padding(0, 1).
		Width(m.boxW).
		Render(content)
}

func (m *Modal) switchSource(source DetailFunc) bool {
	if source == nil {
		return false
	}
	content, ok := source()
	if !ok {
		return false
	}
	m.setContent(source, content)
	m.vp.GotoTop()
	return true
}

func (m *Modal) setContent(source DetailFunc, content DetailContent) {
	m.source = source
	m.title = TerminalText(content.Title)
	m.rawBody = content.Body
	m.layout()
}

func (m *Modal) stepBy(delta int) {
	if m.step != nil {
		if next := m.step(delta); next != nil {
			m.switchSource(next)
		}
	}
}

func (m *Modal) baseCloseHint() string {
	if m.step != nil {
		return modalRowHint + DotChar + modalCloseHint
	}
	return modalCloseHint
}

func (m *Modal) layout() {
	termW, termH := max(1, m.termW), max(1, m.termH)
	maxOuterW := min(termW, max(termW-4, 20), modalMaxOuterW)
	maxInnerW := max(1, maxOuterW-modalBorderPadW)

	innerW := max(
		min(modalMinInnerW, maxInnerW),
		min(maxInnerW, lipgloss.Width(m.title)),
		min(maxInnerW, lipgloss.Width(m.baseCloseHint())),
	)
	for _, line := range strings.Split(m.rawBody, "\n") {
		if w := lipgloss.Width(line); w > innerW {
			innerW = min(maxInnerW, w)
		}
	}

	wrappedLines := wrapDetailLines(m.rawBody, innerW)
	bodyLines := max(1, len(wrappedLines))
	maxBodyH := min(modalMaxBodyH, max(1, termH-7))
	m.scrollable = bodyLines > maxBodyH
	m.innerW = innerW
	m.boxW = min(termW, innerW+modalBorderPadW)

	offset := m.vp.YOffset()
	m.vp.SetWidth(innerW)
	m.vp.SetHeight(min(bodyLines, maxBodyH))
	m.vp.SetContent(strings.Join(wrappedLines, "\n"))
	m.vp.SetYOffset(offset)
}

func (m *Modal) footerHint(innerW int) string {
	var base []string
	switch {
	case m.scrollable && m.step != nil:
		base = []string{modalRowHint + DotChar + modalScrollHint, modalRowHint + DotChar + modalScrollText + DotChar + "esc", modalScrollText + DotChar + "esc"}
	case m.scrollable:
		base = []string{modalScrollHint, modalScrollText + DotChar + "esc, enter", modalScrollText + DotChar + "esc"}
	case m.step != nil:
		base = []string{modalRowHint + DotChar + modalCloseHint, modalRowHint + DotChar + "esc: close", "esc: close"}
	default:
		base = []string{modalCloseHint, "esc: close"}
	}
	suffix := ""
	if m.scrollable {
		suffix = fmt.Sprintf("  %d%%", int(math.Round(m.vp.ScrollPercent()*100)))
	}
	for i, c := range base {
		candidate := c + suffix
		base[i] = candidate
		if lipgloss.Width(candidate) <= innerW {
			return candidate
		}
	}
	return ansi.Truncate(base[len(base)-1], innerW, "…")
}

func wrapDetailLines(body string, width int) []string {
	rawLines := strings.Split(body, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if line == "" {
			out = append(out, "")
			continue
		}
		firstPrefix, contPrefix, rest := splitWrapIndent(line)
		wrapW := width - len(contPrefix)
		if len(contPrefix) == 0 || wrapW < 8 {
			out = append(out, strings.Split(ansi.Wrap(line, width, " "), "\n")...)
			continue
		}
		for i, part := range strings.Split(ansi.Wrap(rest, wrapW, " "), "\n") {
			prefix := contPrefix
			if i == 0 {
				prefix = firstPrefix
			}
			out = append(out, prefix+part)
		}
	}
	return out
}

func splitWrapIndent(line string) (firstPrefix, contPrefix, rest string) {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	if n == 0 {
		return "", "", line
	}
	indent, tail := line[:n], line[n:]
	if strings.HasPrefix(tail, "- ") {
		return indent + "- ", indent + "  ", tail[2:]
	}
	return indent, indent, tail
}
