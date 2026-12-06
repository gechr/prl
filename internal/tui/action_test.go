package tui //nolint:testpackage // exercises unexported internals

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestUnapproveFailsWithoutWriting(t *testing.T) {
	for _, scenario := range []string{"blank reason", "missing login", "login failure", "reviews failure", "later page failure", "no own approval"} {
		t.Run(scenario, func(t *testing.T) {
			requests := 0
			actions := actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
				requests++
				require.Equal(t, http.MethodGet, req.Method)
				if req.URL.Path == "/user" {
					switch scenario {
					case "missing login":
						return githubtest.JSONResponse(req, http.StatusOK, `{}`), nil
					case "login failure":
						return githubtest.JSONResponse(
							req,
							http.StatusUnauthorized,
							`{"message":"unauthorized"}`,
						), nil
					default:
						return githubtest.JSONResponse(
							req,
							http.StatusOK,
							`{"login":"viewer"}`,
						), nil
					}
				}
				if scenario == "reviews failure" || req.URL.Query().Get("page") == "2" {
					return githubtest.JSONResponse(
						req,
						http.StatusForbidden,
						`{"message":"forbidden"}`,
					), nil
				}
				if scenario == "later page failure" {
					review := `{"id":11,"state":"APPROVED","user":{"login":"viewer"}}`
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						"["+strings.Repeat(review+",", 99)+review+"]",
					), nil
				}
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`[{"id":11,"state":"APPROVED","user":{"login":"someone-else"}}]`,
				), nil
			})
			message := defaultUnapproveMessage
			if scenario == "blank reason" {
				message = " \n "
			}
			err := actions.UnapprovePR(approveTestPR(), message)
			if scenario == "no own approval" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			if scenario == "blank reason" {
				require.Zero(t, requests)
			}
		})
	}
}

func TestBatchApprovalPinsEachParticipatingPR(t *testing.T) {
	for _, mode := range []string{"list", "cli"} {
		t.Run(mode, func(t *testing.T) {
			first, second := prtest.PR(1), prtest.PR(2)
			first.HeadSHA = "one"
			heads := map[string]string{
				"/repos/owner/repo/pulls/1": "one",
				"/repos/owner/repo/pulls/2": "two",
			}
			var mu sync.Mutex
			var sent []string
			actions := actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
				path := strings.TrimSuffix(req.URL.Path, "/reviews")
				head, ok := heads[path]
				if !ok {
					return nil, fmt.Errorf("unexpected PR path %s", req.URL.Path)
				}
				if req.Method == http.MethodGet {
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						fmt.Sprintf(`{"head":{"sha":%q}}`, head),
					), nil
				}
				if req.Method != http.MethodPost || req.URL.Path != path+"/reviews" {
					return nil, fmt.Errorf("unexpected %s request to %s", req.Method, req.URL.Path)
				}
				var body map[string]string
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				mu.Lock()
				sent = append(sent, path+"@"+body["commit_id"])
				mu.Unlock()
				return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
			})
			if mode == "cli" {
				require.NoError(
					t,
					actions.Execute(&cli.CLI{Approve: true}, []github.PullRequest{first, second}),
				)
			} else {
				result, ok := approveTargetsCmd(actions, []targetPR{{pr: first}, {pr: second}}, nil)().(batchActionMsg)
				require.True(t, ok)
				require.Zero(t, result.failed)
			}
			require.ElementsMatch(
				t,
				[]string{"/repos/owner/repo/pulls/1@one", "/repos/owner/repo/pulls/2@two"},
				sent,
			)
		})
	}
}

