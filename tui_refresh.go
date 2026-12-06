package main

import (
	"errors"
	"maps"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
)

// changedPRsMsg carries a batch of individual PR reads after actions or stream events.
type changedPRsMsg struct {
	items    []render.PRRowModel
	events   event.Changes
	gens     map[github.PRKey]int
	queryGen int
	err      error
}

type eventAttachMsg struct{ gen int }

type eventListReadTickMsg struct{}

// Required loads (initial data, options and recovery) must finish even when
// automatic refresh is disabled. Only periodic reads may be superseded.
func (m *tuiModel) startPeriodicRefresh() tea.Cmd {
	cmd := m.startRefreshWithPolicy(false, m.refreshPolicy())
	m.refreshCancellable = true
	return cmd
}

// recordChangedPRs runs before action handling, which may leave the review view.
// A rejected review precondition also needs a direct read before retrying.
func (m *tuiModel) recordChangedPRs(msg tea.Msg) {
	var approvals []approvalResult
	var failures []batchResult
	changed := make(github.PRKeys)
	switch msg := msg.(type) {
	case actionDoneMsg:
		m.recordChangedPRs(msg.msg)
		return
	case actionMsg:
		approvals = msg.approvals
		_, hint := errors.AsType[*action.HintError](msg.err)
		_, kept := errors.AsType[*action.BranchKeptError](msg.err)
		if msg.err != nil && !hint && !kept {
			failures = []batchResult{{key: msg.key, err: msg.err}}
		} else if msg.action != tuiActionOpened &&
			(msg.action != tuiActionApproved || msg.outcome == action.ApprovePosted) {
			changed[msg.key] = true
			if msg.action == tuiActionBranchUpdated {
				m.invalidateDiffHead(msg.key)
			}
		}
	case batchActionMsg:
		approvals, failures = msg.approvals, msg.failures
		if msg.action != tuiActionOpened && msg.action != tuiActionApproved &&
			msg.action != tuiActionUnapproved {
			for _, key := range msg.keys {
				changed[key] = true
				if msg.action == tuiActionBranchUpdated {
					m.invalidateDiffHead(key)
				}
			}
		}
	default:
		return
	}
	for _, approval := range approvals {
		if approval.err == nil && approval.outcome == action.ApprovePosted {
			changed[approval.key] = true
		}
	}
	for _, failure := range failures {
		if errors.Is(failure.err, action.ErrReviewChanged) {
			changed[failure.key] = true
			m.invalidateDiffHead(failure.key)
			delete(m.diffStatus, failure.key)
		}
	}
	for key := range changed {
		m.markPRChanged(key)
	}
}

func (m *tuiModel) markPRChanged(key github.PRKey) {
	if m.itemForKey(key) == nil {
		return
	}
	if m.changedPRs == nil {
		m.changedPRs = make(github.PRKeys)
	}
	m.changedPRs[key] = true
	m.bumpPRGeneration(key)
	// In-flight list reads and cache writes predate this mutation.
	m.invalidatePRMetadata(github.PRKeys{key: true})
	if m.refreshing && m.refreshCancellable {
		m.queryGen++
		m.refreshing = false
		m.showRefreshStatus = false
	}
}

func (m *tuiModel) bumpPRGeneration(key github.PRKey) {
	if m.prChangeGen == nil {
		m.prChangeGen = make(map[github.PRKey]int)
	}
	m.prChangeGen[key]++
}

