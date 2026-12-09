package tui_test

import (
	"testing"

	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestPresetFilterMatches(t *testing.T) {
	open := prtest.PR(1)
	open.MergeStatus = github.MergeStatusBlocked

	approved := open
	approved.ViewerApproved = true

	draft := open
	draft.IsDraft = true

	failing := open
	failing.MergeStatus = github.MergeStatusCIFailed

	ready := open
	ready.MergeStatus = github.MergeStatusReady
	ready.ReviewDecision = constant.ReviewApproved

	readyWithoutReviews := ready
	readyWithoutReviews.ReviewDecision = ""

	readyWithoutReviewMetadata := readyWithoutReviews
	readyWithoutReviewMetadata.ReviewDecisionLoaded = false

	readyDraft := ready
	readyDraft.IsDraft = true

	conflicted := open
	conflicted.MergeStatus = github.MergeStatusConflict

	pending := open
	pending.MergeStatus = github.MergeStatusCIPending

	changesRequested := open
	changesRequested.ReviewDecision = constant.ReviewChanges

	blockedAfterApproval := ready
	blockedAfterApproval.MergeStatus = github.MergeStatusApprovedBlocked
	conversations := ready
	conversations.MergeStatus = github.MergeStatusConversations

	behind := ready
	behind.MergeStatus = github.MergeStatusBehind
	behind.Behind = true

	failingDraft := failing
	failingDraft.IsDraft = true

	behindDraft := behind
	behindDraft.IsDraft = true

	closedFailing := failing
	closedFailing.State = constant.ValueClosed

	tests := []struct {
		filter string
		pr     github.PullRequest
		own    bool
		want   bool
	}{
		{"approvable", open, false, true},
		{"approvable", open, true, false},
		{"approvable", approved, false, false},
		{"approvable", draft, false, false},
		{"approvable", failing, false, false},
		{"approvable", ready, false, false},
		{"approvable", readyWithoutReviews, false, false},
		{"approvable", readyWithoutReviewMetadata, false, false},
		{"approvable", changesRequested, false, false},
		{"mergeable", ready, false, true},
		{"mergeable", readyDraft, false, false},
		{"mergeable", open, false, false},
		{"!mine !draft !approved !review:approved", ready, false, false},
		{"conflict", conflicted, false, true},
		{"conflict", failing, false, false},
		{"broken", conflicted, false, true},
		{"broken", failing, false, true},
		{"broken", pending, false, false},
		{"broken", changesRequested, false, false},
		{"blocked", blockedAfterApproval, false, true},
		{"blocked", conversations, false, true},
		{"mergeable", blockedAfterApproval, false, false},
		{"mergeable", conversations, false, false},
		{"blocked", failing, false, true},
		{"blocked", conflicted, false, true},
		{"blocked", changesRequested, false, true},
		{"blocked", draft, false, false},
		{"blocked", failingDraft, false, false},
		{"blocked", behind, false, false},
		{"outdated", behind, false, true},
		{"outdated", ready, false, false},
		{"outdated", behindDraft, false, false},
		{"blocked", closedFailing, false, false},
		{"blocked", open, false, false},
		{"blocked", pending, false, false},
		{"blocked", ready, false, false},
		{"mergeable", behind, false, false},
		{"ready", behind, false, false},
		{"ci:success", behind, false, true},
		{"approvable", conflicted, false, false},
		{"!mine !draft !approved !review:approved ci:pending", pending, false, true},
		{"!mine !draft !approved !review:approved ci:pending", open, false, false},
		{"draft OR conflict", draft, false, true},
		{"draft OR conflict", conflicted, false, true},
		{"draft OR conflict", open, false, false},
		{"mine draft OR ready", draft, false, false},
		{"mine draft OR ready", ready, false, true},
		{"(mine AND draft) OR approved", draft, true, true},
		{"(mine AND draft) OR approved", draft, false, false},
		{"(mine AND draft) OR approved", approved, false, true},
		{"mine AND (draft OR ready)", ready, true, true},
		{"mine AND (draft OR ready)", ready, false, false},
		{"!(draft OR conflict)", open, false, true},
		{"-(draft OR conflict)", draft, false, false},
		{"((draft))", draft, false, true},
		{"!mine !draft !approved", failing, false, true},
		{"-mine,-draft,-approved", approved, false, false},
		{"approved !mine", approved, false, true},
		{"ready", ready, false, true},
		{"ready", open, false, false},
		{"ci:failure", failing, false, true},
		{"ci:pass", open, false, true},
		{"!ci:failure", failing, false, false},
		{"review:required", open, false, true},
		{"review:changes-requested", open, false, false},
		{"review:approved", ready, false, true},
		{"mine draft", draft, true, true},
		{"MINE", open, true, true},
	}
	for _, tt := range tests {
		filter, err := config.ParsePresetFilter(tt.filter)
		require.NoError(t, err, tt.filter)
		require.Equal(
			t,
			tt.want,
			filter.Matches(tt.pr, config.PresetContext{Own: tt.own}),
			tt.filter,
		)
	}
}

func TestWaitingForCIPresetFollowsSearchScope(t *testing.T) {
	filter, ok := config.PresetFilterByName(nil, "Waiting for CI")
	require.True(t, ok)

	pending := prtest.PR(1)
	pending.MergeStatus = github.MergeStatusCIPending

	approved := pending
	approved.ViewerApproved = true

	reviewed := pending
	reviewed.ReviewDecision = constant.ReviewApproved

	draft := pending
	draft.IsDraft = true

	passing := prtest.PR(1)

	tests := []struct {
		name string
		pr   github.PullRequest
		ctx  config.PresetContext
		want bool
	}{
		{"own PR, own search", pending, config.PresetContext{Own: true, SelfScope: true}, true},
		{
			"own approved PR, own search",
			approved,
			config.PresetContext{Own: true, SelfScope: true},
			true,
		},
		{"own draft, own search", draft, config.PresetContext{Own: true, SelfScope: true}, false},
		{
			"own PR with CI passing",
			passing,
			config.PresetContext{Own: true, SelfScope: true},
			false,
		},
		{"own PR, wider search", pending, config.PresetContext{Own: true}, false},
		{"other PR, wider search", pending, config.PresetContext{}, true},
		{"other PR you approved", approved, config.PresetContext{}, false},
		{"other PR already approved", reviewed, config.PresetContext{}, false},
		{"other draft", draft, config.PresetContext{}, false},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, filter.Matches(tt.pr, tt.ctx), tt.name)
	}
}
