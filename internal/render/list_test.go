package render_test

import (
	"testing"
	"time"

	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func TestRenderRepos(t *testing.T) {
	prs := []github.PullRequest{
		{Repository: github.Repository{Name: "zulu"}},
		{Repository: github.Repository{Name: "alpha"}},
		{Repository: github.Repository{Name: "zulu"}},
		{Repository: github.Repository{Name: "bravo"}},
		{Repository: github.Repository{Name: "alpha"}},
	}
	got := render.Repos(prs)
	require.Equal(t, `alpha
bravo
zulu`, got)
}

func TestRenderURLs(t *testing.T) {
	prs := []github.PullRequest{
		{URL: "https://github.com/owner/repo1/pull/1"},
		{URL: "https://github.com/owner/repo2/pull/2"},
	}
	got := render.URLs(prs)
	want := `https://github.com/owner/repo1/pull/1
https://github.com/owner/repo2/pull/2`
	require.Equal(t, want, got)
}

func TestRenderBullets(t *testing.T) {
	prs := []github.PullRequest{
		{URL: "https://github.com/owner/repo1/pull/1"},
	}
	got := render.Bullets(prs)
	want := "* https://github.com/owner/repo1/pull/1"
	require.Equal(t, want, got)
}

func TestRenderJSONOmitsInternalState(t *testing.T) {
	base := github.PullRequest{
		Number:     7,
		Title:      "Example change",
		State:      "open",
		URL:        "https://github.com/owner/repo/pull/7",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
	}
	loaded := base
	loaded.RequestedRef = "owner/old-name#7"
	loaded.StatusFetchedAt = time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	loaded.AwaitingChecks = true
	loaded.HeadValidated = true
	loaded.AutomergeLoaded = true
	loaded.Behind = true
	loaded.ReviewDecisionLoaded = true
	loaded.ViewerApproved = true
	loaded.ViewerApprovalLoaded = true
	loaded.ViewerIsAuthor = true

	want, err := render.JSON([]github.PullRequest{base})
	require.NoError(t, err)
	got, err := render.JSON([]github.PullRequest{loaded})
	require.NoError(t, err)
	require.Equal(t, want, got)
}
