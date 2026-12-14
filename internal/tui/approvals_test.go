package tui //nolint:testpackage // exercises unexported internals

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/canvas"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep/reel"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/key"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

var errApproveTest = errors.New("approve failed")

func (m *tuiModel) cacheDiffForTest(key github.PRKey, headSHA string) {
	if m.diffCache == nil {
		m.diffCache = make(map[github.PRKey]diffFetchedMsg)
	}
	m.diffCache[key] = diffFetchedMsg{
		index: -1, key: key, headSHA: headSHA, base: reviewTestBase(),
		patchDigest: search.HashString(""), fetchedAt: time.Now(),
	}
}

func TestApprovalHelpMatchesViewerState(t *testing.T) {
	for _, tt := range []struct {
		name    string
		prepare func(*github.PullRequest)
		pending bool
		want    bool
	}{
		{name: "unapproved", want: true},
		{name: "approved by viewer", prepare: func(pr *github.PullRequest) { pr.ViewerApproved = true }, want: true},
		{name: "pending", pending: true},
		{name: "approved by others", prepare: func(pr *github.PullRequest) { pr.ReviewDecision = constant.ReviewApproved }, want: true},
		{name: "unknown viewer approval", prepare: func(pr *github.PullRequest) { pr.ViewerApprovalLoaded = false }, want: true},
		{name: "own PR", prepare: func(pr *github.PullRequest) { pr.Author.Login = "viewer" }},
		{name: "draft", prepare: func(pr *github.PullRequest) { pr.IsDraft = true }},
		{name: "closed", prepare: func(pr *github.PullRequest) { pr.State = constant.ValueClosed }},
		{name: "merged", prepare: func(pr *github.PullRequest) { pr.State = constant.ValueMerged }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pr := prtest.PR(1)
			if tt.prepare != nil {
				tt.prepare(&pr)
			}
			m := approvalTestModel("", pr)
			m.diffKey, m.detailKey = github.MakePRKey(pr), github.MakePRKey(pr)
			if tt.pending {
				m.beginApproval([]github.PRKey{github.MakePRKey(pr)})
			}
			for view, hints := range map[string][]key.Hint{
				"list":   m.listHelpPairs(),
				"diff":   m.diffHelpPairs(),
				"detail": m.detailHelpPairs(),
			} {
				require.Equal(t, tt.want, slices.ContainsFunc(hints, func(h key.Hint) bool {
					return h.Key == tuiKeybindApprove
				}), view)
				if view == "diff" && (tt.pending || github.IsViewerApproved(pr)) {
					require.Equal(t, !tt.pending, slices.ContainsFunc(hints, func(h key.Hint) bool {
						return h.Key == tuiKeybindApproveMerge
					}))
				}
			}
		})
	}
}

func TestListApprovalHelpUsesSelectedTargets(t *testing.T) {
	approved, unapproved := prtest.PR(1), prtest.PR(2)
	approved.ViewerApproved = true
	approved.Title, unapproved.Title = "First change", "Second change"
	m := listTUIModel(approved, unapproved)
	m.width, m.sortColumn, m.sortAsc = 160, constant.ColTitle, true
	h := newTUIHarness(t, m)
	h.Wait(" unapprove ").Key("shift+down").Wait(" approve ").Assert("❯ 2 ")
	h.Key("space").Wait(" unapprove ").Assert("❯ 2 ")
	h.KeyUp().Wait("❯ 1 ").Key("space").KeyDown().Wait("❯ 2 ").Assert(" approve ")
}

func TestBeginApprovalHidesSelfRequiredRowImmediately(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	k1, k2 := github.MakePRKey(m.rows[0].Item.PR), github.MakePRKey(m.rows[1].Item.PR)
	m.selected[k1], m.selected[k2] = true, true

	m.beginApproval([]github.PRKey{k1})

	require.True(t, m.filterHidden[k1])
	require.False(t, m.selected[k1])
	require.True(t, m.selected[k2])
	require.Equal(t, 1, m.cursor)
	require.Contains(t, m.pendingApprovals, k1)
	require.True(t, github.IsViewerApproved(m.rows[0].Item.PR))
	require.True(t, github.IsViewerApproved(m.items[0].PR))
}

func TestBeginApprovalWithoutFilterKeepsRowAndMarksIt(t *testing.T) {
	m := approvalTestModel("", prtest.PR(1))
	key := github.MakePRKey(m.rows[0].Item.PR)
	require.Equal(t, tuiNonCursorPrefix, m.rowGutter(0))
	require.Equal(t, m.styles.cursor.Render(tuiCursorPrefix), m.rowCursor(0))

	m.beginApproval([]github.PRKey{key})

	require.False(t, m.filterHidden[key])
	require.Equal(t, render.ActiveIcons.Check+" ", ansi.Strip(m.rowGutter(0)))
	require.Equal(t, m.styles.statusOK.Bold(true).Render(tuiCursorPrefix), m.rowCursor(0))
}

func TestApprovalFailureRestoresRow(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	key := github.MakePRKey(m.rows[0].Item.PR)
	m.beginApproval([]github.PRKey{key})

	m, _ = updateModel(t, m, approvedMsg(key, errApproveTest))

	require.False(t, m.filterHidden[key])
	require.Empty(t, m.pendingApprovals)
	require.False(t, m.rows[0].Item.PR.ViewerApproved)
	require.True(t, m.rows[0].Item.PR.ViewerApprovalLoaded)
	require.Equal(
		t,
		"Approve failed: owner/repo#1: approve failed",
		ansi.Strip(m.toasts.Latest().Text),
	)
}

func TestApprovalFailureKeepsRowHiddenWhenNewFilterExcludesIt(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	key := github.MakePRKey(m.rows[0].Item.PR)
	m.beginApproval([]github.PRKey{key})
	m.cli.CI = github.CIStatusFailure // applied while the approval was in flight

	m, _ = updateModel(t, m, approvedMsg(key, errApproveTest))

	require.False(t, isShown(m, key))
	require.False(t, m.rows[0].Item.PR.ViewerApproved)
}

func TestApprovalFailureAfterRowLeftListRefreshes(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	key := github.MakePRKey(m.rows[0].Item.PR)
	m.beginApproval([]github.PRKey{key})
	m.replaceListItems(m.items[1:])
	m.rows = m.rows[1:]

	m, cmd := updateModel(t, m, approvedMsg(key, errApproveTest))

	require.NotNil(t, cmd)
	require.True(t, m.refreshing)
	require.Empty(t, m.pendingApprovals)
	require.Equal(
		t,
		"Approve failed: owner/repo#1: approve failed",
		ansi.Strip(m.toasts.Latest().Text),
	)
}

