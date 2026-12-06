package prtest

import (
	"fmt"
	"time"

	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
)

// Fixture repository shared by every pull request this package builds.
const (
	// Repo is the fixture repository name.
	Repo = "repo"
	// RepoNWO is the fixture repository in owner/name form.
	RepoNWO = "owner/" + Repo
	// ReviewNumber is the number of the pull request Review returns.
	ReviewNumber = 42
)

// PR returns an open pull request blocked on a required review.
func PR(number int) github.PullRequest {
	return github.PullRequest{
		Number:               number,
		NodeID:               "PR_node",
		State:                constant.ValueOpen,
		MergeStatus:          github.MergeStatusBlocked,
		ReviewDecision:       constant.ReviewRequired,
		ReviewDecisionLoaded: true,
		ViewerApprovalLoaded: true,
		Repository:           github.Repository{Name: Repo, NameWithOwner: RepoNWO},
		URL:                  "https://github.com/owner/repo/pull/1",
	}
}

// Ready returns PR(number) with a fresh, ready-to-merge status.
func Ready(number int) github.PullRequest {
	pr := PR(number)
	pr.NodeID = fmt.Sprintf("PR_%d", number)
	pr.HeadSHA = fmt.Sprintf("head-%d", number)
	pr.MergeStatus = github.MergeStatusReady
	pr.StatusFetchedAt = time.Now().Add(-45 * time.Second)
	return pr
}

// Review returns a minimal pull request to review.
func Review() github.PullRequest {
	return github.PullRequest{
		Number: ReviewNumber,
		Repository: github.Repository{
			Name:          Repo,
			NameWithOwner: RepoNWO,
		},
		URL: "https://github.com/owner/repo/pull/42",
	}
}