func TestApproveMergeKeepsSelectedRevision(t *testing.T) {
	for _, mode := range []string{"list", "cli"} {
		for _, tc := range []struct {
			name, selected, after string
			approveStatus         int
			wantMerge             bool
		}{
			{"selected matched", "one", "one", http.StatusCreated, true},
			{"unchanged after resolving", "", "one", http.StatusCreated, true},
			{"changed after resolving", "", "two", http.StatusCreated, false},
			{"approval refused", "one", "one", http.StatusForbidden, false},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				pr := prtest.PR(1)
				pr.HeadSHA = tc.selected
				var approvals, merges []string
				actions := actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
					switch req.Method {
					case http.MethodGet:
						current := "one"
						if len(approvals) > 0 {
							current = tc.after
						}
						return githubtest.JSONResponse(
							req,
							http.StatusOK,
							fmt.Sprintf(`{"head":{"sha":%q}}`, current),
						), nil
					case http.MethodPost, http.MethodPut:
						var body map[string]string
						if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
							return nil, err
						}
						if req.Method == http.MethodPost {
							approvals = append(approvals, body["commit_id"])
							return githubtest.JSONResponse(req, tc.approveStatus, "{}"), nil
						}
						merges = append(merges, body["sha"])
						return githubtest.JSONResponse(req, http.StatusOK, "{}"), nil
					default:
						return nil, fmt.Errorf("unexpected method %s", req.Method)
					}
				})
				var err error
				if mode == "cli" {
					err = actions.Execute(
						&cli.CLI{Approve: true, Merge: new(true)},
						[]github.PullRequest{pr},
					)
				} else {
					_, _, err = approveAndMerge(actions, pr, nil)
				}
				require.Equal(t, []string{"one"}, approvals)
				if tc.wantMerge {
					require.Equal(t, []string{"one"}, merges)
					require.NoError(t, err)
				} else {
					require.Empty(t, merges)
					require.Error(t, err)
				}
			})
		}
	}
}

func TestInlineReviewThreadPagination(t *testing.T) {
	pr := prtest.Review()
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
			require.Equal(t, "another-comment", g.Variables[action.KeyAfter])
			calls = append(calls, "comments")
			data = `{"node":{"comments":{"nodes":[{"fullDatabaseId":95,"viewerCanDelete":true,"author":{"login":"reader"},"body":"Second note","createdAt":"2022-04-09T07:30:00Z","url":"https://example.org/reviews/2"}]}}}`
		case g.Variables[action.KeyAfter] == nil:
			require.Equal(t, "repo", g.Variables["repo"])
			calls = append(calls, "first")
			data = `{"repository":{"pullRequest":{"headRefOid":"current","reviewThreads":{"pageInfo":{"hasNextPage":true,"endCursor":"another-thread"},"nodes":[{
			"id":"discussion","path":"sample.txt","line":5,"startLine":2,"diffSide":"RIGHT","startDiffSide":"RIGHT","viewerCanReply":true,"viewerCanResolve":true,
			"comments":{"pageInfo":{"hasNextPage":true,"endCursor":"another-comment"},"nodes":[{"fullDatabaseId":"9007199254740993","viewerCanUpdate":true,"author":null,"body":"First note","createdAt":"2022-04-07T14:00:00Z","url":"https://example.org/reviews/1"}]}}]}}}}`
		default:
			require.Equal(t, "another-thread", g.Variables[action.KeyAfter])
			calls = append(calls, "second")
			data = `{"repository":{"pullRequest":{"headRefOid":"current","reviewThreads":{"nodes":[{"id":"old","path":"prior.txt","diffSide":"LEFT","isOutdated":true,"isResolved":true,"viewerCanUnresolve":true,"originalLine":17}]}}}}`
		}
		return githubtest.JSONResponse(req, http.StatusOK, `{"data":`+data+"}"), nil
	})
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	threads, head, err := action.NewRunner(nil, gql).FetchThreads(pr)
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
	m.actions.GQL = gql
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
	m.actions.GQL = gql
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
	m.actions.GQL = gql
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

func approveTestPR() github.PullRequest {
	return github.PullRequest{
		NodeID:     "PR_node",
		Number:     42,
		State:      constant.ValueOpen,
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
	}
}
