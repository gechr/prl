package main

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	xslices "github.com/gechr/x/slices"
)

// fetchDiffCmd shares a single outstanding read per PR across review queues.
func (m *tuiModel) fetchDiffCmd(key prKey) tea.Cmd {
	idx := m.resolveIndex(key, -1)
	if idx < 0 || m.diffInFlight[key] {
		return nil
	}
	if m.diffInFlight == nil {
		m.diffInFlight = make(prKeys)
	}
	m.diffInFlight[key] = true
	pr := m.rows[idx].Item.PR
	actions := m.actions
	headGen := m.diffHeadGen[key]
	cfg := m.diffConfig()
	palette, _ := cfg.palette()
	cached := m.diffCache[key]
	return m.trackRead(func() tea.Msg {
		owner, repo := prOwnerRepo(pr)
		raw, comparison, err := actions.fetchDiff(
			owner,
			repo,
			pr.Number,
			cfg.reviewCommentsEnabled(),
		)
		msg := diffFetchedMsg{
			headGen:          headGen,
			baseRef:          pr.BaseRefName,
			updatedAt:        pr.UpdatedAt,
			index:            idx,
			key:              key,
			diff:             raw,
			headSHA:          comparison.Head.SHA,
			base:             comparison.Base,
			requestedHeadSHA: pr.HeadSHA,
			err:              err,
		}
		if err == nil {
			msg.patchDigest = hashString(raw)
			if raw == cached.diff && cached.patch != nil {
				msg.patch = cached.patch
			} else {
				msg.patch = palette.parse(raw, pr.URL)
			}
			if msg.patch == nil {
				msg.diff = ansi.Strip(raw)
			}
		}
		return msg
	})
}

// Include folded stack members and use the command-line order for named PRs.
func (m *tuiModel) startInDiff() bool {
	var refs []prRef
	if m.params != nil {
		refs = m.params.PRRefs
	} else {
		// Resumed sessions can open from cached rows before rebuilding the search.
		refs, _ = parsePRRefs(m.cli.Query)
	}
	keys := m.startupDiffKeys(refs)
	if len(keys) == 0 {
		return false
	}
	m.view = tuiViewDiff
	m.initCmd = tea.Batch(m.initCmd, m.openDiffQueue(keys))
	return true
}

func (m tuiModel) startupDiffKeys(refs []prRef) []prKey {
	filter := m.displayFilter()
	byRef := make(map[string]prKey, len(refs))
	var keys []prKey
	for i, row := range m.rows {
		if m.rowHiddenBy(filter, i) {
			continue
		}
		key := makePRKey(row.Item.PR)
		if len(refs) == 0 {
			keys = append(keys, key)
			continue
		}
		ref := cmp.Or(row.Item.PR.requestedRef, string(key))
		byRef[strings.ToLower(ref)] = key
	}
	if len(refs) == 0 {
		return keys
	}
	for _, ref := range refs {
		if key, ok := byRef[strings.ToLower(ref.String())]; ok {
			keys = append(keys, key)
		}
	}
	return xslices.Unique(keys)
}

func (m *tuiModel) openDiffQueue(keys []prKey) tea.Cmd {
	m.clearDiffState()
	if len(keys) > 1 {
		m.diffQueue = keys[1:]
		m.diffQueueTotal = len(keys)
	}
	return m.openDiff(keys[0], 0)
}

// Revisits show the last viewed diff while revalidating it. A speculative
// prefetch must still match the known head before it is shown for the first time.
func (m *tuiModel) openDiff(key prKey, from fx.Direction) tea.Cmd {
	pr := m.prForKey(key)
	if pr == nil {
		return nil
	}
	if cached, ok := m.diffCache[key]; ok && (cached.visited || m.diffCurrent(*pr, cached)) {
		show := m.showDiff(cached, from)
		return tea.Batch(show, m.refreshCachedDiff(key))
	}
	m.diffAwaitKey, m.diffAwaitFrom = key, from
	m.diffLoading = true
	flashPending(m, statusDiffing, pr)
	return m.fetchDiffCmd(key)
}

func (m tuiModel) diffCurrent(pr PullRequest, cached diffFetchedMsg) bool {
	if cached.headGen != m.diffHeadGen[cached.key] || pr.BaseRefName != cached.baseRef {
		return false
	}
	if pr.HeadSHA == "" {
		return cached.updatedAt.Equal(pr.UpdatedAt)
	}
	return pr.HeadSHA == cached.requestedHeadSHA || pr.HeadSHA == cached.headSHA
}

func (m *tuiModel) refreshCachedDiff(key prKey) tea.Cmd {
	pr := m.prForKey(key)
	if pr == nil {
		return nil
	}
	if cached, ok := m.diffCache[key]; ok && m.diffCurrent(*pr, cached) &&
		m.reviewReadFresh(key, cached.fetchedAt) {
		return nil
	}
	return m.fetchDiffCmd(key)
}

