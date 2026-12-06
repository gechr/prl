package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

var errUnexpectedGraphQLCall = errors.New("unexpected GraphQL call")

// graphQLRequest is the JSON envelope go-gh serializes each GraphQL request
// into: the operation document plus its variables.
type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// fakeBranchAPI serves PR close, branch-user GraphQL and ref delete requests,
// recording each as "METHOD escaped-path" (GraphQL adds the queried ref).
type fakeBranchAPI struct {
	mu           sync.Mutex
	got          []string
	head         string // JSON for the closed PR's head
	headUser     string // open PR node using the branch as its head
	baseUser     string // open PR node stacked on the branch
	refMissing   bool
	checkStatus  int
	deleteStatus int
}

func (f *fakeBranchAPI) runner(t *testing.T) *ActionRunner {
	t.Helper()
	actions := testActionRunner(t, f.roundTrip)
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(f.roundTrip))
	require.NoError(t, err)
	actions.gql = gql
	return actions
}

func (f *fakeBranchAPI) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func (f *fakeBranchAPI) roundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	request := r.Method + " " + r.URL.EscapedPath()
	switch r.Method {
	case http.MethodPatch:
		f.got = append(f.got, request)
		return githubtest.JSONResponse(r, http.StatusOK, `{"head":`+f.head+`}`), nil
	case http.MethodPost:
		var body struct {
			Variables map[string]string `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		v := body.Variables
		f.got = append(f.got, fmt.Sprintf("%s %s/%s %s base=%s",
			request, v["owner"], v["name"], v["qualified"], v["ref"]))
		if f.checkStatus != 0 {
			return githubtest.JSONResponse(r, f.checkStatus, `{"message":"Server Error"}`), nil
		}
		nodes := func(node string) string {
			if node == "" {
				return `{"nodes":[]}`
			}
			return `{"nodes":[` + node + `]}`
		}
		ref := `{"associatedPullRequests":` + nodes(f.headUser) + `}`
		if f.refMissing {
			ref = "null"
		}
		return githubtest.JSONResponse(r, http.StatusOK, `{"data":{"repository":{"ref":`+ref+
			`,"pullRequests":`+nodes(f.baseUser)+`}}}`), nil
	case http.MethodDelete:
		f.got = append(f.got, request)
		status := cmp.Or(f.deleteStatus, http.StatusNoContent)
		return githubtest.JSONResponse(r, status, `{"message":"Reference does not exist"}`), nil
	}
	return nil, fmt.Errorf("unexpected request %s", request)
}

func TestMergeOrAutomergeBlockedStillTriesDirectMergeFirst(t *testing.T) {
	t.Helper()

	var restCalls atomic.Int32
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			body := githubtest.ReadBody(t, req.Body)
			switch {
			case strings.Contains(body, "enqueuePullRequest"):
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"No merge queue found for branch 'main'"}]}`,
				), nil
			case strings.Contains(body, "enablePullRequestAutoMerge"):
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"automerge unavailable"}]}`,
				), nil
			default:
				t.Fatalf("unexpected GraphQL call: %s", body)
				return nil, errUnexpectedGraphQLCall
			}
		case "/repos/owner/repo/pulls/42/merge":
			restCalls.Add(1)
			return githubtest.JSONResponse(
				req,
				http.StatusMethodNotAllowed,
				`{"message":"merge not allowed"}`,
			), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	pr := github.PullRequest{
		MergeStatus: github.MergeStatusBlocked,
		NodeID:      "PR_node",
		Number:      42,
	}

	_, err = actions.mergeOrAutomerge("owner", "repo", pr)
	require.Error(t, err)
	require.Equal(
		t,
		`merge PR: HTTP 405: merge not allowed (https://api.github.com/repos/owner/repo/pulls/42/merge)
enable automerge: GraphQL: automerge unavailable`,
		err.Error(),
	)
	require.EqualValues(t, 1, restCalls.Load(), "merge should not depend on display status")
}

func TestMergeOrAutomergeReadyStillPrefersDirectMerge(t *testing.T) {
	t.Helper()

	var mergeCalls atomic.Int32
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/repos/owner/repo/pulls/42/merge":
			mergeCalls.Add(1)
			return githubtest.JSONResponse(req, http.StatusOK, `{"merged":true}`), nil
		case "/graphql":
			t.Fatalf("unexpected GraphQL call for ready PR: %s", githubtest.ReadBody(t, req.Body))
			return nil, errUnexpectedGraphQLCall
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	pr := github.PullRequest{
		MergeStatus: github.MergeStatusReady,
		NodeID:      "PR_node",
		Number:      42,
	}

	result, err := actions.mergeOrAutomerge("owner", "repo", pr)
	require.NoError(t, err)
	require.Equal(t, resultMerged, result)
	require.EqualValues(t, 1, mergeCalls.Load())
}

func TestMergeOrAutomergeBlockedFallsBackToAutoMergeWhenQueueUnavailable(t *testing.T) {
	t.Helper()

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			body := githubtest.ReadBody(t, req.Body)
			switch {
			case strings.Contains(body, "enablePullRequestAutoMerge"):
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"data":{"enablePullRequestAutoMerge":{"clientMutationId":"ok"}}}`,
				), nil
			case strings.Contains(body, "enqueuePullRequest"):
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"merge queue unavailable"}]}`,
				), nil
			default:
				t.Fatalf("unexpected GraphQL call: %s", body)
				return nil, errUnexpectedGraphQLCall
			}
		case "/repos/owner/repo/pulls/42/merge":
			return githubtest.JSONResponse(
				req,
				http.StatusMethodNotAllowed,
				`{"message":"merge not allowed"}`,
			), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	pr := github.PullRequest{
		MergeStatus: github.MergeStatusBlocked,
		NodeID:      "PR_node",
		Number:      42,
	}

	result, err := actions.mergeOrAutomerge("owner", "repo", pr)
	require.NoError(t, err)
	require.Equal(t, resultAutomerged, result)
}

func TestMergeOrAutomergeQueueTakesPriorityOverAutomerge(t *testing.T) {
	t.Helper()

	var (
		mergeCalls atomic.Int32
		autoCalls  atomic.Int32
	)
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			body := githubtest.ReadBody(t, req.Body)
			switch {
			case strings.Contains(body, "enqueuePullRequest"):
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"data":{"enqueuePullRequest":{"clientMutationId":"ok"}}}`,
				), nil
			case strings.Contains(body, "enablePullRequestAutoMerge"):
				autoCalls.Add(1)
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"data":{"enablePullRequestAutoMerge":{"clientMutationId":"ok"}}}`,
				), nil
			default:
				t.Fatalf("unexpected GraphQL call: %s", body)
				return nil, errUnexpectedGraphQLCall
			}
		case "/repos/owner/repo/pulls/42/merge":
			mergeCalls.Add(1)
			return githubtest.JSONResponse(
				req,
				http.StatusMethodNotAllowed,
				`{"message":"merge queue required"}`,
			), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	pr := github.PullRequest{
		MergeStatus: github.MergeStatusBlocked,
		NodeID:      "PR_node",
		Number:      42,
	}

	result, err := actions.mergeOrAutomerge("owner", "repo", pr)
	require.NoError(t, err)
	require.Equal(t, resultEnqueued, result)
	require.EqualValues(t, 1, mergeCalls.Load())
	require.Zero(t, autoCalls.Load(), "automerge should not run after enqueue succeeds")
}

func TestMergeOrAutomergeIgnoresMissingMergeQueueInFinalError(t *testing.T) {
	t.Helper()

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			body := githubtest.ReadBody(t, req.Body)
			switch {
			case strings.Contains(body, "enablePullRequestAutoMerge"):
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"User is not authorized for this protected branch"}]}`,
				), nil
			case strings.Contains(body, "enqueuePullRequest"):
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"No merge queue found for branch 'main'"}]}`,
				), nil
			default:
				t.Fatalf("unexpected GraphQL call: %s", body)
				return nil, errUnexpectedGraphQLCall
			}
		case "/repos/owner/repo/pulls/42/merge":
			return githubtest.JSONResponse(
				req,
				http.StatusMethodNotAllowed,
				`{"message":"merge not allowed"}`,
			), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	pr := github.PullRequest{
		MergeStatus: github.MergeStatusBlocked,
		NodeID:      "PR_node",
		Number:      42,
	}

	_, err = actions.mergeOrAutomerge("owner", "repo", pr)
	require.Error(t, err)
	require.Equal(
		t,
		`merge PR: HTTP 405: merge not allowed (https://api.github.com/repos/owner/repo/pulls/42/merge)
enable automerge: GraphQL: User is not authorized for this protected branch`,
		err.Error(),
	)
}

func TestAutomergeMutationsUseCurrentGitHubFieldNames(t *testing.T) {
	t.Helper()

	var seen []string
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/graphql" {
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}

		body := githubtest.ReadBody(t, req.Body)
		switch {
		case strings.Contains(body, "enablePullRequestAutoMerge"):
			seen = append(seen, "enable")
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"enablePullRequestAutoMerge":{"clientMutationId":"ok"}}}`,
			), nil
		case strings.Contains(body, "disablePullRequestAutoMerge"):
			seen = append(seen, "disable")
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"disablePullRequestAutoMerge":{"clientMutationId":"ok"}}}`,
			), nil
		default:
			t.Fatalf("unexpected GraphQL call: %s", body)
			return nil, errUnexpectedGraphQLCall
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)

	require.NoError(t, actions.enableAutomerge("PR_node", ""))
	require.NoError(t, actions.disableAutomerge("PR_node"))
	require.Equal(t, []string{"enable", "disable"}, seen)
}

func TestExecuteBulkUnsubscribeResolvesCurrentLoginOnce(t *testing.T) {
	t.Helper()

	var userCalls atomic.Int32
	var unsubCalls atomic.Int32

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/user":
			userCalls.Add(1)
			return githubtest.JSONResponse(req, http.StatusOK, `{"login":"me"}`), nil
		case "/graphql":
			gqlReq := decodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			require.Equal(t, "mutation Unsubscribe", gqlReq.Query[:len("mutation Unsubscribe")])
			require.Contains(t, []string{"PR_1", "PR_2"}, gqlReq.Variables["id"])
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"updateSubscription":{"clientMutationId":"ok"}}}`,
			), nil
		case "/repos/owner/repo/pulls/1/requested_reviewers",
			"/repos/owner/repo/pulls/2/requested_reviewers":
			unsubCalls.Add(1)
			require.Equal(t, http.MethodDelete, req.Method)
			return githubtest.JSONResponse(req, http.StatusNoContent, `{}`), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	err = actions.Execute(&cli.CLI{Unsubscribe: true}, []github.PullRequest{
		{
			NodeID:     "PR_1",
			Number:     1,
			URL:        "https://github.com/owner/repo/pull/1",
			Repository: github.Repository{NameWithOwner: "owner/repo", Name: "repo"},
		},
		{
			NodeID:     "PR_2",
			Number:     2,
			URL:        "https://github.com/owner/repo/pull/2",
			Repository: github.Repository{NameWithOwner: "owner/repo", Name: "repo"},
		},
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, userCalls.Load())
	require.EqualValues(t, 2, unsubCalls.Load())
}

