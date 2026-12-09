package github

import (
	"strings"

	"github.com/gechr/prl/internal/constant"
)

// MatchesCI reports whether a PR's enriched MergeStatus has the given CI status.
// CISuccess matches PRs where CI passed (MergeStatusReady, MergeStatusBehind or
// MergeStatusBlocked).
// CIFailure matches MergeStatusCIFailed and MergeStatusCIError. CIPending matches
// MergeStatusCIPending.
func MatchesCI(pr PullRequest, ci CIStatus) bool {
	switch ci {
	case CISuccess:
		return pr.MergeStatus == MergeStatusReady || pr.MergeStatus == MergeStatusBehind ||
			pr.MergeStatus == MergeStatusBlocked || pr.MergeStatus == MergeStatusApprovedBlocked ||
			pr.MergeStatus == MergeStatusConversations
	case CIFailure:
		return pr.MergeStatus == MergeStatusCIFailed || pr.MergeStatus == MergeStatusCIError
	case CIPending:
		return pr.MergeStatus == MergeStatusCIPending
	case CINone:
		return false
	}
	return false
}

// MergeReason returns a human-readable reason for the PR's current status.
func MergeReason(pr PullRequest) string {
	state := strings.ToLower(pr.State)
	if state == constant.ValueClosed {
		return valueRejected
	}
	if state == constant.ValueMerged {
		return constant.ValueMerged
	}
	if state != constant.ValueOpen {
		return constant.ValueUnknown
	}
	switch pr.MergeStatus {
	case MergeStatusReady:
		return constant.ValueReadyToMerge
	case MergeStatusCIPending:
		return valueMergeCIPending
	case MergeStatusCIFailed:
		return valueCIFail
	case MergeStatusCIError:
		return valueMergeCIError
	case MergeStatusBlocked:
		if pr.ReviewDecision == constant.ReviewChanges {
			// Same vocabulary as the review column and the --review filter.
			return constant.ReviewFilterChanges
		}
		return constant.ValueNeedsReview
	case MergeStatusApprovedBlocked, MergeStatusConversations:
		return pr.MergeStatus.String()
	case MergeStatusConflict:
		return valueMergeConflict
	case MergeStatusBehind:
		return constant.ValueBehind
	case MergeStatusUnknown:
		return constant.ValueUnknown
	}
	return ""
}

// ReviewStatus returns the PR's review decision as a lowercase string
// matching the `--review` filter values. Non-open PRs have no meaningful
// review decision and render empty; "unknown" means the decision was not
// hydrated (e.g. `--quick`).
func ReviewStatus(pr PullRequest) string {
	if strings.ToLower(pr.State) != constant.ValueOpen {
		return ""
	}
	if !pr.ReviewDecisionLoaded {
		return constant.ValueUnknown
	}
	switch pr.ReviewDecision {
	case constant.ReviewApproved:
		return constant.ReviewFilterApproved
	case constant.ReviewChanges:
		return constant.ReviewFilterChanges
	case constant.ReviewRequired:
		return constant.ReviewFilterRequired
	case constant.ReviewDismissed:
		return strings.ToLower(constant.ReviewDismissed)
	case "":
		return constant.ReviewFilterNone
	}
	return strings.ToLower(pr.ReviewDecision)
}

// IsViewerApproved reports whether the viewer is known to have approved pr.
func IsViewerApproved(pr PullRequest) bool {
	return pr.ViewerApprovalLoaded && pr.ViewerApproved
}

func MatchesReviewDecision(pr PullRequest, review string) bool {
	if review == "" || !pr.ReviewDecisionLoaded {
		return true
	}
	switch review {
	case constant.ReviewFilterApproved:
		return pr.ReviewDecision == constant.ReviewApproved
	case constant.ReviewFilterChanges:
		return pr.ReviewDecision == constant.ReviewChanges
	case constant.ReviewFilterNone:
		return pr.ReviewDecision != constant.ReviewApproved &&
			pr.ReviewDecision != constant.ReviewChanges
	case constant.ReviewFilterRequired, constant.ReviewFilterSelfRequired:
		return pr.ReviewDecision == constant.ReviewRequired
	}
	return true
}
