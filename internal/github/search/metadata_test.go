package search //nolint:testpackage // exercises unexported internals

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

func TestFilterBots(t *testing.T) {
	prs := []github.PullRequest{
		{Author: github.Author{Login: "user1"}},
		{Author: github.Author{Login: "dependabot[bot]"}},
		{Author: github.Author{Login: "user2"}},
		{Author: github.Author{Login: "renovate[bot]"}},
	}
	got := filterBots(prs)
	require.Len(t, got, 2)
	require.Equal(t, "user1", got[0].Author.Login)
	require.Equal(t, "user2", got[1].Author.Login)
}

func TestFilterByDrift(t *testing.T) {
	now := time.Now().UTC()
	prs := []github.PullRequest{
		{
			CreatedAt: now.Add(-48 * time.Hour),
			UpdatedAt: now.Add(-47 * time.Hour),
			// Drift: 1 hour = 3600 seconds
		},
		{
			CreatedAt: now.Add(-48 * time.Hour),
			UpdatedAt: now.Add(-24 * time.Hour),
			// Drift: 24 hours = 86400 seconds
		},
		{
			CreatedAt: now.Add(-48 * time.Hour),
			UpdatedAt: now.Add(-48 * time.Hour),
			// Drift: 0 seconds
		},
	}

	// <= 1 day: should include drift 0 and 3600
	got := filterByDrift(prs, "<=", 86400)
	require.Len(t, got, 3, "filterByDrift(<=86400)")

	// < 1 hour: should only include drift 0
	got = filterByDrift(prs, "<", 3600)
	require.Len(t, got, 1, "filterByDrift(<3600)")

	// > 1 hour: should include drift 86400
	got = filterByDrift(prs, ">", 3600)
	require.Len(t, got, 1, "filterByDrift(>3600)")

	// = 0: should include drift 0
	got = filterByDrift(prs, "=", 0)
	require.Len(t, got, 1, "filterByDrift(=0)")
}

func TestAllAutomergeLoaded(t *testing.T) {
	prs := []github.PullRequest{
		{AutomergeLoaded: true},
		{AutomergeLoaded: true},
	}
	require.True(t, allAutomergeLoaded(prs))

	prs[1].AutomergeLoaded = false
	require.False(t, allAutomergeLoaded(prs))
}

func TestFilterByAutomergeState(t *testing.T) {
	prs := []github.PullRequest{
		{URL: "https://example.com/1", Automerge: true},
		{URL: "https://example.com/2", Automerge: false},
		{URL: "https://example.com/3", Automerge: true},
	}

	enabled := filterByAutomergeState(prs, true)
	require.Len(t, enabled, 2)
	require.Equal(t, "https://example.com/1", enabled[0].URL)
	require.Equal(t, "https://example.com/3", enabled[1].URL)

	disabled := filterByAutomergeState(prs, false)
	require.Len(t, disabled, 1)
	require.Equal(t, "https://example.com/2", disabled[0].URL)
}

