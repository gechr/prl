package tui //nolint:testpackage // exercises unexported internals

import (
	"time"

	"github.com/gechr/primer/table"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/x/ansi"
)

// herdrEnvVar marks a Herdr pane for emulator detection.
const herdrEnvVar = "HERDR_ENV"

var testPRL = render.New()

// testPRs returns 3 PRs ordered oldest to newest by CreatedAt.
func testPRs() []github.PullRequest {
	now := time.Now().UTC()
	return []github.PullRequest{
		{
			Number:     1,
			Title:      "oldest PR",
			URL:        "https://github.com/owner/alpha/pull/1",
			State:      "open",
			Repository: github.Repository{Name: "alpha", NameWithOwner: "owner/alpha"},
			Author:     github.Author{Login: "alice"},
			CreatedAt:  now.Add(-3 * time.Hour),
			UpdatedAt:  now.Add(-1 * time.Hour),
		},
		{
			Number:     2,
			Title:      "middle PR",
			URL:        "https://github.com/owner/bravo/pull/2",
			State:      "merged",
			Repository: github.Repository{Name: "bravo", NameWithOwner: "owner/bravo"},
			Author:     github.Author{Login: "bob"},
			CreatedAt:  now.Add(-2 * time.Hour),
			UpdatedAt:  now.Add(-2 * time.Hour),
		},
		{
			Number:     3,
			Title:      "newest PR",
			URL:        "https://github.com/owner/charlie/pull/3",
			State:      "closed",
			Repository: github.Repository{Name: "charlie", NameWithOwner: "owner/charlie"},
			Author:     github.Author{Login: "carol"},
			CreatedAt:  now.Add(-1 * time.Hour),
			UpdatedAt:  now.Add(-3 * time.Hour),
		},
	}
}

// testModels builds PRRowModels from testPRs, filtered to the test owner.
func testModels() []render.PRRowModel {
	return render.BuildPRRowModels(testPRs(), "owner", nil)
}

// newTestRenderer creates a table.Renderer with tty=true and prl's default reverse
// (newest at top). Extra options override the defaults.
func newTestRenderer(
	columns []render.Column,
	opts ...table.Option,
) *table.Renderer[render.PRRowModel] {
	return newTestRendererWithTTY(columns, true, opts...)
}

func newTestRendererWithTTY(
	columns []render.Column, tty bool, opts ...table.Option,
) *table.Renderer[render.PRRowModel] {
	ansiOpts := []ansi.Option{ansi.WithTerminal(tty)}
	if !tty {
		ansiOpts = append(ansiOpts, ansi.WithHyperlinkFallback(ansi.HyperlinkFallbackURL))
	}
	ctx := table.NewRenderContext(testPRL, ansi.New(ansiOpts...))
	// prl default: newest at top -> clib WithReverse(true).
	allOpts := []table.Option{table.WithReverse(true)}
	allOpts = append(allOpts, opts...)
	return table.NewRenderer[render.PRRowModel](columns, ctx, allOpts...)
}

func testCLI() *cli.CLI {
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
