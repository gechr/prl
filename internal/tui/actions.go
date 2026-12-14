package tui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/primer/key"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/desktop"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/plugin"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/review"
	"github.com/gechr/prl/internal/tui/toast"
	"github.com/gechr/x/ansi"
	xslices "github.com/gechr/x/slices"
)

// targetPR pairs a list index with a copy of the PR at that index.
type targetPR struct {
	index int
	pr    github.PullRequest
}

func (t targetPR) isActionable() bool {
	state := strings.ToLower(t.pr.State)
	return state != constant.ValueMerged && state != constant.ValueClosed
}

type reviewConfirmation struct {
	key     github.PRKey
	version reviewVersion
}

type pendingAction struct {
	state     string
	draft     *bool
	automerge *bool
	at        time.Time
}

func (p *pendingAction) apply(pr *github.PullRequest) bool {
	before := *pr
	if p.state != "" {
		pr.State = p.state
	}
	if p.draft != nil {
		pr.IsDraft = *p.draft
	}
	if p.automerge != nil {
		pr.Automerge = *p.automerge
		pr.AutomergeLoaded = true
	}
	return before.State == pr.State && before.IsDraft == pr.IsDraft &&
		before.Automerge == pr.Automerge
}

func (p *pendingAction) record(action tuiAction) bool {
	switch action {
	case tuiActionMerged, tuiActionForceMerged:
		p.state = constant.ValueMerged
	case tuiActionClosed:
		p.state = constant.ValueClosed
	case tuiActionReopened:
		p.state = constant.ValueOpen
	case tuiActionMarkedDraft:
		p.draft = new(true)
	case tuiActionMarkedReady:
		p.draft = new(false)
	case tuiActionAutomerged:
		p.automerge = new(true)
	case tuiActionApproved,
		tuiActionUnapproved,
		tuiActionBranchUpdated,
		tuiActionCommented,
		tuiActionEnqueued,
		tuiActionOpened,
		tuiActionReviewRequested,
		tuiActionUnsubscribed:
		return false
	}
	return true
}

// actionContext bundles the commonly-needed PR eligibility state
// that action handlers and help builders repeatedly derive.
type actionContext struct {
	idx        int
	pr         github.PullRequest
	key        github.PRKey
	state      string // lowercase State
	draft      bool
	ownPR      bool
	actionable bool // not merged/closed
}

func (m *tuiModel) rememberReview(pr github.PullRequest) {
	m.confirmReview = &reviewConfirmation{key: github.MakePRKey(pr), version: m.reviewVersion(pr)}
}

// applyPendingActions preserves confirmed writes until the search index catches up.
// Expiration allows subsequent external changes to become authoritative.
func (m *tuiModel) applyPendingActions() {
	for key, pending := range m.pendingActions {
		pr := m.confirmed.get(key)
		if pr == nil || time.Since(pending.at) >= 2*time.Minute {
			delete(m.pendingActions, key)
			continue
		}
		matched := pending.apply(pr)
		m.projectPR(key)
		if matched {
			delete(m.pendingActions, key)
		}
		m.reconcileVisibility(key)
	}
}

// Direct PR reads carry the latest lifecycle state. Keep projecting that state
// over lagging search results until the search index catches up.
func (m *tuiModel) recordDirectLifecycle(key github.PRKey, pr github.PullRequest) {
	p, ok := m.pendingActions[key]
	if !ok {
		return
	}
	if p.state != "" {
		p.state = pr.State
	}
	if p.draft != nil {
		p.draft = new(pr.IsDraft)
	}
	if p.automerge != nil && pr.AutomergeLoaded {
		p.automerge = new(pr.Automerge)
	}
	m.pendingActions[key] = p
}

// applyActionState updates known PR state before evaluating the active filters.
func (m *tuiModel) applyActionState(key github.PRKey, action tuiAction) {
	pr := m.confirmed.get(key)
	if pr == nil {
		return
	}
	pending := m.pendingActions[key]
	if pending.record(action) {
		if m.pendingActions == nil {
			m.pendingActions = make(map[github.PRKey]pendingAction)
		}
		pending.at = time.Now()
		pending.apply(pr)
		m.pendingActions[key] = pending
		m.projectPR(key)
		m.rerenderList()
	}
	m.reconcileVisibility(key)
}

func (m tuiModel) targetPRs() []targetPR {
	if len(m.selected) > 0 {
		var targets []targetPR
		for _, idx := range m.visibleIndices() {
			if !m.isCollapsedRow(idx) && m.selected[m.rowKeyAt(idx)] {
				targets = append(targets, targetPR{idx, m.rows[idx].Item.PR})
			}
		}
		return targets
	}
	if pr := m.currentPR(); pr != nil {
		return []targetPR{{m.cursor, *pr}}
	}
	return nil
}

// prForKey returns a pointer to the PR identified by key, or nil if not found.
func (m tuiModel) prForKey(key github.PRKey) *github.PullRequest {
	if idx := m.resolveIndex(key, -1); idx >= 0 && idx < len(m.rows) {
		return &m.rows[idx].Item.PR
	}
	return nil
}

// actionContextForKey resolves a PR key to an actionContext.
// Returns false if the key no longer exists in the current row set.
func (m tuiModel) actionContextForKey(key github.PRKey) (actionContext, bool) {
	idx := m.resolveIndex(key, -1)
	if idx < 0 || idx >= len(m.rows) {
		return actionContext{}, false
	}
	pr := m.rows[idx].Item.PR
	state := strings.ToLower(pr.State)
	return actionContext{
		idx:        idx,
		pr:         pr,
		key:        key,
		state:      state,
		draft:      pr.IsDraft,
		ownPR:      m.isCurrentUserPR(pr),
		actionable: state != constant.ValueMerged && state != constant.ValueClosed,
	}, true
}

// actionContextForCursor resolves the cursor PR to an actionContext.
func (m tuiModel) actionContextForCursor() (actionContext, bool) {
	pr := m.currentPR()
	if pr == nil {
		return actionContext{}, false
	}
	state := strings.ToLower(pr.State)
	return actionContext{
		idx:        m.cursor,
		pr:         *pr,
		key:        github.MakePRKey(*pr),
		state:      state,
		draft:      pr.IsDraft,
		ownPR:      m.isCurrentUserPR(*pr),
		actionable: state != constant.ValueMerged && state != constant.ValueClosed,
	}, true
}

func (m tuiModel) targetActionablePRs() []targetPR {
	return filterTargetPRs(m.targetPRs(), func(t targetPR) bool {
		return !t.isActionable()
	})
}

func (m tuiModel) targetOtherActionablePRs() []targetPR {
	return filterTargetPRs(m.targetActionablePRs(), func(t targetPR) bool {
		return m.isCurrentUserPR(t.pr)
	})
}

