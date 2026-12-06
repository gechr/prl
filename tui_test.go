package main

import (
	"errors"
	"fmt"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep"
	"getsteep.dev/steep/reel"
	"getsteep.dev/steep/reel/vt"
	cansi "github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/filter"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/layout"
	"github.com/gechr/primer/scrollwheel"
	"github.com/gechr/primer/table"
	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/x/ansi"
	xos "github.com/gechr/x/os"
	"github.com/gechr/x/shell"
	"github.com/stretchr/testify/require"
)

func TestShellSingleQuoteEscapesSingleQuotes(t *testing.T) {
	require.Equal(t, `'it'"'"'s fine'`, shell.Quote("it's fine"))
}

func TestUpdateListViewAltRBypassesConfirm(t *testing.T) {
	if !xos.IsDarwin() {
		t.Skip("AI review requires macOS")
	}

	t.Setenv(herdrEnvVar, "")
	t.Setenv("TERM_PROGRAM", "ghostty")
	pr := testReviewPullRequest()
	m := tuiModel{
		items:    []render.PRRowModel{{PR: pr}},
		rows:     []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		selected: make(github.PRKeys),
	}

	model, cmd := m.updateListView(tea.KeyPressMsg{Code: 'r', Text: "r"})
	require.Nil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, "review", bm.confirmAction)

	model, cmd = m.updateListView(tea.KeyPressMsg{Code: 'r', Mod: tea.ModAlt})
	require.NotNil(t, cmd)
	altModel, ok := model.(tuiModel)
	require.True(t, ok)

	require.Empty(t, altModel.confirmAction)
	require.Empty(t, altModel.confirmPrompt)
	require.Nil(t, altModel.confirmCmd)
}

func TestCopilotReviewShortcut(t *testing.T) {
	for _, view := range []tuiView{tuiViewList, tuiViewDetail} {
		t.Run(fmt.Sprint(view), func(t *testing.T) {
			pr := prtest.PR(1)
			m := actionViewTestModel(view, pr)
			pending, release := holdTUIRequest()
			defer release()
			m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost &&
					req.URL.Path == "/repos/owner/repo/pulls/1/requested_reviewers" {
					<-pending
					return githubtest.JSONResponse(req, http.StatusCreated, `{}`), nil
				}
				if req.URL.Path == "/repos/owner/repo/pulls/1" {
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						`{"body":"Updated review details"}`,
					), nil
				}
				return githubtest.JSONResponse(req, http.StatusOK, `[]`), nil
			})
			h := newTUIHarness(t, m)
			h.Key("ctrl+r").
				Wait("Requesting Copilot review " + pr.Ref()).
				AssertNot("Request Copilot review for")
			release()
			if view == tuiViewDetail {
				h.Wait("Updated review details")
			} else {
				h.Wait("Copilot review requested " + pr.Ref())
			}
		})
	}
}

func TestUpdateListViewCtrlRMultiplePRsRequiresConfirm(t *testing.T) {
	h := newTUIHarness(t, listTUIModel(prtest.PR(1), prtest.PR(2)))
	h.Key("shift+down").
		Wait("❯ 2 ").
		Key("ctrl+r").
		Wait("Request Copilot review for 2 PRs?").
		Assert([]string{"Yes", "No"})
	h.KeyEsc().WaitNot("Request Copilot review").Assert("❯ 2 ")
}

func TestUpdateDiffViewRLaunchesAIReview(t *testing.T) {
	if !xos.IsDarwin() {
		t.Skip("AI review requires macOS")
	}
	t.Setenv(herdrEnvVar, "")
	t.Setenv("TERM_PROGRAM", "ghostty")
	pr := testReviewPullRequest()
	h := newTUIHarness(t, actionViewTestModel(tuiViewDiff, pr))
	h.Key("r").Wait("Launch AI review for " + pr.Ref() + "?").Assert("Provider")
	h.KeyEsc().WaitNot("Launch AI review").Assert("+change")
}

func TestRenderHelpOverlayIncludesAltRReviewShortcut(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WT_SESSION", "")
	t.Setenv(herdrEnvVar, "")
	t.Setenv("TERM_PROGRAM", "ghostty")
	m := listTUIModel(testReviewPullRequest())
	m.width, m.height = 120, 40
	h := newTUIHarness(t, m)
	h.Key("?").Wait("shift+↕  Extend selection")
	if xos.IsDarwin() {
		h.Assert([]string{
			"D  Toggle draft                          r  Launch AI review ",
			"m  Merge/Automerge PRs               alt+r  Launch AI review (no confirm)",
			"shift+↕  Extend selection                      s  Send to Slack",
			"A  Approve/Merge PRs                   t/T  Cycle time presets",
			"alt+a  Toggle approval (no confirm)     ctrl+x  Clear all presets",
		})
	} else {
		h.AssertNot("Launch AI review")
	}
}

func TestInlineHelpKeyEmbedsModifiedSingleLetterShortcut(t *testing.T) {
	m := tuiModel{styles: newTuiStyles()}

	rendered, ok := key.Inline(
		"alt+c",
		"copy",
		m.styles.helpKey,
		m.styles.helpText,
	)

	require.True(t, ok)
	require.Equal(
		t,
		m.styles.helpKey.Render("alt+")+
			m.styles.helpKey.Render("c")+
			m.styles.helpText.Render("opy"),
		rendered,
	)
	require.Equal(t, "alt+copy", ansi.Strip(rendered))
}

func TestInlineHelpKeyEmbedsModifiedCtrlShiftChord(t *testing.T) {
	m := tuiModel{styles: newTuiStyles()}

	rendered, ok := key.Inline(
		"ctrl+shift+t",
		"toggle",
		m.styles.helpKey,
		m.styles.helpText,
	)

	require.True(t, ok)
	require.Equal(
		t,
		m.styles.helpKey.Render("ctrl+shift+")+
			m.styles.helpKey.Render("t")+
			m.styles.helpText.Render("oggle"),
		rendered,
	)
	require.Equal(t, "ctrl+shift+toggle", ansi.Strip(rendered))
}

func TestDoPasteRoutesToFocusedReviewPrompt(t *testing.T) {
	m := listTUIModel(testReviewPullRequest())
	m.width, m.height = 120, 40
	m = m.prepareAIReviewConfirm(testReviewPullRequest(), 0)
	m.confirmInputValue = ""
	m.syncConfirmDialog()
	h := newTUIHarness(t, m)
	h.Key("tab", reel.Repeat(len(m.confirmOptions))).Paste("line one\nline two")
	first := h.Locate(reel.Contains("line one"))
	second := h.Locate(reel.Contains("line two"))
	require.Equal(t, first.Y+1, second.Y)
	require.Equal(t, first.X, second.X)
}

func TestDoPasteRoutesToFocusedFilter(t *testing.T) {
	alpha, beta := prtest.PR(1), prtest.PR(2)
	alpha.Title, beta.Title = "alpha", "beta"
	h := newTUIHarness(t, listTUIModel(alpha, beta))
	h.Wait([]string{"alpha", "beta"}).Key("/").Paste("beta")
	h.WaitNot("alpha").Assert("❯ 1  beta")
}

func TestRenderHelpOverlayAlignsExtendedSelectionKey(t *testing.T) {
	m := listTUIModel(testReviewPullRequest())
	m.width, m.height = 120, 40
	h := newTUIHarness(t, m)
	h.Key("?")
	space := h.Locate(reel.Contains("Toggle selection"))
	shift := h.Locate(reel.Contains("Extend selection"))
	require.Equal(t, space.X, shift.X)
}

func TestTuiTableRendererSuppressesIndexColumn(t *testing.T) {
	models := testModels()
	m := tuiModel{
		p:     testPRL,
		cli:   &cli.CLI{Author: &cli.CSVFlag{}},
		width: 120,
	}

	rt := m.tableRendererFor(len(models)).Render(models)

	require.NotEmpty(t, rt.Rows)
	display := ansi.Strip(rt.Rows[0].Display)
	require.Equal(t, "newest PR", display[:len("newest PR")])
}

func TestApplyModeReportSwitchesToGraphemeWidth(t *testing.T) {
	m := tuiModel{
		p:     render.New(),
		cli:   testCLI(),
		width: 120,
	}
	require.Equal(t, ansi.WcWidth, m.p.WidthMethod())

	m = m.applyModeReport(tea.ModeReportMsg{
		Mode:  cansi.ModeUnicodeCore,
		Value: cansi.ModeReset,
	})

	require.Equal(t, ansi.GraphemeWidth, m.p.WidthMethod())
}

func TestApplyModeReportIgnoresUnrecognizedMode(t *testing.T) {
	m := tuiModel{
		p:     render.New(),
		cli:   testCLI(),
		width: 120,
	}

	m = m.applyModeReport(tea.ModeReportMsg{
		Mode:  cansi.ModeUnicodeCore,
		Value: cansi.ModeNotRecognized,
	})
	m = m.applyModeReport(tea.ModeReportMsg{
		Mode:  cansi.ModeSynchronizedOutput,
		Value: cansi.ModeSet,
	})

	require.Equal(t, ansi.WcWidth, m.p.WidthMethod())
}

func TestRerenderShowsEstimatedHeaderWithoutRows(t *testing.T) {
	m := tuiModel{
		p:     testPRL,
		cli:   testCLI(),
		width: 120,
	}

	header, rows, colWidths := m.rerender()
	renderer := m.tableRendererFor(len(m.items))

	titleIdx := -1
	for i, col := range renderer.Columns() {
		if col.Name == constant.ColTitle {
			titleIdx = i
			break
		}
	}

	require.Empty(t, rows)
	require.NotEmpty(t, colWidths)
	require.NotEqual(t, -1, titleIdx)
	require.Equal(
		t,
		"TITLE                           PR                    STATUS    REASON        CREATED  UPDATED",
		ansi.Strip(header),
	)
	require.GreaterOrEqual(t, colWidths[titleIdx], render.ColumnWidthEstimate[constant.ColTitle])
}

