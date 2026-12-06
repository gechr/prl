package command

import (
	"fmt"
	"strings"

	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/plugin"
	"github.com/gechr/prl/internal/render"
	xmaps "github.com/gechr/x/maps"
	xslices "github.com/gechr/x/slices"
)

const tab = "\t"

// handleComplete handles --complete=<kind> --shell=<shell> and prints completions to stdout.
func handleComplete(p *render.Renderer, shell, kind string, cfg *config.Config) error {
	if shell != "fish" {
		return fmt.Errorf("unsupported shell %q (supported: fish)", shell)
	}

	var results []string

	switch kind {
	case constant.ColAuthor:
		results = completeAuthors(cfg)
	case "team":
		results = completeTeams(cfg)
	case constant.ValueRepo:
		results = completeRepositories(cfg)
	case "topic":
		results = completeTopics(cfg)
	case "columns":
		results = completeColumns(p)
	case "slack-recipient":
		results = completeSlackRecipients(cfg)
	default:
		return fmt.Errorf("unknown completion type %q", kind)
	}

	for _, r := range results {
		fmt.Println(r)
	}
	return nil
}

// completeColumns returns column name completions.
func completeColumns(p *render.Renderer) []string {
	defs := p.AllColumnDefs(render.TableLayout{})

	var results []string
	for key, col := range defs {
		name := col.Name
		if name == "" {
			name = key
		}
		results = append(results, name)
	}

	results = xslices.Unique(results)
	xslices.SortNatural(results)
	return results
}

// completionValue returns the value part of a "value\tdescription" completion line.
func completionValue(line string) string {
	val, _, _ := strings.Cut(line, tab)
	return val
}

// completeAuthors returns author completions as "username\tDisplay Name" lines.
// Tries plugin first, falls back to config authors.
func completeAuthors(cfg *config.Config) []string {
	bots := author.DiscoverBots(cfg)

	results := []string{
		constant.ValueAtMe + tab + "Current user",
		"all" + tab + "All authors",
	}

	if cfg == nil {
		return results
	}

	// Try plugin
	for _, r := range tryPluginComplete(cfg, constant.ValueUsers) {
		val, desc, _ := strings.Cut(r, tab)
		results = append(results, author.NormalizeBot(val, bots)+tab+desc)
	}

	// Add config authors as a fallback and supplement to plugin results.
	for _, username := range xmaps.KeysNatural(cfg.Authors) {
		name := cfg.Authors[username]
		if strings.EqualFold(name, github.BotName) {
			name += " " + render.ActiveIcons.Copilot
		}
		results = append(results, username+tab+name)
	}

	return xslices.UniqueFunc(results, completionValue)
}

// completeTeams returns team name completions.
// Tries plugin first, falls back to config teams + team_aliases.
func completeTeams(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}

	results := tryPluginComplete(cfg, "teams")
	if results == nil {
		// Fall back to config teams
		results = xmaps.Keys(cfg.Teams)
	}

	for alias, target := range cfg.TeamAliases {
		results = append(results, alias+tab+target)
	}

	results = xslices.UniqueFunc(results, completionValue)
	xslices.SortNatural(results)
	return results
}

// completeRepositories returns repository name completions from the plugin.
func completeRepositories(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	return tryPluginComplete(cfg, "repos")
}

// completeTopics returns topic completions from the plugin.
func completeTopics(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	return tryPluginComplete(cfg, "topics")
}

// completeSlackRecipients returns Slack recipient completions from the plugin.
func completeSlackRecipients(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}

	return tryPluginComplete(cfg, "slack-recipients")
}

func tryPluginComplete(cfg *config.Config, kind string) []string {
	plug, err := plugin.Discover(cfg)
	if err != nil {
		clog.Debug().Err(err).Str("kind", kind).Msg("Skipping plugin completions")
		return nil
	}

	results, err := plug.Complete(kind)
	if err != nil {
		clog.Debug().Err(err).Str("kind", kind).Msg("Skipping plugin completions")
		return nil
	}

	return results
}