// approvableTargets splits the targets the viewer may approve into those to
// send and those skipped because they are already approved or pending.
func (m tuiModel) approvableTargets(targets []targetPR) ([]targetPR, []targetPR) {
	var send, skipped []targetPR
	for _, t := range targets {
		switch {
		case !m.isApprovable(t.pr):
		case m.approvalBlockReason(github.MakePRKey(t.pr), t.pr) != "":
			skipped = append(skipped, t)
		default:
			send = append(send, t)
		}
	}
	return send, skipped
}

// approveMergeTargets is like approvableTargets, but keeps PRs the viewer has
// already approved (they can still be merged) and only skips pending ones.
func (m tuiModel) approveMergeTargets() ([]targetPR, []targetPR) {
	var send, skipped []targetPR
	for _, t := range m.targetPRs() {
		switch {
		case !m.isApprovable(t.pr):
		case m.approvalBlockReason(github.MakePRKey(t.pr), t.pr) == resultApprovalPending:
			skipped = append(skipped, t)
		default:
			send = append(send, t)
		}
	}
	return send, skipped
}

// pendingTargetsToast shows one pending toast for a key press, however many
// targets it acts on. The action's result completes the same toast.
func (m *tuiModel) pendingTargetsToast(verb string, targets []targetPR) toast.ID {
	if len(targets) == 1 {
		return m.setPendingToast(verb, targets[0].pr.Ref(), targets[0].pr.URL)
	}
	return m.setPendingToast(verb, fmt.Sprintf("%d PRs", len(targets)), "")
}

