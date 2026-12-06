package tui //nolint:testpackage // exercises unexported internals

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	"getsteep.dev/steep/reel"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/scrollwheel"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/event/eventtest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/tui/slide"
	"github.com/stretchr/testify/require"
)

func TestStartInDiff(t *testing.T) {
	first, hidden, last := prtest.PR(1), prtest.PR(2), prtest.PR(3)
	for _, interactive := range []bool{false, true} {
		m := approvalTestModel("", first, hidden, last)
		m.cfg = &config.Config{}
		m.cli.Diff, m.cli.Interactive = true, interactive
		m.filterHidden = github.PRKeys{github.MakePRKey(hidden): true}
		prior := m.toasts.Push("Previous result", false, false)
		require.True(t, m.startInDiff())
		m.dismissToast(prior)
		require.Equal(t, tuiViewDiff, m.view)
		require.Equal(t, github.MakePRKey(first), m.diffAwaitKey)
		require.Equal(t, []github.PRKey{github.MakePRKey(last)}, m.diffQueue)
		require.Empty(t, m.selected)
		want := statusDiffing + " " + first.Ref()
		require.Equal(t, want, ansi.Strip(m.toasts.Latest().Text))
		screen := strings.Split(ansi.Strip(m.View().Content), constant.Newline)
		label := "│ " + want + " │"
		x := (m.width - ansi.StringWidth(label)) / 2
		require.Equal(t, label, ansi.Cut(screen[(m.height-1)/2], x, x+ansi.StringWidth(label)))

		loading, _ := pressKey(t, m, "q")
		require.Equal(t, !interactive, loading.quitting)
		if interactive {
			require.Equal(t, tuiViewList, loading.view)
			require.False(t, loading.diffLoading)
		}

		m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(first)})
		require.Equal(t, github.MakePRKey(first), m.diffKey)
		_, _, hasHeader := strings.Cut(ansi.Strip(m.View().Content), first.Ref()+" »")
		require.True(t, hasHeader)
		m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
		require.Equal(t, github.MakePRKey(last), m.diffAwaitKey)
		m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(last), diff: "+last"})
		require.Equal(t, github.MakePRKey(last), m.diffKey)
		m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		require.Equal(t, !interactive, m.quitting)
		if interactive {
			require.Equal(t, tuiViewList, m.view)
		}
	}
	empty := approvalTestModel("")
	require.False(t, empty.startInDiff())
	require.Equal(t, tuiViewList, empty.view)
}

func TestDirectDiffLoadingBorderAnimates(t *testing.T) {
	pr := prtest.PR(1)
	m := listTUIModel(pr)
	m.cli.Diff = true
	m.cfg.TUI.Animations.Enabled = true
	key := github.MakePRKey(pr)
	m.diffInFlight = github.PRKeys{key: true}
	require.True(t, m.startInDiff())

	h := newTUIHarness(t, m)
	label := "│ " + statusDiffing + " " + pr.Ref() + " │"
	corner := h.Locate(reel.Contains(label)).Offset(0, -1)
	before := cellStyle(h, corner)
	waitCellStyle(t, h, corner, func(s reel.CellStyle) bool { return s.Fg != before.Fg })
	h.Assert(label)
	h.SendProgram(diffFetchedMsg{key: key, diff: "+loaded"}).Wait("+loaded").AssertNot(label)
}

func TestStartInDiffUsesArgumentOrder(t *testing.T) {
	first, hidden, last := prtest.PR(1), prtest.PR(2), prtest.PR(3)
	last.Repository.NameWithOwner = "org/project"
	last.RequestedRef = "org/previous#3"
	middle := prtest.PR(4)
	for _, interactive := range []bool{false, true} {
		m := approvalTestModel("", first, hidden, search.CachedPR(last).PullRequest(), middle)
		m.cli.Diff, m.cli.Interactive = true, interactive
		m.cli.Query = []string{
			"https://github.com/org/previous/pull/3",
			"owner/repo#2,OWNER/Repo#1",
			"owner/repo#4",
			"owner/repo#1",
		}
		params, err := initialTUISearchQuery(m.cli, &config.Config{})
		require.NoError(t, err)
		if !interactive {
			m.params = params
		}
		m.filterHidden = github.PRKeys{github.MakePRKey(hidden): true}

		require.True(t, m.startInDiff())
		require.Equal(t, github.MakePRKey(last), m.diffAwaitKey)
		require.Equal(
			t,
			[]github.PRKey{github.MakePRKey(first), github.MakePRKey(middle)},
			m.diffQueue,
		)
		m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(last), diff: "+last"})
		m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
		require.Equal(t, github.MakePRKey(first), m.diffAwaitKey)
		m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(first), diff: "+first"})
		m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
		require.Equal(t, github.MakePRKey(last), m.diffKey)
		require.Equal(t, github.MakePRKey(first), m.rowKeyAt(0))
	}
}