func TestApprovalSuccessAfterRowLeftListSettles(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	key := github.MakePRKey(m.rows[0].Item.PR)
	m.beginApproval([]github.PRKey{key})
	m.replaceListItems(m.items[1:])
	m.rows = m.rows[1:]

	m, _ = updateModel(t, m, approvedMsg(key, nil))

	require.Empty(t, m.pendingApprovals)
	require.False(t, m.refreshing)
	require.Equal(t, "Approved owner/repo#1", ansi.Strip(m.toasts.Latest().Text))
	require.Equal(t, 2, m.items[0].PR.Number)
	require.Equal(t, 2, m.rows[0].Item.PR.Number)
}

func TestApprovalSuccessInvalidatesInFlightRefresh(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	key := github.MakePRKey(m.rows[0].Item.PR)
	oldCache := m.metadataCache
	m.refreshing = true
	m.refreshCancellable = true
	m.queryGen = 5
	m.beginApproval([]github.PRKey{key})

	m, cmd := updateModel(t, m, approvedMsg(key, nil))

	require.NotNil(t, cmd)
	require.NotSame(t, oldCache, m.metadataCache)
	require.Equal(t, 6, m.queryGen)
	require.False(t, m.refreshing)
	require.True(t, m.filterHidden[key])

	// The superseded refresh still carries the PR as unapproved; it's dropped.
	stale := prtest.PR(1)
	stale.ViewerApproved = false
	m, _ = updateModel(t, m, refreshResultMsg{
		queryGen: 5,
		items:    []render.PRRowModel{{PR: stale}},
	})
	require.Len(t, m.rows, 2)
	require.True(t, github.IsViewerApproved(m.rows[0].Item.PR))
}

func TestRefreshDuringPendingApprovalKeepsRowHidden(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	key := github.MakePRKey(m.rows[0].Item.PR)
	m.beginApproval([]github.PRKey{key})

	fresh := []render.PRRowModel{{PR: prtest.PR(1)}, {PR: prtest.PR(2)}}
	m, _ = updateModel(t, m, refreshResultMsg{queryGen: m.queryGen, items: fresh})

	require.True(t, m.filterHidden[key])
	require.True(t, github.IsViewerApproved(*m.prForKey(key)))
	require.Equal(t, github.MakePRKey(prtest.PR(2)), m.rowKeyAt(m.cursor))
}

func TestBatchApprovalRestoresOnlyFailedKeys(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired,
		prtest.PR(1), prtest.PR(2), prtest.PR(3))
	k1, k2 := github.MakePRKey(m.rows[0].Item.PR), github.MakePRKey(m.rows[1].Item.PR)
	m.beginApproval([]github.PRKey{k1, k2})

	m, _ = updateModel(t, m, batchActionMsg{
		action:   tuiActionApproved,
		count:    2,
		failed:   1,
		keys:     []github.PRKey{k1},
		failures: []batchResult{{key: k2, ref: string(k2), err: errApproveTest}},
		approvals: []approvalResult{
			{key: k1, outcome: action.ApprovePosted},
			{key: k2, err: errApproveTest},
		},
	})

	require.True(t, m.filterHidden[k1])
	require.False(t, m.filterHidden[k2])
	require.False(t, m.rows[1].Item.PR.ViewerApproved)
	require.Empty(t, m.pendingApprovals)
}

func TestAggregateSkipRollsBackViewerFlag(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1), prtest.PR(2))
	key := github.MakePRKey(m.rows[0].Item.PR)
	m.beginApproval([]github.PRKey{key})

	msg := approvedMsg(key, nil)
	msg.outcome = action.ApproveSkippedAggregate
	m, _ = updateModel(t, m, msg)

	require.False(t, m.rows[0].Item.PR.ViewerApproved)
	require.False(t, m.filterHidden[key])
}

func TestPRStatusRespectsApprovalGeneration(t *testing.T) {
	m := approvalTestModel("", prtest.PR(1))
	key := github.MakePRKey(m.rows[0].Item.PR)
	unapproved := prtest.PR(1)
	unapproved.MergeStatus = github.MergeStatusCIFailed

	beforeBegin := m.approvalGen[key]
	m.beginApproval([]github.PRKey{key})
	duringPending := m.approvalGen[key]

	// Requested before the approval, arriving while it is pending.
	m, _ = updateModel(t, m, prStatusMsg{key: key, gen: beforeBegin, pr: unapproved})
	require.True(t, github.IsViewerApproved(m.rows[0].Item.PR))
	// Non-viewer fields still apply.
	require.Equal(t, github.MergeStatusCIFailed, m.rows[0].Item.PR.MergeStatus)

	m, _ = updateModel(t, m, approvedMsg(key, nil))

	// Requested while pending, arriving after settlement.
	m, _ = updateModel(t, m, prStatusMsg{key: key, gen: duringPending, pr: unapproved})
	require.True(t, github.IsViewerApproved(m.rows[0].Item.PR))

	// Requested after settlement: authoritative.
	m, _ = updateModel(
		t,
		m,
		prStatusMsg{
			key:       key,
			gen:       m.approvalGen[key],
			changeGen: m.prChangeGen[key],
			pr:        unapproved,
		},
	)
	require.False(t, m.rows[0].Item.PR.ViewerApproved)
}

func TestListApprovePromptsToUnapprove(t *testing.T) {
	pr := prtest.PR(1)
	pr.ViewerApproved = true
	h := newTUIHarness(t, listTUIModel(pr))
	h.Key("a").
		Wait("Unapprove " + pr.Ref() + "?").
		Assert([]string{"Reason", defaultUnapproveMessage})
	h.KeyEsc().WaitNot(defaultUnapproveMessage).Assert("unapprove")
}

func TestListApproveSkipsPending(t *testing.T) {
	pr := prtest.PR(1)
	m := listTUIModel(pr)
	m.beginApproval([]github.PRKey{github.MakePRKey(pr)})
	h := newTUIHarness(t, m)
	h.Key("a").Wait("Approval pending " + pr.Ref()).AssertNot("Approve " + pr.Ref() + "?")
}

func TestListApproveWithUnloadedViewerStateStillApproves(t *testing.T) {
	pr := prtest.PR(1)
	pr.ViewerApprovalLoaded = false
	h := newTUIHarness(t, listTUIModel(pr))
	h.Key("a").Wait("Approve " + pr.Ref() + "?").Assert([]string{"Yes", "No"})
}