func TestFetchAutomergeStatusOnlyQueriesMissingIDs(t *testing.T) {
	t.Helper()

	var calls int
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		calls++

		body := githubtest.ReadBody(t, req.Body)
		var got struct {
			Variables map[string][]string `json:"variables"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &got))
		require.Equal(t, map[string][]string{"ids": {"PR_2"}}, got.Variables)

		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{"nodes":[{"id":"PR_2","autoMergeRequest":{"enabledAt":"2026-04-10T00:00:00Z"}}]}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{
		{NodeID: "PR_1", Automerge: false, AutomergeLoaded: true},
		{NodeID: "PR_2"},
	}

	enabled, err := fetchAutomergeStatus(gql, prs)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, map[string]bool{"PR_2": true}, enabled)

	applyAutomergeStatus(prs, enabled)
	require.False(t, prs[0].Automerge)
	require.True(t, prs[0].AutomergeLoaded)
	require.True(t, prs[1].Automerge)
	require.True(t, prs[1].AutomergeLoaded)
}

func TestAllReviewDecisionsLoaded(t *testing.T) {
	prs := []github.PullRequest{
		{ReviewDecisionLoaded: true},
		{ReviewDecisionLoaded: true},
	}
	require.True(t, allReviewDecisionsLoaded(prs))

	prs[0].ReviewDecisionLoaded = false
	require.False(t, allReviewDecisionsLoaded(prs))
}

func TestApplyReviewDecisions(t *testing.T) {
	prs := []github.PullRequest{
		{NodeID: "pr-1"},
		{NodeID: "pr-2"},
	}

	applyReviewDecisions(prs, map[string]string{
		"pr-1": constant.ReviewApproved,
		"pr-2": constant.ReviewChanges,
	})

	require.Equal(t, constant.ReviewApproved, prs[0].ReviewDecision)
	require.True(t, prs[0].ReviewDecisionLoaded)
	require.Equal(t, constant.ReviewChanges, prs[1].ReviewDecision)
	require.True(t, prs[1].ReviewDecisionLoaded)
}

func TestApplyListViewerReviewNodes(t *testing.T) {
	prs := []github.PullRequest{
		{NodeID: "pr-1"},
		{NodeID: "pr-2"},
		{NodeID: "pr-3"},
	}

	applyListViewerReviewNodes(prs, "alice", []listViewerReviewNode{
		viewerReviewNode("pr-1", "alice", constant.ReviewApproved),
		viewerReviewNode("pr-2", "alice", constant.ReviewChanges),
	})

	require.True(t, prs[0].ViewerApprovalLoaded)
	require.True(t, prs[0].ViewerApproved)
	require.True(t, prs[1].ViewerApprovalLoaded)
	require.False(t, prs[1].ViewerApproved)
	require.False(t, prs[2].ViewerApprovalLoaded)
}

func TestFilterByViewerApproval(t *testing.T) {
	prs := []github.PullRequest{
		{NodeID: "pr-1", ViewerApprovalLoaded: true, ViewerApproved: true},
		{NodeID: "pr-2", ViewerApprovalLoaded: true, ViewerApproved: false},
		{NodeID: "pr-3"},
		{NodeID: "pr-4", ViewerApprovalLoaded: true, ViewerIsAuthor: true},
	}

	got := filterByViewerApproval(prs)

	require.Equal(t, []github.PullRequest{prs[1], prs[2]}, got)
}

func TestFilterByTimelineActorsLoaded(t *testing.T) {
	prs := []github.PullRequest{
		{
			NodeID: "pr-1",
			URL:    "https://example.com/1",
		},
		{
			NodeID: "pr-2",
			URL:    "https://example.com/2",
		},
		{
			NodeID: "pr-3",
			URL:    "https://example.com/3",
		},
	}

	actors := TimelineActors{
		closed: map[string]string{
			"pr-1": "alice",
			"pr-2": "bob",
			"pr-3": "alice",
		},
		merged: map[string]string{
			"pr-1": "carol",
			"pr-2": "carol",
			"pr-3": "dave",
		},
	}

	filtered := filterByTimelineActorsLoaded(
		prs,
		map[string]bool{"alice": true},
		map[string]bool{"carol": true},
		actors,
	)
	require.Len(t, filtered, 1)
	require.Equal(t, "pr-1", filtered[0].NodeID)
}

func TestHydrateListMetadataBatchesGraphQLRequests(t *testing.T) {
	t.Helper()

	var calls int
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		calls++

		body := githubtest.ReadBody(t, req.Body)
		var got struct {
			Query     string              `json:"query"`
			Variables map[string][]string `json:"variables"`
		}
		err := json.Unmarshal([]byte(body), &got)
		require.NoError(t, err)
		require.Equal(
			t,
			`query ListMetadata($timelineIDs: [ID!]!, $automergeIDs: [ID!]!, $mergeIDs: [ID!]!){timelineNodes:nodes(ids:$timelineIDs){... on PullRequest{id closed:timelineItems(itemTypes:[CLOSED_EVENT],last:1){nodes{... on ClosedEvent{actor{login}}}} merged:timelineItems(itemTypes:[MERGED_EVENT],last:1){nodes{... on MergedEvent{actor{login}}}}}} automergeNodes:nodes(ids:$automergeIDs){... on PullRequest{id autoMergeRequest{enabledAt}}} mergeNodes:nodes(ids:$mergeIDs){... on PullRequest{id headRefOid mergeStateStatus reviewDecision commits(last:1){nodes{commit{id statusCheckRollup{state contexts(first:1){totalCount}} checkSuites(first:50){totalCount pageInfo{hasNextPage endCursor} nodes{conclusion checkRuns(first:1){totalCount}}}}}} autoMergeRequest{enabledAt}}}}`,
			got.Query,
		)
		require.Equal(
			t,
			map[string][]string{
				"timelineIDs":  {"PR_1", "PR_2"},
				"automergeIDs": {"PR_2"},
				"mergeIDs":     {"PR_1"},
			},
			got.Variables,
		)

		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{
				"timelineNodes":[
					{"id":"PR_1","closed":{"nodes":[{"actor":{"login":"alice"}}]},"merged":{"nodes":[]}},
					{"id":"PR_2","closed":{"nodes":[]},"merged":{"nodes":[{"actor":{"login":"bob"}}]}}
				],
				"automergeNodes":[
					{"id":"PR_2","autoMergeRequest":{"enabledAt":"2026-04-10T00:00:00Z"}}
				],
				"mergeNodes":[
					{"id":"PR_1","headRefOid":"sha-1","reviewDecision":"APPROVED","autoMergeRequest":null,"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}}
				]
			}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{
		{NodeID: "PR_1", State: constant.ValueOpen},
		{NodeID: "PR_2", State: constant.ValueClosed},
	}

	actors, err := HydrateMetadata(gql, prs, MetadataRequest{
		Automerge:      true,
		MergeStatus:    true,
		timelineClosed: true,
		timelineMerged: true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, calls)

	require.Equal(t, github.MergeStatusReady, prs[0].MergeStatus)
	require.True(t, prs[0].AutomergeLoaded)
	require.Equal(t, constant.ReviewApproved, prs[0].ReviewDecision)
	require.True(t, prs[0].ReviewDecisionLoaded)

	require.True(t, prs[1].Automerge)
	require.True(t, prs[1].AutomergeLoaded)

	require.Equal(t, "alice", actors.closed["PR_1"])
	require.Equal(t, "bob", actors.merged["PR_2"])
}

func TestHydrateListMetadataKeepsReviewDecisionOnConflicts(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		githubtest.ReadBody(t, req.Body)
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			fmt.Sprintf(`{"data":{"mergeNodes":[
				{"id":"PR_1","headRefOid":"sha-1","mergeStateStatus":%q,"reviewDecision":%q,"commits":{"nodes":[]}}
			]}}`, constant.ValueMergeStateDirty, constant.ReviewChanges),
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{{NodeID: "PR_1", State: constant.ValueOpen}}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.NoError(t, err)

	// A conflicted PR still has a review decision; reporting it as loaded but
	// empty renders the review column as "none".
	require.Equal(t, github.MergeStatusConflict, prs[0].MergeStatus)
	require.True(t, prs[0].ReviewDecisionLoaded)
	require.Equal(t, constant.ReviewChanges, prs[0].ReviewDecision)
}

func TestHydrateListMetadataMarksBehindBranches(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		githubtest.ReadBody(t, req.Body)
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			fmt.Sprintf(`{"data":{"mergeNodes":[
				{"id":"PR_1","headRefOid":"sha-1","mergeStateStatus":%q,"reviewDecision":%q,"commits":{"nodes":[]}},
				{"id":"PR_2","headRefOid":"sha-2","mergeStateStatus":%q,"reviewDecision":%q,"commits":{"nodes":[]}}
			]}}`, valueMergeStateBehind, constant.ReviewApproved, valueMergeStateClean, constant.ReviewApproved),
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{
		{NodeID: "PR_1", State: constant.ValueOpen},
		{NodeID: "PR_2", State: constant.ValueOpen, Behind: true},
	}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.NoError(t, err)

	require.True(t, prs[0].Behind)
	require.False(t, prs[1].Behind)
}

func TestHydrateListMetadataKeepsPartialResponseData(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		githubtest.ReadBody(t, req.Body)
		// GitHub's shape when a token cannot read a PR's check suites: the node
		// itself is intact, the suites it withheld are null, and field-level
		// errors describe what is missing. The merge state is deliberately not
		// CLEAN so the resolved status depends on the CI signal surviving.
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			fmt.Sprintf(`{
				"data":{"mergeNodes":[
					{"id":"PR_1","headRefOid":"sha-1","mergeStateStatus":%q,"reviewDecision":%q,"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":%q},"checkSuites":{"totalCount":1,"nodes":[null]}}}]}}
				]},
				"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by personal access token","path":["mergeNodes",0,"commits","nodes",0,"commit","checkSuites","nodes",0]}]
			}`, valueMergeStateBehind, constant.ReviewApproved, constant.ValueCISuccess),
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{{NodeID: "PR_1", State: constant.ValueOpen}}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.NoError(t, err)
	require.True(t, prs[0].ReviewDecisionLoaded)
	require.Equal(t, constant.ReviewApproved, prs[0].ReviewDecision)
	// Unreadable suites must defer to statusCheckRollup rather than pass
	// themselves off as an authoritative "no CI here".
	require.Equal(t, github.MergeStatusBehind, prs[0].MergeStatus)
}

func TestHydrateListMetadataRejectsNullOnlyNodes(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		githubtest.ReadBody(t, req.Body)
		// Every node withheld. The slice is non-empty, but only of zero values.
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{"mergeNodes":[null]},"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by personal access token","path":["mergeNodes",0,"commits","nodes",0,"commit","checkSuites","nodes",0]}]}`,
		), nil
	})
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{{NodeID: "PR_1", State: constant.ValueOpen}}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.Error(t, err)
	require.False(t, prs[0].ReviewDecisionLoaded)
}