func TestStartInDiffSkipsFailedFetches(t *testing.T) {
	first, last := prtest.PR(1), prtest.PR(2)
	for _, interactive := range []bool{false, true} {
		m := approvalTestModel("", first, last)
		m.cfg = &config.Config{}
		m.cli.Diff, m.cli.Interactive = true, interactive
		require.True(t, m.startInDiff())
		failure := fmt.Errorf("diff unavailable")
		m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(first), err: failure})
		require.Equal(t, github.MakePRKey(last), m.diffAwaitKey)
		want := "Diff failed: " + failure.Error()
		require.Equal(t, want, ansi.Strip(m.toasts.Latest().Text))
		require.True(t, m.toasts.Latest().IsErr)
		pending := statusDiffing + " " + last.Ref()
		require.Equal(
			t,
			[]string{"│ " + pending + " │", "│ " + want + " │"},
			toastLabels(m.View().Content),
		)
		m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(last), err: failure})
		if interactive {
			require.Equal(t, tuiViewList, m.view)
			require.True(t, m.toasts.Latest().IsErr)
		} else {
			require.True(t, m.quitting)
			require.ErrorIs(t, m.exitErr, failure)
		}
	}
}

func TestDiffOnlyWaitsForLastApproval(t *testing.T) {
	pr := prtest.PR(1)
	m := diffTestModel(pr)
	m.cli.Diff = true
	m, _ = pressKey(t, m, "a")
	require.True(t, m.quitAfterActions)
	require.False(t, m.quitting)
	msg := approvedMsg(github.MakePRKey(pr), nil)
	msg.navigated = true
	m, _ = updateModel(t, m, actionDoneMsg{msg: msg})
	require.True(t, m.quitting)
}

func TestPRSlideMovesBothPages(t *testing.T) {
	for _, tc := range []struct {
		from fx.Direction
		want string
	}{
		{fx.Right, "EFGHabcd"},
		{fx.Left, "efghABCD"},
	} {
		s := slide.Slide{
			Previous: "ABCDEFGH",
			From:     tc.from,
			Progress: anim.NewValue(0.5),
		}
		require.Equal(
			t,
			tc.want,
			ansi.Strip(bloom.Render(8, 1, s.Layout(8, 1, bloom.Text("abcdefgh")))),
		)
	}
}

func TestDiffSlideKeepsFrameStationary(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := diffTestModel(first, second)
	const bodyWidth = 80
	oldLine := strings.Repeat("A", bodyWidth)
	newLine := "short"
	m.diff = strings.Repeat(oldLine+constant.Newline, 30)
	m.applyWindowSize(bodyWidth+2, 12)
	dest := github.MakePRKey(second)
	m.diffCache = map[github.PRKey]diffFetchedMsg{
		dest: {
			key:       dest,
			diff:      strings.Repeat(newLine+constant.Newline, 30),
			fetchedAt: time.Now(),
		},
	}

	m, _ = pressKey(t, m, tuiKeybindNext)
	require.True(t, m.slide.Progress.Animating())
	m.slide.Progress.Play(0.5, 1)
	mid := strings.Split(ansi.Strip(m.View().Content), constant.Newline)
	m.slide = slide.Slide{}
	end := strings.Split(ansi.Strip(m.View().Content), constant.Newline)

	const bodyTop = 2 // diff header and separator
	bodyEnd := bodyTop + m.diffView.height
	require.Equal(t, end[:bodyTop], mid[:bodyTop])
	require.Equal(t, end[bodyEnd:], mid[bodyEnd:])
	sharedBody := oldLine[:bodyWidth/2] + newLine + strings.Repeat(" ", bodyWidth/2-len(newLine))
	for row := bodyTop; row < bodyEnd; row++ {
		require.Equal(t, sharedBody+end[row][bodyWidth:], mid[row])
	}
}

