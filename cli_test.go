package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	clib "github.com/gechr/clib/cli/kong"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/plugin"
	"github.com/stretchr/testify/require"
)

func TestDiffFlag(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		interactive bool
	}{
		{[]string{"-d"}, false},
		{[]string{"--diff"}, false},
		{[]string{"-di"}, true},
		{[]string{"--diff", "--interactive"}, true},
	} {
		var cli CLI
		parser, err := kong.New(&cli)
		require.NoError(t, err)
		_, err = parser.Parse(append(tc.args, "--drift", "1d", "query"))
		require.NoError(t, err)
		require.True(t, cli.Diff)
		require.Equal(t, tc.interactive, cli.Interactive)
		require.Equal(t, "1d", cli.Drift)
		require.Equal(t, []string{"query"}, cli.Query)
	}
	cli := &CLI{Diff: true, Watch: true}
	require.EqualError(t, cli.Validate(), "--diff and --watch are mutually exclusive")
}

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
		var c CLI
		parser, err := kong.New(&c)
		require.NoError(t, err)
		_, err = parser.Parse(tc.args)
		require.NoError(t, err)
		m := tuiModel{
			cli: &c,
			p:   &prl{terminalTheme: config.ThemeLight},
			cfg: &config.Config{
				TUI: config.TUIConfig{Diff: config.TUIDiffConfig{Theme: tc.diffTheme}},
			},
		}
		require.Equal(t, tc.want, m.diffConfig().Theme)
	}
}

func TestNormalize_NegatedTeamImpliesAuthorAny(t *testing.T) {
	c := &CLI{Team: CSVFlag{Values: []string{"!ops"}}}
	c.Normalize(&config.Config{})
	require.NotNil(t, c.Author)
	require.Equal(t, []string{constant.ValueAll}, c.Author.Values)
}

func TestNormalize_PositiveTeamOverridesDefaultAuthors(t *testing.T) {
	c := &CLI{Team: CSVFlag{Values: []string{"ops"}}}
	c.Normalize(&config.Config{Default: config.Defaults{Authors: []string{"@me"}}})
	require.NotNil(t, c.Author)
	require.Equal(t, []string{constant.ValueAll}, c.Author.Values)
}

func TestNormalize_MixedTeamsOverrideDefaultAuthors(t *testing.T) {
	c := &CLI{Team: CSVFlag{Values: []string{"ops", "!frontend"}}}
	c.Normalize(&config.Config{Default: config.Defaults{Authors: []string{"@me"}}})
	require.NotNil(t, c.Author)
	require.Equal(t, []string{constant.ValueAll}, c.Author.Values)
}

func TestNormalize_PreservesNegationWhenResolvingTeamAlias(t *testing.T) {
	c := &CLI{Team: CSVFlag{Values: []string{"!ops"}}}
	c.Normalize(&config.Config{TeamAliases: map[string]string{"ops": "acme/operations"}})
	require.Equal(t, []string{"!acme/operations"}, c.Team.Values)
}

func TestNormalizeUserAlias_Me(t *testing.T) {
	tests := map[string]string{
		"me":  "@me",
		"ME":  "@me",
		"!me": "!@me",
		"-Me": "-@me",
	}
	for input, expected := range tests {
		t.Run(input, func(t *testing.T) {
			require.Equal(t, expected, normalizeUserAlias(input))
		})
	}
}

func TestNormalize_CopilotUserAlias(t *testing.T) {
	author := CSVFlag{Values: []string{"Copilot"}}
	c := &CLI{
		Author:          &author,
		Commenter:       CSVFlag{Values: []string{"copilot"}},
		Involves:        CSVFlag{Values: []string{"!COPILOT"}},
		ReviewRequested: CSVFlag{Values: []string{"copilot", "team:copilot"}},
		ReviewedBy:      CSVFlag{Values: []string{"-copilot"}},
		ClosedBy:        CSVFlag{Values: []string{"copilot"}},
		MergedBy:        CSVFlag{Values: []string{"alice"}},
	}

	c.Normalize(&config.Config{})

	require.Equal(t, []string{constant.CopilotReviewer}, c.Author.Values)
	require.Equal(t, []string{constant.CopilotReviewer}, c.Commenter.Values)
	require.Equal(t, []string{"!" + constant.CopilotReviewer}, c.Involves.Values)
	require.Equal(
		t,
		[]string{constant.CopilotReviewer, "team:copilot"},
		c.ReviewRequested.Values,
	)
	require.Equal(t, []string{"-" + constant.CopilotReviewer}, c.ReviewedBy.Values)
	require.Equal(t, []string{constant.CopilotReviewer}, c.ClosedBy.Values)
	require.Equal(t, []string{"alice"}, c.MergedBy.Values)
}

