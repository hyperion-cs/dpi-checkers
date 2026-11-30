package tui

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/checkmenu"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/version"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/screens"
)

const (
	horizontalScrollStep = 8
	verticalScrollStep   = 3
)

type TuiOpt struct {
	Report             *fullcheck.ReportDto
	ReportPath         string
	ForcedLookupResult <-chan error
}

type rootModel struct {
	menu               *screens.Menu
	screen             screens.Screen
	title              string
	session            *session
	viewport           viewport.Model
	modal              primitives.Modal
	configPath         string
	dataPath           string
	configCreateFailed bool
	showDataPath       bool
	offline            bool
	forcedLookupResult <-chan error
	quitting           bool
}

type startupMsg struct{}

func Tui(opt TuiOpt) error {
	fmt.Print(ansi.EraseEntireScreen, ansi.CursorHomePosition)
	if _, err := tea.NewProgram(newRootModel(opt)).Run(); err != nil {
		return fmt.Errorf("could not start tui: %w", err)
	}
	return nil
}

func (rm rootModel) Init() tea.Cmd {
	if rm.offline {
		return nil
	}
	return func() tea.Msg { return startupMsg{} }
}

func (rm rootModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if rm.quitting {
		return rm, nil
	}
	if scoped, ok := msg.(sessionMsg); ok {
		if scoped.session != rm.session {
			return rm, nil
		}
		msg = scoped.msg
	}

	var cmd tea.Cmd
	forwardToChild := true
	switch msg := msg.(type) {
	case startupMsg:
		if rm.offline || rm.screen != nil {
			return rm, nil
		}
		cmd = rm.open(screens.UpdaterTitle, func(ctx context.Context) (screens.Screen, tea.Cmd) {
			return screens.OpenUpdater(ctx, rm.forcedLookupResult)
		})
		if rm.screen == nil {
			cmd = rm.openConfiguredAll()
		}
	case screens.UpdaterDoneMsg:
		if _, updating := rm.screen.(*screens.Updater); updating {
			rm.leave()
			cmd = rm.openConfiguredAll()
		}
	case screens.AllExitMsg:
		if _, running := rm.screen.(*screens.All); running {
			rm.quit()
			cmd = tea.Quit
		}
	case tea.WindowSizeMsg:
		w, h := max(1, msg.Width), max(1, msg.Height)
		rm.viewport.SetWidth(w)
		rm.viewport.SetHeight(h)
		rm.modal.SetBounds(w, h)
	case tea.KeyPressMsg:
		var handled bool
		cmd, handled = rm.handleKey(msg)
		forwardToChild = !handled
	}

	if !rm.quitting && forwardToChild {
		if rm.screen != nil {
			cmd = tea.Batch(cmd, rm.session.bind(rm.screen.Update(msg)))
			if _, tick := msg.(spinner.TickMsg); !tick && rm.modal.IsOpen() {
				rm.modal.Refresh()
			}
		} else {
			cmd = tea.Batch(cmd, rm.menu.Update(msg))
		}
	}
	rm.syncViewport()
	return rm, cmd
}

func (rm rootModel) View() tea.View {
	base := rm.viewport.View()
	if !rm.modal.IsOpen() {
		return tea.NewView(base)
	}
	box := rm.modal.View()
	comp := lipgloss.NewCompositor(
		lipgloss.NewLayer(base).Z(0),
		lipgloss.NewLayer(box).
			X(max(0, (rm.viewport.Width()-lipgloss.Width(box))/2)).
			Y(max(0, (rm.viewport.Height()-lipgloss.Height(box))/2)).
			Z(1),
	)
	return tea.NewView(comp.Render())
}

func newRootModel(opt TuiOpt) rootModel {
	menu := screens.NewMenu()
	if opt.Report != nil {
		menu = screens.NewReportMenu(opt.Report, opt.ReportPath)
	}
	vp := viewport.New(viewport.WithWidth(80), viewport.WithHeight(24))
	vp.SoftWrap = false
	vp.FillHeight = false
	cfg := config.Get()
	model := rootModel{
		menu:               menu,
		viewport:           vp,
		configPath:         cfg.Path,
		dataPath:           cfg.DataDir,
		configCreateFailed: cfg.CreateErr != nil,
		offline:            opt.Report != nil,
		forcedLookupResult: opt.ForcedLookupResult,
	}
	model.syncViewport()
	return model
}