func TestDetailNavigationFollowsFilteredList(t *testing.T) {
	first, hidden, last := prtest.PR(1), prtest.PR(2), prtest.PR(3)
	var firstReads, lastReads atomic.Int32
	first.Title, hidden.Title, last.Title = "Visible A", "Hidden B", "Visible C"
	m := listTUIModel(first, hidden, last)
	m.sortColumn, m.sortAsc = constant.ColTitle, true
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/repos/owner/repo/pulls/1":
			firstReads.Add(1)
			return githubtest.JSONResponse(req, http.StatusOK, `{"body":"First description"}`), nil
		case "/repos/owner/repo/pulls/3":
			lastReads.Add(1)
			return githubtest.JSONResponse(req, http.StatusOK, `{"body":"Last description"}`), nil
		default:
			if strings.HasSuffix(req.URL.Path, "/files") ||
				strings.HasSuffix(req.URL.Path, "/reviews") {
				return githubtest.JSONResponse(req, http.StatusOK, `[]`), nil
			}
			return githubtest.JSONResponse(req, http.StatusNotFound, `{}`), nil
		}
	})
	h := newTUIHarness(t, m)
	h.Key("/").
		Paste("Visible").
		Key("enter").
		Wait("❯ 1  Visible A").
		Key("enter").
		Wait("First description")
	h.KeyLeft().KeyRight().Wait("Last description").WaitNot("First description")
	h.Key("n").Key("p").Wait("First description").WaitNot("Last description")
	h.Key("n").Wait("Last description").KeyEsc().Wait("❯ 2  Visible C").AssertNot(hidden.Title)
	require.EqualValues(t, 1, firstReads.Load())
	require.EqualValues(t, 1, lastReads.Load())
}

func TestDismissedDetailNavigationIgnoresLateReply(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := listTUIModel(first, second)
	m.view, m.detailKey = tuiViewDetail, github.MakePRKey(first)
	m.openDetail(m.resolveIndex(github.MakePRKey(second), -1), fx.Right)
	late := detailFetchedMsg{reviewVersion: m.reviewVersion(second), key: github.MakePRKey(second)}
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m, _ = updateModel(t, m, late)
	require.Equal(t, tuiViewList, m.view)
	require.False(t, m.detailLoading)
	require.Empty(t, m.toasts.Latest().Text)
	require.False(t, m.slide.Progress.Animating())
}

func TestPRSlideOddWidthHasNoGap(t *testing.T) {
	s := slide.Slide{Previous: "ABCDEFGHI", Progress: anim.NewValue(0.5)}
	s.From = fx.Right
	require.Equal(
		t,
		"FGHIabcde",
		ansi.Strip(bloom.Render(9, 1, s.Layout(9, 1, bloom.Text("abcdefghi")))),
	)
	s.From = fx.Left
	require.Equal(
		t,
		"efghiABCD",
		ansi.Strip(bloom.Render(9, 1, s.Layout(9, 1, bloom.Text("abcdefghi")))),
	)
}

func TestPRSlideFrameRouting(t *testing.T) {
	m := diffTestModel(prtest.PR(1))
	m.diff = strings.Repeat("line\n", 40)
	m.applyWindowSize(80, 12)
	oldFrame := m.startPRSlide(fx.Right, m.diffView)()
	m, _ = updateModel(t, m, scrollwheel.Msg[wheelTarget]{Target: wheelTargetDiff, Delta: 1})
	require.False(t, m.slide.Progress.Animating())
	require.Positive(t, m.diffView.offset())

	now := time.Unix(0, 0)
	m.slide.Progress = anim.NewValue(
		0,
		anim.Duration(slide.Duration),
		anim.Clock(func() time.Time { return now }),
	)
	ownFrame := m.slide.Progress.To(1)()
	now = now.Add(slide.Duration)
	m, cmd := updateModel(t, m, oldFrame)
	require.Nil(t, cmd)
	require.True(t, m.slide.Progress.Animating())
	m, _ = updateModel(t, m, ownFrame)
	require.False(t, m.slide.Progress.Animating())
}