// refreshChangedPRs waits until review ends. Late action completions use the
// same path once the list is visible, even with automatic refresh disabled.
func (m *tuiModel) refreshChangedPRs() tea.Cmd {
	if m.view != tuiViewList || m.refreshing || m.changedRefreshInFlight ||
		len(m.changedPRs) == 0 ||
		m.gql == nil {
		return nil
	}
	var refs []github.Ref
	gens := make(map[github.PRKey]int)
	for _, item := range m.items {
		key := github.MakePRKey(item.PR)
		if !m.changedPRs[key] {
			continue
		}
		owner, repo := github.OwnerRepo(item.PR)
		refs = append(refs, github.Ref{Owner: owner, Repo: repo, Number: item.PR.Number})
		gens[key] = m.prChangeGen[key]
	}
	clear(m.changedPRs)
	if len(refs) == 0 {
		return nil
	}
	m.changedRefreshInFlight = true
	gql, resolver := m.gql, m.resolver
	ownerFilter := render.SingleOwner(m.cli.Owner.Values)
	queryGen := m.queryGen
	return func() tea.Msg {
		msg := changedPRsMsg{gens: gens, queryGen: queryGen}
		prs, err := search.FetchPRsByRef(gql, refs)
		if err == nil {
			_, err = search.HydrateMetadata(gql, prs, search.MetadataRequest{
				Automerge: true, MergeStatus: true, ViewerApproval: true,
			})
		}
		msg.err = err
		if err == nil {
			msg.items = render.BuildPRRowModels(prs, ownerFilter, resolver)
		}
		return msg
	}
}

func (m *tuiModel) requeueEvents(events event.Changes) {
	if m.pendingEvents == nil {
		m.pendingEvents = make(event.Changes)
	}
	for key, scope := range events {
		m.pendingEvents[key] |= scope
	}
}

func (m *tuiModel) applyChangedPRs(msg changedPRsMsg) tea.Cmd {
	m.changedRefreshInFlight = false
	m.readingEvents = nil
	if msg.queryGen != m.queryGen {
		if msg.events != nil {
			// The newer search may fail or use cached metadata. Reconcile the
			// affected rows that are still present once it finishes.
			m.requeueEvents(msg.events)
			return nil
		}
		// Options or another list query changed while this read was running.
		for key := range msg.gens {
			m.changedPRs[key] = true
		}
		return nil
	}
	if msg.err != nil {
		if delay := event.ReadRetryDelay(msg.err); msg.events != nil && delay > 0 {
			m.requeueEvents(msg.events)
			m.nextEventListRead = time.Now().Add(delay)
		}
		return tea.Batch(
			tuiFlashMessage(m, "PR refresh failed: "+msg.err.Error(), true),
			m.scheduleMembershipCheck(),
		)
	}
	for _, item := range msg.items {
		key := github.MakePRKey(item.PR)
		if msg.gens[key] != m.prChangeGen[key] {
			continue // a later mutation already queued an authoritative read
		}
		if msg.events != nil && m.pendingEvents[key] != 0 {
			m.pendingEvents[key] |= msg.events[key]
			continue // fetch all affected fields after the newer notification
		}
		pr := m.confirmed.get(key)
		display := m.itemForKey(key)
		if pr == nil || display == nil {
			continue
		}
		if msg.events != nil && msg.events[key]&event.ScopeReviews == 0 {
			// Status-only reads carry the viewer fields captured when the read began.
			sameHead := item.PR.HeadSHA == pr.HeadSHA
			item.PR.ViewerApproved = sameHead && pr.ViewerApproved
			item.PR.ViewerApprovalLoaded = sameHead && pr.ViewerApprovalLoaded
			item.PR.ViewerIsAuthor = pr.ViewerIsAuthor
			if !sameHead {
				m.requeueEvents(event.Changes{key: event.ScopeReviews})
			}
		}
		// Targeted reads use the canonical repository, even when the user named a redirect.
		item.PR.RequestedRef = pr.RequestedRef
		m.recordDirectLifecycle(key, item.PR)
		*display = item
		*pr = item.PR
		m.projectPR(key)
		m.reconcileVisibility(key)
		m.metadataCache.Store(item.PR, search.MetadataRequest{
			MergeStatus:    true,
			ViewerApproval: msg.events == nil || msg.events[key]&event.ScopeReviews != 0,
			Automerge:      msg.events != nil,
		}, search.NewTimelineActors())
		if msg.events != nil {
			if msg.events[key]&event.ScopeReviews != 0 && item.PR.ViewerApprovalLoaded {
				if m.diffStatus == nil {
					m.diffStatus = make(map[github.PRKey]reviewStamp)
				}
				m.diffStatus[key] = reviewStamp{
					reviewVersion: m.reviewVersion(display.PR),
					fetchedAt:     time.Now(),
				}
			}
			m.eventStreams.FollowUpHead(item.PR, msg.events[key])
		}
	}
	m.rerenderList()
	m.saveSnapshot()
	return m.scheduleMembershipCheck()
}

