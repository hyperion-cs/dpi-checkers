package primitives

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestModalCompactSizingWhenContentFits(t *testing.T) {
	var m Modal
	opened := m.Open(func() (DetailContent, bool) {
		return DetailContent{
			Title: "Example" + DotChar + "192.0.2.1",
			Body:  "IP:       192.0.2.1\nAlive:    🟢 yes\nTcp16-20: ✅ no",
		}, true
	}, nil, 120, 40)
	if !opened || !m.IsOpen() {
		t.Fatal("modal failed to open")
	}
	view := m.View()
	stripped := ansi.Strip(view)
	if strings.Contains(stripped, "↑/↓: scroll") {
		t.Fatalf("non-scrollable modal showed scroll hint:\n%s", stripped)
	}
	if !strings.Contains(stripped, "esc, enter, backspace: close") || !strings.Contains(stripped, "Alive:    🟢 yes") {
		t.Fatalf("modal missing expected content:\n%s", stripped)
	}
	// Outer dimensions: width <= maxOuterW, height = 3 body lines + 6 chrome = 9 rows
	if w := lipgloss.Width(view); w > 120 || w > modalMaxOuterW {
		t.Fatalf("modal width = %d, exceeded compact limit", w)
	}
	if h := lipgloss.Height(view); h != 9 {
		t.Fatalf("compact modal height = %d, want 9 (no wasted vertical padding)", h)
	}
}

func TestModalWrapsScrollsAndClosesCleanly(t *testing.T) {
	var lines []string
	for i := 1; i <= 25; i++ {
		lines = append(lines, fmt.Sprintf("  - san%02d.%s.example.com", i, strings.Repeat("x", 45)))
	}
	var m Modal
	if !m.Open(func() (DetailContent, bool) {
		return DetailContent{
			Title: "Long Certificate Host",
			Body:  strings.Join(lines, "\n"),
		}, true
	}, nil, 40, 12) {
		t.Fatal("modal failed to open on compact terminal")
	}

	v := m.View()
	if w := lipgloss.Width(v); w > 40 {
		t.Fatalf("modal width = %d, overflowed termW=40:\n%s", w, ansi.Strip(v))
	}
	if h := lipgloss.Height(v); h > 12 {
		t.Fatalf("modal height = %d, overflowed termH=12:\n%s", h, ansi.Strip(v))
	}
	stripped := ansi.Strip(v)
	if !strings.Contains(stripped, "↑/↓: scroll") || !strings.Contains(stripped, "0%") {
		t.Fatalf("scrollable modal missing scroll progress:\n%s", stripped)
	}
	if !strings.Contains(stripped, "san01.") {
		t.Fatalf("initial top of modal missing first entry:\n%s", stripped)
	}

	for range 20 {
		if closed := m.UpdateKey(tea.KeyPressMsg{Code: tea.KeyDown}); closed {
			t.Fatal("down arrow closed modal")
		}
	}
	scrolled := ansi.Strip(m.View())
	if strings.Contains(scrolled, "san01.") {
		t.Fatalf("scrolling down did not advance viewport:\n%s", scrolled)
	}

	if closed := m.UpdateKey(tea.KeyPressMsg{Code: tea.KeyEscape}); !closed || m.IsOpen() {
		t.Fatal("esc did not close modal")
	}
}

