package tui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
)

// A diff opened without inline reviews has no verified head. Compare its displayed
// content with a revision-checked read only when the reviewer takes an action.
type reviewedRevision struct {
	head        string
	base        action.DiffBase
	patchDigest string
	verifyDiff  bool
}

func (r *reviewedRevision) resolve(
	a *action.Runner,
	pr github.PullRequest,
) (*action.DiffComparison, error) {
	if r == nil {
		return action.SelectedPRHead(pr), nil
	}
	if !r.verifyDiff {
		return action.NewDiffComparison(r.head, r.base, r.patchDigest), nil
	}
	if r.head == "" || r.base.Ref == "" {
		return nil, action.ErrReviewChanged
	}
	owner, repo := github.OwnerRepo(pr)
	raw, comparison, err := a.FetchDiff(owner, repo, pr.Number, true)
	if err != nil {
		return nil, err
	}
	head := comparison.Head.SHA
	if r.head != head || r.base.Ref != comparison.Base.Ref ||
		search.HashString(raw) != r.patchDigest {
		return nil, action.ErrReviewChanged
	}
	return action.NewDiffComparison(head, comparison.Base, r.patchDigest), nil
}

func (r *reviewedRevision) approve(a *action.Runner, pr github.PullRequest) approvalResult {
	comparison, err := r.resolve(a, pr)
	if err != nil {
		return approvalResult{key: github.MakePRKey(pr), err: err}
	}
	return submitApproval(a, pr, comparison)
}

func (r *reviewedRevision) merge(a *action.Runner, pr github.PullRequest) (string, error) {
	comparison, err := r.resolve(a, pr)
	if err != nil {
		return "", err
	}
	owner, repo := github.OwnerRepo(pr)
	return a.MergeOrAutomergeAt(owner, repo, pr, comparison)
}

// pendingApproval records an approval change that has been sent but not confirmed.
type pendingApproval struct {
	head   string
	remove bool
}

// approvalResult is the outcome of one approval change.
type approvalResult struct {
	key     github.PRKey
	head    string
	remove  bool
	outcome action.ApproveOutcome
	err     error
}

// prStatusMsg carries a single PR's freshly fetched status. gen is the key's
// approval generation when the request was sent.
type prStatusMsg struct {
	key       github.PRKey
	gen       int
	changeGen int
	stamp     reviewStamp
	pr        github.PullRequest
	err       error
}

func (m tuiModel) reviewedRevision() *reviewedRevision {
	if m.view == tuiViewDiff {
		cached := m.diffCache[m.diffKey]
		if cached.headSHA == "" {
			return &reviewedRevision{
				head:        cached.requestedHeadSHA,
				base:        action.DiffBase{Ref: cached.baseRef},
				patchDigest: cached.patchDigest,
				verifyDiff:  true,
			}
		}
		return &reviewedRevision{
			head:        cached.headSHA,
			base:        cached.base,
			patchDigest: cached.patchDigest,
		}
	}
	return &reviewedRevision{head: m.detail.HeadSHA, base: action.DiffBase{Ref: m.detail.BaseRef}}
}

func (m *tuiModel) itemForKey(key github.PRKey) *render.PRRowModel {
	for i := range m.items {
		if github.MakePRKey(m.items[i].PR) == key {
			return &m.items[i]
		}
	}
	return nil
}

// reconcileVisibility hides key if its row no longer matches the active
// filters, or unhides it if it matches again.
func (m *tuiModel) reconcileVisibility(key github.PRKey) {
	item := m.itemForKey(key)
	if item == nil || m.cli == nil {
		return
	}
	if m.matchesLocalFilters(*item) {
		delete(m.filterHidden, key)
		return
	}
	if m.filterHidden == nil {
		m.filterHidden = make(github.PRKeys)
	}
	m.filterHidden[key] = true
	delete(m.selected, key)
}

// Project the write onto the head selected when the action or prompt opened.
func (m *tuiModel) beginApprovalTargets(
	targets []targetPR,
	remove bool,
	revision *reviewedRevision,
) {
	if m.pendingApprovals == nil {
		m.pendingApprovals = make(map[github.PRKey]pendingApproval)
	}
	if m.approvalGen == nil {
		m.approvalGen = make(map[github.PRKey]int)
	}
	for _, t := range targets {
		key, head := github.MakePRKey(t.pr), t.pr.HeadSHA
		if !remove && revision != nil && revision.head != "" {
			head = revision.head
		}
		m.pendingApprovals[key] = pendingApproval{head: head, remove: remove}
		m.approvalGen[key]++
		m.projectPR(key)
		m.reconcileVisibility(key)
	}
	m.resyncCursorAndOffset()
}

