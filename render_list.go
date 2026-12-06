package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xslices "github.com/gechr/x/slices"
)

// renderURLs outputs one URL per line.
func renderURLs(prs []github.PullRequest) string {
	lines := make([]string, 0, len(prs))
	for _, pr := range prs {
		lines = append(lines, pr.URL)
	}
	return strings.Join(lines, constant.Newline)
}

// renderBullets outputs "* <url>" per line.
func renderBullets(prs []github.PullRequest) string {
	lines := make([]string, 0, len(prs))
	for _, pr := range prs {
		lines = append(lines, "* "+pr.URL)
	}
	return strings.Join(lines, constant.Newline)
}

// renderRepos outputs unique repo names in alphabetical order.
func renderRepos(prs []github.PullRequest) string {
	names := make([]string, 0, len(prs))
	for _, pr := range prs {
		names = append(names, pr.Repository.Name)
	}
	names = xslices.Unique(names)
	xslices.SortNatural(names)
	return strings.Join(names, constant.Newline)
}

// renderJSON outputs pretty-printed sorted JSON.
func renderJSON(prs []github.PullRequest) (string, error) {
	data, err := json.MarshalIndent(prs, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshaling JSON: %w", err)
	}
	return string(data), nil
}