// updateListActions handles action keybinds in the list view.
// Returns (model, cmd, true) if the key was handled, or (model, nil, false) otherwise.
func (m tuiModel) updateListActions(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case tuiKeybindApprove, tuiKeybindApproveNoConfirm:
		targets, skipped, remove := m.approvalToggleTargets(m.targetPRs())
		if len(targets) == 0 {
			if len(skipped) > 0 {
				return m, flashApprovalBlocked(&m, m.approvalSkipReason(skipped), skipped), true
			}
			return m, nil, true
		}
		// The command captures the PRs before the optimistic update.
		cmd := approvalChangeCmd(m.actions, targets, remove, nil)
		if msg.String() == tuiKeybindApproveNoConfirm {
			m.beginApprovalTargets(targets, remove, nil)
			toast := m.pendingTargetsToast(approvalVerb(remove), targets)
			cmd = m.trackActionWithToast(cmd, toast)
			return m, cmd, true
		}
		m.confirmApprovalChange(targets, remove, cmd, nil)
		return m, nil, true

	case tuiKeybindDiff:
		keys := targetKeys(m.targetPRs())
		if len(keys) == 0 {
			return m, nil, true
		}
		m.refreshTerminalSize()
		cmd := m.openDiffQueue(keys, true)
		return m, tea.Batch(requestWindowSizeCmd(), cmd), true

	case tuiKeybindMerge:
		targets := mergeableTargets(m.targetPRs())
		if len(targets) == 0 {
			return m, nil, true
		}
		actions := m.actions
		batch := make([]targetPR, len(targets))
		copy(batch, targets)
		m.confirmAction = tuiActionMerge
		if len(targets) == 1 {
			m.confirmSubject = targets[0].pr.Ref()
			m.confirmURL = targets[0].pr.URL
			verb := "Automerge "
			if targets[0].pr.MergeStatus == github.MergeStatusReady {
				verb = "Merge "
			}
			m.confirmPrompt = verb + styledRef(&targets[0].pr) + "?"
			t := targets[0]
			m.confirmCmd = func() tea.Msg {
				owner, repo := github.OwnerRepo(t.pr)
				result, err := actions.MergeOrAutomerge(owner, repo, t.pr)
				return actionMsg{
					index:  t.index,
					key:    github.MakePRKey(t.pr),
					action: parseMergeResult(result),
					err:    err,
				}
			}
		} else {
			m.confirmSubject = fmt.Sprintf("%d PRs", len(targets))
			m.confirmPrompt = fmt.Sprintf("%s %d PRs?", batchMergeVerb(batch), len(targets))
			m.confirmCmd = func() tea.Msg {
				return runMergeBatch(actions, batch, false)
			}
		}
		return m, nil, true

	case tuiKeybindApproveMerge:
		targets, skipped := m.approveMergeTargets()
		if len(targets) == 0 {
			if len(skipped) > 0 {
				return m, flashApprovalBlocked(&m, resultApprovalPending, skipped), true
			}
			return m, nil, true
		}
		setupConfirmPrompt(&m, targets, tuiActionApproveMerge, "Approve & merge")
		m.confirmCmd = approveMergeTargetsCmd(m.actions, targets, nil)
		m.confirmOnAccept = func(m *tuiModel) { m.beginApprovalTargets(targets, false, nil) }
		return m, nil, true

	case tuiKeybindForceMerge:
		targets := m.targetPRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		actions := m.actions
		batch := make([]targetPR, len(targets))
		copy(batch, targets)
		m.confirmAction = tuiActionForceMerge
		if len(targets) == 1 {
			m.confirmSubject = targets[0].pr.Ref()
			m.confirmURL = targets[0].pr.URL
			m.confirmPrompt = "Force-merge " + styledRef(&targets[0].pr) + "?"
			t := targets[0]
			m.confirmCmd = func() tea.Msg {
				err := actions.RetryForceMergePR(context.Background(), t.pr.NodeID)
				return actionMsg{
					index:  t.index,
					key:    github.MakePRKey(t.pr),
					action: tuiActionForceMerged,
					err:    err,
				}
			}
		} else {
			m.confirmSubject = fmt.Sprintf("%d PRs", len(targets))
			m.confirmPrompt = fmt.Sprintf("Force-merge %d PRs?", len(targets))
			m.confirmCmd = func() tea.Msg {
				return runBatchAction(
					actions,
					batch,
					tuiActionForceMerged,
					func(a *action.Runner, pr github.PullRequest) error {
						return a.RetryForceMergePR(context.Background(), pr.NodeID)
					},
				)
			}
		}
		return m, nil, true

	case tuiKeybindClose:
		// Dynamic close/reopen: if the current PR is closed, reopen; otherwise close.
		pr := m.currentPR()
		if pr != nil && strings.ToLower(pr.State) == constant.ValueClosed {
			targets := m.targetPRs()
			if len(targets) == 0 {
				return m, nil, true
			}
			toast := m.pendingTargetsToast(statusReopening, targets)
			actionCmd := m.trackActionWithToast(batchCmd(m.actions, targets, tuiActionReopened,
				func(a *action.Runner, pr github.PullRequest) error {
					owner, repo := github.OwnerRepo(pr)
					return a.ReopenPR(owner, repo, pr.Number)
				}), toast)
			return m, actionCmd, true
		}
		targets := m.targetActionablePRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		actions := m.actions
		batch := make([]targetPR, len(targets))
		copy(batch, targets)
		m.confirmAction = tuiActionClose
		m.confirmHasInput = true
		m.confirmInputValue = ""
		if len(targets) == 1 {
			m.confirmSubject = targets[0].pr.Ref()
			m.confirmURL = targets[0].pr.URL
			m.confirmPrompt = "Close " + styledRef(&targets[0].pr) + "?"
			t := targets[0]
			m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
				comment, deleteBranch := submission.Input, submission.DeleteBranch
				return func() tea.Msg {
					owner, repo := github.OwnerRepo(t.pr)
					err := actions.ClosePR(owner, repo, t.pr.Number, comment, deleteBranch)
					return actionMsg{
						index:  t.index,
						key:    github.MakePRKey(t.pr),
						action: tuiActionClosed,
						ref:    t.pr.Ref(),
						url:    t.pr.URL,
						err:    err,
					}
				}
			}
		} else {
			m.confirmSubject = fmt.Sprintf("%d PRs", len(targets))
			m.confirmPrompt = fmt.Sprintf("Close %d PRs?", len(targets))
			m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
				comment, deleteBranch := submission.Input, submission.DeleteBranch
				return func() tea.Msg {
					return runBatchClose(actions, batch, comment, deleteBranch)
				}
			}
		}
		return m, nil, true

	case tuiKeybindDraftToggle:
		pr := m.currentPR()
		if pr == nil {
			return m, nil, true
		}
		state := strings.ToLower(pr.State)
		if state == constant.ValueMerged || state == constant.ValueClosed {
			return m, nil, true
		}
		actions := m.actions
		idx := m.cursor
		prCopy := *pr
		if pr.IsDraft {
			toast := flashPending(&m, statusMarkingReady, pr)
			actionCmd := m.trackActionWithToast(func() tea.Msg {
				err := actions.MarkReady(prCopy.NodeID)
				return actionMsg{
					index:  idx,
					key:    github.MakePRKey(prCopy),
					action: tuiActionMarkedReady,
					err:    err,
				}
			}, toast)
			return m, actionCmd, true
		}
		toast := flashPending(&m, statusMarkingDraft, pr)
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			err := actions.MarkDraft(prCopy.NodeID)
			return actionMsg{
				index:  idx,
				key:    github.MakePRKey(prCopy),
				action: tuiActionMarkedDraft,
				err:    err,
			}
		}, toast)
		return m, actionCmd, true

	case tuiKeybindComment:
		pr := m.currentPR()
		if pr == nil {
			return m, nil, true
		}
		actions := m.actions
		idx := m.cursor
		prCopy := *pr
		m.confirmAction = tuiActionComment
		m.confirmSubject = prCopy.Ref()
		m.confirmURL = prCopy.URL
		m.confirmHasInput = true
		m.confirmInputPlaceholder = tuiCommentPlaceholder
		m.confirmInputValue = ""
		m.confirmPrompt = "Comment on " + styledRef(&prCopy) + "?"
		m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
			comment := submission.Input
			return func() tea.Msg {
				owner, repo := github.OwnerRepo(prCopy)
				err := actions.Comment(owner, repo, prCopy.Number, comment)
				return actionMsg{
					index:  idx,
					key:    github.MakePRKey(prCopy),
					action: tuiActionCommented,
					err:    err,
				}
			}
		}
		return m, nil, true

	case tuiKeybindReview:
		if !review.HasLauncher() {
			m.showInfo(tuiAIReviewUnsupported)
			return m, nil, true
		}
		pr := m.currentPR()
		if pr == nil {
			return m, nil, true
		}
		idx := m.cursor
		prCopy := *pr
		m = m.prepareAIReviewConfirm(prCopy, idx)
		return m, nil, true

	case tuiKeybindReviewNoConfirm:
		if !review.HasLauncher() {
			m.showInfo(tuiAIReviewUnsupported)
			return m, nil, true
		}
		pr := m.currentPR()
		if pr == nil {
			return m, nil, true
		}
		idx := m.cursor
		prCopy := *pr
		provider := config.ConfiguredReviewProvider(m.cfg)
		model := config.ConfiguredReviewModel(m.cfg, provider)
		effort := config.ConfiguredReviewEffort(m.cfg, provider, model)
		prompt := config.ReviewPrompt(prCopy, m.cfg, provider)
		// No dialog = no yolo opt-in. Provider defaults stand.
		launch := review.Options{Provider: provider, Model: model, Effort: effort}
		toast := m.setPendingToast(statusAIReview, prCopy.Ref(), prCopy.URL)
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			err := review.Launch(prCopy, prompt, m.cfg, launch)
			return aiReviewMsg{index: idx, key: github.MakePRKey(prCopy), err: err}
		}, toast)
		return m, actionCmd, true

	case tuiKeybindSlack:
		targets := m.targetActionablePRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		prs := make([]github.PullRequest, len(targets))
		for i, t := range targets {
			prs[i] = t.pr
		}
		count := len(prs)
		cfg := m.cfg
		cli := m.cli
		m.confirmAction = tuiActionSendSlack
		if count == 1 {
			m.confirmSubject = prs[0].Ref()
			m.confirmURL = prs[0].URL
			m.confirmPrompt = "Send " + styledRef(&prs[0]) + " to Slack?"
		} else {
			m.confirmSubject = fmt.Sprintf("%d PRs", count)
			m.confirmPrompt = fmt.Sprintf("Send %d PRs to Slack?", count)
		}
		m.confirmCmd = func() tea.Msg {
			err := plugin.SlackSend(cfg, cli.SendTo, prs)
			return slackSentMsg{count: count, err: err}
		}
		return m, nil, true

	case tuiKeybindSlackNoConfirm:
		targets := m.targetActionablePRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		prs := make([]github.PullRequest, len(targets))
		for i, t := range targets {
			prs[i] = t.pr
		}
		count := len(prs)
		toast := m.pendingTargetsToast(statusSlacking, targets)
		cfg := m.cfg
		cli := m.cli
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			err := plugin.SlackSend(cfg, cli.SendTo, prs)
			return slackSentMsg{count: count, err: err}
		}, toast)
		return m, actionCmd, true

	case tuiKeybindOpen:
		targets := m.targetPRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		for _, t := range targets {
			if err := desktop.OpenURL(t.pr.URL); err != nil {
				return m, flashResult(&m, "Open failed:", err.Error(), "", true), true
			}
		}
		last := targets[len(targets)-1]
		msg := fmt.Sprintf("%d PRs", len(targets))
		if len(targets) == 1 {
			msg = last.pr.Ref()
		}
		m.selected = make(github.PRKeys)
		return m, flashResult(&m, tuiActionOpened.String(), msg, last.pr.URL, false), true

	case tuiKeybindCopyURL:
		targets := m.targetPRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		urls := xslices.Map(targets, func(t targetPR) string { return t.pr.URL })
		xslices.SortNatural(urls)
		if err := desktop.Copy(strings.Join(urls, constant.Newline)); err != nil {
			return m, flashResult(&m, "Copy failed:", err.Error(), "", true), true
		}
		last := targets[len(targets)-1]
		msg := last.pr.Ref()
		if len(targets) > 1 {
			msg = fmt.Sprintf("%d URLs", len(targets))
		}
		m.selected = make(github.PRKeys)
		return m, flashResult(&m, resultCopied, msg, "", false), true

	case tuiKeybindUpdateBranch:
		targets := m.targetActionablePRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		setupConfirmBatch(
			&m,
			targets,
			tuiActionUpdateBranch,
			tuiActionBranchUpdated,
			"Update branch for",
			func(a *action.Runner, pr github.PullRequest) error {
				owner, repo := github.OwnerRepo(pr)
				return a.UpdateBranch(owner, repo, pr.Number, nil)
			},
		)
		return m, nil, true

	case tuiKeybindUnassign:
		targets := m.targetOtherActionablePRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		actions := m.actions
		rest := m.rest
		batch := make([]targetPR, len(targets))
		copy(batch, targets)
		m.confirmAction = tuiActionUnassign
		if len(targets) == 1 {
			m.confirmSubject = targets[0].pr.Ref()
			m.confirmURL = targets[0].pr.URL
			m.confirmPrompt = "Unassign & unsubscribe from " + styledRef(&targets[0].pr) + "?"
			t := targets[0]
			m.confirmCmd = func() tea.Msg {
				login, err := github.CurrentLogin(rest)
				if err != nil {
					return actionMsg{
						index:  t.index,
						key:    github.MakePRKey(t.pr),
						action: tuiActionUnsubscribed,
						err:    err,
					}
				}
				owner, repo := github.OwnerRepo(t.pr)
				err = actions.RemoveReviewRequest(owner, repo, t.pr.Number, login, t.pr.NodeID)
				return actionMsg{
					index:  t.index,
					key:    github.MakePRKey(t.pr),
					action: tuiActionUnsubscribed,
					err:    err,
				}
			}
		} else {
			m.confirmSubject = fmt.Sprintf("%d PRs", len(targets))
			m.confirmPrompt = fmt.Sprintf("Unassign & unsubscribe from %d PRs?", len(targets))
			m.confirmCmd = func() tea.Msg {
				login, err := github.CurrentLogin(rest)
				if err != nil {
					return batchActionMsg{
						action:   tuiActionUnsubscribed,
						count:    len(batch),
						failed:   len(batch),
						failures: batchResultsForTargets(batch, err),
					}
				}
				return runBatchAction(actions, batch, tuiActionUnsubscribed,
					func(a *action.Runner, pr github.PullRequest) error {
						owner, repo := github.OwnerRepo(pr)
						return a.RemoveReviewRequest(owner, repo, pr.Number, login, pr.NodeID)
					})
			}
		}
		return m, nil, true

	case tuiKeybindUnassignNoConfirm:
		targets := m.targetOtherActionablePRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		actions := m.actions
		rest := m.rest
		toast := m.pendingTargetsToast(confirmActionVerb[tuiActionUnassign], targets)
		if len(targets) == 1 {
			t := targets[0]
			actionCmd := m.trackActionWithToast(func() tea.Msg {
				login, err := github.CurrentLogin(rest)
				if err != nil {
					return actionMsg{
						index:  t.index,
						key:    github.MakePRKey(t.pr),
						action: tuiActionUnsubscribed,
						err:    err,
					}
				}
				owner, repo := github.OwnerRepo(t.pr)
				err = actions.RemoveReviewRequest(owner, repo, t.pr.Number, login, t.pr.NodeID)
				return actionMsg{
					index:  t.index,
					key:    github.MakePRKey(t.pr),
					action: tuiActionUnsubscribed,
					err:    err,
				}
			}, toast)
			return m, actionCmd, true
		}
		batch := make([]targetPR, len(targets))
		copy(batch, targets)
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			login, err := github.CurrentLogin(rest)
			if err != nil {
				return batchActionMsg{
					action:   tuiActionUnsubscribed,
					count:    len(batch),
					failed:   len(batch),
					failures: batchResultsForTargets(batch, err),
				}
			}
			return runBatchAction(actions, batch, tuiActionUnsubscribed,
				func(a *action.Runner, pr github.PullRequest) error {
					owner, repo := github.OwnerRepo(pr)
					return a.RemoveReviewRequest(owner, repo, pr.Number, login, pr.NodeID)
				})
		}, toast)
		return m, actionCmd, true

	case tuiKeybindCopilotReview:
		targets := m.targetPRs()
		if len(targets) == 0 {
			return m, nil, true
		}
		actions := m.actions
		if len(targets) == 1 {
			t := targets[0]
			toast := flashPending(&m, statusCopilotReview, &t.pr)
			actionCmd := m.trackActionWithToast(func() tea.Msg {
				owner, repo := github.OwnerRepo(t.pr)
				err := actions.RequestReview(
					owner,
					repo,
					t.pr.Number,
					constant.CopilotReviewer,
				)
				return actionMsg{
					index:  t.index,
					key:    github.MakePRKey(t.pr),
					action: tuiActionReviewRequested,
					err:    err,
				}
			}, toast)
			return m, actionCmd, true
		}
		setupConfirmBatch(
			&m,
			targets,
			tuiActionCopilotReview,
			tuiActionReviewRequested,
			"Request Copilot review for",
			func(a *action.Runner, pr github.PullRequest) error {
				owner, repo := github.OwnerRepo(pr)
				return a.RequestReview(
					owner,
					repo,
					pr.Number,
					constant.CopilotReviewer,
				)
			},
		)
		return m, nil, true
	}

	return m, nil, false
}