// settleApprovals finalises approvals once their requests return. Successful
// approvals keep the optimistic state; failures and aggregate skips roll it
// back. It returns a command that refreshes the list when cached data is now
// stale or a failed PR has left the list.
func (m *tuiModel) settleApprovals(results []approvalResult) tea.Cmd {
	if m.approvalGen == nil {
		m.approvalGen = make(map[github.PRKey]int)
	}
	updated, missing := false, false
	changed := make(github.PRKeys)
	for _, r := range results {
		pending, wasPending := m.pendingApprovals[r.key]
		delete(m.pendingApprovals, r.key)
		m.approvalGen[r.key]++
		if r.err == nil && r.outcome != action.ApproveSkippedAggregate {
			updated = true
			changed[r.key] = true
			head := r.head
			if head == "" {
				head = pending.head
			}
			m.updateConfirmed(r.key, func(pr *github.PullRequest) {
				if pr.HeadSHA == "" && wasPending && pending.head == "" {
					// A list row can lack a head until the write resolves it.
					pr.HeadSHA = r.head
				}
				sameHead := pr.HeadSHA == head
				if sameHead || r.remove {
					pr.ViewerApproved = !r.remove
					// Dismissals span heads. A later approval may need a fresh read.
					pr.ViewerApprovalLoaded = sameHead
				}
			})
			m.reconcileVisibility(r.key)
			continue
		}
		if m.itemForKey(r.key) == nil {
			missing = missing || r.err != nil
			continue
		}
		if wasPending {
			m.projectPR(r.key)
		}
		m.reconcileVisibility(r.key)
	}
	m.resyncCursorAndOffset()

	// Invalidate confirmed approval changes while retaining unrelated cached rows.
	// In-flight hydrations keep writing to the old cache. Restart any refresh
	// that started before the approval landed.
	if updated {
		m.invalidatePRMetadata(changed)
		if m.refreshing {
			m.invalidateRefresh()
			return m.startRefresh(m.showRefreshStatus)
		}
	}
	if missing && !m.refreshing {
		m.invalidateRefresh()
		return m.startRefresh(false)
	}
	return nil
}

// applyPendingApprovals re-applies optimistic approvals to freshly loaded
// items and rebuilds the hidden set for them, so a refresh that lands while
// an approval is in flight doesn't flash the row back.
func (m *tuiModel) applyPendingApprovals() {
	for key := range m.pendingApprovals {
		m.projectPR(key)
		m.reconcileVisibility(key)
	}
}

// approvalFlash shows the result of a single approval.
func (m *tuiModel) approvalFlash(msg actionMsg) tea.Cmd {
	if msg.ref == "" {
		msg.ref = string(msg.key)
	}
	if msg.err != nil {
		return flashResult(m, msg.action.Verb()+" failed:",
			fmt.Sprintf("%s: %v", msg.ref, github.WithErrorDetail(msg.err)), "", true)
	}
	actionLabel := msg.action.String()
	if msg.action == tuiActionApproved && msg.outcome != action.ApprovePosted {
		actionLabel = resultAlreadyApproved
	}
	return flashResult(m, actionLabel, msg.ref, msg.url, false)
}

// statusCmd re-fetches the status of the PR shown in the diff view.
func (m *tuiModel) statusCmd(key github.PRKey) tea.Cmd {
	pr := m.prForKey(key)
	if pr == nil || m.gql == nil || m.eventReadPending(key) {
		return nil
	}
	if stamp, ok := m.diffStatus[key]; ok && m.reviewFresh(*pr, stamp) {
		return nil
	}
	if m.diffStatus == nil {
		m.diffStatus = make(map[github.PRKey]reviewStamp)
	}
	stamp := reviewStamp{reviewVersion: m.reviewVersion(*pr), fetchedAt: time.Now()}
	m.diffStatus[key] = stamp
	gql := m.gql
	prCopy := *pr
	gen := m.approvalGen[key]
	changeGen := m.prChangeGen[key]
	return m.trackRead(func() tea.Msg {
		fresh, err := action.FetchPRStatus(gql, prCopy)
		return prStatusMsg{
			key:       key,
			gen:       gen,
			changeGen: changeGen,
			stamp:     stamp,
			pr:        fresh,
			err:       err,
		}
	})
}