func TestHeaderSortUsesDisplayedColumns(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := numberedListTestModel(48)
	m.tty = true
	m.cli.Columns.Values = []string{constant.ColTitle, constant.ColRef, constant.ColNumber}
	for i := range m.items {
		m.items[i].Title = strings.Repeat("x", 80)
	}
	m.applyWindowSize(52, 20)
	m.ensureScreen()
	painted := m.View()
	frame := m.screen.root.Frame()
	body, ok := frame.Rect(prListID)
	require.True(t, ok)
	require.Less(t, body.Max.X, m.width)
	ref, ok := frame.Rect(
		sortHeaderID(slices.Index(m.sortColumns, constant.ColRef), constant.ColRef),
	)
	require.True(t, ok)
	click := tea.MouseClickMsg{X: body.Max.X, Y: 0, Button: tea.MouseLeft}
	m, _ = updateModel(t, m, click)
	require.Empty(t, m.sortColumn)

	// The resize has arrived, but the user can still see the narrow header.
	m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 20})
	m.View()
	click.X = ref.Min.X
	painted.OnMouse(click)
	m, _ = updateModel(t, m, click)
	require.Equal(t, constant.ColRef, m.sortColumn)
	m.View()
	require.Equal(
		t,
		sortHeaderID(slices.Index(m.sortColumns, constant.ColTitle), constant.ColTitle),
		hitID(m.screen.root, click.X, click.Y),
	)
	m, _ = updateModel(t, m, click)
	require.Equal(t, constant.ColTitle, m.sortColumn)

	m.applyWindowSize(180, 20)
	m.View()
	last, ok := m.screen.root.Frame().
		Rect(sortHeaderID(slices.Index(m.sortColumns, constant.ColNumber), constant.ColNumber))
	require.True(t, ok)
	click.X = last.Min.X + m.colWidths[len(m.colWidths)-1]
	require.Less(t, click.X, m.width)
	m, _ = updateModel(t, m, click)
	require.Equal(t, constant.ColTitle, m.sortColumn)
}

func TestRowClickUsesDisplayedPR(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	first, middle, last := prtest.PR(1), prtest.PR(2), prtest.PR(3)
	first.Title, middle.Title, last.Title = "First", "Middle", "Last"
	m := listTUIModel(first, middle, last)
	m.applyWindowSize(100, 20)
	m.cursor = 1
	m.ensureScreen()
	painted := m.View()
	body, ok := m.screen.root.Frame().Rect(prListID)
	require.True(t, ok)
	want := m.rowKeyAt(m.listLines()[0].row)
	items := render.BuildPRRowModels([]github.PullRequest{last, middle, first}, "", nil)
	m, _ = updateModel(t, m, refreshResultMsg{items: items})
	require.NotEqual(t, want, m.rowKeyAt(m.listLines()[0].row))
	require.NotEqual(t, want, m.rowKeyAt(m.cursor))
	// Bubble Tea builds this view after Update but can receive the click
	// before flushing it. The renderer calls the previously painted view.
	require.NotEqual(t, painted.Content, m.View().Content)
	click := tea.MouseClickMsg{X: body.Min.X, Y: body.Min.Y, Button: tea.MouseLeft}
	painted.OnMouse(click)
	m, _ = updateModel(t, m, click)
	require.Equal(t, want, m.rowKeyAt(m.cursor))
}

func TestClosedDialogClickDoesNotSelectUnderlyingRow(t *testing.T) {
	m := screenRegressionModel(t, 90, 30)
	body, ok := m.screen.root.Frame().Rect(prListID)
	require.True(t, ok)
	m.cursor = 5
	m.openOptions()
	painted := m.View()
	m, _ = pressKey(t, m, "esc")
	require.False(t, m.showOptions)
	m.View()
	click := tea.MouseClickMsg{X: body.Min.X, Y: body.Min.Y, Button: tea.MouseLeft}
	painted.OnMouse(click)
	m, _ = updateModel(t, m, click)
	require.Equal(t, 5, m.cursor)
}

func TestDoubleClickOpensOnlyTheClickedPR(t *testing.T) {
	for _, row := range []int{0, 2} {
		t.Run(fmt.Sprintf("row %d", row), func(t *testing.T) {
			m := listTUIModel(prtest.PR(1), prtest.PR(2), prtest.PR(3))
			m.applyWindowSize(100, 20)
			m.ensureScreen().root = bloom.New(
				bloom.WithClock(func() time.Time { return time.Unix(1, 0) }),
			)
			m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeySpace})
			m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
			m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeySpace})
			selected := github.PRKeys{m.rowKeyAt(0): true, m.rowKeyAt(1): true}
			require.Equal(t, selected, m.selected)
			m.View()
			body, ok := m.screen.root.Frame().Rect(prListID)
			require.True(t, ok)
			want := m.rowKeyAt(row)
			click := func() {
				press := tea.MouseClickMsg{
					X:      body.Min.X + 3,
					Y:      body.Min.Y + row,
					Button: tea.MouseLeft,
				}
				m, _ = updateModel(t, m, press)
				m.View()
				m, _ = updateModel(t, m, tea.MouseReleaseMsg(press))
				m.View()
			}
			click()
			require.Equal(t, row, m.cursor)
			require.False(t, m.detailLoading)
			click()
			require.Equal(t, want, m.detailAwaitKey)
			require.Equal(t, github.PRKeys{want: true}, m.detailInFlight)
			m, _ = updateModel(t, m, detailFetchedMsg{
				key: want, reviewVersion: m.reviewVersion(m.rows[row].Item.PR),
			})
			require.Equal(t, tuiViewDetail, m.view)
			require.Equal(t, want, m.detailKey)
			require.Equal(t, selected, m.selected)
			m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
			require.Equal(t, tuiViewList, m.view)
			require.Equal(t, selected, m.selected)
		})
	}
}

func TestDoubleClickBlursFilter(t *testing.T) {
	m := listTUIModel(prtest.PR(1), prtest.PR(2))
	m.applyWindowSize(100, 20)
	m.ensureScreen().root = bloom.New(bloom.WithClock(func() time.Time { return time.Unix(1, 0) }))
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: '/', Text: "/"})
	require.True(t, m.filterInput.Focused())
	m.View()
	body, ok := m.screen.root.Frame().Rect(prListID)
	require.True(t, ok)
	press := tea.MouseClickMsg{X: body.Min.X + 3, Y: body.Min.Y, Button: tea.MouseLeft}
	for range 2 {
		m, _ = updateModel(t, m, press)
		m.View()
		m, _ = updateModel(t, m, tea.MouseReleaseMsg(press))
		m.View()
	}
	want := m.rowKeyAt(0)
	require.Equal(t, want, m.detailAwaitKey)
	require.False(t, m.filterInput.Focused())
	m, _ = updateModel(t, m, detailFetchedMsg{
		key: want, reviewVersion: m.reviewVersion(m.rows[0].Item.PR),
	})
	require.Equal(t, tuiViewDetail, m.view)
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	require.True(t, m.quitting)
}

func TestDoubleClickDoesNotFollowAReplacedRow(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := listTUIModel(first, second)
	m.applyWindowSize(100, 20)
	m.ensureScreen().root = bloom.New(bloom.WithClock(func() time.Time { return time.Unix(1, 0) }))
	m.View()
	body, ok := m.screen.root.Frame().Rect(prListID)
	require.True(t, ok)
	press := tea.MouseClickMsg{X: body.Min.X, Y: body.Min.Y, Button: tea.MouseLeft}
	m, _ = updateModel(t, m, press)
	m, _ = updateModel(t, m, tea.MouseReleaseMsg(press))
	original := m.rowKeyAt(m.cursor)
	m, _ = updateModel(
		t,
		m,
		refreshResultMsg{
			items: render.BuildPRRowModels([]github.PullRequest{second, first}, "", nil),
		},
	)
	m.View()
	m, _ = updateModel(t, m, press)
	m, _ = updateModel(t, m, tea.MouseReleaseMsg(press))
	require.NotEqual(t, original, m.rowKeyAt(m.cursor))
	require.False(t, m.detailLoading)
}

func TestHeaderSortWithRepeatedColumn(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := numberedListTestModel(5)
	m.tty = true
	m.cli.Columns.Values = []string{constant.ColTitle, constant.ColTitle}
	m.applyWindowSize(100, 20)
	m.ensureScreen()
	for i := range 2 {
		m.View()
		rect, ok := m.screen.root.Frame().Rect(sortHeaderID(i, constant.ColTitle))
		require.True(t, ok)
		m, _ = updateModel(
			t,
			m,
			tea.MouseClickMsg{X: rect.Min.X, Y: rect.Min.Y, Button: tea.MouseLeft},
		)
		require.Equal(t, constant.ColTitle, m.sortColumn)
		require.Equal(t, i == 0, m.sortAsc)
	}
}

func TestRefreshResultClearsRowsButKeepsHeader(t *testing.T) {
	items := testModels()[:1]
	renderer := testPRL.NewTableRendererWidth(testCLI(), true, 120, table.WithShowIndex(false))
	rt := renderer.Render(items)

	m := tuiModel{
		items:       items,
		rows:        rt.Rows,
		header:      rt.Header,
		colWidths:   rt.ColWidths,
		width:       120,
		styles:      newTuiStyles(),
		filterInput: textinput.New(),
		selected:    make(github.PRKeys),
		p:           testPRL,
		cli:         testCLI(),
	}

	model, cmd := m.Update(refreshResultMsg{})

	require.Nil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Empty(t, bm.items)
	require.Empty(t, bm.rows)
	require.Equal(
		t,
		"TITLE                           PR                    STATUS    REASON        CREATED  UPDATED",
		ansi.Strip(bm.header),
	)
	require.NotEmpty(t, bm.colWidths)
}

func TestViewListShowsRefreshingHeaderWithoutRows(t *testing.T) {
	m := listTUIModel()
	m.cli.Columns.Values = nil
	m.width, m.height = 120, 12
	m.spinner, m.refreshing = spinner{frames: []string{"*"}}, true
	want := "*    TITLE                           PR                    STATUS    REASON        CREATED  UPDATED"
	h := newTUIHarness(t, m)
	require.Zero(t, h.Locate(reel.Contains(want)).Y)
}

func TestViewListNumbersVisibleRows(t *testing.T) {
	first, second, third := prtest.PR(1), prtest.PR(2), prtest.PR(3)
	first.Title, second.Title, third.Title = "alpha", "beta", "gamma"
	m := listTUIModel(first, second, third)
	m.sortColumn, m.sortAsc = constant.ColTitle, true
	h := newTUIHarness(t, m)
	h.Wait("❯ 1  alpha").Assert("  2  beta")
	h.Key("/").Paste("eta").Key("enter").Wait("❯ 1  beta").
		Assert("/> eta").AssertNot([]string{first.Title, third.Title})
}

