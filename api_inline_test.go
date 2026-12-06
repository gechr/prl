package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

func TestInlineReviewThreadPagination(t *testing.T) {
	pr := testReviewPullRequest()
	var calls []string
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		g := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
		require.Equal(t, 1, strings.Count(g.Query, " url createdAt "))
		require.Equal(t, 1, strings.Count(g.Query, "viewerCanDelete"))
		require.Equal(t, 1, strings.Count(g.Query, "viewerCanUpdate"))
		for name := range g.Variables {
			// Every supplied variable must appear in its declaration and a field argument.
			require.Equal(t, 2, strings.Count(g.Query, "$"+name), name)
		}
		var data string
		switch {
		case strings.Contains(g.Query, "query InlineThreadComments"):
			require.Equal(t, "discussion", g.Variables["id"])
			require.Equal(t, "another-comment", g.Variables[keyAfter])
			calls = append(calls, "comments")
			data = `{"node":{"comments":{"nodes":[{"fullDatabaseId":95,"viewerCanDelete":true,"author":{"login":"reader"},"body":"Second note","createdAt":"2022-04-09T07:30:00Z","url":"https://example.org/reviews/2"}]}}}`
		case g.Variables[keyAfter] == nil:
			require.Equal(t, "repo", g.Variables["repo"])
			calls = append(calls, "first")
			data = `{"repository":{"pullRequest":{"headRefOid":"current","reviewThreads":{"pageInfo":{"hasNextPage":true,"endCursor":"another-thread"},"nodes":[{
			"id":"discussion","path":"sample.txt","line":5,"startLine":2,"diffSide":"RIGHT","startDiffSide":"RIGHT","viewerCanReply":true,"viewerCanResolve":true,
			"comments":{"pageInfo":{"hasNextPage":true,"endCursor":"another-comment"},"nodes":[{"fullDatabaseId":"9007199254740993","viewerCanUpdate":true,"author":null,"body":"First note","createdAt":"2022-04-07T14:00:00Z","url":"https://example.org/reviews/1"}]}}]}}}}`
		default:
			require.Equal(t, "another-thread", g.Variables[keyAfter])
			calls = append(calls, "second")
			data = `{"repository":{"pullRequest":{"headRefOid":"current","reviewThreads":{"nodes":[{"id":"old","path":"prior.txt","diffSide":"LEFT","isOutdated":true,"isResolved":true,"viewerCanUnresolve":true,"originalLine":17}]}}}}`
		}
		return githubtest.JSONResponse(req, http.StatusOK, `{"data":`+data+"}"), nil
	})
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	threads, head, err := NewActionRunner(nil, gql).fetchThreads(pr)
	require.NoError(t, err)
	require.Equal(t, []string{"first", "comments", "second"}, calls)
	require.Equal(t, "current", head)
	require.Len(t, threads, 2)
	require.Equal(t, "sample.txt · R2-R5", threads[0].Range.Label())
	require.EqualValues(t, 9007199254740993, threads[0].RootID)
	require.Equal(
		t,
		[]diff.Comment{
			{
				ID:        9007199254740993,
				CanEdit:   true,
				Body:      "First note",
				URL:       "https://example.org/reviews/1",
				CreatedAt: time.Date(2022, 4, 7, 14, 0, 0, 0, time.UTC),
			},
			{
				ID: 95, CanDelete: true,
				Author:    "reader",
				Body:      "Second note",
				URL:       "https://example.org/reviews/2",
				CreatedAt: time.Date(2022, 4, 9, 7, 30, 0, 0, time.UTC),
			},
		},
		threads[0].Comments,
	)
	require.True(t, threads[0].CanReply)
	require.True(t, threads[0].CanChangeResolution)
	require.True(t, threads[1].CanChangeResolution)
	require.True(t, threads[1].Outdated)
	require.True(t, threads[1].Resolved)
	require.Equal(t, "prior.txt · L17", threads[1].Range.Label())
}

func TestDiffReviewCommentsDisabled(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected comment request: %s", req.Method)
		return nil, githubtest.ErrUnexpectedGraphQLCall
	})
	m := inlineDiffModel(t, 100, config.ThemeDark, transport)
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	m.actions.gql = gql
	m.cfg.TUI.Diff.ReviewComments = new(false)
	m.syncDiffView()

	require.False(t, m.diffView.commentable)
	require.NotNil(t, m.diffView.projection)
	for _, hint := range m.diffHelpPairs() {
		require.NotEqual(t, inlineKey, hint.Key)
	}
	m, _ = pressKey(t, m, inlineKey)
	require.False(t, m.diffView.projection.KeyboardComment())

	m, cmd := updateModel(t, m, tea.FocusMsg{})
	require.Nil(t, cmd)
	require.Nil(t, m.refreshThreads())
	require.Empty(t, m.threadCache)
}