func TestHydrateListMetadataPropagatesErrorsOutsideCIRollup(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		githubtest.ReadBody(t, req.Body)
		// Every requested root came back with a usable node, so only the error's
		// location disqualifies this response: a review decision that failed to
		// resolve is a value the apply and cache paths would record as loaded
		// despite never arriving.
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			fmt.Sprintf(`{
				"data":{
					"timelineNodes":[{"id":"PR_1","closed":{"nodes":[]},"merged":{"nodes":[]}}],
					"mergeNodes":[{"id":"PR_1","headRefOid":"sha-1","mergeStateStatus":%q,"reviewDecision":null,"commits":{"nodes":[]}}]
				},
				"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by personal access token","path":["mergeNodes",0,"reviewDecision"]}]
			}`, valueMergeStateClean),
		), nil
	})
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{{NodeID: "PR_1", State: constant.ValueOpen}}

	_, err = HydrateMetadata(
		gql,
		prs,
		MetadataRequest{MergeStatus: true, timelineClosed: true},
	)
	require.Error(t, err)
}

func TestHydrateListMetadataFailsWhenResponseHasNoData(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		githubtest.ReadBody(t, req.Body)
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{},"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by personal access token"}]}`,
		), nil
	})
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{{NodeID: "PR_1", State: constant.ValueOpen}}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.Error(t, err)
	require.False(t, prs[0].ReviewDecisionLoaded)
}

func TestHydrateListMetadataHalvesChunkAfterGatewayTimeout(t *testing.T) {
	var mu sync.Mutex
	var sizes []int

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		ids, _ := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body)).Variables["mergeIDs"].([]any)

		mu.Lock()
		sizes = append(sizes, len(ids))
		mu.Unlock()

		// GitHub gives up on the whole batch; only smaller ones come back.
		if len(ids) > 2 {
			return githubtest.JSONResponse(
				req,
				http.StatusGatewayTimeout,
				`{"message":"Gateway Timeout"}`,
			), nil
		}
		nodes := make([]string, 0, len(ids))
		for _, id := range ids {
			nodes = append(nodes, fmt.Sprintf(
				`{"id":%q,"headRefOid":"sha","mergeStateStatus":%q,"reviewDecision":%q,"commits":{"nodes":[]}}`,
				id,
				valueMergeStateClean,
				constant.ReviewApproved,
			))
		}
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			fmt.Sprintf(`{"data":{"mergeNodes":[%s]}}`, strings.Join(nodes, ",")),
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := make([]github.PullRequest, 8)
	for i := range prs {
		prs[i] = github.PullRequest{NodeID: fmt.Sprintf("PR_%d", i), State: constant.ValueOpen}
	}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.NoError(t, err)

	require.Greater(t, len(sizes), 1, "expected the failed batch to be retried in halves")
	for i := range prs {
		require.True(t, prs[i].ReviewDecisionLoaded, "PR %d never enriched", i)
		require.Equal(t, github.MergeStatusReady, prs[i].MergeStatus)
	}
}

func TestHydrateListMetadataDoesNotRetryNonTimeoutFailures(t *testing.T) {
	var mu sync.Mutex
	calls := 0

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		githubtest.ReadBody(t, req.Body)
		mu.Lock()
		calls++
		mu.Unlock()
		return githubtest.JSONResponse(req, http.StatusForbidden, `{"message":"Forbidden"}`), nil
	})
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := make([]github.PullRequest, 8)
	for i := range prs {
		prs[i] = github.PullRequest{NodeID: fmt.Sprintf("PR_%d", i), State: constant.ValueOpen}
	}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.Error(t, err)
	require.Equal(t, 1, calls, "a refused request must not be retried in halves")
}

func TestHydrateListMetadataChunksLargeResultSets(t *testing.T) {
	// Fixed, not derived from hydrateChunkSize: the point is that a result set
	// larger than one chunk gets split.
	const total = 53

	var mu sync.Mutex
	var batchSizes []int

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)

		gqlReq := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
		ids, ok := gqlReq.Variables["mergeIDs"].([]any)
		require.True(t, ok)

		mu.Lock()
		batchSizes = append(batchSizes, len(ids))
		mu.Unlock()

		nodes := make([]string, 0, len(ids))
		for _, id := range ids {
			nodes = append(nodes, fmt.Sprintf(
				`{"id":%q,"headRefOid":"sha","mergeStateStatus":%q,"reviewDecision":%q,"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}}`,
				id,
				valueMergeStateClean,
				constant.ReviewApproved,
			))
		}
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			fmt.Sprintf(`{"data":{"mergeNodes":[%s]}}`, strings.Join(nodes, ",")),
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := make([]github.PullRequest, total)
	for i := range prs {
		prs[i] = github.PullRequest{NodeID: fmt.Sprintf("PR_%d", i), State: constant.ValueOpen}
	}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.NoError(t, err)

	// Split into several queries, none larger than the chunk size, together
	// covering every PR.
	require.Greater(t, len(batchSizes), 1)
	covered := 0
	for _, size := range batchSizes {
		require.LessOrEqual(t, size, hydrateChunkSize)
		covered += size
	}
	require.Equal(t, total, covered)

	// Every PR is enriched - no silent truncation of the oldest results.
	for i := range prs {
		require.True(t, prs[i].ReviewDecisionLoaded, "PR %d missing review decision", i)
		require.Equal(
			t,
			github.MergeStatusReady,
			prs[i].MergeStatus,
			"PR %d missing merge status",
			i,
		)
	}
}