func TestViewListFilterIndicatorIsLeftClamped(t *testing.T) {
	m := listTUIModel()
	m.height = 12
	m.cli.NoBot, m.cli.State = false, constant.ValueClosed
	line := strings.Repeat("─", 38) + "┤ state:closed │ All Time ▾ │ All PRs ▾ ├─"
	h := newTUIHarness(t, m)
	require.Zero(t, h.Locate(reel.Contains(line)).X)
}

func TestListRangeSelection(t *testing.T) {
	for _, tc := range []struct {
		name       string
		start      int
		key        string
		cursor     string
		selected   []string
		unselected string
	}{
		{"extend down", 0, "shift+down", "2", []string{"1", "2"}, "3"},
		{"extend up", 2, "shift+up", "2", []string{"2", "3"}, "1"},
		{"at top", 0, "shift+up", "1", []string{"1"}, "2"},
		{"at bottom", 2, "shift+down", "3", []string{"3"}, "2"},
		{"space", 1, "space", "2", []string{"2"}, "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := numberedListTestModel(3)
			m.cursor = tc.start
			h := newTUIHarness(t, m)
			h.Key(tc.key).Wait("❯ " + tc.cursor + " ")
			for _, label := range tc.selected {
				waitListSelection(t, h, label, true)
			}
			waitListSelection(t, h, tc.unselected, false)
		})
	}
}

func TestListRangeSelectionSurvivesRepeatedAndReversedMovement(t *testing.T) {
	h := newTUIHarness(t, numberedListTestModel(2))
	h.Key("shift+down").Wait("❯ 2 ")
	waitListSelection(t, h, "1", true)
	waitListSelection(t, h, "2", true)
	h.Key("shift+down").KeyUp().Wait("❯ 1 ")
	waitListSelection(t, h, "1", true)
	waitListSelection(t, h, "2", true)
	h.Key("shift+down").Wait("❯ 2 ").Key("shift+up").Wait("❯ 1 ")
	waitListSelection(t, h, "1", true)
	waitListSelection(t, h, "2", true)
}

func TestListNumericJumps(t *testing.T) {
	h := newTUIHarness(t, numberedListTestModel(15))
	h.Key("2").Wait("❯ 2 ").Assert("  1 ")
	h.Key("1").Key("5").Wait("❯ 15 ")
	h.Key("1").Wait("❯ 1 ")
}

func TestRefreshTickIgnoresStaleAndInFlight(t *testing.T) {
	m := tuiModel{
		autoRefresh:     true,
		refreshID:       1,
		view:            tuiViewDetail,
		lastInteraction: time.Now(),
		lastRefreshAt:   time.Now(),
	}

	model, cmd := m.updateDetailView(tea.KeyPressMsg{Code: tea.KeyEsc})

	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, 2, bm.refreshID)

	model, cmd = bm.Update(refreshTickMsg{id: 1})
	require.Nil(t, cmd)
	bm, ok = model.(tuiModel)
	require.True(t, ok)
	require.False(t, bm.refreshing)

	bm.refreshing = true
	model, cmd = bm.Update(refreshTickMsg{id: bm.refreshID})
	require.Nil(t, cmd)
	bm, ok = model.(tuiModel)
	require.True(t, ok)
	require.True(t, bm.refreshing)
}

func TestExitDetailViewReschedulesWhenRefreshNotDue(t *testing.T) {
	pr := testReviewPullRequest()
	key := github.MakePRKey(pr)
	m := tuiModel{
		rows:            []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		items:           []render.PRRowModel{{PR: pr}},
		view:            tuiViewDetail,
		detailKey:       key,
		detailLines:     []string{"line"},
		autoRefresh:     true,
		lastInteraction: time.Now(),
		lastRefreshAt:   time.Now(),
	}

	model, cmd := m.updateDetailView(tea.KeyPressMsg{Code: tea.KeyEsc})

	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, tuiViewList, bm.view)
	require.Equal(t, github.PRKey(""), bm.detailKey)
	require.False(t, bm.refreshing)
	require.Equal(t, 1, bm.detailRefreshID)
	require.Equal(t, 1, bm.refreshID)
}

func TestExitDetailViewStartsImmediateRefreshWhenDue(t *testing.T) {
	pr := testReviewPullRequest()
	key := github.MakePRKey(pr)
	m := tuiModel{
		rows:            []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		items:           []render.PRRowModel{{PR: pr}},
		view:            tuiViewDetail,
		detailKey:       key,
		detailLines:     []string{"line"},
		autoRefresh:     true,
		lastInteraction: time.Now(),
		lastRefreshAt:   time.Now().Add(-2 * watchMaxInterval),
	}

	model, cmd := m.updateDetailView(tea.KeyPressMsg{Code: tea.KeyEsc})

	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, tuiViewList, bm.view)
	require.Equal(t, github.PRKey(""), bm.detailKey)
	require.True(t, bm.refreshing)
	require.Equal(t, 1, bm.detailRefreshID)
	require.Equal(t, 1, bm.refreshID)
}

func TestStaleDetailRefreshCompletionIgnoredAfterExitAndReopen(t *testing.T) {
	pr := testReviewPullRequest()
	key := github.MakePRKey(pr)
	m := tuiModel{
		rows:      []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		items:     []render.PRRowModel{{PR: pr}},
		view:      tuiViewDetail,
		detailKey: key,
		detail: action.PRDetail{
			Checks: []action.PRCheck{{Name: "build", Status: github.CIStatusPending}},
		},
		detailLines:     []string{"old"},
		autoRefresh:     true,
		lastInteraction: time.Now(),
		lastRefreshAt:   time.Now(),
	}

	model, _ := m.updateDetailView(tea.KeyPressMsg{Code: tea.KeyEsc})
	bm, ok := model.(tuiModel)
	require.True(t, ok)

	bm.view = tuiViewDetail
	bm.detailKey = key
	bm.detail = action.PRDetail{
		Checks: []action.PRCheck{{Name: "build", Status: github.CIStatusPending}},
	}
	bm.detailLines = []string{"old"}

	model, cmd := bm.Update(detailChecksRefreshedMsg{
		id:  0,
		key: key,
		checks: []action.PRCheck{{
			Name:       "build",
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIStatusSuccess,
		}},
	})

	require.Nil(t, cmd)
	after, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, github.CIStatusPending, after.detail.Checks[0].Status)
}

func TestDetailApproveUsesImmediateRefreshPathWhenDue(t *testing.T) {
	pr := testReviewPullRequest()
	pr.State = constant.ValueOpen
	key := github.MakePRKey(pr)
	m := tuiModel{
		rows:            []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		items:           []render.PRRowModel{{PR: pr}},
		view:            tuiViewDetail,
		detailKey:       key,
		detailLines:     []string{"line"},
		actions:         &action.Runner{},
		autoRefresh:     true,
		lastInteraction: time.Now(),
		lastRefreshAt:   time.Now().Add(-2 * watchMaxInterval),
	}

	model, cmd := m.updateDetailView(tea.KeyPressMsg{Code: 'a', Text: "a"})

	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, tuiViewList, bm.view)
	require.Equal(t, tuiActionApprove, bm.confirmAction)
	require.True(t, bm.refreshing)
	require.Equal(t, github.PRKey(""), bm.detailKey)
}

func TestExitDiffViewStartsImmediateRefreshWhenDue(t *testing.T) {
	pr := testReviewPullRequest()
	m := tuiModel{
		rows:            []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		items:           []render.PRRowModel{{PR: pr}},
		view:            tuiViewDiff,
		diffKey:         github.MakePRKey(pr),
		diff:            "diff",
		autoRefresh:     true,
		lastInteraction: time.Now(),
		lastRefreshAt:   time.Now().Add(-2 * watchMaxInterval),
	}

	model, cmd := m.updateDiffView(tea.KeyPressMsg{Code: tea.KeyEsc})

	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, tuiViewList, bm.view)
	require.True(t, bm.refreshing)
	require.Equal(t, github.PRKey(""), bm.diffKey)
}

func TestDetailViewReviewAndStatusIcons(t *testing.T) {
	for _, tc := range []struct {
		mode                  config.IconMode
		state, review, status string
	}{
		{config.IconUnicode, "", "🤖 Copilot", "Unknown"},
		{config.IconNerd, constant.ValueMerged, " Copilot", " Merged"},
	} {
		t.Run(tc.mode.String(), func(t *testing.T) {
			previous := render.ActiveIcons
			render.UseIcons(render.IconsFor(tc.mode))
			t.Cleanup(func() { render.UseIcons(previous) })
			pr := testReviewPullRequest()
			pr.Title, pr.Author.Login, pr.State = "Update list", "reviewer", tc.state
			m := actionViewTestModel(tuiViewDetail, pr)
			m.width = 80
			m.resolver = author.NewResolver(m.cfg)
			m.detail.Reviews = []action.PRReview{
				{User: constant.CopilotReviewer, State: "COMMENTED"},
			}
			h := newTUIHarness(t, m)
			top := h.Locate(reel.Contains("Overview"))
			lines := strings.Split(
				h.Wait(tc.review).Assert("No description provided.").View(),
				constant.Newline,
			)
			for i, want := range []string{
				"Overview", "", "    Title: Update list", "   Author: @reviewer", "      URL: " + pr.URL,
				"  Reviews: " + tc.review, "   Status: " + tc.status, "", "No description provided.",
			} {
				require.Equal(t, want, strings.TrimRight(lines[top.Y+i], " "))
			}
		})
	}
}

func TestRenderReviewIconStylesApprovalGreen(t *testing.T) {
	previous := render.ActiveIcons
	render.UseIcons(render.IconsFor(config.IconNerd))
	t.Cleanup(func() { render.UseIcons(previous) })

	require.Equal(
		t,
		render.StyleOK.Render("\u2714"),
		renderReviewIcon(action.PRReview{State: constant.ReviewApproved}),
	)
}

func TestRenderReviewIconKeepsUnicodeApproval(t *testing.T) {
	previous := render.ActiveIcons
	render.UseIcons(render.IconsFor(config.IconUnicode))
	t.Cleanup(func() { render.UseIcons(previous) })

	require.Equal(
		t,
		"✅",
		renderReviewIcon(action.PRReview{State: constant.ReviewApproved}),
	)
}

