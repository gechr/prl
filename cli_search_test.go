package main

import (
	"testing"

	"github.com/alecthomas/kong"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func TestThemeFlag(t *testing.T) {
	for _, tc := range []struct {
		args            []string
		diffTheme, want string
	}{
		{nil, "", "auto"},
		{[]string{"--theme", config.ThemeLight}, "", config.ThemeLight},
		{[]string{"--theme", config.ThemeDark}, config.ThemeLight, config.ThemeLight},
		{[]string{"--theme", "auto"}, config.ThemeDark, config.ThemeDark},
		{[]string{"--theme", config.ThemeDark}, "auto", config.ThemeLight},
	} {
		var c cli.CLI
		parser, err := kong.New(&c)
		require.NoError(t, err)
		_, err = parser.Parse(tc.args)
		require.NoError(t, err)
		m := tuiModel{
			cli: &c,
			p:   &render.Renderer{TerminalTheme: config.ThemeLight},
			cfg: &config.Config{
				TUI: config.TUIConfig{Diff: config.TUIDiffConfig{Theme: tc.diffTheme}},
			},
		}
		require.Equal(t, tc.want, m.diffConfig().Theme)
	}
}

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