// handleViewAction handles keybinds shared between diff and detail views.
// It resolves the PR using the view-appropriate key and, for detail view,
// exits back to the list before actions that show a confirm overlay.
func (m tuiModel) handleViewAction(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	var key github.PRKey
	switch m.view {
	case tuiViewDiff:
		key = m.diffKey
	case tuiViewDetail:
		key = m.detailKey
	case tuiViewList:
		return m, nil, false
	}

	ctx, ok := m.actionContextForKey(key)
	if !ok {
		// PR no longer in list - consume the key but do nothing.
		switch msg.String() {
		case tuiKeybindOpen, tuiKeybindCopyURL, tuiKeybindSlackNoConfirm,
			tuiKeybindUpdateBranch, tuiKeybindDraftToggle, tuiKeybindComment,
			tuiKeybindSlack, tuiKeybindReview, tuiKeybindCopilotReview:
			return m, nil, true
		}
		return m, nil, false
	}

	switch msg.String() {
	case tuiKeybindApprove, tuiKeybindApproveNoConfirm, tuiKeybindMerge, tuiKeybindApproveMerge:
		if m.reviewOutdated() || m.eventReadPending(key) {
			refresh := m.refreshOpenReview()
			message := "Refreshing PR before review."
			if delay := time.Until(
				m.nextEventListRead,
			); delay > 0 && m.pendingEvents[key] != 0 &&
				m.readingEvents[key] == 0 {
				message = fmt.Sprintf(
					"Waiting %s before refreshing this PR.",
					max(time.Second, delay.Round(time.Second)),
				)
			}
			flash := tuiFlashMessage(&m, message, false)
			return m, tea.Batch(refresh, flash), true
		}
	case tuiKeybindOpen:
		if err := desktop.OpenURL(ctx.pr.URL); err != nil {
			return m, flashResult(&m, "Open failed:", err.Error(), "", true), true
		}
		return m, nil, true
	case tuiKeybindCopyURL:
		if err := desktop.Copy(ctx.pr.URL); err != nil {
			return m, flashResult(&m, "Copy failed:", err.Error(), "", true), true
		}
		return m, flashResult(&m, resultCopied, ctx.pr.Ref(), "", false), true
	case tuiKeybindSlackNoConfirm:
		if !ctx.actionable {
			return m, nil, true
		}
		pr := ctx.pr
		toast := flashPending(&m, statusSlacking, &pr)
		cfg := m.cfg
		cli := m.cli
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			err := plugin.SlackSend(cfg, cli.SendTo, []github.PullRequest{pr})
			return slackSentMsg{count: 1, err: err}
		}, toast)
		return m, actionCmd, true
	case tuiKeybindUpdateBranch:
		if !ctx.actionable {
			return m, nil, true
		}
		pr := ctx.pr
		actions := m.actions
		m.confirmAction = tuiActionUpdateBranch
		m.confirmSubject = pr.Ref()
		m.confirmURL = pr.URL
		m.confirmPrompt = "Update branch for " + styledRef(&pr) + "?"
		m.confirmCmd = func() tea.Msg {
			owner, repo := github.OwnerRepo(pr)
			err := actions.UpdateBranch(owner, repo, pr.Number, nil)
			return actionMsg{
				index:  ctx.idx,
				key:    ctx.key,
				action: tuiActionBranchUpdated,
				err:    err,
			}
		}
		return m, nil, true
	case tuiKeybindDraftToggle:
		if !ctx.actionable {
			return m, nil, true
		}
		pr := ctx.pr
		actions := m.actions
		var exitCmd tea.Cmd
		if m.view == tuiViewDetail {
			exitCmd = m.exitDetailView()
		}
		if pr.IsDraft {
			toast := flashPending(&m, statusMarkingReady, &pr)
			actionCmd := m.trackActionWithToast(func() tea.Msg {
				err := actions.MarkReady(pr.NodeID)
				return actionMsg{
					index:  ctx.idx,
					key:    ctx.key,
					action: tuiActionMarkedReady,
					err:    err,
				}
			}, toast)
			return m, tea.Batch(exitCmd, actionCmd), true
		}
		toast := flashPending(&m, statusMarkingDraft, &pr)
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			err := actions.MarkDraft(pr.NodeID)
			return actionMsg{index: ctx.idx, key: ctx.key, action: tuiActionMarkedDraft, err: err}
		}, toast)
		return m, tea.Batch(exitCmd, actionCmd), true
	case tuiKeybindComment:
		pr := ctx.pr
		actions := m.actions
		var exitCmd tea.Cmd
		if m.view == tuiViewDetail {
			exitCmd = m.exitDetailView()
		}
		m.confirmAction = tuiActionComment
		m.confirmSubject = pr.Ref()
		m.confirmURL = pr.URL
		m.confirmHasInput = true
		m.confirmInputPlaceholder = tuiCommentPlaceholder
		m.confirmInputValue = ""
		m.confirmPrompt = "Comment on " + styledRef(&pr) + "?"
		m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
			comment := submission.Input
			return func() tea.Msg {
				owner, repo := github.OwnerRepo(pr)
				err := actions.Comment(owner, repo, pr.Number, comment)
				return actionMsg{
					index:  ctx.idx,
					key:    ctx.key,
					action: tuiActionCommented,
					err:    err,
				}
			}
		}
		return m, exitCmd, true
	case tuiKeybindReview:
		if !review.HasLauncher() {
			var exitCmd tea.Cmd
			if m.view == tuiViewDetail {
				exitCmd = m.exitDetailView()
			}
			m.showInfo(tuiAIReviewUnsupported)
			return m, exitCmd, true
		}
		var exitCmd tea.Cmd
		if m.view == tuiViewDetail {
			exitCmd = m.exitDetailView()
		}
		m = m.prepareAIReviewConfirm(ctx.pr, ctx.idx)
		return m, exitCmd, true
	case tuiKeybindCopilotReview:
		pr := ctx.pr
		toast := flashPending(&m, statusCopilotReview, &pr)
		actions := m.actions
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			owner, repo := github.OwnerRepo(pr)
			err := actions.RequestReview(owner, repo, pr.Number, constant.CopilotReviewer)
			return actionMsg{
				index:  ctx.idx,
				key:    ctx.key,
				action: tuiActionReviewRequested,
				err:    err,
			}
		}, toast)
		return m, actionCmd, true
	case tuiKeybindSlack:
		if !ctx.actionable {
			return m, nil, true
		}
		pr := ctx.pr
		cfg := m.cfg
		cli := m.cli
		var exitCmd tea.Cmd
		if m.view == tuiViewDetail {
			exitCmd = m.exitDetailView()
		}
		m.confirmAction = tuiActionSendSlack
		m.confirmSubject = pr.Ref()
		m.confirmURL = pr.URL
		m.confirmPrompt = "Send " + styledRef(&pr) + " to Slack?"
		m.confirmCmd = func() tea.Msg {
			err := plugin.SlackSend(cfg, cli.SendTo, []github.PullRequest{pr})
			return slackSentMsg{count: 1, err: err}
		}
		return m, exitCmd, true
	}
	return m, nil, false
}

