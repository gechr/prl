package command_test

import (
	"testing"

	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

func TestValidate_RepositoryURLs(t *testing.T) {
	for _, input := range []string{
		"https://github.com/owner/repo",
		"github.com/owner/repo",
		"https://github.com/owner/repo/",
		"https://github.com/owner/repo.git",
		"git@github.com:owner/repo.git",
		"ssh://git@github.com/owner/repo.git",
		"https://github.com/owner/repo/pull/42",
		"github.com/owner/repo#42",
		"owner/repo",
	} {
		t.Run(input, func(t *testing.T) {
			cli := &cli.CLI{
				Repo:   cli.CSVFlag{Values: []string{input}},
				Author: &cli.CSVFlag{Values: []string{"any"}},
			}
			require.NoError(t, cli.Validate())
			require.Equal(t, []string{"owner/repo"}, cli.Repo.Values)
			cli.Normalize(&config.Config{})
			params, err := search.BuildQuery(cli, &config.Config{})
			require.NoError(t, err)
			require.Equal(t, "is:pr archived:false state:open repo:owner/repo", params.Query)
		})
	}
}

func TestValidate_RepositoryURLsPreserveExclusions(t *testing.T) {
	cli := &cli.CLI{Repo: cli.CSVFlag{Values: []string{
		"github.com/owner/repo",
		"!https://github.com/owner/excluded",
		"-git@github.com:owner/other.git",
	}}}
	require.NoError(t, cli.Validate())
	params, err := search.BuildQuery(cli, &config.Config{})
	require.NoError(t, err)
	require.Equal(t,
		"is:pr archived:false state:open repo:owner/repo -repo:owner/excluded -repo:owner/other",
		params.Query,
	)
}