func TestHydrateListMetadataSkipsAutomergeFieldWhenNotRequested(t *testing.T) {
	t.Helper()

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)

		body := githubtest.ReadBody(t, req.Body)
		var got struct {
			Query     string              `json:"query"`
			Variables map[string][]string `json:"variables"`
		}
		err := json.Unmarshal([]byte(body), &got)
		require.NoError(t, err)
		require.Equal(
			t,
			`query ListMetadata($mergeIDs: [ID!]!){mergeNodes:nodes(ids:$mergeIDs){... on PullRequest{id headRefOid mergeStateStatus reviewDecision commits(last:1){nodes{commit{id statusCheckRollup{state contexts(first:1){totalCount}} checkSuites(first:50){totalCount pageInfo{hasNextPage endCursor} nodes{conclusion checkRuns(first:1){totalCount}}}}}}}}}`,
			got.Query,
		)
		require.Equal(t, map[string][]string{"mergeIDs": {"PR_1"}}, got.Variables)

		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{
				"mergeNodes":[
					{"id":"PR_1","headRefOid":"sha-1","reviewDecision":"APPROVED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}}
				]
			}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{
		{NodeID: "PR_1", State: constant.ValueOpen},
	}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{
		MergeStatus: true,
	})
	require.NoError(t, err)
	require.Equal(t, github.MergeStatusReady, prs[0].MergeStatus)
	require.False(t, prs[0].Automerge)
	require.False(t, prs[0].AutomergeLoaded)
	require.Equal(t, constant.ReviewApproved, prs[0].ReviewDecision)
	require.True(t, prs[0].ReviewDecisionLoaded)
}

