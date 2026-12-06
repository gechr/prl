package prtest

import (
	"fmt"
	"time"

	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
)

// zulu sorts after every other title and login in the fixture.
const zulu = "zulu"

// Stacked PR fixture shape: three stacked layers plus one unrelated PR.
const (
	stackedLayers = 3
	stackedPRs    = stackedLayers + 1
)

// Stacked returns pull requests where the first three form a stack and the
// fourth stands alone.
func Stacked() []github.PullRequest {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	repo := github.Repository{Name: "repo", NameWithOwner: "owner/repo"}
	stack := &github.Stack{ID: "example-stack", BaseRefName: "main"}
	prs := make([]github.PullRequest, stackedPRs)
	for i := range prs {
		prs[i] = github.PullRequest{
			Number: i + 1, Title: "middle", State: constant.ValueOpen,
			Repository: repo, HeadRepoNWO: repo.NameWithOwner,
			HeadRefName: fmt.Sprintf("feature/layer-%d", i+1), BaseRefName: "main",
			CreatedAt: now, UpdatedAt: now, Author: github.Author{Login: "middle"},
			URL: fmt.Sprintf("https://github.com/owner/repo/pull/%d", i+1),
		}
		if i < stackedLayers {
			prs[i].Stack = stack
			prs[i].StackPosition = i + 1
		}
	}
	// Both children have extreme sort values, straddling the representative.
	prs[0].Title, prs[0].Number, prs[0].Author.Login = "aardvark", 1, "aardvark"
	prs[0].CreatedAt, prs[0].UpdatedAt = now.Add(-time.Hour), now.Add(time.Hour)
	prs[1].Title, prs[1].Number, prs[1].Author.Login = zulu, 99, zulu
	prs[1].CreatedAt, prs[1].UpdatedAt = now.Add(time.Hour), now.Add(-time.Hour)
	prs[2].Number = 2
	prs[3].Title, prs[3].Number, prs[3].Author.Login = zulu, 10, zulu
	prs[3].CreatedAt, prs[3].UpdatedAt = now.Add(time.Minute), now.Add(time.Minute)
	return prs
}
