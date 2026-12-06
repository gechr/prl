package render

import (
	"fmt"
	"strings"
	"time"

	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xslices "github.com/gechr/x/slices"
)

// PRRowModel holds enriched, typed table data for a pull request before rendering.
type PRRowModel struct {
	PR          github.PullRequest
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
	MergeStatus github.MergeStatus
	MergeReason string
	Review      string
	StackKey    github.PRKey
	StackHeader string
}

// SetPR projects mutable status fields after a read or a local action.
func (item *PRRowModel) SetPR(pr github.PullRequest) {
	item.PR = pr
	item.State = pr.State
	item.MergeStatus = pr.MergeStatus
	item.MergeReason = github.MergeReason(pr)
	item.Review = github.ReviewStatus(pr)
}

// AuthorModel holds resolved author information for display.
type AuthorModel struct {
	Login      string
	Display    string
	URL        string
	IsBot      bool
	IsDeparted bool
}

// BuildPRRowModels creates PRRowModel values from raw PullRequests.
func BuildPRRowModels(
	prs []github.PullRequest,
	ownerFilter string,
	resolver *author.Resolver,
) []PRRowModel {
	models := make([]PRRowModel, len(prs))
	for i, pr := range prs {
		// Build ref text.
		name := pr.Repository.NameWithOwner
		if ownerFilter != "" && ownerFilter != constant.ValueAll {
			name = pr.Repository.Name
		}
		ref := fmt.Sprintf("%s#%d", name, pr.Number)
		owner, _, _ := strings.Cut(pr.Repository.NameWithOwner, "/")

		// Build labels.
		labels := xslices.Map(pr.Labels, func(l github.Label) string { return l.Name })

		models[i] = PRRowModel{
			Ref:       ref,
			Owner:     owner,
			Repo:      pr.Repository.Name,
			RepoNWO:   pr.Repository.NameWithOwner,
			Number:    pr.Number,
			Title:     pr.Title,
			Labels:    labels,
			Author:    BuildAuthorModel(pr.Author.Login, resolver),
			CreatedAt: pr.CreatedAt,
			UpdatedAt: pr.UpdatedAt,
			URL:       pr.URL,
		}
		models[i].SetPR(pr)
	}
	return models
}

// BuildAuthorModel resolves the display name and account status for a GitHub login.
func BuildAuthorModel(login string, resolver *author.Resolver) AuthorModel {
	isBot := strings.HasSuffix(strings.ToLower(login), github.BotSuffix)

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
		return "https://github.com/apps/" + strings.TrimSuffix(login, github.BotSuffix)
	}
	return "https://github.com/" + login
}

// resolveBotDisplay strips [bot] suffix from a resolved display name.
func resolveBotDisplay(display string, resolver *author.Resolver) string {
	before, ok := strings.CutSuffix(display, github.BotSuffix)
	if !ok {
		return display
	}
	if resolved := resolver.Resolve(before); resolved != before {
		return resolved
	}
	return before
}