func (m tuiModel) updateDiffView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// While the next diff loads, the view still shows the previous one: only
	// allow leaving, so actions can't land on the wrong PR.
	if m.diffLoading {
		switch msg.String() {
		case tuiKeybindQuit, key.Esc, tuiKeybindDiff:
			return m, m.exitDiffView()
		}
		return m, nil
	}
	if cmd, handled := m.inlineDiffKey(msg); handled {
		return m, cmd
	}
	if result, cmd, handled := m.handleViewAction(msg); handled {
		return result, cmd
	}
	switch msg.String() {
	case tuiKeybindQuit, key.Esc, tuiKeybindDiff:
		return m, m.exitDiffView()
	case tuiKeybindWrap:
		m.diffWordWrap = new(m.diffConfig().WrapMode() == bloom.WrapNone)
		if err := config.UpdateTUIState(
			func(st *config.TUIState) { st.Diff.WordWrap = m.diffWordWrap },
		); err != nil {
			config.WarnStateSaveErr(err, "diff word wrap")
		}
		m.syncDiffView()
		return m, nil
	case tuiKeybindNext, key.Right:
		// Skip to next in queue without approving.
		_, cmd := m.advanceDiff(fx.Right)
		return m, cmd
	case tuiKeybindPrev, key.Left:
		// Go back to previous diff in history.
		if len(m.diffHistory) == 0 {
			return m, nil
		}
		prev := m.diffHistory[len(m.diffHistory)-1]
		if m.prForKey(prev) == nil {
			return m, nil
		}
		m.diffHistory = m.diffHistory[:len(m.diffHistory)-1]
		// Push current back onto front of queue.
		m.diffQueue = append([]github.PRKey{m.diffKey}, m.diffQueue...)
		cmd := m.openDiff(prev, fx.Left)
		return m, cmd
	case tuiKeybindVimDown, key.Down:
		m.diffView.scroll(1)
		return m, nil
	case tuiKeybindVimUp, key.Up:
		m.diffView.scroll(-1)
		return m, nil
	case key.CtrlF, key.Space:
		m.diffView.scroll(m.diffView.pageRows())
		return m, nil
	case key.CtrlB:
		m.diffView.scroll(-m.diffView.pageRows())
		return m, nil
	case tuiKeybindTop:
		m.diffView.setOffset(0)
		return m, nil
	case tuiKeybindBottom:
		m.diffView.setOffset(math.MaxInt)
		return m, nil
	case tuiKeybindApprove, tuiKeybindApproveNoConfirm:
		ctx, ok := m.actionContextForKey(m.diffKey)
		if !ok || !m.isApprovable(ctx.pr) {
			return m, nil
		}
		if github.IsViewerApproved(ctx.pr) &&
			m.approvalBlockReason(ctx.key, ctx.pr) != resultApprovalPending &&
			msg.String() != tuiKeybindApproveNoConfirm {
			m.confirmApprovalChange([]targetPR{{ctx.idx, ctx.pr}}, true, nil, nil)
			m.rememberReview(ctx.pr)
			return m, nil
		}
		// Toggle approval in the background and move on straight away.
		var approve tea.Cmd
		reason := m.approvalBlockReason(ctx.key, ctx.pr)
		if reason != resultApprovalPending {
			remove := github.IsViewerApproved(ctx.pr)
			revision := m.reviewedRevision()
			targets := []targetPR{{ctx.idx, ctx.pr}}
			toast := m.pendingTargetsToast(approvalVerb(remove), targets)
			approve = m.trackActionWithToast(
				approvalChangeCmd(m.actions, targets, remove, revision),
				toast,
			)
			m.beginApprovalTargets(targets, remove, revision)
		}
		navCmd := m.advanceOrExitDiff()
		var flashCmd tea.Cmd
		if reason == resultApprovalPending {
			flashCmd = flashResult(&m, reason, ctx.pr.Ref(), ctx.pr.URL, false)
		}
		return m, tea.Batch(approve, navCmd, flashCmd)
	case tuiKeybindClose:
		idx := m.resolveIndex(m.diffKey, -1)
		if idx < 0 {
			return m, nil
		}
		pr := m.rows[idx].Item.PR
		state := strings.ToLower(pr.State)
		if state == constant.ValueMerged {
			return m, nil
		}
		if state == constant.ValueClosed {
			actions := m.actions
			toast := flashPending(&m, statusReopening, &pr)
			actionCmd := m.trackActionWithToast(func() tea.Msg {
				owner, repo := github.OwnerRepo(pr)
				err := actions.ReopenPR(owner, repo, pr.Number)
				return actionMsg{
					index:  idx,
					key:    github.MakePRKey(pr),
					action: tuiActionReopened,
					err:    err,
				}
			}, toast)
			return m, actionCmd
		}
		actions := m.actions
		m.confirmAction = tuiActionClose
		m.confirmSubject = pr.Ref()
		m.confirmURL = pr.URL
		m.confirmHasInput = true
		m.confirmInputPlaceholder = tuiCommentPlaceholder
		m.confirmInputValue = ""
		m.confirmPrompt = "Close " + styledRef(&pr) + "?"
		m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
			comment, deleteBranch := submission.Input, submission.DeleteBranch
			return func() tea.Msg {
				owner, repo := github.OwnerRepo(pr)
				err := actions.ClosePR(owner, repo, pr.Number, comment, deleteBranch)
				return actionMsg{
					index:  idx,
					key:    github.MakePRKey(pr),
					action: tuiActionClosed,
					ref:    pr.Ref(),
					url:    pr.URL,
					err:    err,
				}
			}
		}
		return m, nil
	case tuiKeybindUnassign:
		idx := m.resolveIndex(m.diffKey, -1)
		if idx < 0 {
			return m, nil
		}
		pr := m.rows[idx].Item.PR
		state := strings.ToLower(pr.State)
		if m.isCurrentUserPR(pr) || state == constant.ValueMerged || state == constant.ValueClosed {
			return m, nil
		}
		toast := flashPending(&m, statusUnsubscribing, &pr)
		actions := m.actions
		login := m.login
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			owner, repo := github.OwnerRepo(pr)
			err := actions.RemoveReviewRequest(owner, repo, pr.Number, login, pr.NodeID)
			return actionMsg{
				index:  idx,
				key:    github.MakePRKey(pr),
				action: tuiActionUnsubscribed,
				err:    err,
			}
		}, toast)
		return m, actionCmd
	case tuiKeybindMerge:
		idx := m.resolveIndex(m.diffKey, -1)
		if idx < 0 {
			return m, nil
		}
		pr := m.rows[idx].Item.PR
		state := strings.ToLower(pr.State)
		if pr.IsDraft || state == constant.ValueMerged || state == constant.ValueClosed {
			return m, nil
		}
		flash := statusAutomerging
		if pr.MergeStatus == github.MergeStatusReady {
			flash = statusMerging
		}
		toast := flashPending(&m, flash, &pr)
		actions := m.actions
		revision := m.reviewedRevision()
		actionCmd := m.trackActionWithToast(func() tea.Msg {
			result, err := revision.merge(actions, pr)
			return actionMsg{
				index:  idx,
				key:    github.MakePRKey(pr),
				action: parseMergeResult(result),
				err:    err,
			}
		}, toast)
		return m, actionCmd
	case tuiKeybindApproveMerge:
		idx := m.resolveIndex(m.diffKey, -1)
		if idx < 0 {
			return m, nil
		}
		pr := m.rows[idx].Item.PR
		state := strings.ToLower(pr.State)
		if m.isCurrentUserPR(pr) || pr.IsDraft || state == constant.ValueMerged ||
			state == constant.ValueClosed {
			return m, nil
		}
		if m.approvalBlockReason(github.MakePRKey(pr), pr) == resultApprovalPending {
			return m, flashResult(&m, resultApprovalPending, pr.Ref(), pr.URL, false)
		}
		toast := flashPending(&m, statusApproveMerging, &pr)
		targets := []targetPR{{idx, pr}}
		revision := m.reviewedRevision()
		cmd := m.trackActionWithToast(approveMergeTargetsCmd(m.actions, targets, revision), toast)
		m.beginApprovalTargets(targets, false, revision)
		navCmd := m.advanceOrExitDiff()
		return m, tea.Batch(cmd, navCmd)
	}
	return m, nil
}

