package render_test

import (
	"testing"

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