func TestListApproveConfirmBeginsOnAccept(t *testing.T) {
	pr, other := prtest.PR(1), prtest.PR(2)
	pr.Title, other.Title = "First change", "Other change"
	m := listTUIModel(pr, other)
	m.sortColumn, m.sortAsc = constant.ColTitle, true
	m.cli.Review = constant.ReviewFilterSelfRequired
	pending, release := holdTUIRequest()
	defer release()
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return githubtest.JSONResponse(req, http.StatusOK, githubtest.ReviewComparison), nil
		}
		<-pending
		return githubtest.JSONResponse(req, http.StatusCreated, `{}`), nil
	})
	h := newTUIHarness(t, m)
	h.Wait(pr.Title).Key("a").Wait("Approve " + pr.Ref() + "?").Assert(pr.Title)
	h.Key("y").Wait("Approving " + pr.Ref()).AssertNot(pr.Title).Assert(other.Title)
	release()
	h.Wait("Approved " + pr.Ref()).AssertNot(pr.Title)
}

func TestBackgroundApprovalCompletionPreservesNewDiffQueue(t *testing.T) {
	for _, view := range []tuiView{tuiViewList, tuiViewDetail} {
		t.Run(fmt.Sprint(view), func(t *testing.T) {
			var posts atomic.Int32
			m := approvalTestModel("", prtest.PR(42), prtest.PR(2), prtest.PR(3))
			m.actions = actiontest.ApproveRunner(t, false, &posts)
			k1, k2, k3 := m.rowKeyAt(0), m.rowKeyAt(1), m.rowKeyAt(2)
			m.view, m.detailKey = view, k1
			m.detail.HeadSHA = "reviewed"
			m.detail.BaseRef = "main"
			m, cmd := updateModel(t, m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModAlt})
			done := actionDone(t, cmd)
			require.Equal(t, 1, m.actionsInFlight)
			result, ok := done.msg.(actionMsg)
			require.True(t, ok)
			require.NoError(t, result.err)
			require.EqualValues(t, 1, posts.Load())
			m.view, m.diffKey = tuiViewDiff, k2
			m.diffQueue = []github.PRKey{k3}

			m, _ = updateModel(t, m, done)
			require.Zero(t, m.actionsInFlight)

			require.Equal(t, k2, m.diffKey)
			require.Equal(t, []github.PRKey{k3}, m.diffQueue)
			require.False(t, m.diffLoading)
			require.Equal(t, tuiViewDiff, m.view)
		})
	}
}

func TestAlreadyApprovedResultSwapsStaleCache(t *testing.T) {
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(1))
	key := m.rowKeyAt(0)
	oldCache := m.metadataCache
	m.refreshing, m.queryGen = true, 5
	m.beginApproval([]github.PRKey{key})
	msg := approvedMsg(key, nil)
	msg.outcome = action.ApproveAlreadyViewer

	m, cmd := updateModel(t, m, msg)

	require.NotNil(t, cmd)
	require.NotSame(t, oldCache, m.metadataCache)
	require.Equal(t, 6, m.queryGen)
	require.True(t, m.refreshing)
	require.True(t, github.IsViewerApproved(m.rows[0].Item.PR))
}

func TestApproveMergeKeepsApprovedButSkipsPending(t *testing.T) {
	t.Run("already approved", func(t *testing.T) {
		pr := prtest.PR(1)
		pr.ViewerApproved = true
		h := newTUIHarness(t, listTUIModel(pr))
		h.Key("A").Wait("Approve & merge " + pr.Ref() + "?").Assert([]string{"No", "Yes"})
	})
	t.Run("pending", func(t *testing.T) {
		pr := prtest.PR(1)
		m := listTUIModel(pr)
		m.beginApproval([]github.PRKey{github.MakePRKey(pr)})
		h := newTUIHarness(t, m)
		h.Key("A").Wait("Approval pending " + pr.Ref()).AssertNot("Approve & merge")
	})
}

func TestApproveMergeBlocksAnotherApprovalUntilCompletion(t *testing.T) {
	for _, view := range []tuiView{tuiViewList, tuiViewDiff} {
		t.Run(fmt.Sprint(view), func(t *testing.T) {
			m := diffTestModel(prtest.PR(1))
			m.view = view
			key := m.rowKeyAt(0)
			m, _ = pressKey(t, m, tuiKeybindApproveMerge)
			if view == tuiViewList {
				model, _ := m.confirmAccept()
				var ok bool
				m, ok = model.(tuiModel)
				require.True(t, ok)
			}

			require.Equal(t, resultApprovalPending, m.approvalBlockReason(key, m.rows[0].Item.PR))
			m, _ = updateModel(t, m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModAlt})
			require.Equal(t, 1, m.approvalGen[key])
			require.False(t, m.confirmed.get(key).ViewerApproved)
		})
	}
}

func TestDiffApproveMergeAdvancesBeforeCompletion(t *testing.T) {
	first, next := prtest.PR(1), prtest.PR(2)
	m := diffTestModel(first, next)
	firstKey, nextKey := m.diffKey, github.MakePRKey(next)
	m.cacheDiffForTest(firstKey, "reviewed")
	m.cacheDiffForTest(nextKey, "other")
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return githubtest.JSONResponse(req, http.StatusOK, githubtest.ReviewComparison), nil
		}
		return githubtest.JSONResponse(req, http.StatusOK, "{}"), nil
	})

	m, cmd := pressKey(t, m, tuiKeybindApproveMerge)
	require.Equal(t, nextKey, m.diffKey)
	require.Equal(t, 1, m.actionsInFlight)
	require.Contains(t, m.pendingApprovals, firstKey)

	// Returning to the original diff must not let its completion advance again.
	m, _ = pressKey(t, m, tuiKeybindPrev)
	require.Equal(t, firstKey, m.diffKey)
	m, _ = updateModel(t, m, actionDone(t, cmd))
	require.Zero(t, m.actionsInFlight)
	require.Empty(t, m.pendingApprovals)
	require.Equal(t, constant.ValueMerged, m.confirmed.get(firstKey).State)
	require.Equal(t, firstKey, m.diffKey)
	require.Equal(t, []github.PRKey{nextKey}, m.diffQueue)
}

