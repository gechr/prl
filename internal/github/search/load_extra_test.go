package search_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func TestBuildSearchQuery_NegatedRepo(t *testing.T) {
	params, err := search.BuildQuery(&cli.CLI{
		Repo: cli.CSVFlag{Values: []string{"acme/foo", "!acme/bar"}},
	}, &config.Config{})
	require.NoError(t, err)
	require.Equal(t, "is:pr archived:false state:open repo:acme/foo -repo:acme/bar", params.Query)
	require.Equal(
		t,
		search.RepoPullsURL("acme/foo", "is:pr archived:false state:open author:alice"),
		render.GroupSearchURL(params, []search.GroupFilter{{
			Key:   cli.GroupAuthor,
			Query: "author:alice",
		}}),
	)
}

func TestListLoadFiltersAfterEnrichment(t *testing.T) {
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		Host: "github.com", AuthToken: "test",
		Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			query := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body)).Query
			if strings.Contains(query, "search(") {
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"data":{"search":{"nodes":[{"id":"P1","number":1,"state":"OPEN"},{"id":"P2","number":2,"state":"OPEN"}]}}}`,
				), nil
			}
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"mergeNodes":[{"id":"P1","mergeStateStatus":"CLEAN","reviewDecision":"APPROVED"},{"id":"P2","mergeStateStatus":"DIRTY"}],"timelineNodes":[{"id":"P1","closed":{"nodes":[]}},{"id":"P2","closed":{"nodes":[{"actor":{"login":"reviewer"}}]}}]}}`,
			), nil
		}),
	})
	require.NoError(t, err)
	for _, watch := range []bool{false, true} {
		loader := search.Loader{GraphQL: func() (*api.GraphQLClient, error) { return gql, nil }}
		if watch {
			loader.Cache = search.NewMetadataCache()
		}
		for _, tc := range []struct {
			state, ci, closedBy string
			number              int
		}{
			{"ready", "", "", 1}, {"open", "success", "", 1}, {"all", "", "reviewer", 2},
		} {
			cli := searchTestCLI()
			cli.State, cli.CI = tc.state, tc.ci
			if tc.closedBy != "" {
				cli.ClosedBy.Values = []string{tc.closedBy}
			}
			loaded, err := loader.Load(
				cli,
				&search.Params{Query: "is:pr", PerPage: 10, TotalLimit: 10},
			)
			require.NoError(t, err)
			require.Equal(t, 2, loaded.RawFetched)
			require.Len(t, loaded.PRs, 1)
			require.Equal(t, tc.number, loaded.PRs[0].Number)
		}
	}
}

func searchTestCLI() *cli.CLI {
	cli := &cli.CLI{}
	cli.Normalize(&config.Config{
		Default: config.Defaults{
			Limit:  constant.DefaultLimit,
			State:  constant.ValueOpen,
			Output: constant.ValueTable,
			Sort:   constant.ValueName,
			Match:  "title",
		},
	})
	return cli
}
