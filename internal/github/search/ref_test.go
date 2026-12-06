package search_test

import (
	"net/http"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

func TestParsePRRefs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    []github.Ref
		wantErr string
	}{
		{
			name: "no args",
		},
		{
			name: "free text",
			args: []string{"fix", "flaky test"},
		},
		{
			name: "separate URLs",
			args: []string{
				"https://github.com/org/repo/pull/1",
				"https://github.com/org/other/pull/2",
			},
			want: []github.Ref{
				{Owner: "org", Repo: "repo", Number: 1},
				{Owner: "org", Repo: "other", Number: 2},
			},
		},
		{
			name: "pasted newline separated list",
			args: []string{
				"https://github.com/org/repo/pull/1\nhttps://github.com/org/repo/pull/2\n",
			},
			want: []github.Ref{
				{Owner: "org", Repo: "repo", Number: 1},
				{Owner: "org", Repo: "repo", Number: 2},
			},
		},
		{
			name: "comma separated",
			args: []string{"org/repo#1,org/repo#2"},
			want: []github.Ref{
				{Owner: "org", Repo: "repo", Number: 1},
				{Owner: "org", Repo: "repo", Number: 2},
			},
		},
		{
			name: "URL suffixes and shorthand",
			args: []string{
				"https://github.com/org/repo/pull/3/files",
				"github.com/org/repo/pull/4",
				"org/repo/pull/5",
			},
			want: []github.Ref{
				{Owner: "org", Repo: "repo", Number: 3},
				{Owner: "org", Repo: "repo", Number: 4},
				{Owner: "org", Repo: "repo", Number: 5},
			},
		},
		{
			name: "duplicates removed",
			args: []string{"org/repo#1", "https://github.com/org/repo/pull/1"},
			want: []github.Ref{{Owner: "org", Repo: "repo", Number: 1}},
		},
		{
			name:    "mixed with search terms",
			args:    []string{"https://github.com/org/repo/pull/1", "flaky"},
			wantErr: "cannot mix pull request URLs with search terms: flaky",
		},
		{
			name:    "non-GitHub host",
			args:    []string{"https://gitlab.com/org/repo/-/merge_requests/1"},
			wantErr: "pull request URL must refer to GitHub: https://gitlab.com/org/repo/-/merge_requests/1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := github.ParseRefs(tt.args)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestBuildSearchQueryUsesPRRefs(t *testing.T) {
	cli := &cli.CLI{Query: []string{"https://github.com/org/repo/pull/1", "org/repo#2"}}
	params, err := search.BuildQuery(cli, &config.Config{})
	require.NoError(t, err)
	require.Equal(
		t,
		[]github.Ref{
			{Owner: "org", Repo: "repo", Number: 1},
			{Owner: "org", Repo: "repo", Number: 2},
		},
		params.PRRefs,
	)
	require.Equal(t, "org/repo#1 org/repo#2", params.Query)
	require.Equal(t, 2, params.TotalLimit)
}

func TestFetchPRsByRef(t *testing.T) {
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
		require.Equal(t, "query PullRequestsByRef("+
			"$o0: String!, $r0: String!, $n0: Int!, $o1: String!, $r1: String!, $n1: Int!) {\n"+
			"pr0: repository(owner: $o0, name: $r0) { pullRequest(number: $n0) { ...prFields } }\n"+
			"pr1: repository(owner: $o1, name: $r1) { pullRequest(number: $n1) { ...prFields } }\n"+
			"}\n"+search.PRFieldsFragment, body.Query)
		require.Equal(t, "org", body.Variables["o1"])
		require.Equal(t, "other", body.Variables["r1"])
		require.InDelta(t, 7, body.Variables["n1"], 0)
		return githubtest.JSONResponse(req, http.StatusOK, `{"data":{
			"pr0":{"pullRequest":{"id":"A","number":1,"state":"OPEN","title":"one",
				"repository":{"name":"repo","nameWithOwner":"org/repo"}}},
			"pr1":{"pullRequest":{"id":"B","number":7,"state":"MERGED","title":"seven",
				"repository":{"name":"renamed","nameWithOwner":"org/renamed"}}}
		}}`), nil
	})
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		AuthToken: "test",
		Host:      "github.com",
		Transport: transport,
	})
	require.NoError(t, err)

	prs, err := search.FetchPRsByRef(
		gql,
		[]github.Ref{
			{Owner: "org", Repo: "repo", Number: 1},
			{Owner: "org", Repo: "other", Number: 7},
		},
	)
	require.NoError(t, err)
	require.Len(t, prs, 2)
	require.Equal(t, "org/repo", prs[0].Repository.NameWithOwner)
	require.Equal(t, 1, prs[0].Number)
	require.Equal(t, "org/other#7", prs[1].RequestedRef)
	require.Equal(t, constant.ValueMerged, prs[1].State)
	require.Equal(t, 7, prs[1].Number)
}