func TestApproveMergeFailureKeepsSuccessfulApproval(t *testing.T) {
	var posts atomic.Int32
	actions := actiontest.ApproveRunner(t, false, &posts)
	actions.GQL = nil
	// The runner accepts approval, but has no merge endpoint.
	m := approvalTestModel(constant.ReviewFilterSelfRequired, prtest.PR(42))
	m.actions = actions
	key := m.rowKeyAt(0)
	m, _ = pressKey(t, m, tuiKeybindApproveMerge)
	model, cmd := m.confirmAccept()
	var ok bool
	m, ok = model.(tuiModel)
	require.True(t, ok)
	done := actionDone(t, cmd)
	msg, ok := done.msg.(actionMsg)
	require.True(t, ok)
	require.Error(t, msg.err)

	m, _ = updateModel(t, m, done)

	require.EqualValues(t, 1, posts.Load())
	require.Empty(t, m.pendingApprovals)
	pr := m.rows[0].Item.PR
	require.True(t, github.IsViewerApproved(pr))
	require.False(t, isShown(m, key))
	require.True(t, m.toasts.Latest().IsErr)
	want := fmt.Sprintf("Merge failed: %s: %v", pr.Ref(), github.WithErrorDetail(msg.err))
	require.Equal(t, want, ansi.Strip(m.toasts.Latest().Text))
}

func TestApproveMergeBatchSettlesApprovalAndMergeFailures(t *testing.T) {
	var posts atomic.Int32
	m := approvalTestModel(
		constant.ReviewFilterSelfRequired,
		prtest.PR(42),
		prtest.PR(43),
	)
	m.actions = actiontest.ApproveRunner(t, false, &posts)
	m.actions.GQL = nil
	k1, k2 := m.rowKeyAt(0), m.rowKeyAt(1)
	m.selected[k1], m.selected[k2] = true, true
	m, _ = pressKey(t, m, tuiKeybindApproveMerge)
	model, cmd := m.confirmAccept()
	var ok bool
	m, ok = model.(tuiModel)
	require.True(t, ok)
	require.Len(t, m.pendingApprovals, 2)

	m, _ = updateModel(t, m, cmd())

	require.EqualValues(t, 1, posts.Load())
	require.Empty(t, m.pendingApprovals)
	require.True(t, github.IsViewerApproved(m.rows[0].Item.PR))
	require.False(t, github.IsViewerApproved(m.rows[1].Item.PR))
	require.False(t, isShown(m, k1))
	require.True(t, isShown(m, k2))
	require.True(t, m.toasts.Latest().IsErr)
}

func TestDiffApproveAdvancesInstantlyToPrefetchedDiff(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := diffTestModel(first, second)
	key := github.MakePRKey(second)
	m.diffCache = map[github.PRKey]diffFetchedMsg{
		key: {key: key, diff: "+next change", fetchedAt: time.Now()},
	}
	m.cacheDiffForTest(m.diffKey, "reviewed")
	pending, release := holdTUIRequest()
	defer release()
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return githubtest.JSONResponse(req, http.StatusOK, githubtest.ReviewComparison), nil
		}
		if req.Method != http.MethodPost || req.URL.Path != "/repos/owner/repo/pulls/1/reviews" {
			return githubtest.JSONResponse(req, http.StatusNotFound, `{}`), nil
		}
		<-pending
		return githubtest.JSONResponse(req, http.StatusCreated, `{}`), nil
	})
	h := newTUIHarness(t, m)
	h.Key("a").Wait("[2/2] " + second.Ref()).Assert("+next change")
	release()
	h.Wait("Approved " + first.Ref()).Assert("[2/2] " + second.Ref())
}

func TestDiffApproveOnApprovedPRPromptsWithoutAdvancing(t *testing.T) {
	pr := prtest.PR(1)
	pr.ViewerApproved = true
	m := diffTestModel(pr, prtest.PR(2))
	m.cacheDiffForTest(github.MakePRKey(prtest.PR(2)), "")
	h := newTUIHarness(t, m)
	h.Key("a").Wait("Unapprove " + pr.Ref() + "?").Assert(defaultUnapproveMessage)
	h.KeyEsc().WaitNot(defaultUnapproveMessage).Assert("[1/2] " + pr.Ref())
}

func TestDiffApproveOnLastPRReturnsToList(t *testing.T) {
	pr := prtest.PR(1)
	m := diffTestModel(pr)
	m.cacheDiffForTest(m.diffKey, "reviewed")
	m.cfg = &config.Config{}
	pending, release := holdTUIRequest()
	defer release()
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return githubtest.JSONResponse(req, http.StatusOK, githubtest.ReviewComparison), nil
		}
		<-pending
		return githubtest.JSONResponse(req, http.StatusCreated, `{}`), nil
	})
	h := newTUIHarness(t, m)
	h.Wait("[1/1] " + pr.Ref()).Key("a").Wait("All PRs ▾").AssertNot("[1/1]")
	release()
	h.Wait("Approved " + pr.Ref())
}

func TestDiffApproveCompletionDoesNotNavigate(t *testing.T) {
	m := diffTestModel(prtest.PR(1), prtest.PR(2), prtest.PR(3))
	k1, k2 := github.MakePRKey(prtest.PR(1)), github.MakePRKey(prtest.PR(2))
	m.cacheDiffForTest(k2, "")
	m, _ = pressKey(t, m, tuiKeybindApprove)
	require.Equal(t, k2, m.diffKey)

	msg := approvedMsg(k1, nil)
	msg.navigated = true
	m, _ = updateModel(t, m, msg)
	// An out-of-order second completion must not navigate either.
	m, _ = updateModel(t, m, msg)

	require.Equal(t, k2, m.diffKey)
	require.Equal(t, []github.PRKey{github.MakePRKey(prtest.PR(3))}, m.diffQueue)
}

func TestDiffAdvanceWaitsForInFlightFetch(t *testing.T) {
	m := diffTestModel(prtest.PR(1), prtest.PR(2))
	k2 := github.MakePRKey(prtest.PR(2))
	m.diffInFlight = github.PRKeys{k2: true}

	m, cmd := pressKey(t, m, tuiKeybindNext)

	require.NotNil(t, cmd)
	frames, ok := cmd().(tea.BatchMsg)
	require.True(t, ok)
	require.Len(t, frames, 2, "the toast border and entrance animate during the in-flight fetch")
	for _, frame := range frames {
		require.IsType(t, anim.FrameMsg{}, frame())
	}
	require.True(t, m.diffLoading)
	require.Equal(t, k2, m.diffAwaitKey)

	m, _ = updateModel(t, m, diffFetchedMsg{index: -1, key: k2})
	require.Equal(t, k2, m.diffKey)
	require.False(t, m.diffLoading)
}