func TestDetailFetchReplacesUnknownListStatus(t *testing.T) {
	pr := testReviewPullRequest()
	pr.State = constant.ValueOpen
	pr.MergeStatus = github.MergeStatusUnknown
	status := github.MergeStatusReady
	m := tuiModel{
		items: []render.PRRowModel{{PR: pr, MergeStatus: github.MergeStatusUnknown}},
		rows: []render.TableRow{
			{Item: render.PRRowModel{PR: pr, MergeStatus: github.MergeStatusUnknown}},
		},
		detailKey: github.MakePRKey(pr),
		p:         testPRL,
		resolver:  author.NewResolver(&config.Config{}),
		width:     80,
	}

	m.confirmed = newConfirmedPRList(m.items)
	m.applyDetailMergeStatus(github.MakePRKey(pr), &status)

	require.Equal(t, github.MergeStatusReady, m.rows[0].Item.PR.MergeStatus)
	require.Equal(t, github.MergeStatusReady, m.items[0].PR.MergeStatus)
	rendered := ansi.Strip(strings.Join(m.renderDetailContent(), constant.Newline))
	require.Equal(
		t,
		"Overview\n\n    Title: \n   Author: @\n      URL: https://github.com/owner/repo/pull/42\n"+
			"   Status: Ready to merge\n\nNo description provided.",
		rendered,
	)
}

func TestRenderDetailStatusUsesGitHubPillsInNerdMode(t *testing.T) {
	previous := render.ActiveIcons
	render.UseIcons(render.IconsFor(config.IconNerd))
	t.Cleanup(func() { render.UseIcons(previous) })

	tests := []struct {
		name       string
		pr         github.PullRequest
		label      string
		glyph      string
		background color.Color
	}{
		{
			"draft",
			github.PullRequest{State: constant.ValueOpen, IsDraft: true},
			"Draft",
			render.ActiveIcons.StatusDraft,
			render.ColorGitHubDraft,
		},
		{
			"merged",
			github.PullRequest{State: constant.ValueMerged},
			"Merged",
			render.ActiveIcons.StatusMerged,
			render.ColorGitHubDone,
		},
		{
			"closed",
			github.PullRequest{State: constant.ValueClosed},
			"Closed",
			render.ActiveIcons.StatusClosed,
			render.ColorGitHubClosed,
		},
		{
			"ready",
			github.PullRequest{State: constant.ValueOpen, MergeStatus: github.MergeStatusReady},
			"Ready to merge",
			render.ActiveIcons.StatusReady,
			render.ColorGitHubOpen,
		},
		{
			"ci pending",
			github.PullRequest{State: constant.ValueOpen, MergeStatus: github.MergeStatusCIPending},
			"CI pending",
			render.ActiveIcons.StatusCIPending,
			render.ColorGitHubAttention,
		},
		{
			"ci failed",
			github.PullRequest{State: constant.ValueOpen, MergeStatus: github.MergeStatusCIFailed},
			"CI failed",
			render.ActiveIcons.StatusCIFailed,
			render.ColorGitHubClosed,
		},
		{
			"needs review",
			github.PullRequest{State: constant.ValueOpen, MergeStatus: github.MergeStatusBlocked},
			"Needs review",
			render.ActiveIcons.StatusNeedsReview,
			render.ColorGitHubAttention,
		},
		{
			"changes requested",
			github.PullRequest{
				State: constant.ValueOpen, MergeStatus: github.MergeStatusBlocked,
				ReviewDecision: constant.ReviewChanges, ReviewDecisionLoaded: true,
			},
			"Changes requested",
			"",
			render.ColorGitHubClosed,
		},
		{
			"conflict",
			github.PullRequest{State: constant.ValueOpen, MergeStatus: github.MergeStatusConflict},
			"Merge conflicts",
			render.ActiveIcons.StatusConflict,
			render.ColorGitHubClosed,
		},
		{
			constant.ValueUnknown,
			github.PullRequest{},
			"Unknown",
			render.ActiveIcons.StatusUnknown,
			render.ColorGitHubDraft,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := lg.NewStyle().
				Foreground(render.ColorGitHubOnEmphasis).
				Background(tt.background).
				Bold(true).
				Render(statusPrefix(tt.glyph) + tt.label)
			want := pillWrap(body, tt.background, false)
			require.Equal(t, want, (tuiModel{}).renderDetailStatus(tt.pr))
		})
	}
}

func TestRenderDetailStatusKeepsUnicodeLabelsPlain(t *testing.T) {
	previous := render.ActiveIcons
	render.UseIcons(render.IconsFor(config.IconUnicode))
	t.Cleanup(func() { render.UseIcons(previous) })

	require.Equal(
		t,
		render.StyleClosed.Render("Closed"),
		(tuiModel{}).renderDetailStatus(github.PullRequest{State: constant.ValueClosed}),
	)
}

func TestRenderDetailContentStylesCheckIcons(t *testing.T) {
	previous := render.ActiveIcons
	render.UseIcons(render.IconsFor(config.IconNerd))
	t.Cleanup(func() { render.UseIcons(previous) })

	pr := testReviewPullRequest()
	pr.Author.Login = "alice"
	checks := []action.PRCheck{
		{Name: "pending", Status: github.CIStatusPending},
		{
			Name:       "success",
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIStatusSuccess,
			Duration:   5 * time.Second,
		},
		{Name: "failure", Status: action.CIStatusCompleted, Conclusion: github.CIStatusFailure},
		{
			Name:       github.CIConclusionCancelled,
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIConclusionCancelled,
		},
		{
			Name:       github.CIConclusionSkipped,
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIConclusionSkipped,
		},
		{
			Name:       "timed out",
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIConclusionTimedOut,
		},
		{
			Name:       "action required",
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIConclusionActionRequired,
		},
		{
			Name:       github.CIConclusionNeutral,
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIConclusionNeutral,
		},
		{
			Name:       github.CIConclusionStale,
			Status:     action.CIStatusCompleted,
			Conclusion: github.CIConclusionStale,
		},
		{
			Name:       constant.ValueUnknown,
			Status:     action.CIStatusCompleted,
			Conclusion: constant.ValueUnknown,
		},
	}
	m := tuiModel{
		p:         testPRL,
		rows:      []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		detailKey: github.MakePRKey(pr),
		detail:    action.PRDetail{Checks: checks},
		resolver:  author.NewResolver(&config.Config{}),
		width:     80,
	}

	lines := m.renderDetailContent()
	want := []string{
		detailIndent + render.StyleWarning.Render(render.ActiveIcons.CIInProgress) + " pending",
		detailIndent + render.StyleOK.Render(
			render.ActiveIcons.Approved,
		) + " success " + render.StyleCheckDur.Render(
			"[5s]",
		),
		detailIndent + render.StyleDanger.Render(render.ActiveIcons.Rejected) + " failure",
		detailIndent + render.StyleDismiss.Render(render.ActiveIcons.Dismissed) + " cancelled",
		detailIndent + render.StyleDim.Render(render.ActiveIcons.CISkipped) + " skipped",
		detailIndent + render.StyleDanger.Render(render.ActiveIcons.CITimedOut) + " timed out",
		detailIndent + render.StyleWarning.Render(
			render.ActiveIcons.CIActionRequired,
		) + " action required",
		detailIndent + render.StyleDim.Render(render.ActiveIcons.CINeutral) + " neutral",
		detailIndent + render.StyleDim.Render(render.ActiveIcons.CIStale) + " stale",
		detailIndent + render.StyleDim.Render(render.ActiveIcons.CIUnknown) + " unknown",
	}
	require.Equal(t, want, lines[9:9+len(want)])
}

func TestViewDiffHandlesTinyViewport(t *testing.T) {
	m := diffTestModel(prtest.PR(1))
	m.width, m.height = 20, 2
	m.diff = "+small"
	h := newTUIHarness(t, m)
	h.Resize(80, 12).Wait("+small")
}

func TestUpdateDiffViewBottomUsesContentViewport(t *testing.T) {
	m := diffTestModel(prtest.PR(1))
	m.width, m.height = 250, 12
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %02d", i+1)
	}
	m.diff = strings.Join(lines, constant.Newline)
	h := newTUIHarness(t, m)
	h.Wait("1-8/20 (0%)").Assert([]string{"line 01", "line 08"}).AssertNot("line 09")
	slash := h.Locate(reel.Contains("1-8/20")).Offset(3, 0)
	style := cellStyle(h, slash)
	requireScreenColor(t, style.Fg, m.styles.statusOK.GetForeground())
	require.NotZero(t, style.Attrs&vt.AttrFaint)
	require.Zero(t, cellStyle(h, slash.Offset(-1, 0)).Attrs&vt.AttrFaint)
	require.Zero(t, cellStyle(h, slash.Offset(1, 0)).Attrs&vt.AttrFaint)
	h.Key("G").Wait("13-20/20 (100%)").Assert([]string{"line 13", "line 20"}).AssertNot("line 12")
	h.Key("g").Wait("1-8/20 (0%)").Assert("line 01")
}

func TestWrapDiffLinesCreatesStandaloneANSIWrappedRows(t *testing.T) {
	line := render.StyleDanger.Render("+abcdef")

	rows := layout.WrapLines(line, 4)

	require.Len(t, rows, 2)
	require.Equal(t, []string{"+abc", "def"}, []string{
		ansi.Strip(rows[0]),
		ansi.Strip(rows[1]),
	})
	require.LessOrEqual(t, lg.Width(rows[0]), 4)
	require.LessOrEqual(t, lg.Width(rows[1]), 4)
	require.Equal(t, "\x1b[", rows[1][:len("\x1b[")])
}

func TestWindowSizeMsgRewrapsDiffAndClampsScroll(t *testing.T) {
	m := diffTestModel(prtest.PR(1))
	m.width, m.height = 80, 8
	line := "+start " + strings.Repeat("0123456789", 28) + " end"
	m.diff = render.StyleDanger.Render(line)
	h := newTUIHarness(t, m)
	h.Wait("+start ").Key("G").Wait(" end").AssertNot("+start ")
	h.Resize(320, 12).Wait(line).AssertNot("100%")
}