func (m tuiModel) updateDetailView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.detailLoading || m.diffLoading {
		switch msg.String() {
		case tuiKeybindQuit, key.Esc, key.Enter:
			m.clearDiffState()
			return m, m.exitDetailView()
		}
		return m, nil
	}
	if result, cmd, handled := m.handleViewAction(msg); handled {
		return result, cmd
	}
	switch msg.String() {
	case tuiKeybindQuit, key.Esc, key.Enter:
		return m, m.exitDetailView()
	case tuiKeybindNext, key.Right, tuiKeybindPrev, key.Left:
		prev, next := m.detailNeighbors()
		idx, from := next, fx.Right
		if msg.String() == tuiKeybindPrev || msg.String() == key.Left {
			idx, from = prev, fx.Left
		}
		if idx < 0 {
			return m, nil
		}
		cmd := m.openDetail(idx, from)
		return m, cmd
	case tuiKeybindVimDown, key.Down:
		m.detailView.scroll(1)
		return m, nil
	case tuiKeybindVimUp, key.Up:
		m.detailView.scroll(-1)
		return m, nil
	case key.CtrlF, key.Space:
		m.detailView.scroll(m.detailView.geometry().Rows)
		return m, nil
	case key.CtrlB:
		m.detailView.scroll(-m.detailView.geometry().Rows)
		return m, nil
	case tuiKeybindTop:
		m.detailView.setOffset(0)
		return m, nil
	case tuiKeybindBottom:
		m.detailView.setOffset(math.MaxInt)
		return m, nil
	case tuiKeybindDiff:
		// Jump to diff from detail view.
		if m.prForKey(m.detailKey) == nil {
			return m, nil
		}
		m.refreshTerminalSize()
		return m, tea.Batch(
			requestWindowSizeCmd(),
			m.openDiffQueue([]github.PRKey{m.detailKey}, true),
		)
	case tuiKeybindApprove, tuiKeybindApproveNoConfirm:
		ctx, ok := m.actionContextForKey(m.detailKey)
		if !ok || !m.isApprovable(ctx.pr) {
			return m, nil
		}
		if reason := m.approvalBlockReason(ctx.key, ctx.pr); reason == resultApprovalPending {
			return m, flashResult(&m, reason, ctx.pr.Ref(), ctx.pr.URL, false)
		}
		targets := []targetPR{{ctx.idx, ctx.pr}}
		remove := github.IsViewerApproved(ctx.pr)
		revision := m.reviewedRevision()
		cmd := approvalChangeCmd(m.actions, targets, remove, revision)
		refreshCmd := m.exitDetailView()
		if msg.String() == tuiKeybindApproveNoConfirm {
			m.beginApprovalTargets(targets, remove, revision)
			toast := m.pendingTargetsToast(approvalVerb(remove), targets)
			cmd = m.trackActionWithToast(cmd, toast)
			return m, tea.Batch(refreshCmd, cmd)
		}
		m.confirmApprovalChange(targets, remove, cmd, revision)
		m.rememberReview(ctx.pr)
		return m, refreshCmd
	case tuiKeybindMerge:
		idx := m.resolveIndex(m.detailKey, -1)
		if idx < 0 {
			return m, nil
		}
		pr := m.rows[idx].Item.PR
		state := strings.ToLower(pr.State)
		if pr.IsDraft || state == constant.ValueMerged || state == constant.ValueClosed {
			return m, nil
		}
		actions := m.actions
		revision := m.reviewedRevision()
		refreshCmd := m.exitDetailView()
		verb := "Automerge "
		if pr.MergeStatus == github.MergeStatusReady {
			verb = "Merge "
		}
		m.confirmAction = tuiActionMerge
		m.confirmSubject = pr.Ref()
		m.confirmURL = pr.URL
		m.confirmPrompt = verb + styledRef(&pr) + "?"
		m.rememberReview(pr)
		m.confirmCmd = func() tea.Msg {
			result, err := revision.merge(actions, pr)
			return actionMsg{
				index:  idx,
				key:    github.MakePRKey(pr),
				action: parseMergeResult(result),
				err:    err,
			}
		}
		return m, refreshCmd
	}
	return m, nil
}

