package tui //nolint:testpackage // exercises unexported internals

import (
	"net/http"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/event/eventtest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/x/ansi"
	"github.com/stretchr/testify/require"
)

const mergedEventNode = `{"id":"PR_node","state":"MERGED","updatedAt":"2025-08-11T10:00:00Z","headRefOid":"new-head"}`

const eventStatusFields = "id headRefOid mergeStateStatus reviewDecision " +
	"commits(last:1){nodes{commit{id statusCheckRollup{state contexts(first:1){totalCount}} checkSuites(first:50){totalCount pageInfo{hasNextPage endCursor} nodes{conclusion checkRuns(first:1){totalCount}}}}}} " +
	"state isDraft updatedAt baseRefName"

func TestTUIQueuesEventsDuringRefresh(t *testing.T) {
	m := approvalTestModel("", prtest.PR(1), prtest.PR(2))
	m.gql = eventTestClient(t, mergedEventNode, event.ScopeStatus)
	m.autoRefresh = true
	m.refreshing = true
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	key := m.rowKeyAt(0)
	m.eventStreams.Listeners[key] = func() {}
	m.eventStreams.Pending[key] = event.ScopeStatus
	m, _ = updateModel(t, m, event.ChangesMsg{})
	require.NotEmpty(t, m.pendingEvents)
	require.Zero(t, m.queryGen)

	m.refreshing = false
	cmd := m.refreshFromEvents()
	require.Empty(t, m.pendingEvents)
	require.NotNil(t, cmd)
	msg, ok := cmd().(changedPRsMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	require.Len(t, msg.items, 1)
	require.Equal(t, key, github.MakePRKey(msg.items[0].PR))
	require.False(t, m.refreshing)
	require.Zero(t, m.queryGen)
}

func TestUnavailableEventStreamKeepsPeriodicRefresh(t *testing.T) {
	pr := prtest.PR(1)
	m := approvalTestModel("", pr)
	m.autoRefresh = true
	m.eventStreams = eventtest.Streams(http.StatusForbidden)
	t.Cleanup(m.eventStreams.Close)
	m.eventStreams.Sync([]github.PullRequest{pr})
	m.eventStreams.Workers.Wait()
	require.Empty(t, m.eventStreams.TakeChanges())

	m, cmd := updateModel(t, m, refreshTickMsg{id: m.refreshID})
	require.True(t, m.refreshing)
	require.NotNil(t, cmd)
}

func TestTUIEventClearsConflictWithPollingOff(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	pr := prtest.PR(1)
	pr.MergeStatus = github.MergeStatusConflict
	m := approvalTestModel("", pr)
	m.cfg = &config.Config{}
	m.tty = true
	m.cli.Columns.Values = []string{constant.ColRef}
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m, attach := updateModel(
		t,
		m,
		refreshResultMsg{items: render.BuildPRRowModels([]github.PullRequest{pr}, "", nil)},
	)
	require.Empty(t, m.eventStreams.Listeners)
	require.NotNil(t, attach)
	m, _ = updateModel(t, m, attach())
	require.Contains(t, m.eventStreams.Listeners, github.MakePRKey(pr))
	require.Equal(
		t,
		ansi.Force().Hyperlink(pr.URL, render.StyleHeading.Render(pr.Ref())),
		m.rows[0].Cells[0].Text,
	)

	m, _ = pressKey(t, m, tuiKeybindToggleRefresh)
	require.True(t, m.autoRefresh)
	m, _ = pressKey(t, m, tuiKeybindToggleRefresh)
	require.False(t, m.autoRefresh)
	require.Contains(t, m.eventStreams.Listeners, github.MakePRKey(pr))
	select {
	case <-m.eventStreams.Wake:
	case <-time.After(3 * time.Second):
		t.Fatal("missing stream notification")
	}
	const clean = `{"id":"PR_node","state":"OPEN","updatedAt":"2025-08-11T10:00:00Z","mergeStateStatus":"CLEAN"}`
	m.gql = eventTestClient(t, clean, event.ScopeStatusAndReviews)
	m, cmd := updateModel(t, m, event.ChangesMsg{})
	require.True(t, m.changedRefreshInFlight)
	batch, ok := cmd().(tea.BatchMsg)
	require.True(t, ok)
	// The first command waits for the next event, the second refreshes this PR.
	require.Len(t, batch, 2)
	m, cmd = updateModel(t, m, batch[1]())
	require.Equal(t, github.MergeStatusReady, m.confirmed.prs[0].MergeStatus)
	require.Equal(
		t,
		ansi.Force().Hyperlink(pr.URL, m.p.Theme.BoldGreen.Render(pr.Ref())),
		m.rows[0].Cells[0].Text,
	)
	require.Nil(t, cmd)
}

func TestEventReadRetriesWithPollingOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pr := prtest.PR(1)
		key := github.MakePRKey(pr)
		m := approvalTestModel("", pr)
		m.eventStreams = event.NewStreams(true, event.PullRequestEvents, nil)
		defer m.eventStreams.Close()
		m.eventStreams.Listeners[key] = func() {}
		gql, err := api.NewGraphQLClient(api.ClientOptions{
			Host: "github.com", AuthToken: t.Name(),
			Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
				resp := githubtest.JSONResponse(
					req,
					http.StatusServiceUnavailable,
					`{"message":"busy"}`,
				)
				resp.Header.Set(constant.HeaderRetryAfter, "30")
				return resp, nil
			}),
		})
		require.NoError(t, err)
		m.gql = gql
		m.pendingEvents = event.Changes{key: event.ScopeStatus | event.ScopeNewHead}
		first := m.refreshFromEvents()
		require.NotNil(t, first)
		m.pendingEvents = event.Changes{key: event.ScopeReviews}
		result, ok := first().(changedPRsMsg)
		require.True(t, ok)
		require.Error(t, result.err)
		m.applyChangedPRs(result)
		require.False(t, m.autoRefresh)
		require.Equal(t, event.ScopeStatusAndReviews|event.ScopeNewHead, m.pendingEvents[key])
		review := m
		review.view, review.diffKey = tuiViewDiff, key
		review, _ = pressKey(t, review, tuiKeybindApproveNoConfirm)
		require.Zero(t, review.actionsInFlight)
		require.Equal(t, "Waiting 30s before refreshing this PR.", review.toasts.latest().text)
		wait := m.refreshFromEvents()
		require.NotNil(t, wait)
		require.False(t, m.changedRefreshInFlight)
		require.Nil(t, m.refreshFromEvents())
		require.IsType(t, eventListReadTickMsg{}, wait())
		require.Equal(t, time.Now(), m.nextEventListRead)

		m.gql = eventTestClient(t, mergedEventNode, event.ScopeStatusAndReviews)
		retry := m.refreshFromEvents()
		require.NotNil(t, retry)
		result, ok = retry().(changedPRsMsg)
		require.True(t, ok)
		require.NoError(t, result.err)
		m.applyChangedPRs(result)
		require.Equal(t, constant.ValueMerged, m.prForKey(key).State)
		require.Empty(t, m.pendingEvents)
		require.Empty(t, m.readingEvents)
		require.Nil(t, m.refreshFromEvents())
	})
}