func TestQueryString(t *testing.T) {
	tests := []struct {
		name  string
		query []string
		want  string
	}{
		{"plain terms", []string{"branch"}, "branch"},
		{"multiple terms", []string{"fix", "bug"}, "fix bug"},
		{"dash negation", []string{"-branch"}, "NOT branch"},
		{"bang negation", []string{"!branch"}, "NOT branch"},
		{"mixed", []string{"fix", "-branch", "!draft"}, "fix NOT branch NOT draft"},
		{"multi-word negation", []string{"-foo bar"}, `NOT "foo bar"`},
		{"multi-word positive", []string{"foo bar"}, `"foo bar"`},
		{"multi-word mixed", []string{"-branch", "-foo bar"}, `NOT branch NOT "foo bar"`},
		{"bare dash", []string{"-"}, "-"},
		{"bare bang", []string{"!"}, "!"},
		{"empty", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli := &CLI{Query: tt.query}
			require.Equal(t, tt.want, cli.QueryString())
		})
	}
}

func TestValidate_AllowsAuthorAndTeamTogether(t *testing.T) {
	author := clib.CSVFlag{Values: []string{"user-1"}}
	cli := &CLI{
		Author: &author,
		Team:   clib.CSVFlag{Values: []string{"ops"}},
	}

	require.NoError(t, cli.Validate())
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
			cli := &CLI{
				Repo:   CSVFlag{Values: []string{input}},
				Author: &CSVFlag{Values: []string{"any"}},
			}
			require.NoError(t, cli.Validate())
			require.Equal(t, []string{"owner/repo"}, cli.Repo.Values)
			cli.Normalize(&config.Config{})
			params, err := buildSearchQuery(cli, &config.Config{})
			require.NoError(t, err)
			require.Equal(t, "is:pr archived:false state:open repo:owner/repo", params.Query)
		})
	}
}

func TestValidate_RepositoryPaths(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", dir},
		{"-C", dir, "remote", "add", "origin", "https://github.com/owner/repo.git"},
	} {
		err := exec.CommandContext(t.Context(), "git", args...).Run()
		require.NoError(t, err)
	}
	subdir := filepath.Join(dir, "subdir")
	require.NoError(t, os.Mkdir(subdir, 0o755))
	t.Chdir(subdir)

	for _, path := range []string{dir, ".", "..", "../subdir"} {
		for _, prefix := range []string{"", "!", "-"} {
			cli := &CLI{Repo: CSVFlag{Values: []string{prefix + path}}}
			require.NoError(t, cli.Validate())
			require.Equal(t, []string{prefix + "owner/repo"}, cli.Repo.Values)
		}
	}
}

func TestValidate_RepositoryURLsPreserveExclusions(t *testing.T) {
	cli := &CLI{Repo: CSVFlag{Values: []string{
		"github.com/owner/repo",
		"!https://github.com/owner/excluded",
		"-git@github.com:owner/other.git",
	}}}
	require.NoError(t, cli.Validate())
	params, err := buildSearchQuery(cli, &config.Config{})
	require.NoError(t, err)
	require.Equal(t,
		"is:pr archived:false state:open repo:owner/repo -repo:owner/excluded -repo:owner/other",
		params.Query,
	)
}

func TestValidate_RejectsInvalidRepositoryURLs(t *testing.T) {
	for _, input := range []string{
		"https://github.com/owner",
		"github.com/owner",
		"https://github.com.evil.tld/owner/repo",
		"git@notgithub.com:owner/repo.git",
	} {
		t.Run(input, func(t *testing.T) {
			cli := &CLI{Repo: CSVFlag{Values: []string{input}}}
			require.Error(t, cli.Validate())
		})
	}
}

func TestValidate_RejectsNegatedRequestedForUnsubscribe(t *testing.T) {
	tests := []string{"!alice", "team:!ops", "!team:ops"}
	for _, requested := range tests {
		t.Run(requested, func(t *testing.T) {
			cli := &CLI{
				Unsubscribe:     true,
				ReviewRequested: CSVFlag{Values: []string{requested}},
			}
			require.EqualError(
				t,
				cli.Validate(),
				"--unsubscribe cannot use negated --requested values",
			)
		})
	}
}

func TestValidate_GroupRejectsInvalidKey(t *testing.T) {
	cli := &CLI{Group: CSVFlag{Values: []string{"author", "bogus"}}}
	require.EqualError(
		t,
		cli.Validate(),
		`invalid --group value "bogus" (valid: author, repo, owner, state, draft, label)`,
	)
}

func TestGroupKeys_DeduplicatesInFirstSeenOrder(t *testing.T) {
	cli := &CLI{
		Group: CSVFlag{Values: []string{"author", "state", "repo", "repo", "author"}},
	}

	keys, err := cli.GroupKeys()

	require.NoError(t, err)
	require.Equal(t, []groupKey{groupAuthor, groupState, groupRepo}, keys)
}

func TestValidate_GroupMutualExclusion(t *testing.T) {
	tests := map[string]struct {
		mutate func(*CLI)
		want   string
	}{
		"interactive": {
			func(c *CLI) { c.Interactive = true },
			"--group and --interactive are mutually exclusive",
		},
		"watch": {
			func(c *CLI) { c.Watch = true },
			"--group and --watch are mutually exclusive",
		},
		"send": {
			func(c *CLI) { c.Send = true },
			"--group and --send are mutually exclusive",
		},
		"clone": {
			func(c *CLI) { c.Clone = true },
			"--group and --clone are mutually exclusive",
		},
		"action": {
			func(c *CLI) { c.Approve = true },
			"--group cannot be combined with action flags",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cli := &CLI{Group: CSVFlag{Values: []string{"author"}}}
			tt.mutate(cli)
			require.EqualError(t, cli.Validate(), tt.want)
		})
	}
}