func (rm *rootModel) handleKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if key := msg.String(); key == "ctrl+c" || key == "ctrl+с" {
		rm.quit()
		return tea.Quit, true
	}
	if rm.modal.IsOpen() {
		rm.modal.UpdateKey(msg)
		return nil, true
	}
	switch msg.String() {
	case "a":
		rm.viewport.ScrollLeft(horizontalScrollStep)
	case "d":
		rm.viewport.ScrollRight(horizontalScrollStep)
	case "w":
		rm.viewport.ScrollUp(verticalScrollStep)
	case "s":
		rm.viewport.ScrollDown(verticalScrollStep)
	case "p", "з":
		rm.showDataPath = !rm.showDataPath
	case "c", "с":
		if rm.screen == nil || rm.session == nil {
			return nil, false
		}
		c, ok := rm.screen.(screens.Cancelable)
		if !ok || !c.CanCancel() {
			return nil, false
		}
		c.MarkCanceling()
		rm.session.cancelCheck()
	case "q", "й", "esc":
		rm.quit()
		return tea.Quit, true
	case "m", "ь", "backspace":
		if rm.screen != nil {
			rm.leave()
		} else {
			rm.resetScroll()
		}
	case "enter":
		if rm.screen == nil && rm.session == nil {
			if title, open := rm.menu.Selection(); open != nil {
				return rm.open(title, open), true
			}
			return nil, true
		}
		if dp, ok := rm.screen.(screens.DetailProvider); ok {
			if source := dp.OpenDetail(); source != nil && rm.modal.Open(source, dp.StepDetail, rm.viewport.Width(), rm.viewport.Height()) {
				return nil, true
			}
		}
		return nil, false
	default:
		return nil, false
	}
	return nil, true
}

func (rm *rootModel) open(title string, open screens.OpenFunc) tea.Cmd {
	run, ctx := newSession()
	screen, cmd := open(ctx)
	if screen == nil {
		run.cancel()
		return nil
	}
	rm.leave()
	rm.screen, rm.title, rm.session = screen, title, run
	return run.bind(cmd)
}

func (rm *rootModel) openConfiguredAll() tea.Cmd {
	if config.Get().All.Flag {
		return rm.open(checkmenu.AllTitle, screens.OpenAll)
	}
	return nil
}

func (rm *rootModel) leave() {
	rm.modal.Close()
	rm.cancel()
	rm.screen, rm.title = nil, ""
	rm.resetScroll()
}

func (rm *rootModel) resetScroll() {
	rm.viewport.SetXOffset(0)
	rm.viewport.SetYOffset(0)
}

func (rm *rootModel) quit() {
	rm.modal.Close()
	rm.cancel()
	rm.quitting = true
}

func (rm *rootModel) cancel() {
	if rm.session != nil {
		rm.session.cancel()
		rm.session = nil
	}
}

func (rm *rootModel) syncViewport() {
	rm.viewport.SetContent(rm.render())
	rm.viewport.SetXOffset(rm.viewport.XOffset())
	rm.viewport.SetYOffset(rm.viewport.YOffset())
}

func (rm rootModel) render() string {
	var text string
	switch {
	case rm.screen == nil && rm.quitting:
		const (
			githubUrl   = "https://github.com/hyperion-cs/dpi-checkers/"
			telegramUrl = "https://t.me/dpi_checkers"
		)
		text = fmt.Sprintf(
			"See you later! Please star our repository on GitHub:\n%s\n\n🤝 Join our community\nTelegram group: %s",
			primitives.Hyperlink(githubUrl, primitives.SelectedStyle.Render(githubUrl)),
			primitives.Hyperlink(telegramUrl, primitives.SelectedStyle.Render(telegramUrl)),
		)
		return primitives.MainStyle.Render("\n" + text + "\n\n")
	case rm.screen == nil:
		text = rm.menu.View()
	default:
		text = "Tab: " + rm.title + "\n\n" + rm.screen.View()
		if !rm.quitting {
			text += "\n\n" + rm.renderControls()
		} else if _, all := rm.screen.(*screens.All); all {
			text += "\n"
		}
	}
	return primitives.MainStyle.Render("\n" + text + "\n" + rm.renderFooter() + "\n\n")
}

func (rm rootModel) renderControls() string {
	dot := primitives.SubtleStyle.Render(primitives.DotChar)
	var parts []string
	if _, ok := rm.screen.(screens.DetailProvider); ok {
		parts = append(parts, primitives.SelectedStyle.Render("enter: row details"))
	}
	if rm.session != nil {
		if c, ok := rm.screen.(screens.Cancelable); ok && c.CanCancel() {
			parts = append(parts, primitives.SubtleStyle.Render("c: cancel"))
		}
	}
	back := "menu"
	if _, updating := rm.screen.(*screens.Updater); updating {
		back = "skip updater"
	}
	parts = append(parts, primitives.SubtleStyle.Render(
		"m, backspace: "+back+primitives.DotChar+"wasd: scroll"+primitives.DotChar+"q, esc: quit",
	))
	return strings.Join(parts, dot)
}

func (rm rootModel) renderFooter() string {
	footer := version.Value + primitives.DotChar + "p: config/data"
	path, style := rm.configPath, primitives.SubtleStyle
	if rm.showDataPath {
		path = rm.dataPath
	} else if rm.configCreateFailed {
		style = primitives.DangerStyle
	}
	if path == "" {
		return primitives.SubtleStyle.Render(footer)
	}
	return primitives.SubtleStyle.Render(footer+primitives.DotChar+"path: ") + style.Render(primitives.TerminalText(path))
}
