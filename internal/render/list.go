package render

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xslices "github.com/gechr/x/slices"
)

// URLs outputs one URL per line.
func URLs(prs []github.PullRequest) string {
	lines := make([]string, 0, len(prs))
	for _, pr := range prs {
		lines = append(lines, pr.URL)
	}
	return strings.Join(lines, constant.Newline)
}

// Bullets outputs "* <url>" per line.
func Bullets(prs []github.PullRequest) string {
	lines := make([]string, 0, len(prs))
	for _, pr := range prs {
		lines = append(lines, "* "+pr.URL)
	}
	return strings.Join(lines, constant.Newline)
}

// Repos outputs unique repo names in alphabetical order.
func Repos(prs []github.PullRequest) string {
	names := make([]string, 0, len(prs))
	for _, pr := range prs {
		names = append(names, pr.Repository.Name)
	}
	names = xslices.Unique(names)
	xslices.SortNatural(names)
	return strings.Join(names, constant.Newline)
}

// JSON outputs pretty-printed sorted JSON.
func JSON(prs []github.PullRequest) (string, error) {
	data, err := json.MarshalIndent(prs, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshaling JSON: %w", err)
	}
	return string(data), nil
}