func TestViewDiffShowsWrappedContinuationRows(t *testing.T) {
	// Pin launcher detection: the footer's "review" shortcut is gated on
	// hasAIReviewLauncher(), which is env- and platform-dependent.
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WT_SESSION", "")
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv(herdrEnvVar, "")
	t.Setenv("TERM_PROGRAM", "ghostty")
	m := diffTestModel(testReviewPullRequest())
	m.width, m.height, m.diffQueueTotal = 80, 8, 0
	m.diff = render.StyleDanger.Render("+" + strings.Repeat("a", 85))
	h := newTUIHarness(t, m)
	lines := strings.Split(h.Wait("+aaaa").View(), constant.Newline)
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	out := strings.Join(lines, constant.Newline)

	// The "review" shortcut only renders where an AI-review launcher
	// exists (darwin).
	footer := "comment  Close  open  alt+copy  slack  ctrl+r copilot  dismiss"
	if xos.IsDarwin() {
		footer = "comment  Close  open  alt+copy  slack  review  ctrl+r copilot  dismiss"
	}
	require.Equal(
		t,
		"owner/repo#42 »                                                          Unknown\n"+
			"────────────────────────────────────────────────────────────────────────────────\n"+
			"+aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"+
			"aaaaaaaa\n\n"+
			"────────────────────────────────────────────────────────────────────────────────\n"+
			" ↕ scroll  hard wrap  automerge  Draft  approve  Approve/merge  unsubscribe\n"+
			footer,
		out,
	)
}

func TestViewDiffFillsTerminalRectangle(t *testing.T) {
	pr := testReviewPullRequest()
	m := tuiModel{
		p:       testPRL,
		rows:    []render.TableRow{{Item: render.PRRowModel{PR: pr}}},
		diffKey: github.MakePRKey(pr),
		diff:    "+small",
		height:  8,
		width:   120,
		styles:  newTuiStyles(),
	}
	m.syncDiffView()

	assertRenderedFullScreen(t, m.viewDiff().Content, m.width, m.height)
}

func TestViewDetailFillsTerminalRectangle(t *testing.T) {
	m := tuiModel{
		detailLines: []string{"title", "body"},
		height:      8,
		width:       120,
		styles:      newTuiStyles(),
	}
	m.syncDetailView()

	assertRenderedFullScreen(t, m.viewDetail().Content, m.width, m.height)
}

func TestViewListDiffingStatusDoesNotAddFooterLines(t *testing.T) {
	for width := 20; width <= 120; width++ {
		t.Run(fmt.Sprintf("width_%d", width), func(t *testing.T) {
			base := tuiModel{
				header: "TITLE",
				rows: []render.TableRow{{
					Item:    render.PRRowModel{PR: testReviewPullRequest()},
					Display: "demo row",
				}},
				height:      8,
				width:       width,
				styles:      newTuiStyles(),
				filterInput: textinput.New(),
				selected:    make(github.PRKeys),
				p:           testPRL,
				cli:         testCLI(),
			}

			withStatus := base
			flashPending(&withStatus, statusDiffing, &withStatus.rows[0].Item.PR)

			baseLines := strings.Split(ansi.Strip(base.viewList().Content), constant.Newline)
			lines := strings.Split(ansi.Strip(withStatus.viewList().Content), constant.Newline)
			require.Len(t, lines, len(baseLines))
			for _, line := range lines {
				require.LessOrEqual(t, lg.Width(line), withStatus.width)
			}
		})
	}
}

func TestDiffViewportWrapsAndScrollsByRenderedRow(t *testing.T) {
	m := tuiModel{diff: "left\tright\n" + strings.Repeat("x", 40), width: 20, height: 6}
	m.syncDiffView()
	require.Equal(t, "left\tright", m.diffView.buffer.Text(0))
	require.Equal(t, 4, m.diffView.geometry().TotalRows)
	m.diffView.setOffset(1)
	require.Equal(t, 1, m.diffView.offset())
}

func TestTUIWheelFilterCoalescesMouseWheelInput(t *testing.T) {
	ch := make(chan tea.Msg, 1)
	sw := scrollwheel.New(resolveWheelTarget, func(msg tea.Msg) { ch <- msg },
		scrollwheel.WithDelay(time.Millisecond))
	defer sw.Stop()

	model := tuiModel{view: tuiViewDiff}

	require.Nil(t, sw.Filter(model, tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown})))
	require.Nil(t, sw.Filter(model, tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown})))

	select {
	case msg := <-ch:
		wm, ok := msg.(scrollwheel.Msg[wheelTarget])
		require.True(t, ok)
		require.Equal(t, wheelTargetDiff, wm.Target)
		require.Equal(t, 2, wm.Delta)
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timed out waiting for coalesced wheel message")
	}
}

func TestTUIWheelFilterPassesNonWheelMessages(t *testing.T) {
	sw := scrollwheel.New(resolveWheelTarget, nil, scrollwheel.WithDelay(time.Millisecond))
	defer sw.Stop()

	model := tuiModel{view: tuiViewDiff}
	key := tea.KeyPressMsg{}

	got := sw.Filter(model, key)

	require.Equal(t, key, got)
}

func TestDiffScrollbar(t *testing.T) {
	m := diffTestModel(testReviewPullRequest())
	const first, last = "+first line", "+last line"
	m.diff = first + constant.Newline + strings.Repeat(" context\n", 60) + last
	m.applyWindowSize(m.width, m.height)

	testViewportScrollbar(t, m, first, last)
}

func TestDetailScrollbar(t *testing.T) {
	pr := testReviewPullRequest()
	m := approvalTestModel("", pr)
	m.view = tuiViewDetail
	m.detailKey = github.MakePRKey(pr)
	m.resolver = &author.Resolver{}
	const last = "End of description."
	m.detail.Body = strings.Repeat("A paragraph.\n\n", 30) + last
	m.detailLines = m.renderDetailContent()
	m.syncDetailView()

	testViewportScrollbar(t, m, "Overview", last)
}

func TestScrollbarTrackClickJumpsConfirmViewport(t *testing.T) {
	m := listTUIModel(prtest.PR(1))
	m.confirmAction = tuiActionInfo
	m.confirmPrompt = "First message\n" + strings.Repeat("Message\n", 50) + "Last message"
	m.syncConfirmDialog()
	h := newTUIHarness(t, m)
	h.Wait("First message").AssertNot("Last message")
	h.Locate(reel.Contains("╵")).
		LeftClick().
		Wait("Last message").
		AssertNot("First message")
	h.Locate(reel.Contains("OK")).LeftClick().WaitNot("Last message")
}

func TestWrapDiffLinesExpandsTabs(t *testing.T) {
	rows := layout.WrapLines("a\tb", 80)

	require.Len(t, rows, 1)
	require.Equal(t, "a    b", ansi.Strip(rows[0]))
}

func TestSyncDetailViewExpandsTabs(t *testing.T) {
	m := tuiModel{
		detailLines: []string{"left\tright"},
		height:      5,
		width:       20,
		styles:      newTuiStyles(),
	}

	m.syncDetailView()

	out := ansi.Strip(m.detailView.snapshot())
	require.Equal(t, "left    right", strings.TrimSpace(out))
}

func TestFillViewToTerminalExpandsTabs(t *testing.T) {
	m := tuiModel{width: 12, height: 2}

	got := layout.Fill("left\tright", m.width, m.height)

	lines := strings.Split(got, constant.Newline)
	require.Len(t, lines, 2)
	require.Equal(t, "left    right", lines[0])
	require.Equal(t, 12, lg.Width(lines[1]))
}

func TestClosingLastVisibleRowKeepsCursorOnScreen(t *testing.T) {
	prs := make([]github.PullRequest, 5)
	for i := range prs {
		prs[i] = prtest.PR(i + 1)
		prs[i].Title = fmt.Sprintf("Change %d", i+1)
	}
	m := listTUIModel(prs...)
	m.height, m.sortColumn, m.sortAsc = 5, constant.ColTitle, true
	h := newTUIHarness(t, m)
	h.Key("G").Wait("❯ 5  Change 5").AssertNot("Change 4")
	h.SendProgram(actionMsg{key: github.MakePRKey(prs[4]), action: tuiActionClosed}).
		Wait("❯ 4  Change 4").AssertNot("Change 5")
}

func TestBatchActionFailuresSurfaceDetails(t *testing.T) {
	pr := prtest.PR(42)
	h := newTUIHarness(t, listTUIModel(pr))
	h.SendProgram(batchActionMsg{
		action: tuiActionApproved,
		count:  1,
		failed: 1,
		failures: []batchResult{
			{key: github.MakePRKey(pr), ref: pr.Ref(), url: pr.URL, err: errors.New("boom")},
		},
	}).Wait("Approve failed:").Assert(pr.Ref() + ": boom")
	h.Locate(reel.Contains("OK")).LeftClick().WaitNot("Approve failed:").Assert("❯ 1 ")
}

func TestMergeRefreshKeepsKeyedStateAcrossReorder(t *testing.T) {
	prA := testReviewPullRequest()
	prB := github.PullRequest{
		Number: 43,
		Repository: github.Repository{
			Name:          "repo",
			NameWithOwner: "owner/repo",
		},
	}
	oldRows := []render.TableRow{
		{Item: render.PRRowModel{PR: prA}},
		{Item: render.PRRowModel{PR: prB}},
	}
	newRows := []render.TableRow{
		{Item: render.PRRowModel{PR: prB}},
		{Item: render.PRRowModel{PR: prA}},
	}
	m := tuiModel{
		rows:        oldRows,
		items:       []render.PRRowModel{{PR: prA}, {PR: prB}},
		cursor:      1,
		height:      8,
		width:       80,
		styles:      newTuiStyles(),
		filterInput: textinput.New(),
		selected: github.PRKeys{
			github.MakePRKey(prB): true,
		},
		diffQueue: []github.PRKey{github.MakePRKey(prB)},
	}

	m.replaceListItems([]render.PRRowModel{{PR: prB}, {PR: prA}})
	bm := m.mergeRefresh(newRows)

	require.True(t, bm.selected[github.MakePRKey(prB)])
	require.Equal(t, 0, bm.cursor)
	require.Equal(t, []int{0, 1}, bm.visibleIndices())
	require.Equal(t, []github.PRKey{github.MakePRKey(prB)}, bm.diffQueue)
}

