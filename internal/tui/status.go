package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/tui/toast"
)

// actionDoneMsg carries a tracked action's result back to the TUI.
type actionDoneMsg struct {
	msg   tea.Msg
	toast toast.ID
}

// readDoneMsg settles a background read even if its result is stale.
type readDoneMsg struct{ msg tea.Msg }

// trackAction counts cmd as running until its result arrives. cmd must be a
// single action, not a batch, so its result marks the action as finished.
func (m *tuiModel) trackAction(cmd tea.Cmd) tea.Cmd {
	return m.trackActionWithToast(cmd, 0)
}

func (m *tuiModel) trackActionWithToast(cmd tea.Cmd, toast toast.ID) tea.Cmd {
	if cmd == nil {
		return nil
	}
	m.actionsInFlight++
	return func() tea.Msg { return actionDoneMsg{msg: cmd(), toast: toast} }
}

// trackRead tracks a single read command, never a batch or a scheduled timer.
func (m *tuiModel) trackRead(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	m.readsInFlight++
	return func() tea.Msg { return readDoneMsg{msg: cmd()} }
}

func (m tuiModel) programStatus() (clog.ProgramState, clog.ProgramStatusKind) {
	switch {
	case m.confirmAction == tuiActionInfo && m.toasts.HasError():
		return clog.ProgramStateError, ""
	case m.confirmAction != "":
		if m.confirmHasInput || (m.confirmCmd == nil && m.confirmCmdFn == nil) {
			return clog.ProgramStateBlocked, clog.ProgramStatusKindQuestion
		}
		return clog.ProgramStateBlocked, clog.ProgramStatusKindPermission
	case m.toasts.HasError():
		return clog.ProgramStateError, ""
	case m.refreshing || m.changedRefreshInFlight || m.diffLoading || m.detailLoading ||
		len(m.pendingApprovals) > 0 || m.actionsInFlight > 0 || m.readsInFlight > 0:
		return clog.ProgramStateWorking, ""
	default:
		return clog.ProgramStateIdle, ""
	}
}