func TestHydrateListMetadataLoadsViewerApproval(t *testing.T) {
	t.Helper()

	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)

		body := githubtest.ReadBody(t, req.Body)
		var got struct {
			Query     string              `json:"query"`
			Variables map[string][]string `json:"variables"`
		}
		err := json.Unmarshal([]byte(body), &got)
		require.NoError(t, err)
		require.Equal(
			t,
			`query ListMetadata($viewerReviewIDs: [ID!]!){viewer{login} viewerReviewNodes:nodes(ids:$viewerReviewIDs){... on PullRequest{id latestOpinionatedReviews(last:100){nodes{author{login} state}}}}}`,
			got.Query,
		)
		require.Equal(t, map[string][]string{"viewerReviewIDs": {"PR_1", "PR_2"}}, got.Variables)

		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{
				"viewer":{"login":"alice"},
				"viewerReviewNodes":[
					{"id":"PR_1","latestOpinionatedReviews":{"nodes":[{"author":{"login":"alice"},"state":"APPROVED"}]}},
					{"id":"PR_2","latestOpinionatedReviews":{"nodes":[{"author":{"login":"alice"},"state":"CHANGES_REQUESTED"}]}}
				]
			}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs := []github.PullRequest{
		{NodeID: "PR_1", State: constant.ValueOpen},
		{NodeID: "PR_2", State: constant.ValueOpen},
	}

	_, err = HydrateMetadata(gql, prs, MetadataRequest{
		ViewerApproval: true,
	})
	require.NoError(t, err)
	require.True(t, prs[0].ViewerApprovalLoaded)
	require.True(t, prs[0].ViewerApproved)
	require.True(t, prs[1].ViewerApprovalLoaded)
	require.False(t, prs[1].ViewerApproved)
}

func TestHydrateListMetadataCachedReusesUnchangedPRMetadata(t *testing.T) {
	t.Helper()

	var calls int
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		calls++
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{
				"mergeNodes":[
					{"id":"PR_1","reviewDecision":"APPROVED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}}
				]
			}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	updatedAt := time.Date(2026, 4, 23, 12, 0, 0, 0, time.UTC)
	req := MetadataRequest{MergeStatus: true}
	cache := NewMetadataCache()

	prs := []github.PullRequest{{NodeID: "PR_1", State: constant.ValueOpen, UpdatedAt: updatedAt}}
	_, err = hydrateListMetadataCached(gql, prs, req, cache)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, github.MergeStatusReady, prs[0].MergeStatus)

	prs = []github.PullRequest{{NodeID: "PR_1", State: constant.ValueOpen, UpdatedAt: updatedAt}}
	_, err = hydrateListMetadataCached(gql, prs, req, cache)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, github.MergeStatusReady, prs[0].MergeStatus)
	require.Equal(t, constant.ReviewApproved, prs[0].ReviewDecision)
	require.True(t, prs[0].ReviewDecisionLoaded)
}

func TestHydrateListMetadataCachedRefreshesCIOnUnchangedCommit(t *testing.T) {
	states := []struct {
		ciState string
		want    github.MergeStatus
	}{
		{constant.ValueCIFailure, github.MergeStatusCIFailed},
		{constant.ValueCIPending, github.MergeStatusCIPending},
		{constant.ValueCISuccess, github.MergeStatusReady},
		{constant.ValueCIFailure, github.MergeStatusCIFailed},
	}
	var calls int
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Less(t, calls, len(states))
		state := states[calls].ciState
		calls++
		return githubtest.JSONResponse(req, http.StatusOK, fmt.Sprintf(`{"data":{"mergeNodes":[{
			"id":"PR_1","headRefOid":"sha-1","reviewDecision":"APPROVED",
			"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":%q}}}]}
		}]}}`, state)), nil
	})
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	pr := github.PullRequest{
		NodeID:    "PR_1",
		State:     constant.ValueOpen,
		HeadSHA:   "sha-1",
		UpdatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
	}
	req := MetadataRequest{MergeStatus: true}
	cache := NewMetadataCache()
	key, ok := MetadataKey(pr)
	require.True(t, ok)

	for i, state := range states {
		prs := []github.PullRequest{pr}
		_, err = hydrateListMetadataCached(gql, prs, req, cache)
		require.NoError(t, err)
		require.Equal(t, i+1, calls)
		require.Equal(t, state.want, prs[0].MergeStatus)

		// Fresh entries still avoid duplicate requests.
		prs = []github.PullRequest{pr}
		_, err = hydrateListMetadataCached(gql, prs, req, cache)
		require.NoError(t, err)
		require.Equal(t, i+1, calls)
		require.Equal(t, state.want, prs[0].MergeStatus)

		// A retry can change CI without changing either cache identity field.
		entry := cache.Entries[key]
		entry.mergeStatusFetchedAt = time.Now().Add(-listMetadataCacheMaxAge - time.Second)
		cache.Entries[key] = entry
	}
}