func TestParseFilterTerm(t *testing.T) {
	tests := []struct {
		input string
		want  filter.Term
	}{
		{"foo", filter.Term{Text: "foo"}},
		{"^foo", filter.Term{Text: "foo", Prefix: true}},
		{"foo$", filter.Term{Text: "foo", Suffix: true}},
		{"^foo$", filter.Term{Text: "foo", Prefix: true, Suffix: true}},
		{"!foo", filter.Term{Text: "foo", Negate: true}},
		{"!^foo", filter.Term{Text: "foo", Negate: true, Prefix: true}},
		{"!foo$", filter.Term{Text: "foo", Negate: true, Suffix: true}},
		{"!^foo$", filter.Term{Text: "foo", Negate: true, Prefix: true, Suffix: true}},
		{"Foo", filter.Term{Text: "Foo", Case: filter.CaseSensitive}},
		// Bare modifiers: flags set but empty text matches everything.
		{"^", filter.Term{Text: "", Prefix: true}},
		{"$", filter.Term{Text: "", Suffix: true}},
		{"!", filter.Term{Text: "", Negate: true}},
		{"!^", filter.Term{Text: "", Negate: true, Prefix: true}},
		{"!$", filter.Term{Text: "", Negate: true, Suffix: true}},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			require.Equal(t, tt.want, filter.Parse(tt.input))
		})
	}
}

func TestMatchesTerm(t *testing.T) {
	tests := []struct {
		name string
		text string
		term filter.Term
		want bool
	}{
		{"contains", "hello world", filter.Term{Text: "world"}, true},
		{"contains miss", "hello world", filter.Term{Text: "xyz"}, false},
		{"case insensitive", "Hello World", filter.Term{Text: "hello"}, true},
		{
			"case sensitive",
			"Hello World",
			filter.Term{Text: "Hello", Case: filter.CaseSensitive},
			true,
		},
		{
			"case sensitive miss",
			"hello world",
			filter.Term{Text: "Hello", Case: filter.CaseSensitive},
			false,
		},
		{"prefix", "hello world", filter.Term{Text: "hello", Prefix: true}, true},
		{"prefix miss", "hello world", filter.Term{Text: "world", Prefix: true}, false},
		{"suffix", "hello world", filter.Term{Text: "world", Suffix: true}, true},
		{"suffix miss", "hello world", filter.Term{Text: "hello", Suffix: true}, false},
		{"exact", "hello", filter.Term{Text: "hello", Prefix: true, Suffix: true}, true},
		{
			"exact miss",
			"hello world",
			filter.Term{Text: "hello", Prefix: true, Suffix: true},
			false,
		},
		{"negate", "hello world", filter.Term{Text: "xyz", Negate: true}, true},
		{"negate miss", "hello world", filter.Term{Text: "hello", Negate: true}, false},
		{
			"negate prefix",
			"hello world",
			filter.Term{Text: "world", Prefix: true, Negate: true},
			true,
		},
		{
			"negate suffix",
			"hello world",
			filter.Term{Text: "hello", Suffix: true, Negate: true},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, tt.term.Match(tt.text))
		})
	}
}

// --- Filter options overlay tests ---

func TestCurrentFilterValuesDefaultCLI(t *testing.T) {
	cli := testCLI()
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	// testCLI() Normalize sets NoBot=true (from Default.Bots=false),
	// so Bots is "hide" (index 1). Draft defaults to "show" (index 0), CI/Review default to "all",
	// and Archived defaults to "hide" (index 1).
	require.Equal(t, []int{0, 1, 0, 1, 1, 4, 5}, vals)
}

func TestCurrentFilterValuesMapsStateCorrectly(t *testing.T) {
	cli := testCLI()
	cli.State = "merged"
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	require.Equal(t, 2, vals[filterRowState]) // "merged" is index 2
}

func TestCurrentFilterValuesMapsCIFromAlias(t *testing.T) {
	cli := testCLI()
	cli.CI = "s" // alias for "success"
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	require.Equal(t, 0, vals[filterRowCI]) // "success" is index 0
}

func TestCurrentFilterValuesDraft(t *testing.T) {
	cli := testCLI()
	cli.Draft = new(false)
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	require.Equal(t, 1, vals[filterRowDraft]) // "hide" is index 1
}

func TestCurrentFilterValuesDraftTrueMapsToShow(t *testing.T) {
	cli := testCLI()
	cli.Draft = new(true)
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	require.Equal(t, 0, vals[filterRowDraft]) // "show" is index 0
}

func TestCurrentFilterValuesNoBots(t *testing.T) {
	cli := testCLI()
	cli.NoBot = true
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	require.Equal(t, 1, vals[filterRowBots]) // "hide" is index 1
}

func TestCurrentFilterValuesArchived(t *testing.T) {
	cli := testCLI()
	cli.Archived = true
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	require.Equal(t, 0, vals[filterRowArchived]) // "show" is index 0
}

func TestUpdateOptionsOverlayNavigation(t *testing.T) {
	h := newTUIHarness(t, filterClickTestModel())
	h.Key("j")
	waitFilterRow(h, filterRowStacks)
	h.Key("k").Key("k").Key("l")
	waitFilterRow(h, filterRowState)
	waitFilterChoice(t, h, filterRowState, constant.ValueClosed)
}

func TestUpdateOptionsOverlayChangeValue(t *testing.T) {
	h := newTUIHarness(t, filterClickTestModel())
	h.Key("l")
	waitFilterChoice(t, h, filterRowState, constant.ValueClosed)
	h.Key("h")
	waitFilterChoice(t, h, filterRowState, constant.ValueOpen)
}

func TestUpdateOptionsOverlaySpaceCyclesAndWraps(t *testing.T) {
	h := newTUIHarness(t, filterClickTestModel())
	for _, choice := range []string{constant.ValueClosed, constant.ValueMerged, constant.ValueReady, constant.ValueAll, constant.ValueOpen} {
		h.Key("space")
		waitFilterChoice(t, h, filterRowState, choice)
	}
}

func TestOptionsOverlayClosesWithExplicitFlags(t *testing.T) {
	m := filterClickTestModel()
	m.cli.StateExplicit, m.cli.DraftExplicit, m.cli.NoBotExplicit = true, true, true
	m.cli.ArchivedExplicit, m.cli.CIExplicit, m.cli.ReviewExplicit = true, true, true
	m.optionsPicker = m.newFilterPicker()
	h := newTUIHarness(t, m)
	for _, exit := range []string{"O", "q"} {
		h.Wait("enter apply").Key(exit).WaitNot("enter apply").Assert("Options").Key("O")
	}
}

func TestUpdateOptionsOverlayCLIRowsAreEditable(t *testing.T) {
	m := filterClickTestModel()
	m.cli.StateExplicit = true
	m.optionsPicker = m.newFilterPicker()
	h := newTUIHarness(t, m)
	h.Key("l")
	waitFilterChoice(t, h, filterRowState, constant.ValueClosed)
	h.KeyBackspace()
	waitFilterChoice(t, h, filterRowState, constant.ValueOpen)
}

func TestApplyFilterOptionsSavesOnlyChangedCLIRows(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")

	cli := testCLI()
	cli.State, cli.StateExplicit = constant.ValueMerged, true
	cli.Review, cli.ReviewExplicit = constant.ReviewFilterApproved, true
	m := tuiModel{
		showOptions: true,
		cli:         cli,
		cfg:         &config.Config{},
		styles:      newTuiStyles(),
	}
	m.optionsPicker = m.newFilterPicker()
	m.optionsPicker.Values[filterRowState] = filterChoiceIndex(filterRowState, constant.ValueClosed)

	model, _ := m.applyFilterOptions()
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, constant.ValueClosed, bm.cli.State)
	require.Equal(t, constant.ReviewFilterApproved, bm.cli.Review)
	require.Equal(t, constant.ValueClosed, bm.cfg.TUI.Filters.State)
	require.Empty(t, bm.cfg.TUI.Filters.Review, "an unchanged flag stays session-only")
}

func TestRenderOptionsOverlayCLIRowMatchesOtherRows(t *testing.T) {
	m := filterClickTestModel()
	m.cli.State, m.cli.StateExplicit = constant.ValueMerged, true
	m.optionsPicker = m.newFilterPicker()
	m.optionsPicker.Cursor = int(filterRowDraft)
	h := newTUIHarness(t, m)
	merged := cellStyle(h, filterChoiceButton(t, h, filterRowState, constant.ValueMerged))
	require.Equal(t, vt.AttrBold, merged.Attrs)
	requireScreenColor(t, merged.Fg, render.StyleTitle.GetForeground())
	open := cellStyle(h, filterChoiceButton(t, h, filterRowState, constant.ValueOpen))
	require.Equal(t, vt.AttrFaint, open.Attrs)
	requireScreenColor(t, open.Fg, m.styles.defaultChoice.GetForeground())
	closed := cellStyle(h, filterChoiceButton(t, h, filterRowState, constant.ValueClosed))
	require.Equal(t, vt.AttrFaint, closed.Attrs)
	require.Nil(t, closed.Fg.Color)
}

func TestRenderOptionsOverlayHighlightsActiveRow(t *testing.T) {
	m := filterClickTestModel()
	m.optionsPicker.Cursor = int(filterRowDraft)
	h := newTUIHarness(t, m)
	label := h.Locate(reel.Contains("Drafts  "))
	bg := cellStyle(h, label).Bg
	require.NotNil(t, bg.Color)
	require.Equal(t, bg, cellStyle(h, filterChoiceButton(t, h, filterRowDraft, tuiHelpShow)).Bg)
	require.Equal(
		t,
		bg,
		cellStyle(h, filterChoiceButton(t, h, filterRowDraft, valueHide).Offset(8, 0)).Bg,
	)
	inactive := cellStyle(h, h.Locate(reel.Contains("Stacks  "))).Bg
	require.Equal(t, cellStyle(h, h.Locate(reel.Contains("╭"))).Bg, inactive)
	require.NotEqual(t, bg, inactive)
}

func TestRenderOptionsOverlayStylesDefaultChoices(t *testing.T) {
	m := filterClickTestModel()
	h := newTUIHarness(t, m)
	open := filterChoiceButton(t, h, filterRowState, constant.ValueOpen)
	base := cellStyle(h, open)
	require.Equal(t, vt.AttrBold, base.Attrs)
	requireScreenColor(t, base.Fg, render.StyleTitle.GetForeground())
	h.KeyRight()
	waitFilterChoice(t, h, filterRowState, constant.ValueClosed)
	requireScreenColor(t, cellStyle(h, open).Fg, m.styles.defaultChoice.GetForeground())
	require.Equal(t, vt.AttrFaint, cellStyle(h, open).Attrs)
	h.KeyBackspace()
	waitCellStyle(t, h, open, func(s reel.CellStyle) bool { return s == base })
}