func TestDetailNeighborsSkipFoldedStack(t *testing.T) {
	m := newStackTestModel(t)
	m.toggleStack(m.cursorStackKey())
	visible := m.visibleIndices()
	require.Len(t, visible, 2)
	m.detailKey = m.rowKeyAt(visible[1])
	prev, next := m.detailNeighbors()
	require.Equal(t, -1, prev)
	require.Equal(t, -1, next)
}

func TestDialogDismissalPreservesPendingDetail(t *testing.T) {
	m := listTUIModel(prtest.PR(1), prtest.PR(2))
	m.view, m.detailKey, m.detailLoading = tuiViewDetail, m.rowKeyAt(0), true
	m.confirmAction, m.confirmPrompt = tuiActionInfo, "Request completed"
	m.syncConfirmDialog()
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Empty(t, m.confirmAction)
	require.Equal(t, tuiViewDetail, m.view)
	require.True(t, m.detailLoading)
}

func TestActionCompletionPreservesPendingPreviousDiff(t *testing.T) {
	first, second, third := prtest.PR(1), prtest.PR(2), prtest.PR(3)
	m := diffTestModel(second, third, first)
	prev := github.MakePRKey(first)
	m.diffHistory, m.diffQueue = []github.PRKey{prev}, []github.PRKey{github.MakePRKey(third)}
	m.diffInFlight = github.PRKeys{prev: true}
	m, _ = pressKey(t, m, tuiKeybindPrev)
	require.Equal(t, prev, m.diffAwaitKey)
	m, _ = updateModel(t, m, actionMsg{key: github.MakePRKey(second), action: tuiActionCommented})
	require.Equal(t, prev, m.diffAwaitKey)
	require.Equal(t, []github.PRKey{github.MakePRKey(second), github.MakePRKey(third)}, m.diffQueue)
}

func TestMissingAwaitedDiffClearsLoadingStatus(t *testing.T) {
	m := diffTestModel(prtest.PR(1))
	key := github.MakePRKey(prtest.PR(2))
	m.diffLoading, m.diffAwaitKey = true, key
	m.diffToast = m.setPendingToast("Loading", "", "")
	m, _ = updateModel(t, m, diffFetchedMsg{key: key, index: -1})
	require.False(t, m.diffLoading)
	require.Empty(t, m.toasts.Latest().Text)
	require.False(t, m.slide.Progress.Animating())
}

func TestDetailRefreshAfterEventKeepsCachedNavigation(t *testing.T) {
	m := listTUIModel(prtest.PR(1), prtest.PR(2))
	first, second := m.rows[0].Item.PR, m.rows[1].Item.PR
	k1, k2 := github.MakePRKey(first), github.MakePRKey(second)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.eventStreams.Listeners[k1] = func() {}
	result := func(pr github.PullRequest, body string) detailFetchedMsg {
		return detailFetchedMsg{
			reviewVersion: m.reviewVersion(pr), fetchedAt: time.Now(),
			key: github.MakePRKey(pr), detail: action.PRDetail{Body: body},
		}
	}
	m.openDetail(m.resolveIndex(k1, -1), 0)
	m, _ = updateModel(t, m, result(first, "First body"))
	require.True(t, m.detailInFlight[k2], "next detail was prefetched")
	m.openDetail(m.resolveIndex(k2, -1), fx.Right)
	m, _ = updateModel(t, m, result(second, "Second body"))
	m.eventStreams.Pending[k1] = event.ScopeReviews
	m, _ = updateModel(t, m, event.ChangesMsg{})
	m.openDetail(m.resolveIndex(k1, -1), fx.Left)
	require.False(t, m.detailLoading)
	require.Equal(t, "First body", m.detail.Body)
	require.True(t, m.detailInFlight[k1])

	// Another event arrives before the background read completes.
	stale := result(first, "Superseded body")
	m.eventStreams.Pending[k1] = event.ScopeStatus
	m, _ = updateModel(t, m, event.ChangesMsg{})
	m, _ = updateModel(t, m, stale)
	require.True(t, m.detailInFlight[k1])
	require.Equal(t, "First body", m.detail.Body)
	m, _ = updateModel(t, m, result(first, "Current body"))
	require.Equal(t, "Current body", m.detail.Body)
	require.False(t, m.detailInFlight[k1])
	m.exitDetailView()
	m.openDetail(m.resolveIndex(k1, -1), 0)
	require.Equal(t, "Current body", m.detail.Body)
	require.False(t, m.detailInFlight[k1])
}