func TestListMetadataCacheExpiresFieldsIndependently(t *testing.T) {
	pr := github.PullRequest{
		NodeID:               "PR_1",
		State:                constant.ValueOpen,
		HeadSHA:              "sha-1",
		MergeStatus:          github.MergeStatusReady,
		ReviewDecision:       constant.ReviewApproved,
		ReviewDecisionLoaded: true,
		Automerge:            true,
		AutomergeLoaded:      true,
		ViewerApproved:       true,
		ViewerApprovalLoaded: true,
	}
	all := MetadataRequest{MergeStatus: true, Automerge: true, ViewerApproval: true}
	for _, tt := range []struct {
		name string
		req  MetadataRequest
	}{
		{"merge status", MetadataRequest{MergeStatus: true}},
		{"auto-merge", MetadataRequest{Automerge: true}},
		{"viewer approval", MetadataRequest{ViewerApproval: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cache := NewMetadataCache()
			actors := NewTimelineActors()
			cache.Store(pr, all, actors)
			key, ok := MetadataKey(pr)
			require.True(t, ok)
			entry := cache.Entries[key]
			expired := time.Now().Add(-listMetadataCacheMaxAge - time.Second)
			entry.mergeStatusFetchedAt = expired
			entry.automergeFetchedAt = expired
			entry.viewerApprovalFetchedAt = expired
			cache.Entries[key] = entry

			// Refreshing one field must not extend the lifetime of the others.
			cache.Store(pr, tt.req, actors)
			for _, req := range []MetadataRequest{
				{MergeStatus: true}, {Automerge: true}, {ViewerApproval: true},
			} {
				fresh := github.PullRequest{NodeID: pr.NodeID, State: pr.State, HeadSHA: pr.HeadSHA}
				require.Equal(t, req == tt.req, cache.apply(&fresh, req, &actors))
				if req == tt.req {
					switch {
					case req.MergeStatus:
						require.Equal(t, github.MergeStatusReady, fresh.MergeStatus)
					case req.Automerge:
						require.True(t, fresh.Automerge)
					case req.ViewerApproval:
						require.True(t, fresh.ViewerApproved)
					}
				}
			}
		})
	}
}

func TestListMetadataCacheRejectsChangedHead(t *testing.T) {
	cache := NewMetadataCache()
	actors := NewTimelineActors()
	req := MetadataRequest{MergeStatus: true}
	pr := github.PullRequest{
		NodeID:               "PR_1",
		State:                constant.ValueOpen,
		HeadSHA:              "sha-1",
		MergeStatus:          github.MergeStatusReady,
		ReviewDecision:       constant.ReviewApproved,
		ReviewDecisionLoaded: true,
	}
	pr.ViewerApproved = true
	pr.ViewerApprovalLoaded = true
	cache.Store(pr, MetadataRequest{MergeStatus: true, ViewerApproval: true}, actors)
	pr.HeadSHA = "sha-2"
	require.False(t, cache.apply(&pr, req, &actors))

	// Updating status for the new head must discard approval from the old one.
	cache.Store(pr, req, actors)
	require.True(t, cache.apply(&pr, req, &actors))
	require.False(t, cache.apply(&pr, MetadataRequest{ViewerApproval: true}, &actors))
}

func TestHydrateListMetadataCachedRefetchesWhenPRUpdatedAtChanges(t *testing.T) {
	t.Helper()

	var calls int
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		calls++

		state := "SUCCESS"
		if calls > 1 {
			state = "PENDING"
		}

		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{
				"mergeNodes":[
					{"id":"PR_1","reviewDecision":"APPROVED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"`+state+`"}}}]}}
				]
			}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	req := MetadataRequest{MergeStatus: true}
	cache := NewMetadataCache()

	prs := []github.PullRequest{
		{
			NodeID:    "PR_1",
			State:     constant.ValueOpen,
			UpdatedAt: time.Date(2026, 4, 23, 12, 0, 0, 0, time.UTC),
		},
	}
	_, err = hydrateListMetadataCached(gql, prs, req, cache)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, github.MergeStatusReady, prs[0].MergeStatus)

	prs = []github.PullRequest{
		{
			NodeID:    "PR_1",
			State:     constant.ValueOpen,
			UpdatedAt: time.Date(2026, 4, 23, 12, 1, 0, 0, time.UTC),
		},
	}
	_, err = hydrateListMetadataCached(gql, prs, req, cache)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	require.Equal(t, github.MergeStatusCIPending, prs[0].MergeStatus)
}

func TestValidateCachedHeadsInvalidatesChangedEntries(t *testing.T) {
	t.Helper()

	var calls int
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		calls++

		body := githubtest.ReadBody(t, req.Body)
		var got struct {
			Query     string              `json:"query"`
			Variables map[string][]string `json:"variables"`
		}
		err := json.Unmarshal([]byte(body), &got)
		require.NoError(t, err)
		require.Equal(
			t,
			`query HeadRefOIDs($ids:[ID!]!){nodes(ids:$ids){... on PullRequest{id headRefOid}}}`,
			got.Query,
		)
		require.Equal(t, map[string][]string{"ids": {"PR_1"}}, got.Variables)

		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{"nodes":[{"id":"PR_1","headRefOid":"sha-2"}]}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	cache := NewMetadataCache()
	pr := github.PullRequest{
		NodeID:         "PR_1",
		State:          constant.ValueOpen,
		UpdatedAt:      time.Date(2026, 4, 23, 12, 0, 0, 0, time.UTC),
		HeadSHA:        "sha-1",
		MergeStatus:    github.MergeStatusReady,
		ReviewDecision: constant.ReviewApproved,
	}
	cache.Store(pr, MetadataRequest{MergeStatus: true}, NewTimelineActors())

	changed, err := ValidateCachedHeads(gql, []github.PullRequest{{
		NodeID:    "PR_1",
		State:     constant.ValueOpen,
		UpdatedAt: pr.UpdatedAt,
	}}, cache)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, 1, calls)
	require.Empty(t, cache.pendingHeadChecks([]github.PullRequest{{
		NodeID:    "PR_1",
		State:     constant.ValueOpen,
		UpdatedAt: pr.UpdatedAt,
	}}))
}

