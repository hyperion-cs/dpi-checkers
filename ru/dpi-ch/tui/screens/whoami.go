package screens

import (
	"context"
	"errors"
	"fmt"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/whoami"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

type whoamiModel struct {
	fetchState
	result whoami.Result
	err    error
}

type whoamiResultMsg struct {
	result whoami.Result
	err    error
}

func openWhoami(ctx context.Context) (Screen, tea.Cmd) {
	model := &whoamiModel{fetchState: newFetchState(true)}
	return model, tea.Batch(model.spinner.Tick, func() tea.Msg {
		result, err := whoami.Check(ctx)
		return whoamiResultMsg{result, err}
	})
}

func (model *whoamiModel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case whoamiResultMsg:
		model.finish()
		model.result, model.err = msg.result, msg.err
	case spinner.TickMsg:
		return model.tick(msg)
	}
	return nil
}

func (model *whoamiModel) View() string {
	if model.fetching {
		return model.statusLine("fetching...")
	}
	if errors.Is(model.err, context.Canceled) {
		return "⚠️ canceled"
	}
	if errors.Is(model.err, inetlookup.ErrUnavailable) && model.result.Ip != "" {
		return fmt.Sprintf("IP: %s\nTTLB: %d ms\n⚠️ %s", primitives.TerminalText(model.result.Ip), model.result.Ttlb.Milliseconds(), inetlookup.ErrUnavailable)
	}
	if model.err != nil {
		return resultErrorText(model.err, fmt.Sprintf("⚠️ error when fetching: %s", primitives.TerminalText(model.err.Error())))
	}
	r := model.result
	return fmt.Sprintf("IP: %s\nSubnet: %s\nOrg: %s (%s)\nLocation: %s\nTTLB: %d ms",
		primitives.TerminalText(r.Ip), primitives.TerminalText(r.Subnet), primitives.TerminalText(r.Org), primitives.TerminalText(r.Asn),
		formatLocationFlag(r.Location), r.Ttlb.Milliseconds())
}