func TestUpdateOptionsOverlayResetUsesConfigDefaults(t *testing.T) {
	m := filterClickTestModel()
	m.cfg.Default.State = constant.ValueMerged
	m.optionsPicker = m.newFilterPicker()
	h := newTUIHarness(t, m)
	for _, tc := range []struct {
		row           filterRow
		staged, reset string
	}{
		{filterRowState, constant.ValueClosed, constant.ValueMerged},
		{filterRowBots, tuiHelpShow, valueHide},
		{filterRowDraft, valueHide, tuiHelpShow},
		{filterRowArchived, tuiHelpShow, valueHide},
	} {
		filterChoiceButton(t, h, tc.row, tc.staged).LeftClick()
		waitFilterChoice(t, h, tc.row, tc.staged)
		h.KeyBackspace()
		waitFilterChoice(t, h, tc.row, tc.reset)
	}
}

func TestActiveFilterTagsNoBotsFromTestCLI(t *testing.T) {
	// testCLI() Normalize sets NoBot=true from Default.Bots=false,
	// so "bots:hide" is always present.
	cli := testCLI()
	m := tuiModel{cli: cli}

	tags := m.activeFilterTags()

	require.Equal(t, []string{"bots:hide"}, tags)
}

func TestActiveFilterTagsEmptyWhenAllDefaults(t *testing.T) {
	cli := &cli.CLI{State: constant.ValueOpen}
	m := tuiModel{cli: cli}

	tags := m.activeFilterTags()

	require.Empty(t, tags)
}

func TestActiveFilterTagsVariousFilters(t *testing.T) {
	cli := testCLI()
	cli.State = "merged"
	cli.Draft = new(false)
	cli.NoBot = true
	cli.CI = "success"
	cli.Review = "approved"
	m := tuiModel{cli: cli}

	tags := m.activeFilterTags()

	require.Contains(t, tags, "state:merged")
	require.Contains(t, tags, "drafts:hide")
	require.Contains(t, tags, "bots:hide")
	require.Contains(t, tags, "ci:success")
	require.Contains(t, tags, "review:approved")
}

func TestActiveFilterTagsAbbreviatesCIFailure(t *testing.T) {
	cli := testCLI()
	cli.CI = "failure"
	m := tuiModel{cli: cli}

	tags := m.activeFilterTags()

	require.Contains(t, tags, "ci:fail")
	require.NotContains(t, tags, "ci:failure")
}

func TestActiveFilterTagsNilCLI(t *testing.T) {
	m := tuiModel{}
	require.Nil(t, m.activeFilterTags())
}

func TestListViewportAccountsForFilterIndicator(t *testing.T) {
	// CLI with no active filter tags → no indicator line.
	cliClean := &cli.CLI{State: constant.ValueOpen}
	m := tuiModel{
		height:      20,
		width:       80,
		styles:      newTuiStyles(),
		filterInput: textinput.New(),
		cli:         cliClean,
		p:           testPRL,
	}

	vpNoIndicator := m.listViewport()

	// Activate a filter → tags render inline on the separator, so viewport stays the same.
	cliClean.State = "merged"
	vpWithIndicator := m.listViewport()

	require.Equal(t, vpNoIndicator, vpWithIndicator)
}

func TestStaleRefreshResultWithOldQueryGenDiscarded(t *testing.T) {
	items := testModels()[:1]
	renderer := testPRL.NewTableRendererWidth(testCLI(), true, 120, table.WithShowIndex(false))
	rt := renderer.Render(items)

	m := tuiModel{
		items:       items,
		rows:        rt.Rows,
		header:      rt.Header,
		colWidths:   rt.ColWidths,
		width:       120,
		styles:      newTuiStyles(),
		filterInput: textinput.New(),
		selected:    make(github.PRKeys),
		p:           testPRL,
		cli:         testCLI(),
		queryGen:    2,
	}

	// Stale result with old queryGen should be discarded.
	model, cmd := m.Update(refreshResultMsg{
		items:    nil,
		rows:     nil,
		queryGen: 1,
	})

	require.Nil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	// Items should not be cleared since the result was stale.
	require.Len(t, bm.items, len(items))
}

func TestStaleRefreshResultWithOldQueryGenKeepsRefreshing(t *testing.T) {
	m := tuiModel{
		refreshing: true,
		queryGen:   2,
	}

	model, cmd := m.Update(refreshResultMsg{
		queryGen: 1,
	})

	require.Nil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.True(t, bm.refreshing)
}

func TestRefreshResultCompletesSilently(t *testing.T) {
	items := testModels()[:1]
	renderer := testPRL.NewTableRendererWidth(testCLI(), true, 120, table.WithShowIndex(false))
	rt := renderer.Render(items)

	m := tuiModel{
		width:       120,
		height:      12,
		styles:      newTuiStyles(),
		filterInput: textinput.New(),
		selected:    make(github.PRKeys),
		p:           testPRL,
		cli:         testCLI(),
		refreshing:  true,
		queryGen:    1,
	}

	model, cmd := m.Update(refreshResultMsg{
		items:    items,
		rows:     rt.Rows,
		queryGen: 1,
	})

	require.Nil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.False(t, bm.refreshing)
	require.Zero(t, bm.toasts.count)
}

func TestHeadValidationMsgStartsRefreshWhenChanged(t *testing.T) {
	m := tuiModel{
		view:        tuiViewList,
		styles:      newTuiStyles(),
		filterInput: textinput.New(),
		selected:    make(github.PRKeys),
		p:           testPRL,
		cli:         testCLI(),
		queryGen:    2,
		autoRefresh: true,
	}

	model, cmd := m.Update(headValidationMsg{
		changed:  true,
		queryGen: 2,
	})

	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.True(t, bm.refreshing)
	require.Equal(t, 3, bm.queryGen)
}

func TestHeadValidationMsgIgnoredWhenStale(t *testing.T) {
	m := tuiModel{
		view:     tuiViewList,
		queryGen: 2,
	}

	model, cmd := m.Update(headValidationMsg{
		changed:  true,
		queryGen: 1,
	})

	require.Nil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.False(t, bm.refreshing)
	require.Equal(t, 2, bm.queryGen)
}

func TestBrowseNamedPRsAcrossStates(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cli := testCLI()
	cli.Query = []string{"https://github.com/org/repo/pull/1", "org/repo#2", "org/repo#3"}
	cli.Drift = "7d"
	cli.ClosedBy.Values = []string{"someone"}
	saved := config.TUIFiltersConfig{
		State: constant.ValueOpen, Draft: new(false), Bots: new(true), Archived: new(false),
		CI: github.CIStatusSuccess, Review: constant.ReviewFilterRequired,
		Preset: "Mergeable", Time: "1 day",
	}
	cfg := &config.Config{TUI: config.TUIConfig{Filters: saved}}
	params, err := initialTUISearchQuery(cli, cfg)
	require.NoError(t, err)
	require.Len(t, params.PRRefs, 3)
	require.Empty(t, cli.Drift)
	require.Empty(t, cli.ClosedBy.Values)

	m := tuiModel{cli: cli, cfg: cfg}
	for i, state := range []string{constant.ValueOpen, constant.ValueClosed, constant.ValueMerged} {
		m.rows = append(m.rows, testFilterRow(i+1, func(item *render.PRRowModel) {
			item.PR.State = state
			item.PR.IsDraft = true
			item.Author.IsBot = true
		}))
	}
	require.Equal(t, []int{0, 1, 2}, m.visibleIndices())

	m.optionsPicker = m.newFilterPicker()
	m.persistFilterState()
	require.Equal(t, saved, cfg.TUI.Filters)
}

func TestApplyTUIFilterDefaultsSetsNonExplicitFields(t *testing.T) {
	cli := &cli.CLI{}
	cli.Normalize(&config.Config{
		Default: config.Defaults{
			Limit:  constant.DefaultLimit,
			State:  constant.ValueOpen,
			Output: constant.ValueTable,
			Sort:   constant.ValueName,
			Match:  "title",
		},
	})

	cfg := &config.Config{
		TUI: config.TUIConfig{
			Filters: config.TUIFiltersConfig{
				State: "merged",
				CI:    "success",
			},
		},
	}

	changed := applyTUIFilterDefaults(cli, cfg)

	require.True(t, changed)
	require.Equal(t, "merged", cli.State)
	require.Equal(t, "success", cli.CI)
}

func TestApplyTUIFilterDefaultsSkipsExplicitFields(t *testing.T) {
	cli := &cli.CLI{
		State: "closed",
	}
	cli.StateExplicit = true
	cli.Normalize(&config.Config{
		Default: config.Defaults{
			Limit:  constant.DefaultLimit,
			State:  constant.ValueOpen,
			Output: constant.ValueTable,
			Sort:   constant.ValueName,
			Match:  "title",
		},
	})

	cfg := &config.Config{
		TUI: config.TUIConfig{
			Filters: config.TUIFiltersConfig{
				State: "merged",
			},
		},
	}

	changed := applyTUIFilterDefaults(cli, cfg)

	require.False(t, changed)
	require.Equal(t, "closed", cli.State) // not overridden
}

func TestApplyTUIFilterDefaultsIgnoresLegacyDraftTrue(t *testing.T) {
	cli := &cli.CLI{}
	cli.Normalize(&config.Config{
		Default: config.Defaults{
			Limit:  constant.DefaultLimit,
			State:  constant.ValueOpen,
			Output: constant.ValueTable,
			Sort:   constant.ValueName,
			Match:  "title",
		},
	})

	cfg := &config.Config{
		TUI: config.TUIConfig{
			Filters: config.TUIFiltersConfig{
				Draft: new(true),
			},
		},
	}

	changed := applyTUIFilterDefaults(cli, cfg)

	require.False(t, changed)
	require.Nil(t, cli.Draft)
}