// applyPRStatus merges a fetched status into the row. Viewer approval is only
// taken from responses requested after the key's last approval change.
func (m *tuiModel) applyPRStatus(msg prStatusMsg) {
	if !msg.stamp.fetchedAt.IsZero() {
		pr := m.prForKey(msg.key)
		if m.diffStatus[msg.key] != msg.stamp {
			return
		}
		delete(m.diffStatus, msg.key)
		if pr == nil || msg.stamp.reviewVersion != m.reviewVersion(*pr) {
			return
		}
	}
	if msg.changeGen != m.prChangeGen[msg.key] {
		return
	}
	if msg.err != nil {
		clog.Debug().Err(msg.err).Str("pr", string(msg.key)).Msg("PR status refresh failed")
		return
	}
	if m.itemForKey(msg.key) == nil {
		return
	}
	fresh := msg.pr
	pending, inFlight := m.pendingApprovals[msg.key]
	viewerCurrent := !inFlight && msg.gen == m.approvalGen[msg.key]
	if inFlight && fresh.ReviewDecisionLoaded && fresh.HeadSHA != "" &&
		fresh.HeadSHA != pending.head {
		viewerCurrent = true // The pending write targets a different head.
	}
	if fresh.ReviewDecisionLoaded && !msg.stamp.fetchedAt.IsZero() {
		m.recordDirectLifecycle(msg.key, fresh)
	}
	m.updateConfirmed(msg.key, func(pr *github.PullRequest) {
		if fresh.ReviewDecisionLoaded {
			pr.State = fresh.State
			pr.IsDraft = fresh.IsDraft
			pr.UpdatedAt = fresh.UpdatedAt
			pr.Automerge = fresh.Automerge
			pr.AutomergeLoaded = fresh.AutomergeLoaded
			pr.AwaitingChecks = fresh.AwaitingChecks
			pr.HeadValidated = fresh.HeadValidated
			pr.StatusFetchedAt = fresh.StatusFetchedAt
			pr.MergeStatus = fresh.MergeStatus
			pr.Behind = fresh.Behind
			pr.ReviewDecision = fresh.ReviewDecision
			pr.ReviewDecisionLoaded = true
			pr.HeadSHA = fresh.HeadSHA
			pr.BaseRefName = fresh.BaseRefName
		}
		if fresh.ViewerApprovalLoaded && viewerCurrent {
			pr.ViewerApproved = fresh.ViewerApproved
			pr.ViewerApprovalLoaded = true
			pr.ViewerIsAuthor = fresh.ViewerIsAuthor
		}
	})
	if p, ok := m.pendingActions[msg.key]; ok {
		m.updateConfirmed(msg.key, func(pr *github.PullRequest) { p.apply(pr) })
	}
	if !msg.stamp.fetchedAt.IsZero() {
		m.diffStatus[msg.key] = reviewStamp{
			reviewVersion: m.reviewVersion(*m.prForKey(msg.key)),
			fetchedAt:     time.Now(),
		}
	}
	m.reconcileVisibility(msg.key)
	m.rerenderList()
	m.resyncCursorAndOffset()
}

// approvalBlockReason explains why a PR can't be approved again, or returns ""
// if it can.
func (m tuiModel) approvalBlockReason(key github.PRKey, pr github.PullRequest) string {
	if _, ok := m.pendingApprovals[key]; ok {
		return resultApprovalPending
	}
	if github.IsViewerApproved(pr) {
		return resultAlreadyApproved
	}
	return ""
}

// approvalSkipReason picks the flash text for a set of skipped targets.
func (m tuiModel) approvalSkipReason(skipped []targetPR) string {
	for _, t := range skipped {
		if m.approvalBlockReason(github.MakePRKey(t.pr), t.pr) == resultApprovalPending {
			return resultApprovalPending
		}
	}
	return resultAlreadyApproved
}

