package search //nolint:testpackage // exercises unexported internals

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestPeriodicMetadataPolicy(t *testing.T) {
	pr := prtest.Ready(1)
	pr.ViewerIsAuthor = true
	cache := NewMetadataCache()
	req := MetadataRequest{MergeStatus: true, ViewerApproval: true}
	cache.Store(pr, req, NewTimelineActors())
	key, _ := MetadataKey(pr)
	entry := cache.Entries[key]
	entry.viewerApprovalFetchedAt = pr.StatusFetchedAt
	cache.Entries[key] = entry
	for _, tc := range []struct {
		name    string
		age     time.Duration
		visible bool
		status  github.MergeStatus
		want    bool
	}{
		{"visible retained", 45 * time.Second, true, github.MergeStatusReady, true},
		{"visible due", time.Minute, true, github.MergeStatusReady, false},
		{"offscreen retained", 2 * time.Minute, false, github.MergeStatusReady, true},
		{"offscreen due", 3 * time.Minute, false, github.MergeStatusReady, false},
		{"pending due", time.Second, false, github.MergeStatusCIPending, false},
		{"unknown due", time.Second, false, github.MergeStatusUnknown, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry.mergeStatus = tc.status
			cache.Entries[key] = entry
			got := pr
			got.ViewerIsAuthor = false
			actors := NewTimelineActors()
			policy := &RefreshPolicy{
				Now:     pr.StatusFetchedAt.Add(tc.age),
				Visible: github.PRKeys{github.MakePRKey(pr): tc.visible},
			}
			require.Equal(t, tc.want, cache.applyWithPolicy(&got, req, &actors, policy))
			if tc.want {
				require.Equal(t, pr.StatusFetchedAt, got.StatusFetchedAt)
				require.True(t, got.ViewerIsAuthor)
			}
		})
	}
	actors := NewTimelineActors()
	require.False(t, cache.apply(&pr, req, &actors), "explicit reads retain the 30 second lifetime")
	entry.mergeStatus = github.MergeStatusReady
	cache.Entries[key] = entry
	policy := &RefreshPolicy{Now: pr.StatusFetchedAt.Add(time.Second)}
	changed := pr
	changed.HeadSHA = "different-head"
	require.False(t, cache.applyWithPolicy(&changed, req, &actors, policy))
	changed = pr
	changed.UpdatedAt = time.Now()
	require.False(t, cache.applyWithPolicy(&changed, req, &actors, policy))
}

func TestPeriodicHydrationOnlyFetchesDueRows(t *testing.T) {
	prs := []github.PullRequest{prtest.Ready(1), prtest.Ready(2), prtest.Ready(3)}
	prs[1].MergeStatus = github.MergeStatusCIPending
	cache := NewMetadataCache()
	req := MetadataRequest{MergeStatus: true}
	for _, pr := range prs {
		cache.Store(pr, req, NewTimelineActors())
	}
	var calls int
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test", Host: "github.com",
		Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			body := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			require.Equal(t, []any{"PR_2"}, body.Variables["mergeIDs"])
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"mergeNodes":[{"id":"PR_2","headRefOid":"head-2","mergeStateStatus":"CLEAN","reviewDecision":"APPROVED"}]}}`,
			), nil
		}),
	})
	require.NoError(t, err)
	policy := &RefreshPolicy{
		Now:     time.Now(),
		Visible: github.PRKeys{github.MakePRKey(prs[0]): true},
	}
	_, err = hydrateListMetadataForRefresh(gql, prs, req, cache, policy)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.True(t, prs[1].HeadValidated)
	require.Equal(t, []string{"PR_1", "PR_3"}, cache.pendingHeadChecks(prs))
	_, err = hydrateListMetadataForRefresh(gql, prs, req, cache, policy)
	require.NoError(t, err)
	require.Equal(t, 1, calls, "settled results are reused next tick")
	require.Equal(t, []string{"PR_1", "PR_2", "PR_3"}, cache.pendingHeadChecks(prs))
}

func TestMissingMetadataDoesNotRenewFreshness(t *testing.T) {
	pr := prtest.Ready(1)
	cache := NewMetadataCache()
	req := MetadataRequest{MergeStatus: true, ViewerApproval: true}
	cache.Store(pr, req, NewTimelineActors())
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test", Host: "github.com",
		Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"mergeNodes":[null],"viewer":{"login":"viewer"},"viewerReviewNodes":[null]}}`,
			), nil
		}),
	})
	require.NoError(t, err)
	prs := []github.PullRequest{pr}
	_, err = hydrateListMetadataCached(gql, prs, req, cache)
	require.NoError(t, err)
	require.Equal(t, pr.StatusFetchedAt, prs[0].StatusFetchedAt)
	require.False(t, prs[0].HeadValidated)
	actors := NewTimelineActors()
	require.False(
		t,
		cache.applyWithPolicy(&prs[0], req, &actors, &RefreshPolicy{Now: time.Now()}),
	)
}

func TestGraphQLQueriesPreserveConditionalResponses(t *testing.T) {
	for _, tc := range []struct {
		query string
		read  bool
	}{
		{`query Rows { nodes(ids: []) { id } }`, true},
		{`{ viewer { login } }`, true},
		{"# mutation is a comment\nquery Rows { viewer { login } }", true},
		{`query Rows($x: String = "mutation") { mutation: viewer { login } }`, true},
		{`fragment Fields on User { login } query Rows { viewer { ...Fields } }`, true},
		{`query Rows { viewer { login } } mutation Change { updateThing { id } }`, false},
		{`mutation Change { updateThing { id } }`, false},
		{`subscription Events { node { id } }`, false},
		{`query Broken {`, false},
		{``, false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			limiter := github.NewRateLimiter()
			limiter.Conditional["cached"] = github.ConditionalResponse{}
			body, err := json.Marshal(map[string]string{"query": tc.query})
			require.NoError(t, err)
			req, err := http.NewRequest(
				http.MethodPost,
				"https://api.github.com/graphql",
				bytes.NewReader(body),
			)
			require.NoError(t, err)
			limiter.NoteSuccess(req)
			require.Equal(t, tc.read, len(limiter.Conditional) == 1)
			require.Equal(t, string(body), githubtest.ReadBody(t, req.Body))
		})
	}
}
