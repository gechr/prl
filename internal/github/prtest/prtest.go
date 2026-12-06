package prtest

import (
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
)

func PR(number int) github.PullRequest {
	return github.PullRequest{
		Number:               number,
		NodeID:               "PR_node",
		State:                constant.ValueOpen,
		MergeStatus:          github.MergeStatusBlocked,
		ReviewDecision:       constant.ReviewRequired,
		ReviewDecisionLoaded: true,
		ViewerApprovalLoaded: true,
		Repository:           github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		URL:                  "https://github.com/owner/repo/pull/1",
	}
}
