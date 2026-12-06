package command

import (
	"fmt"
	"os"

	"github.com/alecthomas/kong"
	clib "github.com/gechr/clib/cli/kong"
	"github.com/gechr/clib/help"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/render"
)

// helpPrinter returns a Kong HelpPrinter that renders colored help output.
func helpPrinter(p *render.Renderer, cfg *config.Config) kong.HelpPrinter {
	renderer := help.NewRenderer(p.Theme)

	defaultAuthor := cli.FormatCSV(cfg.Default.Authors)
	if defaultAuthor == "" {
		defaultAuthor = constant.ValueAtMe
	}

	defaultCols := cli.FormatCSV(cfg.Default.Columns)
	if defaultCols == "" {
		defaultCols = cli.FormatCSV(render.DefaultColumns())
	}

	return clib.HelpPrinterFunc(renderer,
		clib.NodeSectionsFunc(clib.WithArguments(&cli.CLI{})),
		help.WithFlagDefault("columns", defaultCols),
		help.WithFlagDefault("owner", cli.FormatCSV(cfg.Default.Owners)),
		help.WithFlagDefault("author", defaultAuthor),
		help.WithFlagDefault("limit", fmt.Sprintf("%d", cfg.Default.Limit)),
		help.WithHelpFlags("Print short help", "Print long help with examples"),
		help.WithLongHelp(os.Args,
			buildExamplesSection(),
			buildConfigurationSection(p, cfg),
		),
	)
}

func buildConfigurationSection(p *render.Renderer, cfg *config.Config) help.Section {
	pluginName := cfg.Plugin
	if pluginName == "" {
		pluginName = "(auto-discover prl-plugin-* on PATH)"
	}

	return help.Section{
		Title: "Configuration",
		Content: []help.Content{
			help.Text("  " +
				p.Theme.Magenta.Bold(true).Render("plugin") +
				"  External binary for completions and resolution" +
				p.Theme.DimDefault(pluginName)),
			help.Text("  A plugin binary enables smart filtering:"),
			help.FlagGroup{
				{
					Long: constant.ColAuthor,
					Desc: "Show real names via plugin or config authors",
				},
				{
					Long: "team",
					Desc: "Resolve team members via plugin or config teams",
				},
				{
					Long: "topic",
					Desc: "Resolve repo topics via plugin",
				},
			},
		},
	}
}

func buildExamplesSection() help.Section {
	return help.Section{
		Title: "Examples",
		Content: []help.Content{
			help.Examples{
				{
					Comment: "List your open PRs",
					Command: app.Name,
				},
				{
					Comment: "List all your PRs (open + closed + merged)",
					Command: "prl -s all",
				},
				{
					Comment: "List your open PRs in a specific repo",
					Command: "prl --repo owner/repo",
				},
				{
					Comment: "Search your open PRs matching 'golangci-lint'",
					Command: "prl golangci-lint",
				},
				{
					Comment: "List PRs from every team except one (prefix a value with ! or - to exclude it)",
					Command: "prl -t !team-name -s all",
				},
			},
		},
	}
}