func TestDiffKeysIgnoredWhileNextDiffLoads(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := diffTestModel(first, second)
	m.cfg = &config.Config{}
	m.diffInFlight = github.PRKeys{github.MakePRKey(second): true}
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		t.Error("approval or duplicate fetch dispatched while loading the next diff")
		return githubtest.JSONResponse(req, http.StatusBadRequest, `{}`), nil
	})
	h := newTUIHarness(t, m)
	h.Key("n").Wait("Diffing " + second.Ref()).Assert("[1/2] " + first.Ref() + " »")
	h.Key("a").KeyEsc().Wait("All PRs ▾").AssertNot("Approving")
}

func TestDiffPrefetchWithStaleHeadRefetches(t *testing.T) {
	pr2 := prtest.PR(2)
	pr2.HeadSHA = "new"
	m := diffTestModel(prtest.PR(1), pr2)
	k2 := github.MakePRKey(pr2)
	m.cacheDiffForTest(k2, "old")

	m, cmd := pressKey(t, m, tuiKeybindNext)

	require.NotNil(t, cmd)
	require.True(t, m.diffLoading)
	require.Equal(t, k2, m.diffAwaitKey)
	require.True(t, m.diffInFlight[k2])
}

func TestDiffAwaitedPrefetchWithChangedHeadRefetches(t *testing.T) {
	pr2 := prtest.PR(2)
	pr2.HeadSHA = "old"
	m := diffTestModel(prtest.PR(1), pr2)
	k1, k2 := m.diffKey, github.MakePRKey(pr2)
	_ = m.prefetchNext()
	m.updateConfirmed(k2, func(pr *github.PullRequest) { pr.HeadSHA = "new" })
	m, _ = pressKey(t, m, tuiKeybindNext)

	m, cmd := updateModel(t, m, diffFetchedMsg{
		index:            -1,
		key:              k2,
		headSHA:          "old",
		requestedHeadSHA: "old",
		diff:             "stale diff",
	})

	require.NotNil(t, cmd)
	require.True(t, m.diffLoading)
	require.Equal(t, k2, m.diffAwaitKey)
	require.Equal(t, k1, m.diffKey)
	require.True(t, m.diffInFlight[k2])
	require.Empty(t, m.diff)
}

func TestDiffFetchAcceptsHeadAheadOfUnchangedRow(t *testing.T) {
	pr := prtest.PR(1)
	pr.HeadSHA = "old"
	m := diffTestModel(pr)
	key := m.diffKey
	_ = m.openDiff(key, 0)

	m, _ = updateModel(t, m, diffFetchedMsg{
		index: -1, key: key, headSHA: "new", requestedHeadSHA: "old",
	})

	require.False(t, m.diffLoading)
	require.Empty(t, m.diffAwaitKey)
	require.Equal(t, key, m.diffKey)
	require.Empty(t, m.diffInFlight)
}

func TestDiffFetchAfterExitCachesWithoutReopening(t *testing.T) {
	m := diffTestModel(prtest.PR(1), prtest.PR(2))
	k2 := github.MakePRKey(prtest.PR(2))
	m, _ = pressKey(t, m, tuiKeybindNext) // waiting on k2
	m, _ = pressKey(t, m, "q")            // leave the diff view
	require.Equal(t, tuiViewList, m.view)

	m, _ = updateModel(t, m, diffFetchedMsg{index: -1, key: k2})

	require.Equal(t, tuiViewList, m.view)
	require.Contains(t, m.diffCache, k2)
	require.Empty(t, m.diffAwaitKey)
}

func TestDiffPrevRecordsOutgoingKeyInHistory(t *testing.T) {
	m := diffTestModel(prtest.PR(1), prtest.PR(2))
	k1, k2 := github.MakePRKey(prtest.PR(1)), github.MakePRKey(prtest.PR(2))
	m.cacheDiffForTest(k2, "")
	m, _ = pressKey(t, m, tuiKeybindNext)
	require.Equal(t, []github.PRKey{k1}, m.diffHistory)

	m, _ = pressKey(t, m, tuiKeybindPrev)

	require.Empty(t, m.diffHistory)
	require.Equal(t, []github.PRKey{k2}, m.diffQueue)
	require.Equal(t, k1, m.diffAwaitKey)
}

func TestRenderPRStatusLine(t *testing.T) {
	pr := prtest.PR(1)
	pr.MergeStatus = github.MergeStatusCIFailed
	pr.ViewerApproved = true
	m := approvalTestModel("", pr)

	require.Equal(
		t,
		"CI failed · Review required · "+render.ActiveIcons.Check+" Approved by you",
		ansi.Strip(m.renderPRStatusLine(pr)),
	)

	// "Needs your review" already covers a required review.
	pr.ViewerApproved = false
	require.Equal(
		t,
		"CI failed · Needs your review",
		ansi.Strip(m.renderPRStatusLine(pr)),
	)

	// ...and "Needs review".
	pr.MergeStatus = github.MergeStatusBlocked
	require.Equal(t, "Needs your review", ansi.Strip(m.renderPRStatusLine(pr)))

	// Once approved, "Needs review" means other reviewers are still needed.
	pr.ViewerApproved = true
	require.Equal(
		t,
		"Needs review · "+render.ActiveIcons.Check+" Approved by you",
		ansi.Strip(m.renderPRStatusLine(pr)),
	)

	pr.IsDraft = true
	pr.Author.Login = "viewer"
	require.Equal(
		t,
		"Draft · Review required · Your PR",
		ansi.Strip(m.renderPRStatusLine(pr)),
	)
}

func TestRenderPRStatusLineReviewStates(t *testing.T) {
	for _, tt := range []struct {
		name    string
		prepare func(*github.PullRequest)
		want    string
	}{
		{
			name: "approved by another reviewer",
			prepare: func(pr *github.PullRequest) {
				pr.MergeStatus = github.MergeStatusReady
				pr.ReviewDecision = constant.ReviewApproved
			},
			want: "Ready to merge",
		},
		{
			name: "approved with failing CI",
			prepare: func(pr *github.PullRequest) {
				pr.MergeStatus = github.MergeStatusCIFailed
				pr.ReviewDecision = constant.ReviewApproved
			},
			want: "CI failed · Approved",
		},
		{
			name: "ready without required reviews",
			prepare: func(pr *github.PullRequest) {
				pr.MergeStatus = github.MergeStatusReady
				pr.ReviewDecision = ""
			},
			want: "Ready to merge",
		},
		{
			name: "ready with review decision unavailable",
			prepare: func(pr *github.PullRequest) {
				pr.MergeStatus = github.MergeStatusReady
				pr.ReviewDecisionLoaded = false
			},
			want: "Ready to merge",
		},
		{
			name:    "draft",
			prepare: func(pr *github.PullRequest) { pr.IsDraft = true },
			want:    "Draft · Review required",
		},
		{
			name:    "changes requested",
			prepare: func(pr *github.PullRequest) { pr.ReviewDecision = constant.ReviewChanges },
			want:    "Changes requested",
		},
		{
			name: "changes requested after viewer approval",
			prepare: func(pr *github.PullRequest) {
				pr.ReviewDecision = constant.ReviewChanges
				pr.ViewerApproved = true
			},
			want: "Changes requested · " + render.ActiveIcons.Check + " Approved by you",
		},
		{
			name: "changes requested with failing CI",
			prepare: func(pr *github.PullRequest) {
				pr.ReviewDecision = constant.ReviewChanges
				pr.MergeStatus = github.MergeStatusCIFailed
			},
			want: "CI failed · Changes requested",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pr := prtest.PR(1)
			tt.prepare(&pr)
			m := approvalTestModel("", pr)

			require.Equal(t, tt.want, ansi.Strip(m.renderPRStatusLine(pr)))
		})
	}
}

