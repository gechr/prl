package main

import (
	"fmt"
	"strings"
	"time"

	xslices "github.com/gechr/x/slices"
)

// PRRowModel holds enriched, typed table data for a pull request before rendering.
type PRRowModel struct {
	PR          PullRequest
	Ref         string
	Owner       string
	Repo        string
	RepoNWO     string
	Number      int
	Title       string
	Labels      []string
	Author      AuthorModel
	State       string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	URL         string
	MergeStatus MergeStatus
	MergeReason string
	Review      string
	StackKey    prKey
	StackHeader string
}

// AuthorModel holds resolved author information for display.
type AuthorModel struct {
	Login      string
	Display    string
	URL        string
	IsBot      bool
	IsDeparted bool
}

// buildPRRowModels creates PRRowModel values from raw PullRequests.
func buildPRRowModels(
	prs []PullRequest,
	ownerFilter string,
	resolver *AuthorResolver,
) []PRRowModel {
	models := make([]PRRowModel, len(prs))
	for i, pr := range prs {
		// Build ref text.
		name := pr.Repository.NameWithOwner
		if ownerFilter != "" && ownerFilter != valueAll {
			name = pr.Repository.Name
		}
		ref := fmt.Sprintf("%s#%d", name, pr.Number)
		owner, _, _ := strings.Cut(pr.Repository.NameWithOwner, "/")

		// Build labels.
		labels := xslices.Map(pr.Labels, func(l Label) string { return l.Name })

		models[i] = PRRowModel{
			Ref:       ref,
			Owner:     owner,
			Repo:      pr.Repository.Name,
			RepoNWO:   pr.Repository.NameWithOwner,
			Number:    pr.Number,
			Title:     pr.Title,
			Labels:    labels,
			Author:    buildAuthorModel(pr.Author.Login, resolver),
			CreatedAt: pr.CreatedAt,
			UpdatedAt: pr.UpdatedAt,
			URL:       pr.URL,
		}
		models[i].setPR(pr)
	}
	return models
}

// setPR projects mutable status fields after a read or a local action.
func (item *PRRowModel) setPR(pr PullRequest) {
	item.PR = pr
	item.State = pr.State
	item.MergeStatus = pr.MergeStatus
	item.MergeReason = deriveMergeReason(pr)
	item.Review = deriveReviewStatus(pr)
}

// buildAuthorModel resolves the display name and account status for a GitHub login.
func buildAuthorModel(login string, resolver *AuthorResolver) AuthorModel {
	isBot := strings.HasSuffix(strings.ToLower(login), BotSuffix)

	am := AuthorModel{Login: login, URL: authorURL(login, isBot), IsBot: isBot}

	if resolver == nil {
		am.Display = login
		return am
	}

	am.Display = resolver.Resolve(login)

	if isBot {
		am.Display = resolveBotDisplay(am.Display, resolver)
	} else {
		am.IsDeparted = resolver.IsKnown(login) && !resolver.IsActive(login)
	}

	return am
}

// authorURL returns the GitHub URL for the given login.
func authorURL(login string, isBot bool) string {
	if isBot {
		return "https://github.com/apps/" + strings.TrimSuffix(login, BotSuffix)
	}
	return "https://github.com/" + login
}

// resolveBotDisplay strips [bot] suffix from a resolved display name.
func resolveBotDisplay(display string, resolver *AuthorResolver) string {
	before, ok := strings.CutSuffix(display, BotSuffix)
	if !ok {
		return display
	}
	if resolved := resolver.Resolve(before); resolved != before {
		return resolved
	}
	return before
}

// deriveMergeReason returns a human-readable reason for the PR's current status.
func deriveMergeReason(pr PullRequest) string {
	state := strings.ToLower(pr.State)
	if state == valueClosed {
		return valueRejected
	}
	if state == valueMerged {
		return valueMerged
	}
	if state != valueOpen {
		return valueUnknown
	}
	switch pr.MergeStatus {
	case MergeStatusReady:
		return valueReadyToMerge
	case MergeStatusCIPending:
		return valueMergeCIPending
	case MergeStatusCIFailed:
		return valueCIFail
	case MergeStatusCIError:
		return valueMergeCIError
	case MergeStatusBlocked:
		if pr.ReviewDecision == valueReviewChanges {
			// Same vocabulary as the review column and the --review filter.
			return valueReviewFilterChanges
		}
		return valueNeedsReview
	case MergeStatusConflict:
		return valueMergeConflict
	case MergeStatusBehind:
		return valueBehind
	case MergeStatusUnknown:
		return valueUnknown
	}
	return ""
}

// deriveReviewStatus returns the PR's review decision as a lowercase string
// matching the `--review` filter values. Non-open PRs have no meaningful
// review decision and render empty; "unknown" means the decision was not
// hydrated (e.g. `--quick`).
func deriveReviewStatus(pr PullRequest) string {
	if strings.ToLower(pr.State) != valueOpen {
		return ""
	}
	if !pr.reviewDecisionLoaded {
		return valueUnknown
	}
	switch pr.ReviewDecision {
	case valueReviewApproved:
		return valueReviewFilterApproved
	case valueReviewChanges:
		return valueReviewFilterChanges
	case valueReviewRequired:
		return valueReviewFilterRequired
	case valueReviewDismissed:
		return strings.ToLower(valueReviewDismissed)
	case "":
		return valueReviewFilterNone
	}
	return strings.ToLower(pr.ReviewDecision)
}