func TestApplyFilterOptionsHidesNonMatchingRowsImmediately(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	human := testFilterRow(1, nil)
	bot := testFilterRow(2, func(item *render.PRRowModel) {
		item.Author.IsBot = true
	})
	draft := testFilterRow(3, func(item *render.PRRowModel) {
		item.PR.IsDraft = true
	})

	m := tuiModel{
		cli:         testCLI(),
		cfg:         &config.Config{},
		styles:      newTuiStyles(),
		rows:        []render.TableRow{human, bot, draft},
		items:       []render.PRRowModel{human.Item, bot.Item, draft.Item},
		height:      20,
		width:       120,
		filterInput: textinput.New(),
		selected:    make(github.PRKeys),
		p:           testPRL,
	}
	m.optionsPicker = m.newFilterPicker()
	m.optionsPicker.Values[filterRowBots] = filterChoiceIndex(filterRowBots, filterChoiceTrue)
	m.optionsPicker.Values[filterRowDraft] = filterChoiceIndex(filterRowDraft, filterChoiceFalse)

	model, cmd := m.applyFilterOptions()
	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)

	// Rows stay loaded, but the bot and draft PRs drop out of view right away.
	require.Len(t, bm.rows, 3)
	require.Equal(t, []int{0}, bm.visibleIndices())
	require.True(t, bm.filterHidden[github.MakePRKey(bot.Item.PR)])
	require.True(t, bm.filterHidden[github.MakePRKey(draft.Item.PR)])
}

func TestRefreshResultClearsLocalFilterHiding(t *testing.T) {
	row := testFilterRow(1, nil)

	m := tuiModel{
		cli:         testCLI(),
		cfg:         &config.Config{},
		styles:      newTuiStyles(),
		rows:        []render.TableRow{row},
		items:       []render.PRRowModel{row.Item},
		height:      20,
		width:       120,
		filterInput: textinput.New(),
		selected:    make(github.PRKeys),
		filterHidden: github.PRKeys{
			github.MakePRKey(row.Item.PR): true,
		},
		p: testPRL,
	}
	require.Empty(t, m.visibleIndices())

	model, _ := m.Update(refreshResultMsg{
		rows:  []render.TableRow{row},
		items: []render.PRRowModel{row.Item},
	})
	bm, ok := model.(tuiModel)
	require.True(t, ok)

	require.Empty(t, bm.filterHidden)
	require.Equal(t, []int{0}, bm.visibleIndices())
}

func TestMatchesLocalFiltersKeepsUnknownReviewDecision(t *testing.T) {
	cli := testCLI()
	cli.Review = constant.ReviewFilterApproved
	m := tuiModel{cli: cli}

	unhydrated := testFilterRow(1, nil).Item
	require.True(t, m.matchesLocalFilters(unhydrated))

	approved := testFilterRow(2, func(item *render.PRRowModel) {
		item.PR.ReviewDecision = constant.ReviewApproved
		item.PR.ReviewDecisionLoaded = true
	}).Item
	require.True(t, m.matchesLocalFilters(approved))

	changes := testFilterRow(3, func(item *render.PRRowModel) {
		item.PR.ReviewDecision = constant.ReviewChanges
		item.PR.ReviewDecisionLoaded = true
	}).Item
	require.False(t, m.matchesLocalFilters(changes))
}

func TestApplyFilterOptionsResetClearsOverridesAndRestoresDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(config.DefaultYAML), 0o600))

	cfg := &config.Config{
		Default: config.Defaults{
			Limit:  constant.DefaultLimit,
			State:  constant.ValueMerged,
			Output: constant.ValueTable,
			Sort:   constant.ValueName,
			Match:  "title",
			Bots:   false,
		},
	}

	cli := &cli.CLI{}
	cli.Normalize(cfg)
	cli.State = constant.ValueClosed
	cli.NoBot = false
	cli.Archived = true

	m := tuiModel{
		cli:      cli,
		cfg:      cfg,
		styles:   newTuiStyles(),
		selected: make(github.PRKeys),
		p:        testPRL,
	}
	m.optionsPicker = m.newFilterPicker()
	m.optionsPicker.IsReset[filterRowState] = true
	m.optionsPicker.IsReset[filterRowBots] = true
	m.optionsPicker.IsReset[filterRowArchived] = true

	model, cmd := m.applyFilterOptions()
	require.NotNil(t, cmd)
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, constant.ValueMerged, bm.cli.State)
	require.True(t, bm.cli.NoBot)
	require.False(t, bm.cli.Archived)

	// Reset filters are persisted to the state file (not config): state cleared
	// to empty, and the boolean filters cleared to nil (rendered as null).
	st, err := config.LoadTUIState()
	require.NoError(t, err)
	require.NotNil(t, st)
	require.Empty(t, st.Filters.State)
	require.Nil(t, st.Filters.Bots)
	require.Nil(t, st.Filters.Archived)

	// Config is left untouched - the user manages config; the TUI writes state.
	loaded, err := config.Load()
	require.NoError(t, err)
	require.Empty(t, loaded.TUI.Filters.State)
	require.Nil(t, loaded.TUI.Filters.Bots)
	require.Nil(t, loaded.TUI.Filters.Archived)

	// State takes precedence: overlaying it clears the merged-state config default.
	config.ApplyTUIState(loaded, st)
	require.Empty(t, loaded.TUI.Filters.State)
	require.Nil(t, loaded.TUI.Filters.Bots)
	require.Nil(t, loaded.TUI.Filters.Archived)
}

func TestActiveFilterTagsRendersCIExpression(t *testing.T) {
	cli := testCLI()
	cli.CI = "pending,-failure"
	m := tuiModel{cli: cli}

	require.Contains(t, m.activeFilterTags(), "ci:pending,!fail")
}

func TestCurrentFilterValuesMapsCINotFailing(t *testing.T) {
	cli := testCLI()
	cli.CI = "-f"
	m := tuiModel{cli: cli}

	vals := m.currentFilterValues()

	require.Equal(
		t,
		github.CIFilterNotFailing,
		m.filterChoices(filterRowCI)[vals[filterRowCI]].Value,
	)
}

func TestApplyFilterOptionsKeepsUnrepresentedCIExpression(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")

	cfg := &config.Config{Default: config.Defaults{
		Limit:  constant.DefaultLimit,
		State:  constant.ValueOpen,
		Output: constant.ValueTable,
		Sort:   constant.ValueName,
		Match:  "title",
	}}
	cli := &cli.CLI{}
	cli.Normalize(cfg)
	cli.CI = "pending,!success"
	m := tuiModel{showOptions: true, cli: cli, cfg: cfg, styles: newTuiStyles()}
	m.optionsPicker = m.newFilterPicker()

	choices := m.filterChoices(filterRowCI)
	require.Equal(t, "pending,!success", choices[m.optionsPicker.Values[filterRowCI]].Label)
	require.Len(t, choices, len(filterOptionDefs[filterRowCI].choices)+1)

	// Change an unrelated row, then apply: the CI expression must survive.
	m.optionsPicker.Values[filterRowArchived] = 0
	model, _ := m.applyFilterOptions()
	bm, ok := model.(tuiModel)
	require.True(t, ok)
	require.Equal(t, "pending,!success", bm.cli.CIFilter().String())
	require.True(t, bm.cli.Archived)
	require.Equal(t, "pending,!success", bm.cfg.TUI.Filters.CI)
}

func TestDetailCodeBlockFitsBesideScrollbar(t *testing.T) {
	m := actionViewTestModel(tuiViewDetail, testReviewPullRequest())
	m.detail.Body = "~~~go\nsun := 4\n~~~"
	m.detail.Files = []action.PRFile{
		{Filename: "arrival.txt", Status: valueAdded, Additions: 2456},
		{Filename: "past.txt", Status: action.ValueRemoved, Deletions: 64},
		{Filename: "name.txt", Status: valueRenamed},
	}
	m.detailLines = m.renderDetailContent()
	m.syncDetailView()
	h := newTUIHarness(t, m)
	for _, width := range []int{90, 52} {
		header := "╭─ go " + strings.Repeat(
			"─",
			width-tuiScrollbarWidth-2-ansi.StringWidth("╭─ go ╮"),
		) + "╮"
		h.Resize(width, 40).Wait(header).Assert("A arrival.txt  +2,456 -0").
			Assert("D past.txt  -64").Assert("R name.txt").AssertNot("+0")
		top := h.Locate(reel.Contains("╭─ go "))
		for dy, edge := range []string{"╮", "│", "╯"} {
			require.Equal(
				t,
				edge,
				h.Session().Screen().Cells[top.Y+dy][width-tuiScrollbarWidth-1].Content,
			)
		}
	}
}

func hitID(root *bloom.Root, x, y int) bloom.ID {
	return frameHit(root.Frame(), x, y)
}

func waitListSelection(t *testing.T, h *steep.Harness, label string, selected bool) {
	t.Helper()
	row := h.Locate(reel.Matches(regexp.MustCompile("(?m)^.." + regexp.QuoteMeta(label) + " ")))
	waitCellStyle(
		t,
		h,
		row.Offset(2, 0),
		func(style reel.CellStyle) bool { return (style.Attrs&vt.AttrBold != 0) == selected },
	)
}

func testViewportScrollbar(t *testing.T, m tuiModel, first, last string) {
	t.Helper()
	h := newTUIHarness(t, m)
	h.Wait(first).AssertNot(last)
	require.Equal(t, cansi.ModeSet, h.ModeSetting(cansi.ModeMouseAnyEvent))

	top := h.Locate(reel.Contains("╻"))
	bottom := h.Locate(reel.Contains("╵"))
	bottom.LeftClick().Wait(last).AssertNot(first)
	bottom.LeftDrag(top).Wait(first).AssertNot(last)

	// After release, a drag in the text must leave the viewport at the top.
	// Down then advances exactly one row, as shown by the footer's range.
	top.Offset(-1, 0).LeftDrag(bottom.Offset(-1, 0))
	h.KeyDown().Wait(" 2-").AssertNot(first)
}

func assertRenderedFullScreen(t *testing.T, content string, width, height int) {
	t.Helper()

	lines := strings.Split(ansi.Strip(content), constant.Newline)
	require.Len(t, lines, height)
	for _, line := range lines {
		require.LessOrEqual(t, lg.Width(line), width)
	}
}

func testFilterRow(number int, mutate func(*render.PRRowModel)) render.TableRow {
	item := render.PRRowModel{
		PR: github.PullRequest{
			Number:     number,
			State:      constant.ValueOpen,
			Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		},
	}
	if mutate != nil {
		mutate(&item)
	}
	return render.TableRow{Item: item}
}

func testReviewPullRequest() github.PullRequest {
	return github.PullRequest{
		Number: 42,
		Repository: github.Repository{
			Name:          "repo",
			NameWithOwner: "owner/repo",
		},
		URL: "https://github.com/owner/repo/pull/42",
	}
}