func batchResultsForTargets(targets []targetPR, err error) []batchResult {
	failures := make([]batchResult, 0, len(targets))
	for _, t := range targets {
		failures = append(failures, batchResult{
			key: github.MakePRKey(t.pr),
			ref: t.pr.Ref(),
			url: t.pr.URL,
			err: err,
		})
	}
	return failures
}

func filterTargetPRs(targets []targetPR, exclude func(targetPR) bool) []targetPR {
	n := 0
	for _, t := range targets {
		if !exclude(t) {
			targets[n] = t
			n++
		}
	}
	return targets[:n]
}

func mergeableTargets(targets []targetPR) []targetPR {
	return filterTargetPRs(targets, func(t targetPR) bool {
		return t.pr.IsDraft || !t.isActionable()
	})
}

// batchCmd returns a tea.Cmd that runs fn for a single target or as a batch.
func batchCmd(
	actions *action.Runner,
	targets []targetPR,
	result tuiAction,
	fn func(*action.Runner, github.PullRequest) error,
) tea.Cmd {
	if len(targets) == 1 {
		t := targets[0]
		return func() tea.Msg {
			err := fn(actions, t.pr)
			return actionMsg{index: t.index, key: github.MakePRKey(t.pr), action: result, err: err}
		}
	}
	batch := make([]targetPR, len(targets))
	copy(batch, targets)
	return func() tea.Msg {
		return runBatchAction(actions, batch, result, fn)
	}
}