func TestRenderPRStatusLineSpacesPills(t *testing.T) {
	render.UseIcons(render.IconsNerd)
	t.Cleanup(func() { render.UseIcons(render.IconsUnicode) })
	pr := prtest.PR(1)
	pr.MergeStatus = github.MergeStatusCIFailed
	m := approvalTestModel("", pr)

	want := m.renderDetailStatus(pr) + " " +
		statusBadge("Needs your review", "", render.ColorGitHubAccent,
			lg.NewStyle().Foreground(render.ColorGitHubAccent))
	require.Equal(t, want, m.renderPRStatusLine(pr))
}

func TestDetailViewLinksHeadBranch(t *testing.T) {
	pr := prtest.PR(1)
	pr.HeadRepoNWO = "contributor/fork"
	pr.HeadRefName = "feature/issue#7"
	const want = "https://github.com/contributor/fork/tree/feature/issue%237"
	m := actionViewTestModel(tuiViewDetail, pr)
	m.syncDetailView()
	content := m.View().Content
	lines := strings.Split(ansi.Strip(content), constant.Newline)
	row := slices.IndexFunc(lines, func(line string) bool {
		return strings.Contains(line, "Branch: "+pr.HeadRefName)
	})
	require.NotEqual(t, -1, row)
	col := strings.Index(lines[row], pr.HeadRefName)
	screen := canvas.Parse(content, m.reviewWidthMethod())
	require.Equal(t, want, screen.CellAt(col, row).Link.URL)
	require.Equal(t, want, screen.CellAt(col+len(pr.HeadRefName)-1, row).Link.URL)
}

func TestDiffHeaderTruncatesTitleBeforeStatus(t *testing.T) {
	const title = "owner/repo#1 » a long title that keeps going"
	require.Equal(
		t,
		"owner/repo#1 » a long title tha…  Status",
		bloom.Render(40, 1, diffHeader(title, "Status")),
	)
	require.Equal(
		t,
		"short                             Status",
		bloom.Render(40, 1, diffHeader("short", "Status")),
	)

	require.Equal(
		t,
		"owner/repo#1 » a long t…",
		bloom.Render(24, 1, diffHeader(title, "A very long status")),
	)
}

func TestDiffHeaderPreservesLinksAndTerminalCellWidths(t *testing.T) {
	const url = "https://example.com/change"
	const title = "A long title with an emoji ⬆️ near the end"
	const status = "⬆️ OK"
	header := diffHeader(ansi.SetHyperlink(url)+title+ansi.SetHyperlink(""), status)
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		root := bloom.New(bloom.WithWidthMethod(method))
		width := diffHeaderMinTitle + len(helpGap) + method.StringWidth(status)
		line := root.Render(width, 1, header)
		require.Equal(
			t,
			method.Truncate(title, diffHeaderMinTitle, render.ValueEllipsis)+helpGap+status,
			ansi.Strip(line),
		)
		screen := canvas.Parse(line, method)
		require.Equal(t, url, screen.CellAt(0, 0).Link.URL)
		require.Empty(t, screen.CellAt(width-1, 0).Link.URL)
		require.Equal(
			t,
			method.Truncate(title, width-1, render.ValueEllipsis),
			ansi.Strip(root.Render(width-1, 1, header)),
		)
	}
}

func TestCyclePreset(t *testing.T) {
	failing, passing := prtest.PR(1), prtest.PR(2)
	failing.Title, passing.Title = "Failing change", "Passing change"
	failing.MergeStatus = github.MergeStatusCIFailed
	m := listTUIModel(failing, passing)
	m.cli.Preset = "Removed from config"
	h := newTUIHarness(t, m)
	h.Key("f").Wait("Needs your review ▾").Assert(passing.Title).AssertNot(failing.Title)
	for _, preset := range []string{"Waiting for CI", "Approved by you", "Mergeable", "Outdated", "Blocked", "All PRs"} {
		h.Key("f").Wait(preset + " ▾")
	}
	h.Assert([]string{failing.Title, passing.Title})
	h.Key("F").Wait("Blocked ▾").Assert(failing.Title).AssertNot(passing.Title)
}

func TestCyclePresetUsesConfiguredPresets(t *testing.T) {
	failing, passing := prtest.PR(1), prtest.PR(2)
	failing.Title, passing.Title = "Broken build", "Working build"
	failing.MergeStatus = github.MergeStatusCIFailed
	m := listTUIModel(failing, passing)
	m.cfg.TUI.Presets.Filters = []config.TUIPresetConfig{{Name: "Broken", Filter: "ci:failure"}}
	h := newTUIHarness(t, m)
	h.Key("f").Wait("Broken ▾").Assert(failing.Title).AssertNot(passing.Title)
	h.Key("f").Wait("All PRs ▾").Assert(passing.Title)
}

func TestLocalFiltersSurviveRefresh(t *testing.T) {
	failing := prtest.PR(1)
	failing.MergeStatus = github.MergeStatusCIFailed
	m := approvalTestModel("", prtest.PR(2))
	m.cli.CI = github.CIFilterNotFailing

	fresh := []render.PRRowModel{{PR: failing}, {PR: prtest.PR(2)}}
	m, _ = updateModel(t, m, refreshResultMsg{queryGen: m.queryGen, items: fresh})

	require.Len(t, m.rows, 2, "rows outside the CI filter are kept, hidden")
	require.False(t, isShown(m, github.MakePRKey(failing)))
	require.True(t, isShown(m, github.MakePRKey(prtest.PR(2))))
}