func TestValidate_CountOverridesGroup(t *testing.T) {
	cli := &CLI{
		Group: CSVFlag{Values: []string{"author"}},
		Count: true,
	}
	require.NoError(t, cli.Validate())
	require.False(t, cli.GroupActive())
	require.True(t, cli.Count)
}

func TestValidate_AllowsGroupWithFilters(t *testing.T) {
	cli := &CLI{
		Group: CSVFlag{Values: []string{"author", "repo"}},
		State: constant.ValueAll,
		NoBot: true,
	}
	require.NoError(t, cli.Validate())
}

func TestNormalize_GroupRaisesLimitDefault(t *testing.T) {
	cfg := &config.Config{Default: config.Defaults{Limit: constant.DefaultLimit}}

	grouped := &CLI{Group: CSVFlag{Values: []string{"author"}}}
	grouped.Normalize(cfg)
	require.NotNil(t, grouped.Limit)
	require.Equal(t, maxGroupResults, *grouped.Limit)
	require.False(t, grouped.limitExplicit)

	plain := &CLI{}
	plain.Normalize(cfg)
	require.Equal(t, constant.DefaultLimit, *plain.Limit)

	explicit := 5
	override := &CLI{Group: CSVFlag{Values: []string{"author"}}, Limit: &explicit}
	override.Normalize(cfg)
	require.Equal(t, 5, *override.Limit)
	require.True(t, override.limitExplicit)
}

func TestNormalize_ConfigDefaultColumns(t *testing.T) {
	cfg := &config.Config{Default: config.Defaults{
		Columns: []string{constant.ColTitle, constant.ColRef},
		Limit:   constant.DefaultLimit,
		Output:  constant.ValueBullet,
	}}

	configured := &CLI{}
	configured.Normalize(cfg)
	require.Equal(t, []string{constant.ColTitle, constant.ColRef}, configured.Columns.Values)
	require.False(t, configured.columnsExplicit)

	// A configured column list is a display preference, so default.output wins.
	configured.ApplyOutputOverrides()
	require.Equal(t, constant.ValueBullet, *configured.Output)

	// The CLI holds a copy, so later edits can't reach back into the config.
	configured.Columns.Values[0] = constant.ColOwner
	require.Equal(t, []string{constant.ColTitle, constant.ColRef}, cfg.Default.Columns)

	explicit := &CLI{Columns: CSVFlag{Values: []string{constant.ColAuthor}}}
	explicit.Normalize(cfg)
	require.Equal(t, []string{constant.ColAuthor}, explicit.Columns.Values)
	require.True(t, explicit.columnsExplicit)
	require.Equal(t, constant.ValueTable, *explicit.Output)
}

func TestValidate_IntervalRequiresInteractiveOrWatch(t *testing.T) {
	interval := 30 * time.Second
	cli := &CLI{Interval: &interval}

	require.EqualError(t, cli.Validate(), "--interval requires --diff, --interactive, or --watch")
}

func TestValidate_IntervalMustBePositive(t *testing.T) {
	interval := time.Duration(0)
	cli := &CLI{Interactive: true, Interval: &interval}

	require.EqualError(t, cli.Validate(), "--interval must be greater than 0")
}

func TestValidate_AllowsInteractiveInterval(t *testing.T) {
	interval := 30 * time.Second
	cli := &CLI{Interactive: true, Interval: &interval}

	require.NoError(t, cli.Validate())
}

func TestValidate_AllowsWatchInterval(t *testing.T) {
	interval := 30 * time.Second
	cli := &CLI{Watch: true, Interval: &interval}

	require.NoError(t, cli.Validate())
}

func TestValidate_NormalizesReviewFilterHyphens(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"changes-requested", constant.ReviewFilterChanges},
		{"changes_requested", constant.ReviewFilterChanges},
		{"self-required", constant.ReviewFilterSelfRequired},
		{"self_required", constant.ReviewFilterSelfRequired},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			cli := &CLI{Review: tt.input}
			require.NoError(t, cli.Validate())
			require.Equal(t, tt.want, cli.Review)
		})
	}
}

func TestNormalizeSendToRecipient(t *testing.T) {
	tests := []struct {
		name      string
		recipient string
		want      string
	}{
		{name: "bare channel", recipient: "pull-requests", want: "#pull-requests"},
		{name: "channel", recipient: "#pull-requests", want: "#pull-requests"},
		{name: "user handle", recipient: "@alice", want: "@alice"},
		{name: "email", recipient: "alice@example.com", want: "alice@example.com"},
		{name: "channel id", recipient: "C123456", want: "C123456"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, plugin.NormalizeSendToRecipient(tt.recipient))
		})
	}
}
