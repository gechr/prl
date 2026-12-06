package search_test

import (
	"net/http"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

func TestCheckSuitePagesBatchDifferentCursors(t *testing.T) {
	firstPage := func(id string) *search.CheckStatusCommit {
		rollup := &search.CommitStatusRollup{State: constant.ValueCISuccess}
		rollup.Contexts.TotalCount = 1
		return &search.CheckStatusCommit{
			ID: id, StatusCheckRollup: rollup,
			CheckSuites: search.ListCheckSuites{
				PageInfo: search.DetailPageInfo{
					HasNextPage: true,
					EndCursor:   new(id + "-cursor"),
				},
				TotalCount: 2,
				Nodes: []*search.ListCheckSuite{
					search.TestCheckSuite(new(constant.ValueCISuccess), 1),
				},
			},
		}
	}
	hidden, passing, failed := firstPage("one"), firstPage("two"), firstPage("three")
	failed.CheckSuites.Nodes[0] = search.TestCheckSuite(new(constant.ValueCIFailure), 1)
	calls := 0
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		Host: github.Host, AuthToken: t.Name(),
		Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			body := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			require.Equal(t, map[string]any{
				"id0": "one", "after0": "one-cursor", "id1": "two", "after1": "two-cursor",
			}, body.Variables)
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"c0":{"checkSuites":null},"c1":{"checkSuites":{"totalCount":2,"nodes":[{"conclusion":"SUCCESS","checkRuns":{"totalCount":1}}]}}},"errors":[{"type":"FORBIDDEN","path":["c0","checkSuites"]}]}`,
			), nil
		}),
	})
	require.NoError(t, err)
	require.NoError(
		t,
		search.FetchCheckSuitePages(gql, []*search.CheckStatusCommit{hidden, passing, failed}),
	)
	require.Equal(t, 1, calls)
	require.Equal(t, constant.ValueCISuccess, hidden.CIState())
	require.Equal(t, constant.ValueCISuccess, passing.CIState())
	require.Equal(t, constant.ValueCIFailure, failed.CIState())
}
