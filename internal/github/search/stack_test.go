package search_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

func TestStackMetadataGraphQLShapeAndCache(t *testing.T) {
	var node search.GraphQLSearchPRNode
	require.NoError(t, json.Unmarshal([]byte(`{
		"id":"example-pr","number":3,"headRefName":"feature/top","baseRefName":"feature/base",
		"repository":{"name":"repo","nameWithOwner":"owner/repo"},
		"headRepository":{"name":"repo","nameWithOwner":"owner/repo"},
		"stack":{"id":"example-stack","baseRefName":"main"},"stackEntry":{"position":3}
	}`), &node))
	pr := search.ToPullRequestGraphQL(node)
	require.Equal(t, "example-stack", pr.Stack.ID)
	require.Equal(t, 3, pr.StackPosition)
	require.Equal(t, "owner/repo", pr.HeadRepoNWO)
	pr.Labels = nil // the cache normalizes empty labels to nil
	require.Equal(t, pr, search.CachedPR(pr).PullRequest())
}

func TestHydrateStackMetadataRESTFallback(t *testing.T) {
	requests := 0
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		var payload struct {
			Variables struct {
				IDs []string `json:"ids"`
			} `json:"variables"`
		}
		require.NoError(t, json.Unmarshal(body, &payload))
		require.Equal(t, []string{"example-pr"}, payload.Variables.IDs)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body: io.NopCloser(strings.NewReader(`{
			"data":{"nodes":[{"id":"example-pr","headRefName":"feature/top","baseRefName":"feature/base",
			"headRepository":{"nameWithOwner":"owner/repo"},"stack":{"id":"example-stack","baseRefName":"main"},
			"stackEntry":{"position":3}}]}}`)),
		}, nil
	})
	gql, err := api.NewGraphQLClient(
		api.ClientOptions{AuthToken: "test", Host: "github.com", Transport: transport},
	)
	require.NoError(t, err)
	prs := []github.PullRequest{{NodeID: "example-pr"}}
	require.NoError(t, search.HydrateStackMetadata(gql, prs))
	require.Equal(t, "feature/top", prs[0].HeadRefName)
	require.Equal(t, "main", prs[0].Stack.BaseRefName)
	require.Equal(t, 3, prs[0].StackPosition)
	require.NoError(t, search.HydrateStackMetadata(gql, prs))
	require.Equal(t, 1, requests, "GraphQL search metadata needs no extra hydration")
}