func TestOverlayCIOnlyChangeAppliesWithoutRefetch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	failing := prtest.PR(1)
	failing.MergeStatus = github.MergeStatusCIFailed
	m := approvalTestModel("", failing, prtest.PR(2))
	m.cfg = &config.Config{}
	m.showOptions = true
	m.optionsPicker = m.newFilterPicker()
	m.optionsPicker.Values[filterRowCI] = filterChoiceIndex(filterRowCI, github.CIFilterNotFailing)

	model, cmd := m.applyFilterOptions()
	m, ok := model.(tuiModel)
	require.True(t, ok)

	require.Nil(t, cmd)
	require.False(t, m.refreshing)
	require.Equal(t, github.CIFilterNotFailing, m.cli.CI)
	require.False(t, isShown(m, github.MakePRKey(failing)))
}

func TestTagSeparatorSetsPresetApart(t *testing.T) {
	m := approvalTestModel("")
	m.cfg = &config.Config{}
	m.cli.Preset = "Needs your review"
	m.cli.NoBot = true

	line := testListSeparator(&m)

	require.Equal(
		t,
		"┤ bots:hide │ All Time ▾ │ Needs your review ▾ ├─",
		line[len(line)-len("┤ bots:hide │ All Time ▾ │ Needs your review ▾ ├─"):],
	)

	// Narrow: the option filters are shortened, the preset stays whole.
	m.width = 31
	m.cli.State = constant.ValueMerged
	line = testListSeparator(&m)
	require.Equal(t, "┤ sta… │ Needs your review ▾ ├─", line)
}

func TestCyclePresetIsRestoredOnNextLaunch(t *testing.T) {
	newTUIHarness(t, listTUIModel(prtest.PR(1))).Key("f").Wait("Needs your review ▾")

	st, err := config.LoadTUIState()
	require.NoError(t, err)
	cfg := &config.Config{}
	config.ApplyTUIState(cfg, st)
	cli := testCLI()
	applyTUIFilterDefaults(cli, cfg)
	require.Equal(t, "Needs your review", cli.Preset)
}

