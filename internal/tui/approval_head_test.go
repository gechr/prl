package tui //nolint:testpackage // exercises unexported internals

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func (m *tuiModel) beginApproval(keys []github.PRKey) { m.beginApprovalChange(keys, false) }

func (m *tuiModel) beginApprovalChange(keys []github.PRKey, remove bool) {
	targets := make([]targetPR, 0, len(keys))
	for _, key := range keys {
		targets = append(targets, targetPR{pr: *m.prForKey(key)})
	}
	m.beginApprovalTargets(targets, remove, nil)
}

func TestApprovalCompletionKeepsReplacementHeadState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		input  string
		review *reviewedRevision
		batch  bool
	}{
		{name: "selected", input: "original"},
		{name: "batch", input: "original", batch: true},
		{name: "resolved head", batch: true},
		{name: "review", review: &reviewedRevision{head: "original", base: action.DiffBase{Ref: "main"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := prtest.PR(1), prtest.PR(2)
			first.HeadSHA = tc.input
			second.HeadSHA = "original"
			key := github.MakePRKey(first)
			m := approvalTestModel("", first, second)
			m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						`{"head":{"sha":"original"},"base":{"ref":"main"}}`,
					), nil
				}
				var body map[string]string
				require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
				require.Equal(t, "original", body["commit_id"])
				return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
			})
			targets := []targetPR{{0, first}}
			if tc.batch {
				targets = append(targets, targetPR{1, second})
			}
			m.confirmApprovalChange(targets, false, nil, tc.review)
			first.HeadSHA = "replacement"
			m.applyChangedPRs(changedPRsMsg{
				items:  render.BuildPRRowModels([]github.PullRequest{first}, "", nil),
				events: event.Changes{key: event.ScopeStatusAndReviews},
			})
			m.confirmOnAccept(&m)
			require.False(t, github.IsViewerApproved(*m.prForKey(key)))
			msg := approveTargetsCmd(m.actions, targets, tc.review)()
			m, _ = updateModel(t, m, msg)
			require.Empty(t, m.pendingApprovals)
			require.False(t, github.IsViewerApproved(*m.confirmed.get(key)))
			require.False(t, github.IsViewerApproved(*m.prForKey(key)))
			if tc.batch {
				require.True(t, github.IsViewerApproved(*m.prForKey(github.MakePRKey(second))))
			}
		})
	}
}

func TestUnapproveReconcilesReplacementHead(t *testing.T) {
	for _, approved := range []bool{false, true} {
		t.Run(fmt.Sprintf("approvedAgain=%t", approved), func(t *testing.T) {
			pr := prtest.PR(1)
			pr.HeadSHA, pr.ViewerApproved = "original", true
			key := github.MakePRKey(pr)
			m := approvalTestModel("", pr)
			m.actions = dismissalTestRunner(t, func(_, _ string) int { return http.StatusOK })
			m.confirmApprovalChange([]targetPR{{pr: pr}}, true, nil, nil)
			m.confirmOnAccept(&m)
			result := m.confirmCmdFn(confirmSubmission{Input: defaultUnapproveMessage})()

			pr.HeadSHA = "replacement"
			m.applyChangedPRs(changedPRsMsg{
				items:  render.BuildPRRowModels([]github.PullRequest{pr}, "", nil),
				events: event.Changes{key: event.ScopeStatusAndReviews},
			})
			require.True(t, github.IsViewerApproved(*m.prForKey(key)))
			m, _ = updateModel(t, m, result)
			require.False(t, github.IsViewerApproved(*m.prForKey(key)))
			require.False(t, m.confirmed.get(key).ViewerApprovalLoaded)
			require.True(t, m.changedPRs[key])

			pr.ViewerApproved = approved
			m.applyChangedPRs(changedPRsMsg{
				items: render.BuildPRRowModels([]github.PullRequest{pr}, "", nil),
				gens:  map[github.PRKey]int{key: m.prChangeGen[key]},
			})
			require.True(t, m.confirmed.get(key).ViewerApprovalLoaded)
			require.Equal(t, approved, github.IsViewerApproved(*m.prForKey(key)))
		})
	}
}

func TestApprovalStatusReadsReplacementHeadWhilePending(t *testing.T) {
	first := prtest.PR(1)
	first.HeadSHA, first.ViewerApproved = "original", true
	key := github.MakePRKey(first)
	m := approvalTestModel("", first)
	m.beginApprovalTargets([]targetPR{{0, first}}, false, nil)
	first.HeadSHA, first.ViewerApproved = "replacement", false
	m.applyPRStatus(prStatusMsg{key: key, gen: m.approvalGen[key], pr: first})
	require.False(t, github.IsViewerApproved(*m.confirmed.get(key)))
	require.False(t, github.IsViewerApproved(*m.prForKey(key)))
	m.settleApprovals([]approvalResult{{key: key, head: "original"}})
	require.False(t, github.IsViewerApproved(*m.prForKey(key)))
}

func TestStatusOnlyHeadChangeRefetchesViewerApproval(t *testing.T) {
	pr := prtest.PR(1)
	pr.HeadSHA, pr.ViewerApproved = "original", true
	key := github.MakePRKey(pr)
	m := approvalTestModel("", pr)
	pr.HeadSHA = "replacement"
	m.applyChangedPRs(changedPRsMsg{
		items:  render.BuildPRRowModels([]github.PullRequest{pr}, "", nil),
		events: event.Changes{key: event.ScopeStatus},
	})
	require.False(t, m.prForKey(key).ViewerApprovalLoaded)
	require.Equal(t, event.ScopeReviews, m.pendingEvents[key])
}