func TestFirstDetailVisitAfterPrefetchInvalidation(t *testing.T) {
	m := listTUIModel(prtest.PR(1), prtest.PR(2))
	first, second := m.rows[0].Item.PR, m.rows[1].Item.PR
	k1, k2 := github.MakePRKey(first), github.MakePRKey(second)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.eventStreams.Listeners[k2] = func() {}
	result := func(pr github.PullRequest, body string) detailFetchedMsg {
		return detailFetchedMsg{
			key: github.MakePRKey(pr), reviewVersion: m.reviewVersion(pr),
			fetchedAt: time.Now(), detail: action.PRDetail{Body: body},
		}
	}

	m.openDetail(0, 0)
	m, _ = updateModel(t, m, result(first, "First body"))
	require.True(t, m.detailInFlight[k2])
	m, _ = updateModel(t, m, result(second, "Prefetched body"))
	m.eventStreams.Pending[k2] = event.ScopeReviews
	m, _ = updateModel(t, m, event.ChangesMsg{})
	m.openDetail(1, fx.Right)
	require.True(t, m.detailLoading)
	require.Equal(t, k1, m.detailKey)
	require.Equal(t, "First body", m.detail.Body)
	require.True(t, m.detailInFlight[k2])
	m, _ = updateModel(t, m, result(second, "Updated body"))
	require.False(t, m.detailLoading)
	require.Equal(t, k2, m.detailKey)
	require.Equal(t, "Updated body", m.detail.Body)
}

func TestDiffHeadEventRefreshesOnlyChangedContent(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := diffTestModel(first, second)
	k1, k2 := github.MakePRKey(first), github.MakePRKey(second)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.eventStreams.Listeners[k1] = func() {}
	m.openDiff(k1, 0)
	m, _ = updateModel(t, m, diffFetchedMsg{key: k1, diff: "+first"})
	m, _ = updateModel(t, m, diffFetchedMsg{key: k2, diff: "+second"})
	m.eventStreams.Pending[k1] = event.ScopeReviews
	m, _ = updateModel(t, m, event.ChangesMsg{})
	require.Empty(t, m.diffInFlight)

	m.eventStreams.Pending[k1] = event.ScopeNewHead
	m, _ = updateModel(t, m, event.ChangesMsg{})
	require.True(t, m.diffInFlight[k1])
	require.False(t, m.diffLoading)
	m, _ = pressKey(t, m, tuiKeybindNext)
	m, _ = pressKey(t, m, tuiKeybindPrev)
	require.Equal(t, k1, m.diffKey)
	require.False(t, m.diffLoading)
	require.Equal(t, "+first", m.diff)
	m, _ = pressKey(t, m, tuiKeybindNext)
	m, _ = updateModel(t, m, diffFetchedMsg{key: k1, headGen: m.diffHeadGen[k1], diff: "+updated"})
	require.Equal(t, k2, m.diffKey)
	m, _ = pressKey(t, m, tuiKeybindPrev)
	require.Equal(t, "+updated", m.diff)
	m.exitDiffView()
	m.openDiff(k1, 0)
	require.Equal(t, "+updated", m.diff)
	require.Empty(t, m.diffInFlight)
}

