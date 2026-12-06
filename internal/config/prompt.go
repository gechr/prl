package config

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/x/set"
)

const (
	ReviewProviderUnknown ReviewProvider = ""
	ReviewProviderClaude  ReviewProvider = "claude"
	ReviewProviderCodex   ReviewProvider = "codex"
	ReviewProviderGemini  ReviewProvider = "gemini"
	DefaultReviewProvider                = ReviewProviderCodex
)

const aiReviewPromptSubmatchCount = 2

var aiReviewPromptPlaceholderPattern = regexp.MustCompile(`\{([a-zA-Z][a-zA-Z0-9]*)\}`)

type ReviewProvider string

func NormalizeReviewProvider(provider string) ReviewProvider {
	normalized := ReviewProvider(strings.ToLower(provider))
	switch normalized {
	case ReviewProviderClaude, ReviewProviderCodex, ReviewProviderGemini:
		return normalized
	case ReviewProviderUnknown:
		return ReviewProviderUnknown
	default:
		return ReviewProviderUnknown
	}
}

func ReviewPrompt(pr github.PullRequest, cfg *Config, provider ReviewProvider) string {
	prompt, err := renderReviewPrompt(reviewPromptTemplate(cfg, provider), pr)
	if err == nil {
		return prompt
	}

	clog.Warn().
		Err(err).
		Str("provider", string(provider)).
		Msg("Invalid AI review prompt template; falling back to default")
	prompt, _ = renderReviewPrompt(defaultReviewPromptTemplate(provider), pr)
	return prompt
}

func reviewPromptPlaceholderNames() []string {
	return []string{
		"prNumber",
		constant.ValueRepo,
		constant.ColOwner,
		"ownerWithRepo",
		"prURL",
		"prRef",
		constant.ColTitle,
	}
}

func defaultReviewPromptTemplate(_ ReviewProvider) string {
	return `Perform a comprehensive code review of PR #{prNumber} in {ownerWithRepo}.

The PR branch is checked out.

First read the PR context with:
gh pr view {prNumber} --repo {ownerWithRepo}

Then get the diff with:
gh pr diff {prNumber} --repo {ownerWithRepo}

Focus on: correctness, edge cases, error handling, performance, readability, and style.

Be thorough but concise.`
}

func reviewPromptTemplate(cfg *Config, provider ReviewProvider) string {
	if cfg != nil {
		switch provider {
		case ReviewProviderClaude:
			if cfg.TUI.Review.Providers.Claude.Prompt != "" {
				return cfg.TUI.Review.Providers.Claude.Prompt
			}
		case ReviewProviderCodex:
			if cfg.TUI.Review.Providers.Codex.Prompt != "" {
				return cfg.TUI.Review.Providers.Codex.Prompt
			}
		case ReviewProviderGemini:
			if cfg.TUI.Review.Providers.Gemini.Prompt != "" {
				return cfg.TUI.Review.Providers.Gemini.Prompt
			}
		case ReviewProviderUnknown:
			return defaultReviewPromptTemplate(DefaultReviewProvider)
		}
	}
	return defaultReviewPromptTemplate(provider)
}

func validateReviewPromptTemplate(template string) error {
	allowed := set.New(reviewPromptPlaceholderNames()...)

	unknown := set.New[string]()
	for _, match := range aiReviewPromptPlaceholderPattern.FindAllStringSubmatch(template, -1) {
		if len(match) < aiReviewPromptSubmatchCount {
			continue
		}
		if !allowed.Contains(match[1]) {
			unknown.Add(match[1])
		}
	}
	if unknown.Len() == 0 {
		return nil
	}

	return fmt.Errorf(
		"unknown placeholder(s): %s (available: %s)",
		strings.Join(set.Sorted(unknown), ", "),
		strings.Join(reviewPromptPlaceholderNames(), ", "),
	)
}

func renderReviewPrompt(template string, pr github.PullRequest) (string, error) {
	if err := validateReviewPromptTemplate(template); err != nil {
		return "", err
	}

	owner, repo := github.OwnerRepo(pr)
	values := map[string]string{
		"prNumber":         fmt.Sprintf("%d", pr.Number),
		constant.ValueRepo: repo,
		constant.ColOwner:  owner,
		"ownerWithRepo":    pr.Repository.NameWithOwner,
		"prURL":            pr.URL,
		"prRef":            pr.Ref(),
		constant.ColTitle:  pr.Title,
	}

	rendered := aiReviewPromptPlaceholderPattern.ReplaceAllStringFunc(
		template,
		func(match string) string {
			parts := aiReviewPromptPlaceholderPattern.FindStringSubmatch(match)
			if len(parts) < aiReviewPromptSubmatchCount {
				return match
			}
			return values[parts[1]]
		},
	)
	return rendered, nil
}
