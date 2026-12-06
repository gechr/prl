package app_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/gechr/clog"
	"github.com/gechr/primer/pick"
	"github.com/gechr/prl/internal/app"
	"github.com/stretchr/testify/require"
)

func TestCompletedProgramState(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want clog.ProgramState
	}{
		{name: "success", want: clog.ProgramStateDone},
		{name: "handled success", err: app.ErrOK, want: clog.ProgramStateDone},
		{name: "failure", err: errors.New("request failed"), want: clog.ProgramStateError},
		{name: "handled failure", err: app.ErrFatal, want: clog.ProgramStateError},
		{name: "canceled", err: app.ErrCanceled, want: clog.ProgramStateIdle},
		{name: "picker canceled", err: pick.ErrCanceled, want: clog.ProgramStateIdle},
		{name: "form canceled", err: huh.ErrUserAborted, want: clog.ProgramStateIdle},
		{name: "TUI interrupted", err: fmt.Errorf("interactive TUI: %w", tea.ErrInterrupted), want: clog.ProgramStateIdle},
		{name: "wrapped cancellation", err: fmt.Errorf("select: %w", pick.ErrCanceled), want: clog.ProgramStateIdle},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, app.CompletedState(tt.err))
		})
	}
}

func TestProgramStatusRedirectedOutput(t *testing.T) {
	previous := clog.Default()
	t.Cleanup(func() { clog.SetDefault(previous) })
	for _, mode := range []clog.ColorMode{clog.ColorAlways, clog.ColorNever} {
		var output bytes.Buffer
		clog.SetDefault(clog.New(clog.NewOutput(&output, mode)))
		app.ReportStatus(clog.ProgramStateWorking, "")
		app.ReportStatus(clog.ProgramStateBlocked, clog.ProgramStatusKindPermission)
		app.ReportStatus(clog.ProgramStateDone, "")
		require.Empty(t, output.String())
	}
}

func TestWatchProgramStatus(t *testing.T) {
	for _, tt := range []struct {
		name       string
		fetching   bool
		validating int
		failed     bool
		want       clog.ProgramState
	}{
		{name: "waiting", want: clog.ProgramStateIdle},
		{name: "fetching", fetching: true, want: clog.ProgramStateWorking},
		{name: "validating", validating: 1, want: clog.ProgramStateWorking},
		{name: "overlapping validations", validating: 2, want: clog.ProgramStateWorking},
		{name: "fetch during validation", fetching: true, validating: 1, want: clog.ProgramStateWorking},
		{name: "failed", failed: true, want: clog.ProgramStateError},
		{name: "validation after failure", validating: 1, failed: true, want: clog.ProgramStateError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, app.WatchStatus(tt.fetching, tt.validating, tt.failed))
		})
	}
}