// isApprovable reports whether the viewer may approve pr at all (ignoring
// whether they already have).
func (m tuiModel) isApprovable(pr github.PullRequest) bool {
	state := strings.ToLower(pr.State)
	return !m.isCurrentUserPR(pr) && !pr.IsDraft && state != constant.ValueMerged &&
		state != constant.ValueClosed
}

func submitApproval(
	a *action.Runner,
	pr github.PullRequest,
	comparison *action.DiffComparison,
) approvalResult {
	outcome, err := a.ApprovePRAt(pr, comparison)
	return approvalResult{
		key:     github.MakePRKey(pr),
		head:    comparison.Head.SHA,
		outcome: outcome,
		err:     err,
	}
}

// approveCmd approves a single PR in the background.
func approveCmd(actions *action.Runner, t targetPR, revision *reviewedRevision) tea.Cmd {
	return func() tea.Msg {
		approval := revision.approve(actions, t.pr)
		return actionMsg{
			index:     t.index,
			key:       github.MakePRKey(t.pr),
			ref:       t.pr.Ref(),
			url:       t.pr.URL,
			action:    tuiActionApproved,
			outcome:   approval.outcome,
			approvals: []approvalResult{approval},
			navigated: true,
			err:       approval.err,
		}
	}
}

// approveTargetsCmd approves one PR or a batch in the background.
func approveTargetsCmd(
	actions *action.Runner,
	targets []targetPR,
	revision *reviewedRevision,
) tea.Cmd {
	if len(targets) == 1 {
		return approveCmd(actions, targets[0], revision)
	}
	batch := make([]targetPR, len(targets))
	copy(batch, targets)
	return func() tea.Msg {
		var mu sync.Mutex
		approvals := make([]approvalResult, 0, len(batch))
		msg := runBatchAction(actions, batch, tuiActionApproved,
			func(a *action.Runner, pr github.PullRequest) error {
				approval := revision.approve(a, pr)
				mu.Lock()
				approvals = append(approvals, approval)
				mu.Unlock()
				return approval.err
			})
		msg.approvals = approvals
		return msg
	}
}

// approveAndMerge keeps the approval outcome separate from the merge outcome.
func approveAndMerge(
	actions *action.Runner,
	pr github.PullRequest,
	revision *reviewedRevision,
) (string, approvalResult, error) {
	comparison, err := revision.resolve(actions, pr)
	if err != nil {
		return "", approvalResult{key: github.MakePRKey(pr), err: err}, err
	}
	approval := submitApproval(actions, pr, comparison)
	if approval.err != nil {
		return "", approval, approval.err
	}
	owner, repo := github.OwnerRepo(pr)
	result, err := actions.MergeOrAutomergeAt(owner, repo, pr, comparison)
	return result, approval, err
}

func approveMergeTargetsCmd(
	actions *action.Runner,
	targets []targetPR,
	revision *reviewedRevision,
) tea.Cmd {
	if len(targets) == 1 {
		t := targets[0]
		return func() tea.Msg {
			result, approval, err := approveAndMerge(actions, t.pr, revision)
			action := parseMergeResult(result)
			if approval.err != nil {
				action = tuiActionApproved
			}
			return actionMsg{
				index:     t.index,
				key:       github.MakePRKey(t.pr),
				ref:       t.pr.Ref(),
				url:       t.pr.URL,
				action:    action,
				outcome:   approval.outcome,
				approvals: []approvalResult{approval},
				navigated: true,
				err:       err,
			}
		}
	}
	batch := append([]targetPR(nil), targets...)
	return func() tea.Msg {
		return runMergeBatch(actions, batch, true)
	}
}

func targetKeys(targets []targetPR) []github.PRKey {
	keys := make([]github.PRKey, len(targets))
	for i, t := range targets {
		keys[i] = github.MakePRKey(t.pr)
	}
	return keys
}

// flashApprovalBlocked reports targets that were skipped because they are
// already approved or awaiting approval.
func flashApprovalBlocked(m *tuiModel, reason string, skipped []targetPR) tea.Cmd {
	if len(skipped) == 1 {
		return flashResult(m, reason, skipped[0].pr.Ref(), skipped[0].pr.URL, false)
	}
	return flashResult(m, reason, fmt.Sprintf("%d PRs", len(skipped)), "", false)
}
