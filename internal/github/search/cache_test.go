package search_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

func TestListResultCacheRoundTrip(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(github.EnvKeyToken, "cache-test-token")

	now := time.Date(2026, 6, 24, 12, 0, 0, 0, time.UTC)
	prs := []github.PullRequest{
		{
			Automerge:      true,
			Author:         github.Author{Login: "alice"},
			CreatedAt:      now.Add(-time.Hour),
			HeadSHA:        "abc123",
			IsDraft:        true,
			Labels:         []github.Label{{Name: "bug"}},
			MergeStatus:    github.MergeStatusCIFailed,
			NodeID:         "PR_node",
			Number:         42,
			Repository:     github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
			ReviewDecision: constant.ReviewApproved,
			State:          constant.ValueOpen,
			Title:          "Fix cache",
			TitleRaw:       " Fix cache ",
			UpdatedAt:      now,
			URL:            "https://github.com/owner/repo/pull/1",

			AutomergeLoaded:      true,
			ReviewDecisionLoaded: true,
			ViewerApprovalLoaded: true,
			ViewerApproved:       true,
			ViewerIsAuthor:       true,
		},
	}

	require.NoError(t, search.SaveResultCache(testCacheCLI(), testCacheParams(), prs))

	got, ok, err := search.LoadListResultCache(testCacheCLI(), testCacheParams(), 0)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, prs, got)
}

func TestListResultCacheIgnoresDifferentSearch(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(github.EnvKeyToken, "cache-test-token")

	cli := testCacheCLI()
	params := testCacheParams()
	require.NoError(t, search.SaveResultCache(cli, params, []github.PullRequest{{NodeID: "one"}}))

	changed := *params
	changed.Query += " repo:other/repo"
	got, ok, err := search.LoadListResultCache(cli, &changed, 0)
	require.NoError(t, err)
	require.False(t, ok)
	require.Nil(t, got)
}

func TestListResultCacheKeyIncludesLocalFilters(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(github.EnvKeyToken, "cache-test-token")

	cli := testCacheCLI()
	params := testCacheParams()
	require.NoError(t, search.SaveResultCache(cli, params, []github.PullRequest{{NodeID: "one"}}))

	changed := *cli
	changed.CI = github.CIStatusFailure
	got, ok, err := search.LoadListResultCache(&changed, params, 0)
	require.NoError(t, err)
	require.False(t, ok)
	require.Nil(t, got)
}

func TestListResultCacheSeparatesTUIAndWatch(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(github.EnvKeyToken, "cache-test-token")
	cli := testCacheCLI()
	cli.Interactive = true
	params := testCacheParams()
	require.NoError(t, search.SaveResultCache(cli, params, []github.PullRequest{{NodeID: "one"}}))
	watch := *cli
	watch.Interactive = false
	watch.Watch = true

	got, ok, err := search.LoadListResultCache(&watch, params, 0)

	require.NoError(t, err)
	require.False(t, ok)
	require.Nil(t, got)
}

func TestListResultCacheIgnoresStaleResult(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(github.EnvKeyToken, "cache-test-token")

	cli := testCacheCLI()
	params := testCacheParams()
	require.NoError(t, search.SaveResultCache(cli, params, []github.PullRequest{{NodeID: "one"}}))

	path, _, err := search.ListResultCachePath(cli, params)
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	var cache search.ListResultCacheFile
	require.NoError(t, json.Unmarshal(data, &cache))
	cache.SavedAt = time.Now().Add(-search.TUIResultCacheMaxAge - time.Minute)
	data, err = json.Marshal(cache)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, search.ResultCacheFilePerm))

	got, ok, err := search.LoadListResultCache(cli, params, search.TUIResultCacheMaxAge)
	require.NoError(t, err)
	require.False(t, ok)
	require.Nil(t, got)

	got, ok, err = search.LoadListResultCache(cli, params, 0)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, got, 1)
}

func TestListResultCacheAcceptsFreshResult(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(github.EnvKeyToken, "cache-test-token")

	cli := testCacheCLI()
	params := testCacheParams()
	prs := []github.PullRequest{{NodeID: "one"}}
	require.NoError(t, search.SaveResultCache(cli, params, prs))

	got, ok, err := search.LoadListResultCache(cli, params, search.TUIResultCacheMaxAge)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, prs, got)
}

func testCacheCLI() *cli.CLI {
	output := constant.ValueTable
	draft := false
	return &cli.CLI{
		ClosedBy: cli.CSVFlag{Values: []string{"alice"}},
		CI:       github.CIStatusSuccess,
		Draft:    &draft,
		NoBot:    true,
		Output:   &output,
		Quick:    true,
		Review:   constant.ReviewFilterSelfRequired,
		State:    constant.ValueOpen,
	}
}

func testCacheParams() *search.Params {
	return &search.Params{
		Query:      "is:pr archived:false author:@me",
		Sort:       constant.ValueUpdated,
		Order:      constant.ValueDesc,
		PerPage:    30,
		TotalLimit: 30,
	}
}