func TestExecuteForceMergeBatchesCheckPolling(t *testing.T) {
	t.Helper()

	checksStarted := make(chan string, 1)
	mergesStarted := make(chan string, 2)
	releaseChecks := make(chan struct{})
	var checkCalls atomic.Int32

	nodeIDFromBody := func(body string) string {
		switch {
		case strings.Contains(body, `"PR_1"`):
			return "PR_1"
		case strings.Contains(body, `"PR_2"`):
			return "PR_2"
		default:
			t.Fatalf("missing PR node id in GraphQL body: %s", body)
			return ""
		}
	}

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/graphql" {
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}

		body := githubtest.ReadBody(t, req.Body)
		switch {
		case strings.Contains(body, "query CheckStates"):
			checkCalls.Add(1)
			checksStarted <- body
			<-releaseChecks
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"nodes":[
					{"id":"PR_1","state":"OPEN","mergeStateStatus":"CLEAN","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}},
					{"id":"PR_2","state":"OPEN","mergeStateStatus":"CLEAN","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}}
				]}}`,
			), nil
		case strings.Contains(body, "mutation ForceMerge"):
			mergesStarted <- nodeIDFromBody(body)
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"mergePullRequest":{"clientMutationId":"ok"}}}`,
			), nil
		default:
			t.Fatalf("unexpected GraphQL request: %s", body)
			return nil, errUnexpectedGraphQLCall
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	prs := []github.PullRequest{
		{
			NodeID:     "PR_1",
			Number:     1,
			URL:        "https://github.com/owner/repo/pull/1",
			Repository: github.Repository{NameWithOwner: "owner/repo", Name: "repo"},
		},
		{
			NodeID:     "PR_2",
			Number:     2,
			URL:        "https://github.com/owner/repo/pull/2",
			Repository: github.Repository{NameWithOwner: "owner/repo", Name: "repo"},
		},
	}

	done := make(chan error, 1)
	go func() {
		done <- actions.Execute(&cli.CLI{ForceMerge: true}, prs)
	}()

	select {
	case body := <-checksStarted:
		gqlReq := decodeGraphQLBody(t, body)
		require.ElementsMatch(t, []any{"PR_1", "PR_2"}, gqlReq.Variables["ids"])
	case <-time.After(10 * time.Second):
		t.Fatal("batched force-merge check poll did not start")
	}

	select {
	case nodeID := <-mergesStarted:
		close(releaseChecks)
		t.Fatalf("merge started too early before all waiting PRs began polling: %s", nodeID)
	default:
	}

	close(releaseChecks)

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("force-merge execution did not finish")
	}

	require.Positive(t, checkCalls.Load())
	require.ElementsMatch(t, []string{"PR_1", "PR_2"}, []string{<-mergesStarted, <-mergesStarted})
}

func TestForceMergeCheckPollReachesLateWaiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pr := prtest.PR(1)
		var polls atomic.Int32
		gql, err := api.NewGraphQLClient(
			githubtest.ClientOptions(func(req *http.Request) (*http.Response, error) {
				rollup := "SUCCESS"
				if polls.Add(1) > 1 {
					rollup = "FAILURE"
				}
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"data":{"nodes":[{"id":"PR_node","state":"OPEN","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"`+rollup+`"}}}]}}]}}`,
				), nil
			}),
		)
		require.NoError(t, err)
		batcher := newCheckStateBatcher(NewActionRunner(nil, gql), []github.PullRequest{pr})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go batcher.run(ctx)
		synctest.Wait()
		require.EqualValues(t, 1, polls.Load())

		require.NoError(t, batcher.wait(ctx, pr, nil))
		require.EqualValues(t, 1, polls.Load())
		require.EqualError(t, batcher.wait(ctx, pr, nil), "checks failed for "+pr.URL)
		require.EqualValues(t, 2, polls.Load())
	})
}

func TestFetchPRDetailUsesSingleGraphQLPageWhenItFits(t *testing.T) {
	t.Helper()

	var restCalls atomic.Int32
	var gqlCalls atomic.Int32

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			gqlCalls.Add(1)
			gqlReq := decodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			require.Equal(t, "query PRDetailPage", gqlReq.Query[:len("query PRDetailPage")])
			require.Equal(t, "PR_node", gqlReq.Variables["id"])
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"node":{
					"body":"hello world",
					"headRefOid":"reviewed","baseRefName":"main",
					"mergeStateStatus":"BEHIND",
					"reviewDecision":"APPROVED",
					"reviews":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[
						{"author":{"login":"alice"},"state":"COMMENTED"},
						{"author":{"login":"alice"},"state":"APPROVED"},
						{"author":{"login":"bob"},"state":"CHANGES_REQUESTED"}
					]},
					"files":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[
						{"path":"gone.txt","changeType":"DELETED","additions":0,"deletions":4}
					]},
					"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"PENDING","contexts":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[
						{"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"SUCCESS","startedAt":"2026-04-10T00:00:00Z","completedAt":"2026-04-10T00:01:00Z"},
						{"__typename":"StatusContext","context":"lint","state":"PENDING"}
					]}}}}]}
				}}}`,
			), nil
		default:
			restCalls.Add(1)
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	detail, err := actions.fetchPRDetail("owner", "repo", 42, "PR_node")
	require.NoError(t, err)

	require.Zero(t, restCalls.Load())
	require.EqualValues(t, 1, gqlCalls.Load())
	require.Equal(t, "hello world", detail.Body)
	require.Equal(t, "reviewed", detail.headSHA)
	require.Equal(t, "main", detail.baseRef)
	require.Equal(t, constant.ValueBehind, detail.MergeableState)
	require.NotNil(t, detail.MergeStatus)
	require.Equal(t, github.MergeStatusCIPending, *detail.MergeStatus)
	require.Equal(t, []PRReview{
		{User: "alice", State: "APPROVED"},
		{User: "bob", State: "CHANGES_REQUESTED"},
	}, detail.Reviews)
	require.Equal(t, []PRFile{{
		Filename:  "gone.txt",
		Status:    "removed",
		Additions: 0,
		Deletions: 4,
	}}, detail.Files)
	require.Len(t, detail.Checks, 2)
	require.Equal(t, "lint", detail.Checks[0].Name)
	require.Equal(t, "build", detail.Checks[1].Name)
}

func TestFetchPRDetailPaginatesFilesWhenNeeded(t *testing.T) {
	t.Helper()

	var gqlCalls atomic.Int32

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/graphql" {
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}

		gqlCalls.Add(1)
		body := githubtest.ReadBody(t, req.Body)
		switch {
		case strings.Contains(body, "query PRDetailPage"):
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"node":{
					"body":"body",
					"mergeStateStatus":"CLEAN",
					"reviews":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]},
					"files":{"pageInfo":{"hasNextPage":true,"endCursor":"files-2"},"nodes":[
						{"path":"a.txt","changeType":"ADDED","additions":1,"deletions":0}
					]},
					"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]}}}}]}
				}}}`,
			), nil
		case strings.Contains(body, "query PRDetailFiles"):
			require.Equal(t, "files-2", decodeGraphQLBody(t, body).Variables["after"])
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"node":{"files":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[
					{"path":"b.txt","changeType":"RENAMED","additions":2,"deletions":1}
				]}}}}`,
			), nil
		default:
			t.Fatalf("unexpected GraphQL request: %s", body)
			return nil, errUnexpectedGraphQLCall
		}
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, gql)
	detail, err := actions.fetchPRDetail("owner", "repo", 42, "PR_node")
	require.NoError(t, err)

	require.EqualValues(t, 2, gqlCalls.Load())
	require.Equal(t, []PRFile{
		{Filename: "a.txt", Status: "added", Additions: 1, Deletions: 0},
		{Filename: "b.txt", Status: "renamed", Additions: 2, Deletions: 1},
	}, detail.Files)
}

func TestFetchDiffReusesDedicatedClient(t *testing.T) {
	t.Helper()

	var diffCalls atomic.Int32
	var shaCalls atomic.Int32

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/repos/owner/repo/pulls/42" {
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
		if req.Header.Get("Accept") == "application/vnd.github.diff" {
			diffCalls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("diff --git a/a.txt b/a.txt")),
				Request:    req,
			}, nil
		}
		shaCalls.Add(1)
		return githubtest.JSONResponse(req, http.StatusOK, `{"head":{"sha":"abc123"}}`), nil
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	diffREST, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Headers:   map[string]string{"Accept": "application/vnd.github.diff"},
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, nil)
	actions.diffClient = diffREST

	diff, sha, err := actions.fetchDiff("owner", "repo", 42, true)
	require.NoError(t, err)
	require.Equal(t, "diff --git a/a.txt b/a.txt", diff)
	require.Equal(t, "abc123", sha.Head.SHA)
	firstClient := actions.diffClient

	diff, sha, err = actions.fetchDiff("owner", "repo", 42, false)
	require.NoError(t, err)
	require.Equal(t, "diff --git a/a.txt b/a.txt", diff)
	require.Empty(t, sha)
	require.Same(t, firstClient, actions.diffClient)
	require.EqualValues(t, 2, diffCalls.Load())
	require.EqualValues(t, 2, shaCalls.Load())
}

func TestIsBranchUpToDateErrMatchesNoNewCommitsResponse(t *testing.T) {
	t.Helper()

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(
			req,
			http.StatusUnprocessableEntity,
			`{"message":"There are no new commits on the base branch."}`,
		), nil
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	actions := NewActionRunner(rest, nil)
	err = actions.updateBranch("owner", "repo", 42, nil)
	require.Error(t, err)
	require.True(t, isBranchUpToDateErr(err), "expected up-to-date error, got %v", err)

	require.False(t, isBranchUpToDateErr(nil))
	require.False(t, isBranchUpToDateErr(errors.New("some other error")))
}

func TestApprovePRSkipsWhenViewerKnownApproved(t *testing.T) {
	var posts atomic.Int32
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request: %s", req.URL.Path)
		return nil, errUnexpectedGraphQLCall
	})
	opts := api.ClientOptions{AuthToken: "test", Host: "github.com", Transport: transport}
	rest, err := api.NewRESTClient(opts)
	require.NoError(t, err)
	gql, err := api.NewGraphQLClient(opts)
	require.NoError(t, err)
	pr := approveTestPR()
	pr.ViewerApproved = true
	pr.ViewerApprovalLoaded = true

	outcome, err := NewActionRunner(rest, gql).approvePR(pr)

	require.NoError(t, err)
	require.Equal(t, approveAlreadyViewer, outcome)
	require.Zero(t, posts.Load())
}

func TestApprovePRRechecksStaleViewerState(t *testing.T) {
	var posts atomic.Int32
	actions := approveTestRunner(t, true, &posts)
	pr := approveTestPR()
	pr.ViewerApprovalLoaded = true // stale: list data says not approved

	outcome, err := actions.approvePR(pr)

	require.NoError(t, err)
	require.Equal(t, approveAlreadyViewer, outcome)
	require.Zero(t, posts.Load())
}

func TestApprovePRPostsWhenOnlyOthersApproved(t *testing.T) {
	var posts atomic.Int32
	actions := approveTestRunner(t, false, &posts)
	pr := approveTestPR()
	pr.ReviewDecision = constant.ReviewApproved
	pr.ReviewDecisionLoaded = true

	outcome, err := actions.approvePR(pr)

	require.NoError(t, err)
	require.Equal(t, approvePosted, outcome)
	require.EqualValues(t, 1, posts.Load())
}

func TestApprovePRFallsBackToAggregateWhenViewerUnknown(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request: %s", req.URL.Path)
		return nil, errUnexpectedGraphQLCall
	})
	rest, err := api.NewRESTClient(
		api.ClientOptions{AuthToken: "test", Host: "github.com", Transport: transport},
	)
	require.NoError(t, err)
	pr := approveTestPR()
	pr.ReviewDecision = constant.ReviewApproved
	pr.ReviewDecisionLoaded = true

	outcome, err := NewActionRunner(rest, nil).approvePR(pr)

	require.NoError(t, err)
	require.Equal(t, approveSkippedAggregate, outcome)
}

func TestExecuteForceMergeFailureReturnsError(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := githubtest.ReadBody(t, req.Body)
		if req.URL.Path != "/graphql" || !strings.Contains(body, "query CheckStates") {
			t.Fatalf("unexpected request: %s %s", req.URL.Path, body)
		}
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{"nodes":[
				{"id":"PR_1","state":"OPEN","mergeStateStatus":"BLOCKED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}}
			]}}`,
		), nil
	})
	opts := api.ClientOptions{AuthToken: "test", Host: "github.com", Transport: transport}
	rest, err := api.NewRESTClient(opts)
	require.NoError(t, err)
	gql, err := api.NewGraphQLClient(opts)
	require.NoError(t, err)

	err = NewActionRunner(rest, gql).Execute(&cli.CLI{ForceMerge: true}, []github.PullRequest{{
		NodeID:     "PR_1",
		Number:     1,
		URL:        "https://github.com/example/repo/pull/1",
		Repository: github.Repository{NameWithOwner: "example/repo", Name: "repo"},
	}})
	require.ErrorIs(t, err, app.ErrFatal)
}