func TestDiffArrowKeysNavigateQueue(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	m := diffTestModel(first, second)
	k2 := github.MakePRKey(second)
	m.diff = "+first change"
	m.diffCache = map[github.PRKey]diffFetchedMsg{
		k2: {key: k2, diff: "+second change", fetchedAt: time.Now()},
	}
	var reads atomic.Int32
	firstFetch, release := holdTUIRequest()
	defer release()
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusOK, `{"head":{"sha":"fixture"}}`), nil
	})
	m.actions.DiffClient = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/repos/owner/repo/pulls/1":
			reads.Add(1)
			<-firstFetch
			return githubtest.JSONResponse(req, http.StatusOK, "+reloaded first change"), nil
		case "/repos/owner/repo/pulls/2":
			t.Error("refetched a cached diff")
			return githubtest.JSONResponse(req, http.StatusBadRequest, ""), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{}`), nil
		}
	}).REST
	h := newTUIHarness(t, m)
	h.Wait("[1/2] " + first.Ref()).Assert("+first change")
	h.KeyRight().Wait("[2/2] " + second.Ref()).Wait("+second change").WaitNot("+first change")
	h.KeyLeft().Wait("Diffing " + first.Ref()).Assert("+second change")
	release()
	h.Wait("[1/2] " + first.Ref()).Wait("+reloaded first change")
	h.KeyRight().Wait("[2/2] " + second.Ref()).Wait("+second change")
	h.KeyLeft().Wait("[1/2] " + first.Ref()).Wait("+reloaded first change")
	require.EqualValues(t, 1, reads.Load())
}

func TestEmptyOverlayExplainsFilteredResults(t *testing.T) {
	failing := prtest.PR(1)
	failing.Title, failing.MergeStatus = "Failing build", github.MergeStatusCIFailed
	h := newTUIHarness(t, listTUIModel(failing))
	h.Wait(failing.Title).Key("f").Wait("No pull requests match the current filter")
	h.SendProgram(refreshResultMsg{}).Wait("No pull requests found for the current query")
}

// TestWaitingForCIFollowsSearchedAuthors ties the authors the search query
// restricts to with the scope:self term in the default Waiting for CI preset.
func TestWaitingForCIFollowsSearchedAuthors(t *testing.T) {
	tests := []struct {
		name      string
		authors   []string
		teams     []string
		wantQuery string // author qualifiers in the query; empty skips the check
		wantSelf  bool
	}{
		{name: "self", authors: []string{"@me"}, wantQuery: "author:@me", wantSelf: true},
		{name: "self alias", authors: []string{"me"}, wantQuery: "author:@me", wantSelf: true},
		{name: "login", authors: []string{"ALICE"}, wantQuery: "author:ALICE", wantSelf: true},
		{
			name:      "self minus someone",
			authors:   []string{"@me", "!bob"},
			wantQuery: "author:@me -author:bob",
			wantSelf:  true,
		},
		{
			name:      "self and all",
			authors:   []string{"@me", "all"},
			wantQuery: "author:@me",
			wantSelf:  true,
		},
		{
			name:      "cancelled other author",
			authors:   []string{"@me", "bob", "!bob"},
			wantQuery: "author:@me",
			wantSelf:  true,
		},
		{name: "cancelled self", authors: []string{"@me", "!@me"}, wantSelf: false},
		{
			name:      "negated only",
			authors:   []string{"!bob"},
			wantQuery: "-author:bob",
			wantSelf:  false,
		},
		{name: "self and other", authors: []string{"@me", "bob"}, wantSelf: false},
		{name: "everyone", authors: []string{"all"}, wantSelf: false},
		{name: "team", authors: []string{"@me"}, teams: []string{"ops"}, wantSelf: false},
		{name: "negated team", authors: []string{"@me"}, teams: []string{"!ops"}, wantSelf: false},
		{
			name:      "negated team containing the viewer",
			authors:   []string{"alice"},
			teams:     []string{"!ops"},
			wantQuery: "-author:bob",
			wantSelf:  false,
		},
		{
			name:     "cancelled team",
			authors:  []string{"@me"},
			teams:    []string{"ops", "!ops"},
			wantSelf: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli := &cli.CLI{
				Author: &cli.CSVFlag{Values: tt.authors},
				Team:   cli.CSVFlag{Values: tt.teams},
			}
			cli.Normalize(&config.Config{Default: config.Defaults{
				Limit:  constant.DefaultLimit,
				State:  constant.ValueOpen,
				Output: constant.ValueTable,
				Sort:   constant.ValueName,
				Match:  "title",
			}})
			if tt.wantQuery != "" {
				// Without a plugin on PATH, teams resolve from config.
				t.Setenv("PATH", "")
				params, err := search.BuildQuery(cli, &config.Config{
					Teams: map[string][]string{"ops": {"alice", "bob"}},
				})
				require.NoError(t, err)
				require.True(t, strings.HasSuffix(params.Query, " "+tt.wantQuery), params.Query)
			}

			pr := prtest.PR(1)
			pr.Author.Login = "alice"
			pr.MergeStatus = github.MergeStatusCIPending
			m := approvalTestModel("", pr)
			m.login = "alice"
			m.cli = cli
			m.cli.Preset = "Waiting for CI"

			require.Equal(t, tt.wantSelf, m.searchesSelf())
			require.Equal(t, tt.wantSelf, isShown(m, github.MakePRKey(pr)))
		})
	}
}

func TestCyclePresetSkipsUnavailablePresets(t *testing.T) {
	pr := prtest.PR(1)
	pr.Title, pr.Author.Login = "My change", "viewer"
	m := listTUIModel(pr)
	m.cli.Author = &cli.CSVFlag{Values: []string{constant.ValueAtMe}}
	m.cli.Preset = "Needs your review"
	h := newTUIHarness(t, m)
	h.Wait("All PRs ▾").Assert(pr.Title).AssertNot("Needs your review ▾")
	for _, preset := range []string{"Waiting for CI", "Mergeable", "Outdated", "Blocked", "All PRs", "Waiting for CI"} {
		h.Key("f").Wait(preset + " ▾")
	}
}

func TestUnavailablePresetSurvivesStateSaveAndReturns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	saved := &config.Config{}
	saved.TUI.Filters.Preset = "Needs your review"
	require.NoError(t, config.SaveTUIState(saved))

	st, err := config.LoadTUIState()
	require.NoError(t, err)
	cfg := &config.Config{}
	config.ApplyTUIState(cfg, st)
	opts := testCLI()
	opts.Author = &cli.CSVFlag{Values: []string{constant.ValueAtMe}}
	applyTUIFilterDefaults(opts, cfg)
	require.Equal(t, "Needs your review", opts.Preset)

	failing := prtest.PR(1)
	failing.MergeStatus = github.MergeStatusCIFailed
	m := approvalTestModel("", failing)
	m.cfg = cfg
	m.cli = opts
	key := github.MakePRKey(failing)
	require.True(t, m.searchesSelf())
	require.True(t, isShown(m, key), "an unavailable preset filters nothing")

	m.optionsPicker = m.newFilterPicker()
	m.persistFilterState()
	st, err = config.LoadTUIState()
	require.NoError(t, err)
	require.Equal(t, "Needs your review", st.Filters.Preset, "unrelated saves keep the preset")

	m.cli.Author = &cli.CSVFlag{Values: []string{constant.ValueAll}}
	require.False(t, isShown(m, key), "the preset filters again once available")
}

func TestCyclePresetBackFromUnavailablePreset(t *testing.T) {
	m := listTUIModel(prtest.PR(1))
	m.cli.Author = &cli.CSVFlag{Values: []string{constant.ValueAtMe}}
	m.cli.Preset = "Needs your review"
	newTUIHarness(t, m).Key("F").Wait("Blocked ▾")
}

func TestCyclePresetWithNoAvailablePresets(t *testing.T) {
	m := listTUIModel(prtest.PR(1))
	m.cfg.TUI.Presets.Filters = []config.TUIPresetConfig{
		{Name: "Mine", Filter: "mine", When: "scope:self"},
	}
	h := newTUIHarness(t, m)
	for _, key := range []string{"f", "F"} {
		h.Key(key).
			Locate(reel.Contains("All PRs ▾")).
			LeftClick().
			Wait("✓ All PRs").
			AssertNot("Mine")
		h.KeyEsc().WaitNot("✓ All PRs")
	}
}

func TestFailedApprovalProjectsLatestConfirmedRead(t *testing.T) {
	pr := prtest.PR(1)
	m := approvalTestModel("", pr)
	key := github.MakePRKey(pr)
	m.beginApproval([]github.PRKey{key})
	require.False(t, m.confirmed.get(key).ViewerApproved)
	pr.ViewerApproved = true
	m, _ = updateModel(
		t,
		m,
		refreshResultMsg{items: render.BuildPRRowModels([]github.PullRequest{pr}, "", nil)},
	)
	m.settleApprovals([]approvalResult{{key: key, err: errApproveTest}})
	require.True(t, m.confirmed.get(key).ViewerApproved)
	require.True(t, m.prForKey(key).ViewerApproved)
}

func approvalTestModel(review string, prs ...github.PullRequest) tuiModel {
	cli := testCLI()
	cli.Review = review
	items := make([]render.PRRowModel, len(prs))
	rows := make([]render.TableRow, len(prs))
	for i, pr := range prs {
		items[i] = render.PRRowModel{PR: pr, MergeStatus: pr.MergeStatus}
		rows[i] = render.TableRow{Item: items[i]}
	}
	return tuiModel{
		cli:           cli,
		items:         items,
		confirmed:     newConfirmedPRList(items),
		rows:          rows,
		selected:      make(github.PRKeys),
		styles:        newTuiStyles(),
		login:         "viewer",
		metadataCache: search.NewMetadataCache(),
		width:         80,
		height:        20,
		p:             testPRL,
	}
}

func updateModel(t *testing.T, m tuiModel, msg tea.Msg) (tuiModel, tea.Cmd) {
	t.Helper()
	model, cmd := m.Update(msg)
	tm, ok := model.(tuiModel)
	require.True(t, ok)
	return tm, cmd
}

func pressKey(t *testing.T, m tuiModel, keyText string) (tuiModel, tea.Cmd) {
	t.Helper()
	return updateModel(t, m, tea.KeyPressMsg{Code: rune(keyText[0]), Text: keyText})
}

// isShown reports whether key's row is in the visible list.
func isShown(m tuiModel, key github.PRKey) bool {
	idx := m.resolveIndex(key, -1)
	return idx >= 0 && !m.isRowHidden(idx)
}

func approvedMsg(key github.PRKey, err error) actionMsg {
	return actionMsg{key: key, index: -1, ref: string(key), action: tuiActionApproved, err: err}
}

// diffTestModel shows the first PR's diff with the rest queued.
func diffTestModel(prs ...github.PullRequest) tuiModel {
	m := approvalTestModel("", prs...)
	m.view = tuiViewDiff
	m.diffKey = github.MakePRKey(prs[0])
	for _, pr := range prs[1:] {
		m.diffQueue = append(m.diffQueue, github.MakePRKey(pr))
	}
	m.diffQueueTotal = len(prs)
	m.diffQueuePos = 1
	return m
}
