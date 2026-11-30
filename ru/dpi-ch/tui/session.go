package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/screens"
)

type session struct {
	done      <-chan struct{}
	cancel    context.CancelFunc
	stopCheck context.CancelCauseFunc
}

type sessionMsg struct {
	session *session
	msg     tea.Msg
}

func newSession() (*session, context.Context) {
	sessionCtx, sessionCancel := context.WithCancel(context.Background())
	checkCtx, checkCancel := context.WithCancelCause(screens.WithSessionDone(sessionCtx, sessionCtx.Done()))
	return &session{
		done:      sessionCtx.Done(),
		cancel:    sessionCancel,
		stopCheck: checkCancel,
	}, checkCtx
}

func (s *session) cancelCheck() {
	if s != nil && s.stopCheck != nil {
		s.stopCheck(screens.ErrUserCanceled)
	}
}

func (s *session) canceled() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *session) bind(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		if s.canceled() {
			return nil
		}
		switch msg := cmd().(type) {
		case nil:
			return nil
		case tea.BatchMsg:
			// Bubble Tea schedules batches itself. Tag the results of their commands.
			cmds := make(tea.BatchMsg, len(msg))
			for i, cmd := range msg {
				cmds[i] = s.bind(cmd)
			}
			return cmds
		default:
			return sessionMsg{s, msg}
		}
	}
}