func TestInlineStreamSupersedesOutstandingThreadRead(t *testing.T) {
	m := inlineDiffModel(t, 100, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	key := m.diffKey
	count := 0
	gql, err := api.NewGraphQLClient(
		githubtest.ClientOptions(func(req *http.Request) (*http.Response, error) {
			count++
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"repository":{"pullRequest":{"headRefOid":"revision-one","reviewThreads":{"nodes":[]}}}}}`,
			), nil
		}),
	)
	require.NoError(t, err)
	m.actions.gql = gql
	read := m.refreshThreads()
	require.NotNil(t, read)
	m.eventStreams = &event.Streams{
		Listeners: map[github.PRKey]context.CancelFunc{key: func() {}},
		Pending:   event.Changes{key: event.ScopeReviews},
	}
	m.queueReviewEvents()
	waiting, ok := read().(readDoneMsg)
	require.True(t, ok)
	latest, cmd := updateModel(t, m, waiting)
	require.NotNil(t, cmd)
	latest, _ = updateModel(t, latest, cmd())
	require.Equal(t, 2, count)
	require.Nil(t, latest.refreshThreads())
	require.Empty(t, latest.diffInFlight)
}

func TestFetchDiffRechecksComparisonAroundPatch(t *testing.T) {
	for _, changeAgain := range []bool{false, true} {
		t.Run(fmt.Sprintf("changeAgain=%t", changeAgain), func(t *testing.T) {
			var metadataReads, diffReads int
			actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
				metadataReads++
				base := "main"
				if metadataReads > 1 {
					base = "release"
				}
				if changeAgain && metadataReads > 2 {
					base = "next"
				}
				data := fmt.Sprintf(`{"head":{"sha":"topic"},"base":{"ref":%q,"sha":"base"}}`, base)
				return githubtest.JSONResponse(req, http.StatusOK, data), nil
			})
			actions.diffClient = testActionRunner(
				t,
				func(req *http.Request) (*http.Response, error) {
					diffReads++
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						fmt.Sprintf("patch %d", diffReads),
					), nil
				},
			).rest
			raw, comparison, err := actions.fetchDiff("org", "repo", 2, true)
			require.Equal(t, 3, metadataReads)
			require.Equal(t, 2, diffReads)
			if changeAgain {
				require.EqualError(t, err, "pull request changed while fetching its diff")
				require.Empty(t, raw)
				require.Empty(t, comparison)
			} else {
				require.NoError(t, err)
				require.Equal(t, "patch 2", raw)
				require.Equal(t, "topic", comparison.Head.SHA)
				require.Equal(t, diffBase{Ref: "release", SHA: "base"}, comparison.Base)
			}
		})
	}
}

func TestThreadResolutionSupersedesOutstandingRead(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		g := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
		if strings.Contains(g.Query, "mutation") {
			return githubtest.JSONResponse(req, http.StatusOK, `{"data":{"update":{"thread":{
				"id":"topic","isResolved":true,"viewerCanUnresolve":true}}}}`), nil
		}
		return githubtest.JSONResponse(req, http.StatusOK, `{"data":{"repository":{"pullRequest":{
			"headRefOid":"revision-one","reviewThreads":{"nodes":[{"id":"topic","viewerCanResolve":true}]}}}}}`), nil
	})
	m := inlineDiffModel(t, 100, config.ThemeDark, transport)
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	m.actions.gql = gql
	initial := &threadSnapshot{
		head: "revision-one", threads: []diff.Thread{{ID: "topic", CanChangeResolution: true}},
	}
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {snapshot: initial}}

	// Delay delivery of an unresolved thread read until the mutation has completed.
	read := m.refreshThreads()
	require.NotNil(t, read)
	stale := read()
	request := threadResolutionRequest{key: m.diffKey, thread: "topic", resolved: true}
	resolve := m.setThreadResolution(request)
	require.NotNil(t, resolve)
	require.Nil(t, m.setThreadResolution(request))
	m, _ = updateModel(t, m, resolve())
	require.True(t, m.findThread("topic").Resolved)
	require.False(t, initial.threads[0].Resolved)
	require.Nil(t, m.setThreadResolution(request))

	m, retry := updateModel(t, m, stale)
	require.True(t, m.findThread("topic").Resolved)
	require.NotNil(t, retry)
}