func TestEventReconcilesActiveReviewLifecycle(t *testing.T) {
	for _, view := range []tuiView{tuiViewDiff, tuiViewDetail} {
		pr := prtest.PR(1)
		other := prtest.PR(2)
		m := approvalTestModel("", pr, other)
		key := github.MakePRKey(pr)
		m.view, m.detailKey, m.diffKey = view, key, key
		m.eventStreams = event.NewStreams(true, event.PullRequestEvents, nil)
		m.eventStreams.Listeners[key] = func() {}
		m.pendingEvents = event.Changes{
			key:                     event.ScopeStatus,
			github.MakePRKey(other): event.ScopeStatus,
		}
		m.gql = eventTestClient(t, mergedEventNode, event.ScopeStatusAndReviews)
		require.True(t, m.eventReadPending(key))
		read := m.refreshFromEvents()
		require.NotNil(t, read)
		require.True(t, m.eventReadPending(key))
		require.Nil(t, m.statusCmd(key))
		msg, ok := read().(changedPRsMsg)
		require.True(t, ok)
		require.NoError(t, msg.err)
		m.applyChangedPRs(msg)
		pr = *m.prForKey(key)
		require.Equal(t, constant.ValueMerged, pr.State)
		require.False(t, m.isApprovable(pr))
		ctx, ok := m.actionContextForKey(key)
		require.True(t, ok)
		require.False(t, ctx.actionable)
		require.Equal(t, event.Changes{github.MakePRKey(other): event.ScopeStatus}, m.pendingEvents)
		require.Nil(t, m.refreshFromEvents())
		m.eventStreams.Close()
	}
}

