package search_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

// searchPRsGoldenQuery is the exact document executeSearchGraphQL sends. It is
// pinned deliberately: adding per-node mergeability or check-suite fields here
// makes a full page of search results expensive enough for GitHub to time the
// query out, which is what HydrateMetadata's chunked node queries exist to
// avoid.
const searchPRsGoldenQuery = `query SearchPullRequests($query: String!, $first: Int!, $after: String) {
				search(type: ISSUE, query: $query, first: $first, after: $after) {
					nodes {
						... on PullRequest {
							id
							number
							title
							url
							state
							isDraft
							createdAt
							updatedAt
							mergedAt
							headRefOid
							headRefName
							baseRefName
							headRepository { name nameWithOwner }
							stack { id baseRefName }
							stackEntry { position }
							autoMergeRequest { enabledAt }
							author { login }
							repository { name nameWithOwner }
							labels(first: 100) { nodes { name } }
						}
					}
					pageInfo { hasNextPage endCursor }
				}
			}`

func TestGraphQLSearchQueryCarriesSort(t *testing.T) {
	params := &search.Params{
		Query: "is:pr archived:false",
		Sort:  constant.ValueUpdated,
		Order: constant.ValueDesc,
	}

	require.Equal(t, "is:pr archived:false sort:updated-desc", search.GraphQLSearchQuery(params))
}

func TestExecuteListSearchFallsBackWhenGraphQLIsEmpty(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			gqlReq := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			require.Equal(t, "is:pr archived:false sort:updated-desc", gqlReq.Variables["query"])
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"search":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}`,
			), nil
		case "/search/issues":
			require.Equal(t, "true", req.URL.Query().Get("advanced_search"))
			require.Equal(t, "is:pr archived:false", req.URL.Query().Get("q"))
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"total_count":1,"items":[{
					"created_at":"2026-06-24T11:00:00Z",
					"draft":false,
					"html_url":"https://github.com/owner/repo/pull/7",
					"labels":[],
					"node_id":"PR_7",
					"number":7,
					"pull_request":{"merged_at":null},
					"repository_url":"https://api.github.com/repos/owner/repo",
					"state":"open",
					"title":"Restore fallback",
					"updated_at":"2026-06-24T12:00:00Z",
					"user":{"login":"alice"}
				}]}`,
			), nil
		default:
			t.Fatalf("unexpected request path: %s", req.URL.Path)
			return nil, githubtest.ErrUnexpectedGraphQLCall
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

	prs, err := search.ExecuteListSearch(
		rest,
		func() (*api.GraphQLClient, error) { return gql, nil },
		&search.Params{
			Query:      "is:pr archived:false",
			Sort:       constant.ValueUpdated,
			Order:      constant.ValueDesc,
			PerPage:    30,
			TotalLimit: 30,
		},
		true,
	)

	require.NoError(t, err)
	require.Len(t, prs, 1)
	require.Equal(t, 7, prs[0].Number)
	require.Equal(t, "owner/repo", prs[0].Repository.NameWithOwner)
	require.Equal(t, "Restore fallback", prs[0].Title)
}

func TestToPullRequestGraphQLLeavesEnrichmentUnloaded(t *testing.T) {
	node := search.GraphQLSearchPRNode{
		Author: &struct {
			Login string `json:"login"`
		}{Login: "alice"},
		AutoMergeRequest: &struct {
			EnabledAt string `json:"enabledAt"`
		}{EnabledAt: "2026-06-24T12:01:00Z"},
		CreatedAt:  mustTime(t, "2026-06-24T11:00:00Z"),
		HeadRefOID: "abc123",
		ID:         "PR_node",
		Number:     42,
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		State:      "OPEN",
		Title:      "  Ship GraphQL  ",
		UpdatedAt:  mustTime(t, "2026-06-24T12:00:00Z"),
		URL:        "https://github.com/owner/repo/pull/42",
	}
	node.Labels.Nodes = []struct {
		Name string `json:"name"`
	}{{Name: "enhancement"}}

	pr := search.ToPullRequestGraphQL(node)

	require.Equal(t, 42, pr.Number)
	require.Equal(t, "Ship GraphQL", pr.Title)
	require.Equal(t, "  Ship GraphQL  ", pr.TitleRaw)
	require.Equal(t, constant.ValueOpen, pr.State)
	require.Equal(t, "abc123", pr.HeadSHA)
	require.Equal(t, []github.Label{{Name: "enhancement"}}, pr.Labels)

	// Merge status and review decision are hydrated separately so the search
	// query stays cheap enough to survive a full page of results. Auto-merge is
	// a scalar and stays in the search response.
	require.Equal(t, github.MergeStatusUnknown, pr.MergeStatus)
	require.False(t, pr.ReviewDecisionLoaded)
	require.True(t, pr.AutomergeLoaded)
	require.True(t, pr.Automerge)
}

func TestExecuteSearchGraphQLSendsPinnedQuery(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/graphql", req.URL.Path)
		require.Equal(
			t,
			searchPRsGoldenQuery,
			githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body)).Query,
		)
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{"search":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}`,
		), nil
	})
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	_, err = search.ExecuteSearchGraphQL(gql, &search.Params{
		Query:      "is:pr archived:false",
		PerPage:    100,
		TotalLimit: 100,
	})
	require.NoError(t, err)
}

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)
	return parsed
}
