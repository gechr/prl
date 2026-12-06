package vcs_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/vcs"
	"github.com/stretchr/testify/require"
)

func TestBuildCloneTargetsUsesRepoNumberGraphQLFallbackForMissingNodeID(t *testing.T) {
	t.Helper()

	var graphQLCalls int
	gqlTransport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		graphQLCalls++

		body := githubtest.ReadBody(t, req.Body)
		var payload struct {
			Query string `json:"query"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &payload))
		require.Equal(
			t,
			`query {_repo_0: repository(owner: "owner", name: "repo") {_pr_0_0: pullRequest(number: 1315) { headRefName }}}`,
			payload.Query,
		)

		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{"_repo_0":{"_pr_0_0":{"headRefName":"chore/fetch-head-via-graphql"}}}}`,
		), nil
	})

	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: gqlTransport,
	})
	require.NoError(t, err)

	restTransport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected REST request: %s", req.URL.Path)
		return nil, nil //nolint:nilnil // test transport always fails the test above
	})

	rest, err := api.NewRESTClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: restTransport,
	})
	require.NoError(t, err)

	targets := vcs.BuildCloneTargets(rest, gql, []github.PullRequest{
		{
			Number: 1315,
			Repository: github.Repository{
				Name:          "repo",
				NameWithOwner: "owner/repo",
			},
		},
	})

	require.Equal(t, 1, graphQLCalls)
	require.Equal(t, []vcs.CloneTarget{
		{
			NameWithOwner: "owner/repo",
			Branch:        "chore/fetch-head-via-graphql",
			Number:        1315,
		},
	}, targets)
}