func TestModalCapsHeightAndSupportsRowStepping(t *testing.T) {
	var longLines []string
	for i := 1; i <= 65; i++ {
		longLines = append(longLines, fmt.Sprintf("  - san-%02d.example.com", i))
	}
	rows := []DetailContent{
		{Title: "First", Body: strings.Join(longLines, "\n")},
		{Title: "Second", Body: "Line 1\nLine 2"},
	}
	idx := 0
	var step StepFunc
	step = func(delta int) DetailFunc {
		next := idx + delta
		if next < 0 || next >= len(rows) {
			return nil
		}
		idx = next
		return func() (DetailContent, bool) { return rows[idx], true }
	}

	var m Modal
	if !m.Open(func() (DetailContent, bool) { return rows[0], true }, step, 120, 60) {
		t.Fatal("modal failed to open")
	}
	v := m.View()
	if h := lipgloss.Height(v); h != modalMaxBodyH+6 {
		t.Fatalf("tall terminal modal height = %d, want capped %d", h, modalMaxBodyH+6)
	}
	if !strings.Contains(ansi.Strip(v), "←/→: row"+DotChar+"↑/↓: scroll") {
		t.Fatalf("scrollable modal missing row/scroll hint:\n%s", ansi.Strip(v))
	}

	// Scroll down inside First, ensure 'd'/'a' do not change row or close, then step right -> resets scroll to Second.
	m.UpdateKey(tea.KeyPressMsg{Code: 's', Text: "s"})
	m.UpdateKey(tea.KeyPressMsg{Code: 'd', Text: "d"})
	m.UpdateKey(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if idx != 0 {
		t.Fatalf("a/d changed row index to %d", idx)
	}

	m.UpdateKey(tea.KeyPressMsg{Code: tea.KeyRight})
	if idx != 1 {
		t.Fatalf("right arrow did not advance row index")
	}
	secondView := ansi.Strip(m.View())
	if !strings.Contains(secondView, "Second") || !strings.Contains(secondView, "←/→: row"+DotChar+modalCloseHint) {
		t.Fatalf("stepped modal did not update to Second:\n%s", secondView)
	}
	if m.vp.YOffset() != 0 {
		t.Fatalf("row step retained non-zero scroll offset %d", m.vp.YOffset())
	}

	// Stepping past end stays on Second; stepping left with 'h' returns to First at top.
	m.UpdateKey(tea.KeyPressMsg{Code: tea.KeyRight})
	if idx != 1 {
		t.Fatalf("out-of-bounds right changed index to %d", idx)
	}
	m.UpdateKey(tea.KeyPressMsg{Code: 'h', Text: "h"})
	if idx != 0 || m.vp.YOffset() != 0 {
		t.Fatalf("left step did not return to First at top: idx=%d offset=%d", idx, m.vp.YOffset())
	}
}

func TestWrapDetailLinesPreservesHangingIndent(t *testing.T) {
	const width = 44

	locBody := "  " + SubtleStyle.Render("Location: https://accounts.google.com/ServiceLogin?passive=1209600&continue=https%3A%2F%2Faccounts.google.com%2F")
	locLines := wrapDetailLines(locBody, width)
	if len(locLines) < 2 {
		t.Fatalf("expected Location line to wrap, got %d lines", len(locLines))
	}
	for i, line := range locLines {
		stripped := ansi.Strip(line)
		if !strings.HasPrefix(stripped, "  ") {
			t.Errorf("Location wrapped line %d lost leading indent: %q", i, stripped)
		}
		if w := lipgloss.Width(line); w > width {
			t.Errorf("Location wrapped line %d width = %d > %d: %q", i, w, width, stripped)
		}
	}

	explBody := "  " + SubtleStyle.Render("The TLS handshake timed out while comparison succeeded or also timed out (possible filtering).")
	explLines := wrapDetailLines(explBody, width)
	if len(explLines) < 2 {
		t.Fatalf("expected explanation line to wrap, got %d lines", len(explLines))
	}
	for i, line := range explLines {
		if stripped := ansi.Strip(line); !strings.HasPrefix(stripped, "  ") {
			t.Errorf("explanation wrapped line %d lost leading indent: %q", i, stripped)
		}
	}

	bulletBody := "  - [provider hijacking] 8.8.8.8:53 => hijacked by 193.232.177.48 (AS43832; Join-stock company Internet Exchange)"
	bulletLines := wrapDetailLines(bulletBody, width)
	if len(bulletLines) < 2 {
		t.Fatalf("expected bullet line to wrap, got %d lines", len(bulletLines))
	}
	if first := ansi.Strip(bulletLines[0]); !strings.HasPrefix(first, "  - ") {
		t.Errorf("bullet line 0 prefix = %q, want \"  - \"", first)
	}
	for i := 1; i < len(bulletLines); i++ {
		if cont := ansi.Strip(bulletLines[i]); !strings.HasPrefix(cont, "    ") {
			t.Errorf("bullet continuation line %d = %q, want \"    \" hanging indent", i, cont)
		}
		if w := lipgloss.Width(bulletLines[i]); w > width {
			t.Errorf("bullet wrapped line %d width = %d > %d", i, w, width)
		}
	}
}
