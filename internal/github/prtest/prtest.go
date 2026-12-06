package prtest

import (
	"fmt"
	"time"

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

func Ready(number int) github.PullRequest {
	pr := PR(number)
	pr.NodeID = fmt.Sprintf("PR_%d", number)
	pr.HeadSHA = fmt.Sprintf("head-%d", number)
	pr.MergeStatus = github.MergeStatusReady
	pr.StatusFetchedAt = time.Now().Add(-45 * time.Second)
	return pr
}
