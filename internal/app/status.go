package app

import (
	"errors"
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/gechr/clog"
	"github.com/gechr/primer/pick"
)

const (
	Name = "prl"

	exitInterrupted = 130 // 128 + SIGINT, for platforms that cannot re-raise
)

// ReportStatus reports the program state to the terminal. Only static
// application metadata belongs in terminal status reports.
func ReportStatus(state clog.ProgramState, kind clog.ProgramStatusKind) {
	clog.SetProgramStatus(clog.ProgramStatus{State: state, Kind: kind, App: Name})
}

// IdleOnInterrupt reports idle if SIGINT or SIGTERM ends the run, then
// re-delivers the signal so the process exits exactly as it would without the
// handler. The returned function stops watching.
func IdleOnInterrupt() func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case sig := <-ch:
			ReportStatus(clog.ProgramStateIdle, "")
			signal.Stop(ch)
			if p, err := os.FindProcess(os.Getpid()); err == nil && p.Signal(sig) == nil {
				return
			}
			os.Exit(exitInterrupted)
		case <-done:
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}
}

func CompletedState(err error) clog.ProgramState {
	switch {
	case errors.Is(err, ErrCanceled),
		errors.Is(err, pick.ErrCanceled),
		errors.Is(err, huh.ErrUserAborted),
		errors.Is(err, tea.ErrInterrupted):
		return clog.ProgramStateIdle
	case err == nil, errors.Is(err, ErrOK):
		return clog.ProgramStateDone
	default:
		return clog.ProgramStateError
	}
}

func WatchStatus(fetching bool, validating int, failed bool) clog.ProgramState {
	switch {
	case failed:
		return clog.ProgramStateError
	case fetching || validating > 0:
		return clog.ProgramStateWorking
	default:
		return clog.ProgramStateIdle
	}
}