// showDiff switches the view to a fetched diff, then refreshes the PR's status
// and prefetches the next queued diff.
func (m *tuiModel) showDiff(msg diffFetchedMsg, from fx.Direction) tea.Cmd {
	m.diffLoading = false
	m.diffAwaitKey, m.diffAwaitFrom = "", 0
	idx := m.resolveIndex(msg.key, msg.index)
	if idx < 0 {
		m.clearToast()
		return m.resumeOpenReview() // PR no longer in list
	}
	m.refreshTerminalSize()
	var slide tea.Cmd
	if m.view == tuiViewDiff && m.diffKey != msg.key {
		m.closeInlineEditor(true)
		slide = m.startPRSlide(from, m.diffView)
	}
	if m.view == tuiViewDetail {
		m.stopDetailRefresh(true)
	}
	msg.visited = true
	m.diffCache[msg.key] = msg
	m.diffKey = msg.key
	m.diffQueuePos = m.diffQueueTotal - len(m.diffQueue)
	m.setDiffContent(msg)
	m.diffView.setOffset(0)
	m.view = tuiViewDiff
	m.clearToast()
	return tea.Batch(slide, m.statusCmd(msg.key), m.prefetchNext(), m.refreshThreads())
}

func (m *tuiModel) setDiffContent(msg diffFetchedMsg) {
	m.contentRevision++
	m.diff, m.patch = msg.diff, msg.patch
	m.syncDiffView()
}

// prefetchNext starts fetching the next queued diff unless it is already
// cached or in flight.
func (m *tuiModel) prefetchNext() tea.Cmd {
	for _, key := range m.diffQueue {
		if m.resolveIndex(key, -1) < 0 {
			continue
		}
		return m.refreshCachedDiff(key)
	}
	return nil
}

// handleDiffFetched routes a fetched diff: the one the view is waiting for is
// shown, anything else is kept for later.
func (m tuiModel) handleDiffFetched(msg diffFetchedMsg) (tea.Model, tea.Cmd) {
	delete(m.diffInFlight, msg.key)
	pr := m.prForKey(msg.key)
	awaited := msg.key == m.diffAwaitKey
	visible := m.view == tuiViewDiff && msg.key == m.diffKey
	if pr != nil && !m.diffCurrent(*pr, msg) {
		if awaited || (visible && !m.diffLoading) {
			cmd := m.fetchDiffCmd(msg.key)
			return m, cmd
		}
		return m, nil
	}
	if msg.err == nil && pr != nil {
		if m.diffCache == nil {
			m.diffCache = make(map[prKey]diffFetchedMsg)
		}
		msg.fetchedAt = time.Now()
		msg.visited = visible || m.diffCache[msg.key].visited
		m.invalidateRetargetedThreads(msg)
		m.diffCache[msg.key] = msg
		if visible && !awaited {
			m.refreshVisibleDiff(msg)
			if !m.diffLoading {
				cmd := m.refreshThreads()
				return m, cmd
			}
		}
	}
	if !awaited {
		if visible && !m.diffLoading && msg.err != nil {
			return m, flashResult(&m, "Diff refresh failed:", msg.err.Error(), "", true)
		}
		return m, nil
	}
	starting := m.view == tuiViewDiff && m.diffKey == ""
	if starting && pr == nil && msg.err == nil {
		msg.err = fmt.Errorf("pull request is no longer in the results")
	}
	from := m.diffAwaitFrom
	m.diffLoading = false
	m.diffAwaitKey, m.diffAwaitFrom = "", 0
	if msg.err != nil {
		// Skip to next in queue if available, opening it first so its pending
		// toast cannot replace the error.
		advanced, nextCmd := advanceDiffQueue(&m, 0)
		flashCmd := flashResult(&m, "Diff failed:", fmt.Sprintf("%v", msg.err), "", true)
		if advanced {
			return m, tea.Batch(flashCmd, nextCmd)
		}
		if starting {
			if !m.cli.diffOnly() {
				return m, tea.Batch(flashCmd, m.exitDiffView())
			}
			m.exitErr = fmt.Errorf("opening diff for %s: %w", msg.key, msg.err)
			return m, m.quit()
		}
		return m, tea.Batch(flashCmd, m.resumeOpenReview())
	}
	return m, m.showDiff(msg, from)
}

func (m *tuiModel) refreshVisibleDiff(msg diffFetchedMsg) {
	if e := m.inline; e != nil && e.target.thread == "" && !e.target.matchesDiff(msg) {
		// Keep the original lines behind the draft until its author can reselect.
		e.err = errInlineHeadChanged.Error()
		return
	}
	if m.inline != nil && msg.patch == nil {
		// Keep a reply visible even when a retarget leaves no native patch.
		return
	}
	m.setDiffContent(msg)
}

// advanceDiffQueue pops the next PR from the diff queue and opens it. It
// returns false when the queue is exhausted.
func advanceDiffQueue(m *tuiModel, from fx.Direction) (bool, tea.Cmd) {
	for len(m.diffQueue) > 0 {
		key := m.diffQueue[0]
		m.diffQueue = m.diffQueue[1:]
		if m.resolveIndex(key, -1) < 0 {
			continue
		}
		return true, m.openDiff(key, from)
	}
	return false, nil
}

// advanceDiff moves to the next queued diff, recording the current one in
// history so it can be revisited.
func (m *tuiModel) advanceDiff(from fx.Direction) (bool, tea.Cmd) {
	outgoing := m.diffKey
	advanced, cmd := advanceDiffQueue(m, from)
	if advanced && outgoing != "" {
		m.diffHistory = append(m.diffHistory, outgoing)
	}
	return advanced, cmd
}

// advanceOrExitDiff moves to the next queued diff, or back to the list when
// the queue is exhausted.
func (m *tuiModel) advanceOrExitDiff() tea.Cmd {
	if advanced, cmd := m.advanceDiff(0); advanced {
		return cmd
	}
	return m.exitDiffView()
}