func TestSortPRs(t *testing.T) {
	now := time.Now().UTC()
	prs := []github.PullRequest{
		{
			Repository: github.Repository{Name: "charlie"},
			CreatedAt:  now.Add(-3 * time.Hour),
			UpdatedAt:  now.Add(-1 * time.Hour),
		},
		{
			Repository: github.Repository{Name: "alpha"},
			CreatedAt:  now.Add(-1 * time.Hour),
			UpdatedAt:  now.Add(-3 * time.Hour),
		},
		{
			Repository: github.Repository{Name: "bravo"},
			CreatedAt:  now.Add(-2 * time.Hour),
			UpdatedAt:  now.Add(-2 * time.Hour),
		},
	}

	// Sort by name
	sortPRs(prs, github.SortName)
	require.Equal(t, "alpha", prs[0].Repository.Name)
	require.Equal(t, "bravo", prs[1].Repository.Name)
	require.Equal(t, "charlie", prs[2].Repository.Name)

	// Sort by created
	sortPRs(prs, github.SortCreated)
	require.Equal(
		t,
		"charlie",
		prs[0].Repository.Name,
		"SortCreated: expected charlie first (oldest)",
	)

	// Sort by updated
	sortPRs(prs, github.SortUpdated)
	require.Equal(
		t,
		"alpha",
		prs[0].Repository.Name,
		"SortUpdated: expected alpha first (oldest update)",
	)
}