// rerenderList rebuilds cells and styles as well as row data, retaining the
// cursor and selections by PR identity when sorting changes the row order.
func (m *tuiModel) rerenderList() {
	if len(m.items) == 0 || m.p == nil || m.cli == nil {
		return
	}
	header, rows, widths := m.rerender()
	*m = m.reindexRows(m.rows, rows)
	m.header, m.colWidths = header, widths
}

// A targeted read must not postpone the next full membership check.
func (m *tuiModel) scheduleMembershipCheck() tea.Cmd {
	if !m.autoRefresh {
		return nil
	}
	m.invalidateRefresh()
	delay := refreshDelay(len(m.items), time.Since(m.lastInteraction), m.refreshIntervalOverride())
	remaining := delay - time.Since(m.lastRefreshAt)
	if remaining <= 0 && m.view == tuiViewList && !m.refreshing && m.actionsInFlight == 0 &&
		len(m.changedPRs) == 0 {
		return m.startPeriodicRefresh()
	}
	return scheduleTick(max(0, remaining), refreshTickMsg{id: m.refreshID})
}

func (m *tuiModel) syncVisibleEventStreams(msg tea.Msg) tea.Cmd {
	if m.eventStreams == nil {
		return nil
	}
	if m.height == 0 {
		return nil
	}
	wanted := make(event.Targets)
	// The review queue can extend beyond the list viewport.
	switch m.view {
	case tuiViewDetail:
		if pr := m.prForKey(m.detailKey); pr != nil {
			wanted.Add(*pr)
		}
	case tuiViewDiff:
		if pr := m.prForKey(m.diffKey); pr != nil {
			wanted.Add(*pr)
		}
	case tuiViewList:
	}
	for _, line := range m.viewportLines() {
		if line.row >= 0 && line.header == "" {
			wanted.Add(m.rows[line.row].Item.PR)
		}
		if len(wanted) == event.MaxStreams {
			break
		}
	}
	if m.eventTargets != nil && maps.Equal(m.eventTargets, wanted) {
		if tick, ok := msg.(eventAttachMsg); ok && tick.gen == m.eventAttachGen {
			m.eventStreams.Attach(wanted)
		}
		return nil
	}
	m.eventTargets = wanted
	m.eventAttachGen++
	m.eventStreams.DetachHidden(wanted)
	if len(m.eventStreams.Listeners) == len(wanted) {
		return nil
	}
	return scheduleTick(event.AttachDelay, eventAttachMsg{gen: m.eventAttachGen})
}

func (m *tuiModel) invalidateDiffHead(key github.PRKey) {
	if m.diffHeadGen == nil {
		m.diffHeadGen = make(map[github.PRKey]int)
	}
	m.diffHeadGen[key]++
}

// Invalidate review content as events arrive. Reconcile the visible review
// first and keep other rows queued until the list is visible.
func (m *tuiModel) queueReviewEvents() tea.Cmd {
	changed := m.eventStreams.TakeChanges()
	if len(changed) == 0 {
		return nil
	}
	m.requeueEvents(changed)
	if m.prEventGen == nil {
		m.prEventGen = make(map[github.PRKey]int)
	}
	for key, scope := range changed {
		m.prEventGen[key]++
		if scope&event.ScopeReviews != 0 {
			m.invalidateThreads(key)
		}
		if scope&event.ScopeNewHead != 0 {
			m.invalidateDiffHead(key)
		}
	}
	if changed[m.detailKey] != 0 || changed[m.diffKey] != 0 {
		return m.refreshOpenReview()
	}
	return nil
}

func (m tuiModel) eventReadPending(key github.PRKey) bool {
	return m.pendingEvents[key] != 0 || m.readingEvents[key] != 0 || m.eventStreams.HasPending(key)
}

