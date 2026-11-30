package screens

import (
	"context"
	"errors"
	"fmt"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/cidrwhitelist"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

type cidrwhitelistModel struct {
	fetchState
	err error
}

type cidrwhitelistResultMsg struct{ err error }

func openCidrWhitelist(ctx context.Context) (Screen, tea.Cmd) {
	model := &cidrwhitelistModel{fetchState: newFetchState(true)}
	return model, tea.Batch(model.spinner.Tick, func() tea.Msg {
		return cidrwhitelistResultMsg{err: cidrwhitelist.Check(ctx)}
	})
}

func (model *cidrwhitelistModel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case cidrwhitelistResultMsg:
		model.finish()
		model.err = msg.err
	case spinner.TickMsg:
		return model.tick(msg)
	}
	return nil
}

func (model *cidrwhitelistModel) View() string {
	if model.fetching {
		return model.statusLine("fetching...")
	}
	switch {
	case model.err == nil:
		return primitives.OkStyle.Render("You're NOT under one ;)")
	case model.err == cidrwhitelist.ErrDetected:
		return primitives.DangerStyle.Render("You're UNDER one :(")
	case model.err == cidrwhitelist.ErrNoInetAccess:
		return primitives.WarningStyle.Render("It seems that there is no Internet access (even to resources from the whitelist).")
	case errors.Is(model.err, context.Canceled):
		return primitives.WarningStyle.Render("⚠️ canceled")
	case errors.Is(model.err, inetutil.ErrLocalInterface):
		return primitives.WarningStyle.Render(primitives.TerminalText(model.err.Error()))
	default:
		return primitives.WarningStyle.Render(resultErrorText(model.err, fmt.Sprintf("error: %s", primitives.TerminalText(model.err.Error()))))
	}
}
