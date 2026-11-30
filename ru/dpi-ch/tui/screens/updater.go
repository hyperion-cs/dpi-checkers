package screens

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/version"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/updater"
)

const UpdaterTitle = "Updater"

type UpdaterDoneMsg struct{}

type Updater struct {
	err             error
	restartRequired bool
	fetching        bool
	pendingSelf     bool
	ctx             context.Context
	spinner         spinner.Model
	progress        string
}

type updaterErrMsg struct{ err error }
type updaterSelfDoneMsg struct{ version string }
type updaterLookupDoneMsg struct{}

func OpenUpdater(ctx context.Context, lookupResult <-chan error) (Screen, tea.Cmd) {
	cfg := config.Get()
	updateLookup := lookupResult != nil
	var updateSelf bool
	if !version.Container() && !(cfg.All.Flag && cfg.All.AutoExit) {
		updateSelf = cfg.Updater.ForceUpdate || (cfg.Updater.Enabled && updater.SelfUpdateDue())
	}
	if !updateSelf && !updateLookup {
		return nil, nil
	}

	model := &Updater{fetching: true, spinner: primitives.NewSpinner(), ctx: ctx}
	if updateLookup {
		model.pendingSelf = updateSelf
		model.progress = "checking for inetlookup updates..."
		return model, tea.Batch(updaterInetlookupCmd(ctx, lookupResult), model.spinner.Tick)
	}
	model.progress = "checking for updates to itself"
	return model, tea.Batch(updaterSelfCmd(ctx, cfg.Updater.ForceUpdate), model.spinner.Tick)
}

func (model *Updater) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case updaterLookupDoneMsg:
		if model.pendingSelf {
			model.pendingSelf = false
			model.progress = "checking for updates to itself"
			return updaterSelfCmd(model.ctx, config.Get().Updater.ForceUpdate)
		}
		return func() tea.Msg { return UpdaterDoneMsg{} }
	case updaterSelfDoneMsg:
		model.fetching = false
		model.restartRequired = true
		model.progress = msg.version
	case updaterErrMsg:
		model.fetching = false
		model.err = msg.err
	case spinner.TickMsg:
		if model.fetching {
			var cmd tea.Cmd
			model.spinner, cmd = model.spinner.Update(msg)
			return cmd
		}
	}
	return nil
}

func (model *Updater) View() string {
	if model.err != nil {
		if isTimeoutErr(model.err) {
			return "⚠️ error: network timeout while checking for updates"
		}
		return fmt.Sprintf("⚠️ error: %s", primitives.TerminalText(model.err.Error()))
	}
	if model.fetching {
		return fmt.Sprintf("%s %s\n", model.spinner.View(), primitives.TerminalText(model.progress))
	}
	if model.restartRequired {
		return fmt.Sprintf("✅ dpi-ch utility has been updated (=> %s). Please restart.", primitives.TerminalText(model.progress))
	}
	return "noop"
}

func updaterSelfCmd(ctx context.Context, force bool) tea.Cmd {
	return func() tea.Msg {
		upd, err := updater.SelfCheckUpdates(ctx)
		if err != nil && !errors.Is(err, updater.ErrUnsupportedOsOrArch) {
			if force {
				return updaterErrMsg{err: err}
			}
			log.Printf("updater/self: %v", err)
		}
		if err != nil || !upd.Available() {
			return UpdaterDoneMsg{}
		}
		if err := updater.SelfUpdate(ctx, upd.AssetUrl, upd.AssetFilename, upd.AssetVersion); err != nil {
			return updaterErrMsg{err: err}
		}
		return updaterSelfDoneMsg{version: upd.AssetVersion}
	}
}

func updaterInetlookupCmd(ctx context.Context, result <-chan error) tea.Cmd {
	return func() tea.Msg {
		select {
		case err := <-result:
			if err != nil {
				return updaterErrMsg{err: err}
			}
			return updaterLookupDoneMsg{}
		case <-ctx.Done():
			return nil
		}
	}
}

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	ne, ok := errors.AsType[net.Error](err)
	return ok && ne.Timeout()
}