func TestConcurrentDiffClientInitialization(t *testing.T) {
	t.Setenv("GH_HOST", "github.com")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "test")
	actions := NewActionRunner(nil, nil)
	type result struct {
		client *api.RESTClient
		err    error
	}
	const workers = 8
	start := make(chan struct{})
	results := make(chan result, workers)
	for range workers {
		go func() {
			<-start
			c, err := actions.diffRESTClient()
			results <- result{c, err}
		}()
	}
	close(start)
	var first *api.RESTClient
	for range workers {
		got := <-results
		require.NoError(t, got.err)
		if first == nil {
			first = got.client
		}
		require.Same(t, first, got.client)
	}
}

func TestClosePRDeleteBranch(t *testing.T) {
	const (
		patch      = "PATCH /repos/owner/repo/pulls/7"
		check      = "POST /graphql owner/repo refs/heads/topic base=topic"
		deleteHead = "DELETE /repos/owner/repo/git/refs/heads/topic"
		sameRepo   = `{"ref":"topic","repo":{"full_name":"owner/repo"}}`
	)
	for _, tc := range []struct {
		name string
		fake *fakeBranchAPI
		want []string
		// wantKept is the BranchKeptError reason, or empty for a clean result.
		wantKept string
	}{
		{
			name: "same repo",
			fake: &fakeBranchAPI{head: sameRepo},
			want: []string{patch, check, deleteHead},
		},
		{
			name: "fork",
			fake: &fakeBranchAPI{head: `{"ref":"topic","repo":{"full_name":"contributor/fork"}}`},
			want: []string{
				patch,
				"POST /graphql contributor/fork refs/heads/topic base=topic",
				"DELETE /repos/contributor/fork/git/refs/heads/topic",
			},
		},
		{
			name: "deleted fork",
			fake: &fakeBranchAPI{head: `{"ref":"topic","repo":null}`},
			want: []string{patch},
		},
		{
			name: "branch already gone",
			fake: &fakeBranchAPI{head: sameRepo, refMissing: true},
			want: []string{patch, check},
		},
		{
			name: "fragment character",
			fake: &fakeBranchAPI{head: `{"ref":"group/topic#one","repo":{"full_name":"owner/repo"}}`},
			want: []string{
				patch,
				"POST /graphql owner/repo refs/heads/group/topic#one base=group/topic#one",
				"DELETE /repos/owner/repo/git/refs/heads/group/topic%23one",
			},
		},
		{
			name: "percent escape",
			fake: &fakeBranchAPI{head: `{"ref":"group/topic%23one","repo":{"full_name":"owner/repo"}}`},
			want: []string{
				patch,
				"POST /graphql owner/repo refs/heads/group/topic%23one base=group/topic%23one",
				"DELETE /repos/owner/repo/git/refs/heads/group/topic%2523one",
			},
		},
		{
			name: "stacked PR uses branch as base",
			fake: &fakeBranchAPI{
				head:     sameRepo,
				baseUser: `{"number":8,"repository":{"nameWithOwner":"owner/repo"}}`,
			},
			want:     []string{patch, check},
			wantKept: "owner/repo#8 still uses it",
		},
		{
			// The same branch also backs a PR into a sibling fork.
			name: "PR into another repo uses branch as head",
			fake: &fakeBranchAPI{
				head:     `{"ref":"topic","repo":{"full_name":"contributor/fork"}}`,
				headUser: `{"number":3,"repository":{"nameWithOwner":"sibling/fork"}}`,
			},
			want: []string{
				patch,
				"POST /graphql contributor/fork refs/heads/topic base=topic",
			},
			wantKept: "sibling/fork#3 still uses it",
		},
		{
			name:     "check fails",
			fake:     &fakeBranchAPI{head: sameRepo, checkStatus: http.StatusBadGateway},
			want:     []string{patch, check},
			wantKept: "checking for other PRs failed",
		},
		{
			name:     "delete fails",
			fake:     &fakeBranchAPI{head: sameRepo, deleteStatus: http.StatusUnprocessableEntity},
			want:     []string{patch, check, deleteHead},
			wantKept: "deleting it failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := tc.fake
			err := fake.runner(t).closePR("owner", "repo", 7, "", true)
			require.Equal(t, tc.want, fake.requests())
			if tc.wantKept == "" {
				require.NoError(t, err)
				return
			}
			kept, ok := errors.AsType[*BranchKeptError](err)
			require.True(t, ok, "got %v", err)
			require.Equal(t, tc.wantKept, kept.Reason)
		})
	}
}

