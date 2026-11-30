package screens

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/checkmenu"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

var ErrUserCanceled = errors.New("tui: canceled by user")

type Screen interface {
	Update(tea.Msg) tea.Cmd
	View() string
}

// DetailProvider is implemented by screens whose rows can open a detail overlay.
type DetailProvider interface {
	OpenDetail() primitives.DetailFunc
	StepDetail(delta int) primitives.DetailFunc
}

// Cancelable is implemented by screens whose running check can be canceled in place.
type Cancelable interface {
	CanCancel() bool
	MarkCanceling()
}

type OpenFunc func(context.Context) (Screen, tea.Cmd)

type Menu struct {
	pos    int
	items  []menuItem
	header string
}

type sessionDoneKey struct{}

type menuItem struct {
	name, desc string
	featured   bool
	open       OpenFunc
}

// WithSessionDone attaches the screen lifetime channel so checks canceled in place can still finish reporting.
func WithSessionDone(ctx context.Context, done <-chan struct{}) context.Context {
	return context.WithValue(ctx, sessionDoneKey{}, done)
}

func NewMenu() *Menu {
	m := &Menu{header: "Select what you want to check."}
	for _, entry := range checkmenu.Catalog() {
		var open OpenFunc
		switch entry.Kind {
		case checkmenu.KindAll:
			open = OpenAll
		case checkmenu.KindWhoami:
			open = openWhoami
		case checkmenu.KindCidr:
			open = openCidrWhitelist
		case checkmenu.KindDns:
			open = openDns
		case checkmenu.KindWebhost:
			targets := entry.Section.Targets
			open = func(ctx context.Context) (Screen, tea.Cmd) { return openWebhost(ctx, targets) }
		}
		m.items = append(m.items, menuItem{entry.Title, entry.Description, entry.Featured, open})
	}
	return m
}

func (m *Menu) Update(msg tea.Msg) tea.Cmd {
	if msg, ok := msg.(tea.KeyPressMsg); ok && len(m.items) > 0 {
		switch primitives.NormKey(msg.String()) {
		case "up":
			m.pos = (m.pos - 1 + len(m.items)) % len(m.items)
		case "down":
			m.pos = (m.pos + 1) % len(m.items)
		}
	}
	return nil
}

func (m *Menu) Selection() (string, OpenFunc) {
	if len(m.items) == 0 {
		return "", nil
	}
	item := m.items[m.pos]
	return primitives.TerminalText(item.name), item.open
}

func (m *Menu) View() string {
	var out strings.Builder
	out.WriteString(m.header + "\n\n")
	for i, item := range m.items {
		name := primitives.TerminalText(item.name)
		desc := primitives.TerminalText(item.desc)
		if i == m.pos {
			out.WriteString(primitives.ActiveRowStyle.Render("[x] " + name))
		} else {
			if !item.featured {
				name = primitives.InfoStyle.Render(name)
			}
			out.WriteString("[ ] " + name)
		}
		if desc != "" {
			out.WriteString(" " + primitives.SubtleStyle.Render(desc))
		}
		out.WriteString("\n")
	}
	out.WriteString("\n\n")
	out.WriteString(primitives.SubtleStyle.Render(fmt.Sprintf("↑/↓: select%senter: choose%swasd: scroll%sq, esc: quit", primitives.DotChar, primitives.DotChar, primitives.DotChar)))
	return out.String()
}

func sessionDone(ctx context.Context) <-chan struct{} {
	done, _ := ctx.Value(sessionDoneKey{}).(<-chan struct{})
	return done
}

func stepTableDetail(tbl *table.Model, delta int, open func() primitives.DetailFunc) primitives.DetailFunc {
	if delta == 0 {
		return nil
	}
	prev := tbl.Cursor()
	if delta < 0 {
		tbl.MoveUp(-delta)
	} else {
		tbl.MoveDown(delta)
	}
	if tbl.Cursor() == prev {
		return nil
	}
	return open()
}