// setupConfirmBatch populates the confirm overlay for a single or batch action.
func setupConfirmBatch(
	m *tuiModel,
	targets []targetPR,
	action string,
	result tuiAction,
	verb string,
	fn func(*action.Runner, github.PullRequest) error,
) {
	setupConfirmPrompt(m, targets, action, verb)
	m.confirmCmd = batchCmd(m.actions, targets, result, fn)
}

// setupConfirmPrompt fills in the confirm overlay's prompt and subject.
func setupConfirmPrompt(m *tuiModel, targets []targetPR, action, verb string) {
	m.confirmAction = action
	if len(targets) == 1 {
		m.confirmSubject = targets[0].pr.Ref()
		m.confirmURL = targets[0].pr.URL
		m.confirmPrompt = verb + " " + styledRef(&targets[0].pr) + "?"
		return
	}
	m.confirmSubject = fmt.Sprintf("%d PRs", len(targets))
	m.confirmPrompt = fmt.Sprintf("%s %d PRs?", verb, len(targets))
}

// approvalVerb names an approval change while it is in progress.
func approvalVerb(remove bool) string {
	if remove {
		return confirmActionVerb[tuiActionUnapprove]
	}
	return confirmActionVerb[tuiActionApprove]
}

func runBatchAction(
	actions *action.Runner,
	targets []targetPR,
	action tuiAction,
	fn func(*action.Runner, github.PullRequest) error,
) batchActionMsg {
	results := make([]batchResult, len(targets))
	var wg sync.WaitGroup
	wg.Add(len(targets))
	for i, t := range targets {
		go func(i int, t targetPR) {
			defer wg.Done()
			results[i] = batchResult{
				key: github.MakePRKey(t.pr),
				ref: t.pr.Ref(),
				url: t.pr.URL,
				err: fn(actions, t.pr),
			}
		}(i, t)
	}
	wg.Wait()
	var succeeded []github.PRKey
	var failures []batchResult
	failed := 0
	for _, r := range results {
		if r.err != nil {
			failed++
			failures = append(failures, r)
		} else {
			succeeded = append(succeeded, r.key)
		}
	}
	return batchActionMsg{
		action:   action,
		count:    len(targets),
		failed:   failed,
		keys:     succeeded,
		failures: failures,
	}
}

// runMergeBatch retains each PR's actual merge or automerge outcome.
func runMergeBatch(actions *action.Runner, targets []targetPR, approve bool) batchActionMsg {
	var mu sync.Mutex
	results := make(map[github.PRKey]tuiAction, len(targets))
	var approvals []approvalResult
	msg := runBatchAction(actions, targets, tuiActionMerged,
		func(a *action.Runner, pr github.PullRequest) error {
			var result string
			var err error
			var approval approvalResult
			if approve {
				result, approval, err = approveAndMerge(a, pr, nil)
			} else {
				owner, repo := github.OwnerRepo(pr)
				result, err = a.MergeOrAutomerge(owner, repo, pr)
			}
			mu.Lock()
			defer mu.Unlock()
			results[github.MakePRKey(pr)] = parseMergeResult(result)
			if approve {
				approvals = append(approvals, approval)
			}
			return err
		})
	msg.actions = results
	msg.approvals = approvals
	return msg
}

// runBatchClose closes every target before deleting any branch, so PRs closed
// together, such as a stack, no longer count as open users of each other's
// branches. PRs that share a head branch delete it once.
func runBatchClose(
	actions *action.Runner,
	targets []targetPR,
	comment string,
	deleteBranch bool,
) batchActionMsg {
	var mu sync.Mutex
	heads := make(map[github.PRKey]action.PRHead, len(targets))
	msg := runBatchAction(
		actions,
		targets,
		tuiActionClosed,
		func(a *action.Runner, pr github.PullRequest) error {
			owner, repo := github.OwnerRepo(pr)
			head, err := a.ClosePRHead(owner, repo, pr.Number, comment)
			mu.Lock()
			heads[github.MakePRKey(pr)] = head
			mu.Unlock()
			return err
		},
	)
	if !deleteBranch {
		return msg
	}
	closed := make(map[github.PRKey]bool, len(msg.keys))
	for _, key := range msg.keys {
		closed[key] = true
	}
	type branch struct{ repo, ref string }
	seen := make(map[branch]bool)
	var deletions []targetPR
	for _, t := range targets {
		key := github.MakePRKey(t.pr)
		head := heads[key]
		if !closed[key] {
			continue
		}
		if head.Repo != nil {
			b := branch{head.Repo.FullName, head.Ref}
			if seen[b] {
				continue
			}
			seen[b] = true
		}
		deletions = append(deletions, t)
	}
	deleted := runBatchAction(
		actions,
		deletions,
		tuiActionClosed,
		func(a *action.Runner, pr github.PullRequest) error {
			return a.DeleteHeadBranch(heads[github.MakePRKey(pr)])
		},
	)
	msg.warnings = deleted.failures
	return msg
}

func renderBatchFailurePrompt(msg batchActionMsg) string {
	var sections []string
	switch {
	case len(msg.failures) > 0:
		title := render.StyleDanger.Bold(true).Render(msg.action.Verb() + " failed:")
		sections = append(sections, renderBatchResults(title, msg.failures))
	case msg.failed > 0:
		sections = append(sections, "Some batch actions failed.")
	}
	if len(msg.warnings) > 0 {
		title := render.StyleWarning.Bold(true).Render("Branches kept:")
		sections = append(sections, renderBatchResults(title, msg.warnings))
	}
	return strings.Join(sections, constant.Newline+constant.Newline)
}

func renderBatchResults(title string, results []batchResult) string {
	const maxResults = 5
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", title)
	limit := min(len(results), maxResults)
	for i := range limit {
		result := results[i]
		if result.ref != "" {
			ref := render.StyleRef.Bold(true).Render(result.ref)
			if result.url != "" {
				ref = ansi.Force().Hyperlink(result.url, ref)
			}
			fmt.Fprintf(&b, "%s: %v\n", ref, result.err)
			continue
		}
		fmt.Fprintf(&b, "%v\n", result.err)
	}
	if remaining := len(results) - limit; remaining > 0 {
		fmt.Fprintf(&b, "\n...and %d more.", remaining)
	}
	return strings.TrimRight(b.String(), constant.Newline)
}