func TestClosePRKeepsBranchWithoutDeleteFlag(t *testing.T) {
	fake := &fakeBranchAPI{head: `{"ref":"topic","repo":{"full_name":"owner/repo"}}`}
	require.NoError(t, fake.runner(t).closePR("owner", "repo", 7, "", false))
	require.Equal(t, []string{"PATCH /repos/owner/repo/pulls/7"}, fake.requests())
}

// decodeGraphQLBody parses a serialized GraphQL POST body so tests can assert
// exact equality on the operation and its variables rather than matching
// substrings of the whitespace-formatted query document.
func decodeGraphQLBody(t *testing.T, body string) graphQLRequest {
	t.Helper()

	var req graphQLRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	return req
}

// approveTestRunner returns an ActionRunner whose GraphQL viewer-review query
// reports viewerApproved, and counts approval POSTs.
func approveTestRunner(t *testing.T, viewerApproved bool, posts *atomic.Int32) *ActionRunner {
	t.Helper()
	state := "COMMENTED"
	if viewerApproved {
		state = constant.ReviewApproved
	}
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			body := githubtest.ReadBody(t, req.Body)
			if !strings.Contains(body, "viewerReviewNodes") {
				t.Fatalf("unexpected GraphQL call: %s", body)
				return nil, errUnexpectedGraphQLCall
			}
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"viewer":{"login":"reviewer"},`+
					`"viewerReviewNodes":[{"id":"PR_node","latestOpinionatedReviews":{"nodes":[`+
					`{"author":{"login":"reviewer"},"state":"`+state+`"}]}}]}}`,
			), nil
		case "/repos/owner/repo/pulls/42":
			return githubtest.JSONResponse(req, http.StatusOK, reviewTestComparison), nil
		case "/repos/owner/repo/pulls/42/reviews":
			posts.Add(1)
			return githubtest.JSONResponse(req, http.StatusOK, `{}`), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})
	opts := api.ClientOptions{AuthToken: "test", Host: "github.com", Transport: transport}
	rest, err := api.NewRESTClient(opts)
	require.NoError(t, err)
	gql, err := api.NewGraphQLClient(opts)
	require.NoError(t, err)
	return NewActionRunner(rest, gql)
}

func approveTestPR() github.PullRequest {
	return github.PullRequest{
		NodeID:     "PR_node",
		Number:     42,
		State:      constant.ValueOpen,
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
	}
}
