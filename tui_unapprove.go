package main

import (
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
)

const defaultUnapproveMessage = "Approval withdrawn by reviewer."

// approvalToggleTargets approves a mixed selection, or removes approvals when
// every eligible target is already approved. Pending targets are always skipped.
func (m tuiModel) approvalToggleTargets(targets []targetPR) ([]targetPR, []targetPR, bool) {
	approve, skipped := m.approvableTargets(targets)
	if len(approve) > 0 {
		return approve, skipped, false
	}
	var remove, pending []targetPR
	for _, target := range skipped {
		if _, ok := m.pendingApprovals[github.MakePRKey(target.pr)]; ok {
			pending = append(pending, target)
		} else {
			remove = append(remove, target)
		}
	}
	return remove, pending, true
}

func (m *tuiModel) confirmApprovalChange(
	targets []targetPR,
	remove bool,
	cmd tea.Cmd,
	revision *reviewedRevision,
) {
	action, verb := tuiActionApprove, "Approve"
	if remove {
		action, verb = tuiActionUnapprove, "Unapprove"
	}
	setupConfirmPrompt(m, targets, action, verb)
	m.confirmCmd = cmd
	if remove {
		m.confirmHasInput = true
		m.confirmInputLabel = "Reason"
		m.confirmInputValue = defaultUnapproveMessage
		actions := m.actions
		batch := append([]targetPR(nil), targets...)
		m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
			return unapproveTargetsCmd(actions, batch, submission.Input)
		}
	}
	m.confirmOnAccept = func(m *tuiModel) { m.beginApprovalTargets(targets, remove, revision) }
}

func approvalHelp(remove bool) string {
	if remove {
		return tuiHelpUnapprove
	}
	return tuiHelpApprove
}

func approvalChangeCmd(
	actions *action.Runner,
	targets []targetPR,
	remove bool,
	revision *reviewedRevision,
) tea.Cmd {
	if !remove {
		return approveTargetsCmd(actions, targets, revision)
	}
	return unapproveTargetsCmd(actions, targets, defaultUnapproveMessage)
}

func unapproveTargetsCmd(actions *action.Runner, targets []targetPR, message string) tea.Cmd {
	cmd := batchCmd(
		actions,
		targets,
		tuiActionUnapproved,
		func(a *action.Runner, pr github.PullRequest) error {
			return a.UnapprovePR(pr, message)
		},
	)
	return func() tea.Msg {
		switch msg := cmd().(type) {
		case actionMsg:
			msg.ref, msg.url = targets[0].pr.Ref(), targets[0].pr.URL
			msg.navigated = true
			msg.approvals = []approvalResult{{key: msg.key, remove: true, err: msg.err}}
			return msg
		case batchActionMsg:
			for _, key := range msg.keys {
				msg.approvals = append(msg.approvals, approvalResult{key: key, remove: true})
			}
			for _, failure := range msg.failures {
				msg.approvals = append(
					msg.approvals,
					approvalResult{key: failure.key, remove: true, err: failure.err},
				)
			}
			return msg
		default:
			return msg
		}
	}
}