// Disk snapshots have no live cache entry until the first successful read.
func (m tuiModel) reviewOutdated() bool {
	switch m.view {
	case tuiViewDiff:
		cached, ok := m.diffCache[m.diffKey]
		if !ok {
			return m.resumeRefreshPending || m.diffHeadGen[m.diffKey] != 0
		}
		if !m.diffConfig().ReviewCommentsEnabled() &&
			(cached.requestedHeadSHA == "" || cached.baseRef == "") {
			return true
		}
		pr := m.prForKey(m.diffKey)
		return pr == nil || !m.diffCurrent(*pr, cached)
	case tuiViewDetail:
		cached, ok := m.detailCache[m.detailKey]
		if !ok {
			return m.resumeRefreshPending
		}
		pr := m.prForKey(m.detailKey)
		return pr == nil || cached.reviewVersion != m.reviewVersion(*pr)
	case tuiViewList:
	}
	return false
}

// A failed navigation leaves the previous PR visible. Its refresh may have
// been superseded while the destination was loading.
func (m *tuiModel) resumeOpenReview() tea.Cmd {
	refresh := m.refreshOpenReview()
	if refresh != nil || m.detailInFlight[m.detailKey] {
		return refresh
	}
	return m.scheduleDetailRefresh()
}

func (m *tuiModel) refreshOpenReview() tea.Cmd {
	switch m.view {
	case tuiViewDetail:
		if m.gql != nil && m.eventReadPending(m.detailKey) {
			return nil
		}
		pr := m.prForKey(m.detailKey)
		cached, ok := m.detailCache[m.detailKey]
		if pr != nil && (!ok || !m.reviewFresh(*pr, cached.reviewStamp)) {
			return m.refetchDetail()
		}
	case tuiViewDiff:
		if !m.diffLoading {
			return tea.Batch(
				m.statusCmd(m.diffKey),
				m.refreshCachedDiff(m.diffKey),
				m.refreshThreads(),
			)
		}
	case tuiViewList:
	}
	return nil
}

// Fetch the status fields of notified PRs from their confirmed rows. The list
// query and local actions have priority over stream reads.
func (m *tuiModel) refreshFromEvents() tea.Cmd {
	if len(m.pendingEvents) == 0 || m.refreshing || m.changedRefreshInFlight ||
		m.actionsInFlight > 0 || m.gql == nil {
		return nil
	}
	var reviewKey github.PRKey
	switch m.view {
	case tuiViewDiff:
		reviewKey = m.diffKey
	case tuiViewDetail:
		reviewKey = m.detailKey
	case tuiViewList:
	}
	if m.view != tuiViewList && m.pendingEvents[reviewKey] == 0 {
		return nil
	}
	// Event delivery can precede a list read by the entire time spent in review.
	if delay := time.Until(m.nextEventListRead); delay > 0 {
		if m.eventListReadScheduled {
			return nil
		}
		m.eventListReadScheduled = true
		return scheduleTick(delay, eventListReadTickMsg{})
	}
	changed := m.pendingEvents
	if m.view == tuiViewList {
		m.pendingEvents = nil
	} else {
		// Review actions also need the viewer's latest approval. Fetch it in
		// the same query as lifecycle state for the open review.
		changed = event.Changes{reviewKey: m.pendingEvents[reviewKey] | event.ScopeReviews}
		delete(m.pendingEvents, reviewKey)
	}
	gens := make(map[github.PRKey]int, len(changed))
	for key := range changed {
		gens[key] = m.prChangeGen[key]
	}
	prs := search.EventPRs(m.confirmed.prs, changed)
	if len(prs) == 0 {
		return nil
	}
	m.changedRefreshInFlight = true
	m.readingEvents = changed
	m.nextEventListRead = time.Now().Add(constant.WatchMinInterval)
	gql, resolver := m.gql, m.resolver
	owner := render.SingleOwner(m.cli.Owner.Values)
	gen := m.queryGen
	return func() tea.Msg {
		msg := changedPRsMsg{events: changed, gens: gens, queryGen: gen}
		msg.err = search.RefreshEventFields(
			gql,
			prs,
			changed,
			search.MetadataRequest{Automerge: true, MergeStatus: true, ViewerApproval: true},
		)
		if msg.err == nil {
			msg.items = render.BuildPRRowModels(prs, owner, resolver)
		}
		return msg
	}
}
