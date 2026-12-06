package command

import (
	"fmt"
	"strings"

	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
)

// buildDryRunOutput returns the search query string for dry-run display.
func buildDryRunOutput(p *render.Renderer, params *search.Params, opts *cli.CLI) string {
	var parts []string
	parts = append(parts, p.Theme.Bold.Render("query:")+" "+params.Query)
	if params.Sort != "" {
		parts = append(parts, p.Theme.Bold.Render("sort:")+" "+params.Sort)
		parts = append(parts, p.Theme.Bold.Render("order:")+" "+params.Order)
	}
	parts = append(parts, fmt.Sprintf("%s %d", p.Theme.Bold.Render("limit:"), params.TotalLimit))
	if opts.Drift != "" {
		if op, threshold, err := cli.ParseDrift(opts.Drift); err == nil {
			parts = append(
				parts,
				p.Theme.Bold.Render("drift:")+" "+search.FormatDrift(op, threshold),
			)
		}
	}
	if opts.Send {
		parts = append(parts, p.Theme.Bold.Render("slack:")+" "+formatSlackDryRun(opts))
	}
	return strings.Join(parts, constant.Newline)
}

// formatSlackDryRun returns a human-readable summary of where --send will route.
func formatSlackDryRun(cli *cli.CLI) string {
	if cli.SendTo != "" {
		return cli.SendTo + " (--send-to override)"
	}
	return "(via plugin)"
}