func TestResolveMergeStatus(t *testing.T) {
	approved := constant.ReviewApproved
	changes := constant.ReviewChanges

	tests := []struct {
		name             string
		ciState          string
		reviewDecision   *string
		mergeStateStatus string
		want             github.MergeStatus
	}{
		{"ci failed", constant.ValueCIFailure, &approved, "", github.MergeStatusCIFailed},
		{
			"approved but blocked",
			constant.ValueCISuccess,
			&approved,
			"BLOCKED",
			github.MergeStatusApprovedBlocked,
		},
		{
			"blocked with pending checks",
			constant.ValueCIPending,
			&approved,
			"BLOCKED",
			github.MergeStatusCIPending,
		},
		{
			"blocked with failing checks",
			constant.ValueCIFailure,
			&approved,
			"BLOCKED",
			github.MergeStatusCIFailed,
		},
		{
			"blocked awaiting approval",
			constant.ValueCISuccess,
			nil,
			"BLOCKED",
			github.MergeStatusBlocked,
		},
		{
			"clean with failed CI",
			constant.ValueCIError,
			&approved,
			valueMergeStateClean,
			github.MergeStatusCIFailed,
		},
		{"ci startup failure", valueCIStartupFailed, &approved, "", github.MergeStatusCIError},
		{"ci pending", constant.ValueCIPending, &approved, "", github.MergeStatusCIPending},
		{"ci success + approved", constant.ValueCISuccess, &approved, "", github.MergeStatusReady},
		{
			"behind + ci success + approved",
			constant.ValueCISuccess,
			&approved,
			valueMergeStateBehind,
			github.MergeStatusBehind,
		},
		{
			"behind + ci failed",
			constant.ValueCIFailure,
			&approved,
			valueMergeStateBehind,
			github.MergeStatusCIFailed,
		},
		{
			"behind + ci success + no approval",
			constant.ValueCISuccess,
			nil,
			valueMergeStateBehind,
			github.MergeStatusBlocked,
		},
		// CODEOWNERS-only repos: required_reviewers=0 leaves reviewDecision empty but mergeStateStatus=CLEAN
		{
			"clean + ci success + empty reviewDecision",
			constant.ValueCISuccess,
			nil,
			valueMergeStateClean,
			github.MergeStatusReady,
		},
		// repos with no CI checks: ciState="" but mergeStateStatus=CLEAN
		{
			"clean + no ci + empty reviewDecision",
			"",
			nil,
			valueMergeStateClean,
			github.MergeStatusReady,
		},
		{
			"ci success + no approval + not clean",
			constant.ValueCISuccess,
			nil,
			"",
			github.MergeStatusBlocked,
		},
		// Repos without a required-review rule report CLEAN even when a reviewer
		// asked for changes.
		{
			"clean + changes requested",
			constant.ValueCISuccess,
			&changes,
			valueMergeStateClean,
			github.MergeStatusBlocked,
		},
		{
			"ci success + changes requested + not clean",
			constant.ValueCISuccess,
			&changes,
			"",
			github.MergeStatusBlocked,
		},
		{
			"ci success + no approval + dirty",
			constant.ValueCISuccess,
			nil,
			constant.ValueMergeStateDirty,
			github.MergeStatusBlocked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ResolveMergeStatus(tt.ciState, tt.reviewDecision, tt.mergeStateStatus)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestCommitCIStateCombinesSuitesAndRollup(t *testing.T) {
	pass := testCheckSuite(new(constant.ValueCISuccess), 1)
	fail := testCheckSuite(new(constant.ValueCIFailure), 1)
	pending := testCheckSuite(nil, 1)
	phantom := testCheckSuite(new(constant.ValueCIFailure), 0)
	startup := testCheckSuite(new(valueCIStartupFailed), 0)
	for _, tc := range []struct {
		name, rollup, want string
		contexts           int
		suites             []*listCheckSuite
	}{
		{"failed legacy status", constant.ValueCIFailure, constant.ValueCIFailure, 2, []*listCheckSuite{pass}},
		{"pending legacy status", constant.ValueCIPending, constant.ValueCIPending, 2, []*listCheckSuite{pass}},
		{"failed suite after pending suite", constant.ValueCIPending, constant.ValueCIFailure, 2, []*listCheckSuite{pending, fail}},
		{"workflow startup failure", constant.ValueCISuccess, valueCIStartupFailed, 1, []*listCheckSuite{startup, pass}},
		{"phantom suites", constant.ValueCISuccess, "", 0, []*listCheckSuite{phantom}},
		{"legacy with phantom suites", constant.ValueCIFailure, constant.ValueCIFailure, 1, []*listCheckSuite{phantom}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commit := CheckStatusCommit{
				CheckSuites:       listCheckSuites{TotalCount: len(tc.suites), Nodes: tc.suites},
				StatusCheckRollup: &commitStatusRollup{State: tc.rollup},
			}
			commit.StatusCheckRollup.Contexts.TotalCount = tc.contexts
			require.Equal(t, tc.want, commit.CIState())
		})
	}
}

func TestHiddenSuitesWithoutRollupUseMergeState(t *testing.T) {
	commit := CheckStatusCommit{CheckSuites: listCheckSuites{
		TotalCount: 1,
		Nodes:      []*listCheckSuite{nil},
	}}
	state := commit.CIState()
	require.Empty(t, state)
	require.Equal(
		t,
		github.MergeStatusReady,
		ResolveMergeStatus(state, new(constant.ReviewApproved), valueMergeStateClean),
	)
}

func TestCommitCIStateUsesRollupForIncompleteSuites(t *testing.T) {
	passes := make([]*listCheckSuite, 50)
	for i := range passes {
		passes[i] = testCheckSuite(new(constant.ValueCISuccess), 1)
	}
	for _, tc := range []struct {
		name   string
		suites listCheckSuites
		want   string
	}{
		{"hidden and empty", listCheckSuites{TotalCount: 2, Nodes: []*listCheckSuite{nil, testCheckSuite(nil, 0)}}, constant.ValueCISuccess},
		{"capped page", listCheckSuites{TotalCount: 60, Nodes: passes}, constant.ValueCIPending},
		{"observed pending", listCheckSuites{TotalCount: 2, Nodes: []*listCheckSuite{testCheckSuite(nil, 1)}}, constant.ValueCIPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rollup := &commitStatusRollup{State: constant.ValueCISuccess}
			rollup.Contexts.TotalCount = 3
			commit := CheckStatusCommit{CheckSuites: tc.suites, StatusCheckRollup: rollup}
			require.Equal(t, tc.want, commit.CIState())
		})
	}
}

func TestCheckSuitesCIStateIgnoresPhantomSuites(t *testing.T) {
	suites := listCheckSuites{
		TotalCount: 2,
		Nodes: []*listCheckSuite{
			testCheckSuite(new(constant.ValueCIFailure), 0),
			testCheckSuite(nil, 0),
		},
	}

	got, ok := checkSuitesCIState(suites, nil)
	require.True(t, ok)
	require.Empty(t, got)
}

func TestCheckSuitesCIStateReportsStartupFailuresWithoutRuns(t *testing.T) {
	suites := listCheckSuites{
		TotalCount: 2,
		Nodes: []*listCheckSuite{
			testCheckSuite(new(valueCIStartupFailed), 0),
			testCheckSuite(new(constant.ValueCISuccess), 1),
		},
	}

	got, ok := checkSuitesCIState(suites, nil)
	require.True(t, ok)
	require.Equal(t, valueCIStartupFailed, got)
}

func TestCheckSuitesCIStatePrefersFailureOverStartupFailure(t *testing.T) {
	suites := listCheckSuites{
		TotalCount: 2,
		Nodes: []*listCheckSuite{
			testCheckSuite(new(valueCIStartupFailed), 0),
			testCheckSuite(new(constant.ValueCIFailure), 1),
		},
	}

	got, ok := checkSuitesCIState(suites, nil)
	require.True(t, ok)
	require.Equal(t, constant.ValueCIFailure, got)
}

func TestCheckSuitesCIStateDegradesTruncatedPassToPending(t *testing.T) {
	suites := listCheckSuites{
		TotalCount: 2,
		Nodes:      []*listCheckSuite{testCheckSuite(new(constant.ValueCISuccess), 1)},
	}

	got, ok := checkSuitesCIState(suites, nil)
	require.True(t, ok)
	require.Equal(t, constant.ValueCIPending, got)
}

func TestCheckSuitesCIStatePassesWhenAllVisibleSuitesPass(t *testing.T) {
	suites := listCheckSuites{
		TotalCount: 1,
		Nodes:      []*listCheckSuite{testCheckSuite(new(constant.ValueCISuccess), 1)},
	}

	got, ok := checkSuitesCIState(suites, nil)
	require.True(t, ok)
	require.Equal(t, constant.ValueCISuccess, got)
}

func viewerReviewNode(id, login, state string) listViewerReviewNode {
	node := listViewerReviewNode{ID: id}
	node.LatestOpinionatedReviews.Nodes = append(node.LatestOpinionatedReviews.Nodes, struct {
		Author *struct {
			Login string `json:"login"`
		} `json:"author"`
		State string `json:"state"`
	}{
		Author: &struct {
			Login string `json:"login"`
		}{Login: login},
		State: state,
	})
	return node
}

func testCheckSuite(conclusion *string, runs int) *listCheckSuite {
	return &listCheckSuite{
		CheckRuns: new(struct {
			TotalCount int `json:"totalCount"`
		}{TotalCount: runs}),
		Conclusion: conclusion,
	}
}