func TestOutdatedDiffBlocksReviewActions(t *testing.T) {
	for _, binding := range []string{
		tuiKeybindApprove, tuiKeybindApproveNoConfirm, tuiKeybindMerge, tuiKeybindApproveMerge,
	} {
		t.Run(binding, func(t *testing.T) {
			pr := prtest.PR(1)
			m := diffTestModel(pr)
			key := github.MakePRKey(pr)
			m.openDiff(key, 0)
			m, _ = updateModel(t, m, diffFetchedMsg{key: key, diff: "+initial"})
			m.invalidateDiffHead(key)
			m.openDiff(key, 0)
			m, _ = pressKey(t, m, binding)
			require.Zero(t, m.actionsInFlight)
			require.Equal(t, tuiViewDiff, m.view)
			require.True(t, m.diffInFlight[key])
			m, _ = updateModel(
				t,
				m,
				diffFetchedMsg{key: key, headGen: m.diffHeadGen[key], err: errApproveTest},
			)
			m, _ = pressKey(t, m, binding)
			require.Zero(t, m.actionsInFlight)
			require.True(t, m.diffInFlight[key], "retry the failed refresh")
			m, _ = updateModel(
				t,
				m,
				diffFetchedMsg{key: key, headGen: m.diffHeadGen[key], diff: "+current"},
			)
			m, _ = pressKey(t, m, binding)
			require.Equal(t, 1, m.actionsInFlight)
		})
	}
}

func TestSubscribedReviewRevalidatesContentAfterQuietInterval(t *testing.T) {
	pr := prtest.PR(1)
	pr.HeadSHA = "same"
	key := github.MakePRKey(pr)
	m := listTUIModel(pr)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.eventStreams.Listeners[key] = func() {}
	old := time.Now().Add(-search.QuietStatusInterval)
	m.detailCache = map[github.PRKey]detailFetchedMsg{key: {
		reviewVersion: m.reviewVersion(
			pr,
		),
		fetchedAt: old,
		detail:    action.PRDetail{Body: "Earlier body"},
	}}
	m.openDetail(0, 0)
	require.Equal(t, "Earlier body", m.detail.Body)
	require.True(t, m.detailInFlight[key])
	m.diffCache = map[github.PRKey]diffFetchedMsg{key: {
		key: key, headSHA: pr.HeadSHA, diff: "+earlier", fetchedAt: old, visited: true,
	}}
	m.openDiff(key, 0)
	require.Equal(t, "+earlier", m.diff)
	require.True(t, m.diffInFlight[key])
}

func TestFailedDiffNavigationKeepsRefreshedPatch(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := diffTestModel(first, second)
	active := github.MakePRKey(first)
	m.openDiff(active, 0)
	m, _ = updateModel(t, m, diffFetchedMsg{key: active, diff: "+old"})
	m.invalidateDiffHead(active)
	m.refreshCachedDiff(active)
	m, _ = pressKey(t, m, tuiKeybindNext)
	m, _ = updateModel(
		t,
		m,
		diffFetchedMsg{key: active, headGen: m.diffHeadGen[active], diff: "+fresh"},
	)
	m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(second), err: errApproveTest})
	require.False(t, m.diffLoading)
	require.Equal(t, active, m.diffKey)
	require.Equal(t, "+fresh", m.diff)
}

func TestFailedDetailNavigationResumesStaleRefresh(t *testing.T) {
	m := listTUIModel(prtest.PR(1), prtest.PR(2))
	first, second := m.rows[0].Item.PR, m.rows[1].Item.PR
	active := github.MakePRKey(first)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.eventStreams.Listeners[active] = func() {}
	detail := func(body string) detailFetchedMsg {
		return detailFetchedMsg{
			key: active, reviewVersion: m.reviewVersion(first),
			fetchedAt: time.Now(), detail: action.PRDetail{Body: body},
		}
	}
	m.openDetail(0, 0)
	m, _ = updateModel(t, m, detail("Original"))
	m.eventStreams.Pending[active] = event.ScopeReviews
	m, _ = updateModel(t, m, event.ChangesMsg{})
	superseded := detail("Intermediate")
	m.eventStreams.Pending[active] = event.ScopeReviews
	m, _ = updateModel(t, m, event.ChangesMsg{})
	m, _ = pressKey(t, m, tuiKeybindNext)
	m, _ = updateModel(t, m, superseded)
	require.True(t, m.detailLoading)
	require.False(t, m.detailInFlight[active])

	m, _ = updateModel(t, m, detailFetchedMsg{
		key: github.MakePRKey(second), reviewVersion: m.reviewVersion(second), err: errApproveTest,
	})
	require.False(t, m.detailLoading)
	require.Equal(t, active, m.detailKey)
	require.Equal(t, "Original", m.detail.Body)
	require.True(t, m.detailInFlight[active])
	m, _ = updateModel(t, m, detail("Current"))
	require.Equal(t, "Current", m.detail.Body)
	require.False(t, m.detailInFlight[active])
}

