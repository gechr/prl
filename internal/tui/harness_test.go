package tui //nolint:testpackage // exercises unexported internals

import (
	"image/color"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"getsteep.dev/steep"
	"getsteep.dev/steep/reel"
	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func cellStyle(h *steep.Harness, at steep.Location) reel.CellStyle {
	cell := h.Session().Screen().Cells[at.Y][at.X]
	if cell == nil {
		return reel.CellStyle{}
	}
	return cell.Style
}

func scrollbarBottom(h *steep.Harness) steep.Location {
	top := h.Locate(reel.Contains("┃"))
	rows := h.Session().Screen().Cells
	bottom := top.Y
	for y := top.Y + 1; y < len(rows); y++ {
		cell := rows[y][top.X]
		if cell == nil || (cell.Content != "│" && cell.Content != "┃") {
			break
		}
		bottom = y
	}
	return top.Offset(0, bottom-top.Y)
}

func requireScreenColor(t *testing.T, actual reel.ScreenColor, expected color.Color) {
	t.Helper()
	want, err := (reel.ScreenColor{Color: expected}).MarshalText()
	require.NoError(t, err)
	got, err := actual.MarshalText()
	require.NoError(t, err)
	require.Equal(t, string(want), string(got))
}

func waitCellStyle(
	t *testing.T,
	h *steep.Harness,
	at steep.Location,
	match func(reel.CellStyle) bool,
) {
	t.Helper()
	require.Eventually(t, func() bool {
		return match(cellStyle(h, at))
	}, steep.DefaultTimeout, 10*time.Millisecond, "style at (%d, %d)", at.X, at.Y)
}

func numberedListTestModel(count int) tuiModel {
	prs := make([]github.PullRequest, count)
	for i := range prs {
		prs[i] = prtest.PR(i + 1)
	}
	return listTUIModel(prs...)
}

func listTUIModel(prs ...github.PullRequest) tuiModel {
	m := approvalTestModel("", prs...)
	m.cfg = &config.Config{}
	m.resolver = &author.Resolver{}
	m.cli.Columns.Values = []string{constant.ColTitle, constant.ColRef}
	m.filterInput = textinput.New()
	m.replaceListItems(render.BuildPRRowModels(prs, "", m.resolver))
	m.header, m.rows, m.colWidths = m.rerender()
	return m
}

// holdTUIRequest lets the test observe the pending action before its HTTP response arrives.
func holdTUIRequest() (<-chan struct{}, func()) {
	pending := make(chan struct{})
	return pending, sync.OnceFunc(func() { close(pending) })
}

func actionViewTestModel(view tuiView, pr github.PullRequest) tuiModel {
	m := listTUIModel(pr)
	m.view, m.width, m.height = view, 160, 30
	switch view {
	case tuiViewList:
		return m
	case tuiViewDetail:
		m.detailKey = github.MakePRKey(pr)
		m.detailLines = m.renderDetailContent()
	case tuiViewDiff:
		m.diffKey = github.MakePRKey(pr)
		m.diff = "+change"
	}
	return m
}

func newTUIHarness(t *testing.T, m tuiModel) *steep.Harness {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var h *steep.Harness
	wheelFilter, stopWheel := newWheelFilter(func(msg tea.Msg) { h.SendProgram(msg) })
	h = steep.NewHarness(
		t,
		m,
		steep.WithWindowSize(m.width, m.height),
		steep.WithColor(steep.ColorTrueColor),
		steep.WithProgramOptions(tea.WithFilter(wheelFilter)),
	)
	t.Cleanup(stopWheel)
	return h
}