func TestDiffStatusReadReopensAsDraft(t *testing.T) {
	pr := prtest.PR(1)
	pr.State, pr.MergeStatus = constant.ValueClosed, github.MergeStatusUnknown
	pr.BaseRefName = "main"
	m := approvalTestModel("", pr)
	m.gql = eventTestClient(
		t,
		`{"id":"PR_node","state":"OPEN","isDraft":true,"updatedAt":"2026-01-03T10:00:00Z","headRefOid":"new-head","baseRefName":"release","mergeStateStatus":"BLOCKED","autoMergeRequest":{"enabledAt":"2026-01-03T10:00:00Z"}}`,
		event.ScopeStatusAndReviews,
	)
	key := github.MakePRKey(pr)
	read, ok := m.statusCmd(key)().(readDoneMsg)
	require.True(t, ok)
	msg, ok := read.msg.(prStatusMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	m.applyPRStatus(msg)
	fresh := m.prForKey(key)
	require.Equal(t, constant.ValueOpen, fresh.State)
	require.True(t, fresh.IsDraft)
	require.True(t, fresh.Automerge)
	require.Equal(t, "new-head", fresh.HeadSHA)
	require.Equal(t, "release", fresh.BaseRefName)
	require.False(t, fresh.UpdatedAt.IsZero())
	require.False(t, m.isApprovable(*fresh))
}

func TestTUIEventStreamsFollowFilteredViewport(t *testing.T) {
	var prs []github.PullRequest
	for n := 1; n <= event.MaxStreams+1; n++ {
		pr := prtest.PR(n)
		pr.URL = "https://github.com/owner/repo/pull/" + strconv.Itoa(n)
		prs = append(prs, pr)
	}
	target := prs[0]
	target.Title = "Distinctive title"
	prs[0] = target
	m := approvalTestModel("", prs...)
	m.filterInput = textinput.New()
	m.cli.Columns.Values = []string{constant.ColTitle}
	m.items = render.BuildPRRowModels(prs, "", nil)
	m.rerenderList()
	m.height = 7
	m.cursor, m.offset = 0, 0
	m.eventStreams = eventtest.Streams(http.StatusForbidden)
	t.Cleanup(m.eventStreams.Close)
	m, _ = pressKey(t, m, "/")
	initial := eventAttachMsg{gen: m.eventAttachGen}
	m, _ = updateModel(t, m, initial)
	first := m.rowKeyAt(m.visibleIndices()[0])
	require.Len(t, m.eventStreams.Listeners, m.listViewport())
	require.Contains(t, m.eventStreams.Listeners, first)
	require.NotContains(t, m.eventStreams.Listeners, github.MakePRKey(target))
	m.eventStreams.Queue(t.Context(), first, event.ScopeStatus)

	m, _ = updateModel(t, m, tea.PasteMsg{Content: target.Title})
	m, _ = updateModel(t, m, initial)
	require.Empty(t, m.eventStreams.Listeners)
	m, _ = updateModel(t, m, eventAttachMsg{gen: m.eventAttachGen})
	require.Len(t, m.eventStreams.Listeners, 1)
	require.Contains(t, m.eventStreams.Listeners, github.MakePRKey(target))
	require.Empty(t, m.eventStreams.Pending)

	m, _ = updateModel(t, m, tea.PasteMsg{Content: " without a match"})
	require.Empty(t, m.eventStreams.Listeners)
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
	intermediate := eventAttachMsg{gen: m.eventAttachGen}
	m, _ = pressKey(t, m, tuiKeybindTop)
	m, _ = updateModel(t, m, intermediate)
	require.Empty(t, m.eventStreams.Listeners)
	m, _ = updateModel(t, m, eventAttachMsg{gen: m.eventAttachGen})
	require.NotContains(t, m.eventStreams.Listeners, github.MakePRKey(target))
	require.Contains(t, m.eventStreams.Listeners, first)
}

func TestTUIReviewPreservesPendingHeadProbe(t *testing.T) {
	pr := prtest.PR(1)
	m := approvalTestModel("", pr)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	key := github.MakePRKey(pr)
	canceled := false
	m.eventStreams.Listeners[key] = func() { canceled = true }
	m.eventStreams.Pending[key] = event.ScopeStatus | event.ScopeFirstHeadProbe
	m.view = tuiViewDetail
	m, _ = updateModel(t, m, event.ChangesMsg{})
	require.NotEmpty(t, m.pendingEvents)
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
	require.Equal(t, tuiViewList, m.view)
	require.False(t, canceled)
	require.Equal(
		t,
		event.Changes{key: event.ScopeStatus | event.ScopeFirstHeadProbe},
		m.pendingEvents,
	)
}

func TestTUIKeepsListeningAfterStreamFailure(t *testing.T) {
	for _, polling := range []bool{false, true} {
		t.Run("polling="+strconv.FormatBool(polling), func(t *testing.T) {
			pr := prtest.PR(1)
			m := approvalTestModel("", pr)
			m.cfg = &config.Config{}
			m.autoRefresh = polling
			m.eventStreams = eventtest.Streams(http.StatusForbidden)
			t.Cleanup(m.eventStreams.Close)
			m.eventStreams.Sync([]github.PullRequest{pr, prtest.PR(2)})
			m.eventStreams.Workers.Wait()
			require.Len(t, m.eventStreams.Failed, 1)
			m, cmd := updateModel(t, m, m.eventStreams.Wait())
			require.NotNil(t, cmd)
			require.Equal(t, !polling, m.toasts.latest().isErr)
			if !polling {
				require.Equal(
					t,
					"Event stream unavailable for a PR (press R for periodic refresh)",
					m.toasts.latest().text,
				)
			}
			m.eventStreams.Wake <- struct{}{}
			next := cmd()
			if batch, ok := next.(tea.BatchMsg); ok {
				for _, command := range batch {
					next = command()
					if _, received := next.(event.ChangesMsg); received {
						break
					}
				}
			}
			require.IsType(t, event.ChangesMsg{}, next)
		})
	}
}

func TestWatchEventReadsOnlyChangedStatus(t *testing.T) {
	pr := prtest.PR(1)
	pr.Title = "Original title"
	other := prtest.PR(2)
	other.NodeID = "other"
	prs := []github.PullRequest{pr, other}
	changed := event.Changes{github.MakePRKey(pr): event.ScopeStatus}
	got, err := search.RefreshWatchEvents(
		eventTestClient(t, mergedEventNode, event.ScopeStatus),
		testCLI(),
		&search.Params{},
		prs,
		changed,
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, []github.PullRequest{other}, got)
	got, err = search.RefreshWatchEvents(
		eventTestClient(t, mergedEventNode, event.ScopeStatus),
		testCLI(),
		&search.Params{PRRefs: []github.Ref{{Number: 1}}},
		prs,
		changed,
		nil,
	)
	require.NoError(t, err)
	require.Len(t, got, 2)
	for _, row := range got {
		if row.Number == pr.Number {
			require.Equal(t, constant.ValueMerged, row.State)
			require.Equal(t, pr.Title, row.Title)
			require.Equal(t, "new-head", row.HeadSHA)
		} else {
			require.Equal(t, other, row)
		}
	}
	require.Equal(t, constant.ValueOpen, prs[0].State)
}

func TestMixedEventBatchRequestsOnlyAffectedViewerReviews(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	first.NodeID, second.NodeID = "review", "check"
	first.State = constant.ValueClosed
	first.Title = "Keep title"
	second.ViewerApproved = true
	prs := []github.PullRequest{first, second}
	events := event.Changes{
		github.MakePRKey(first):  event.ScopeStatusAndReviews,
		github.MakePRKey(second): event.ScopeStatus,
	}
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		Host: "github.com", AuthToken: "test",
		Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			body := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			require.Equal(t, []any{"review", "check"}, body.Variables["mergeIDs"])
			require.Equal(t, []any{"review"}, body.Variables["viewerReviewIDs"])
			require.Equal(
				t,
				"query ListMetadata($mergeIDs: [ID!]!, $viewerReviewIDs: [ID!]!){mergeNodes:nodes(ids:$mergeIDs){... on PullRequest{"+eventStatusFields+"}} viewer{login} viewerReviewNodes:nodes(ids:$viewerReviewIDs){... on PullRequest{id latestOpinionatedReviews(last:100){nodes{author{login} state}}}}}",
				body.Query,
			)
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"mergeNodes":[{"id":"review","state":"OPEN","updatedAt":"2025-08-11T10:00:00Z","headRefOid":"new","mergeStateStatus":"CLEAN","reviewDecision":"APPROVED"},{"id":"check","state":"OPEN","updatedAt":"2025-08-11T10:00:00Z","mergeStateStatus":"DIRTY"}],"viewer":{"login":"tester"},"viewerReviewNodes":[{"id":"review","latestOpinionatedReviews":{"nodes":[{"author":{"login":"tester"},"state":"APPROVED"}]}}]}}`,
			), nil
		}),
	})
	require.NoError(t, err)
	require.NoError(
		t,
		search.RefreshEventFields(
			gql,
			prs,
			events,
			search.MetadataRequest{MergeStatus: true, ViewerApproval: true},
		),
	)
	require.Equal(t, constant.ValueOpen, prs[0].State)
	require.Equal(t, first.Title, prs[0].Title)
	require.True(t, prs[0].ViewerApproved)
	require.Equal(t, github.MergeStatusConflict, prs[1].MergeStatus)
	require.True(t, prs[1].ViewerApproved)
}

func TestReviewSubscribesToPRBeyondViewport(t *testing.T) {
	m := numberedListTestModel(event.MaxStreams + 2)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.syncVisibleEventStreams(nil)
	last := m.rows[len(m.rows)-1].Item.PR
	key := github.MakePRKey(last)
	require.NotContains(t, m.eventTargets, key)
	m.view, m.diffKey = tuiViewDiff, key
	m.syncVisibleEventStreams(nil)
	require.Len(t, m.eventTargets, event.MaxStreams)
	require.Contains(t, m.eventTargets, key)
}

func TestTUIDeferredEventReadsObserveMinimumInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pr := prtest.PR(1)
		key := github.MakePRKey(pr)
		m := approvalTestModel("", pr)
		m.gql = eventTestClient(t, mergedEventNode, event.ScopeStatus)
		m.eventStreams = event.NewStreams(true, event.PullRequestEvents, nil)
		defer m.eventStreams.Close()
		m.eventStreams.Listeners[key] = func() {}
		m.eventStreams.Pending[key] = event.ScopeStatus
		m.queueReviewEvents()
		time.Sleep(constant.WatchMinInterval)
		require.NotNil(t, m.refreshFromEvents())
		m.changedRefreshInFlight = false
		m.eventStreams.Queue(t.Context(), key, event.ScopeReviews)
		time.Sleep(event.BatchDelay)
		synctest.Wait()
		m.queueReviewEvents()
		wake := m.refreshFromEvents()
		require.False(t, m.changedRefreshInFlight)
		require.NotNil(t, wake)
		require.Nil(t, m.refreshFromEvents(), "one wake suffices for the pending batch")
		m, _ = updateModel(t, m, wake())
		require.True(t, m.changedRefreshInFlight)
	})
}

func eventTestClient(t *testing.T, node string, scope event.Scope) *api.GraphQLClient {
	t.Helper()
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		Host: "github.com", AuthToken: "test",
		Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			body := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			require.Equal(t, []any{"PR_node"}, body.Variables["mergeIDs"])
			vars := "$mergeIDs: [ID!]!"
			fields := "mergeNodes:nodes(ids:$mergeIDs){... on PullRequest{" + eventStatusFields + " autoMergeRequest{enabledAt}}}"
			if scope&event.ScopeReviews != 0 {
				require.Equal(t, []any{"PR_node"}, body.Variables["viewerReviewIDs"])
				vars += ", $viewerReviewIDs: [ID!]!"
				fields += " viewer{login} viewerReviewNodes:nodes(ids:$viewerReviewIDs){... on PullRequest{id latestOpinionatedReviews(last:100){nodes{author{login} state}}}}"
			}
			require.Equal(t, "query ListMetadata("+vars+"){"+fields+"}", body.Query)
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"mergeNodes":[`+node+`]}}`,
			), nil
		}),
	})
	require.NoError(t, err)
	return gql
}