func TestFailedDiffNavigationResumesStaleRefresh(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	active := github.MakePRKey(first)
	m := diffTestModel(first, second)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.eventStreams.Listeners[active] = func() {}
	m.openDiff(active, 0)
	m, _ = updateModel(t, m, diffFetchedMsg{key: active, diff: "+old"})
	m.eventStreams.Pending[active] = event.ScopeNewHead
	m, _ = updateModel(t, m, event.ChangesMsg{})
	superseded := diffFetchedMsg{key: active, headGen: m.diffHeadGen[active], diff: "+intermediate"}
	m.eventStreams.Pending[active] = event.ScopeNewHead
	m, _ = updateModel(t, m, event.ChangesMsg{})
	m, _ = pressKey(t, m, tuiKeybindNext)
	m, _ = updateModel(t, m, superseded)
	require.True(t, m.diffLoading)
	require.False(t, m.diffInFlight[active])

	m, _ = updateModel(t, m, diffFetchedMsg{key: github.MakePRKey(second), err: errApproveTest})
	require.False(t, m.diffLoading)
	require.Equal(t, active, m.diffKey)
	require.Equal(t, "+old", m.diff)
	require.True(t, m.diffInFlight[active])
	m, _ = updateModel(
		t,
		m,
		diffFetchedMsg{key: active, headGen: m.diffHeadGen[active], diff: "+current"},
	)
	require.Equal(t, "+current", m.diff)
	require.False(t, m.reviewOutdated())
}

func TestFileJumpDurationAndInterruption(t *testing.T) {
	m := nativeDiffModel(t, 100, config.TUIDiffConfig{})
	v := m.diffView
	v.animations = true
	now := time.Unix(0, 0)
	v.scrollMotion = anim.NewValue(
		0,
		anim.Duration(slide.Duration),
		anim.Ease(anim.InOutQuad),
		anim.Clock(func() time.Time { return now }),
	)
	for _, distance := range []int{4, 24} {
		v.setOffset(0)
		next := v.jumpToRow(distance)
		require.NotNil(t, next)
		frame := next()
		now = now.Add(slide.Duration / 2)
		m, next = updateModel(t, m, frame)
		require.NotNil(t, next)
		require.Equal(t, distance/2, v.offset())
		frame = next()
		now = now.Add(slide.Duration / 2)
		m, _ = updateModel(t, m, frame)
		require.Equal(t, distance, v.offset())
		require.False(t, v.scrollMotion.Animating())
	}
	next := v.jumpToRow(0)
	require.NotNil(t, next)
	frame := next()
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	interrupted := v.offset()
	now = now.Add(slide.Duration)
	_, _ = updateModel(t, m, frame)
	require.False(t, v.scrollMotion.Animating())
	require.Equal(t, interrupted, v.offset())
}

func TestNewDiffQueueBypassesListSnapshots(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(github.EnvKeyToken, "test-placeholder")

	cli := testCLI()
	cli.CI, cli.Interactive = github.CIStatusFailure, true
	params := &search.Params{
		Query:      "is:pr archived:false author:@me",
		Sort:       constant.ValueUpdated,
		Order:      constant.ValueDesc,
		PerPage:    30,
		TotalLimit: 30,
	}
	for _, status := range []github.MergeStatus{github.MergeStatusReady, github.MergeStatusCIFailed} {
		// Cached rows may all be hidden, or may match despite having since disappeared.
		pr := prtest.PR(1)
		pr.MergeStatus = status
		require.NoError(t, search.SaveResultCache(cli, params, []github.PullRequest{pr}))
		cached, at := initialTUISnapshot(cli, params, nil)
		require.Len(t, cached, 1)
		require.False(t, at.IsZero())

		for _, interactive := range []bool{false, true} {
			direct := *cli
			direct.Diff, direct.Interactive = true, interactive
			cached, at = initialTUISnapshot(&direct, params, nil)
			require.Empty(t, cached)
			require.True(t, at.IsZero())
		}
	}
}
