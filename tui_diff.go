package main

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"

	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/search"
	xslices "github.com/gechr/x/slices"
)

// fetchDiffCmd shares a single outstanding read per PR across review queues.
func (m *tuiModel) fetchDiffCmd(key github.PRKey) tea.Cmd {
	idx := m.resolveIndex(key, -1)
	if idx < 0 || m.diffInFlight[key] {
		return nil
	}
	if m.diffInFlight == nil {
		m.diffInFlight = make(github.PRKeys)
	}
	m.diffInFlight[key] = true
	pr := m.rows[idx].Item.PR
	actions := m.actions
	headGen := m.diffHeadGen[key]
	cfg := m.diffConfig()
	palette, _ := diffPalette(cfg)
	cached := m.diffCache[key]
	return m.trackRead(func() tea.Msg {
		owner, repo := github.OwnerRepo(pr)
		raw, comparison, err := actions.FetchDiff(
			owner,
			repo,
			pr.Number,
			cfg.ReviewCommentsEnabled(),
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
			msg.patchDigest = search.HashString(raw)
			if raw == cached.diff && cached.patch != nil {
				msg.patch = cached.patch
			} else {
				msg.patch = parsePaletteDiff(palette, raw, pr.URL)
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
	var refs []github.Ref
	if m.params != nil {
		refs = m.params.PRRefs
	} else {
		// Resumed sessions can open from cached rows before rebuilding the search.
		refs, _ = github.ParseRefs(m.cli.Query)
	}
	keys := m.startupDiffKeys(refs)
	if len(keys) == 0 {
		return false
	}
	m.view = tuiViewDiff
	m.initCmd = tea.Batch(m.initCmd, m.openDiffQueue(keys, false))
	return true
}

func (m tuiModel) startupDiffKeys(refs []github.Ref) []github.PRKey {
	filter := m.displayFilter()
	byRef := make(map[string]github.PRKey, len(refs))
	var keys []github.PRKey
	for i, row := range m.rows {
		if m.rowHiddenBy(filter, i) {
			continue
		}
		key := github.MakePRKey(row.Item.PR)
		if len(refs) == 0 {
			keys = append(keys, key)
			continue
		}
		ref := cmp.Or(row.Item.PR.RequestedRef, string(key))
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

func (m *tuiModel) openDiffQueue(keys []github.PRKey, showResult bool) tea.Cmd {
	m.clearDiffState()
	if showResult {
		m.diffOpenCount = len(keys)
	}
	if len(keys) > 1 {
		m.diffQueue = keys[1:]
		m.diffQueueTotal = len(keys)
	}
	return m.openDiff(keys[0], 0)
}

// Revisits show the last viewed diff while revalidating it. A speculative
// prefetch must still match the known head before it is shown for the first time.
func (m *tuiModel) openDiff(key github.PRKey, from fx.Direction) tea.Cmd {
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
	switch {
	case m.diffOpenCount <= 1:
		m.dismissToast(m.diffToast)
		m.diffToast = flashPending(m, statusDiffing, pr)
	case m.diffToast == 0:
		m.diffToast = m.setPendingToast(statusDiffing, diffPRCount(m.diffOpenCount), "")
	}
	return m.fetchDiffCmd(key)
}

func (m *tuiModel) clearDiffLoading() {
	m.dismissToast(m.diffToast)
	m.diffToast = 0
	m.diffOpenCount, m.diffOpenErr = 0, nil
	m.diffLoading = false
	m.diffAwaitKey, m.diffAwaitFrom = "", 0
}

func (m *tuiModel) finishDiffToast(action, ref string, isErr bool) tea.Cmd {
	id := m.diffToast
	m.diffToast = 0
	return m.finishToast(id, m.toastResultText(action, ref, "", isErr), isErr)
}

func (m tuiModel) diffCurrent(pr github.PullRequest, cached diffFetchedMsg) bool {
	if cached.headGen != m.diffHeadGen[cached.key] || pr.BaseRefName != cached.baseRef {
		return false
	}
	if pr.HeadSHA == "" {
		return cached.updatedAt.Equal(pr.UpdatedAt)
	}
	return pr.HeadSHA == cached.requestedHeadSHA || pr.HeadSHA == cached.headSHA
}

func (m *tuiModel) refreshCachedDiff(key github.PRKey) tea.Cmd {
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
	if m.resolveIndex(msg.key, msg.index) < 0 {
		m.clearDiffLoading()
		return m.resumeOpenReview() // PR no longer in list
	}
	var notice tea.Cmd
	switch {
	case m.diffOpenErr != nil:
		notice = m.finishDiffToast("Diff skipped:", m.diffOpenErr.Error(), true)
	case m.diffOpenCount > 1:
		notice = m.finishDiffToast("Reviewing", diffPRCount(m.diffOpenCount), false)
	}
	m.clearDiffLoading()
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
	return tea.Batch(notice, slide, m.statusCmd(msg.key), m.prefetchNext(), m.refreshThreads())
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
			m.diffCache = make(map[github.PRKey]diffFetchedMsg)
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
	if pr == nil && msg.err == nil && (starting || m.diffOpenCount > 0) {
		msg.err = fmt.Errorf("pull request is no longer in the results")
	}
	if msg.err != nil {
		return m.handleDiffOpenError(msg.key, msg.err, starting)
	}
	return m, m.showDiff(msg, m.diffAwaitFrom)
}

func (m tuiModel) handleDiffOpenError(
	key github.PRKey,
	err error,
	starting bool,
) (tea.Model, tea.Cmd) {
	grouped := m.diffOpenCount > 0
	if grouped {
		m.diffOpenErr = errors.Join(m.diffOpenErr, fmt.Errorf("%s: %w", key, err))
	} else {
		m.clearDiffLoading()
	}
	advanced, nextCmd := advanceDiffQueue(&m, 0)
	if grouped && advanced {
		return m, nextCmd
	}
	var flashCmd tea.Cmd
	if grouped {
		flashCmd = m.finishDiffToast("Diff failed:", m.diffOpenErr.Error(), true)
		m.clearDiffLoading()
	} else {
		flashCmd = flashResult(&m, "Diff failed:", err.Error(), "", true)
	}
	switch {
	case advanced:
		return m, tea.Batch(flashCmd, nextCmd)
	case !starting:
		return m, tea.Batch(flashCmd, m.resumeOpenReview())
	case !m.cli.DiffOnly():
		return m, tea.Batch(flashCmd, m.exitDiffView())
	default:
		m.exitErr = fmt.Errorf("opening diff for %s: %w", key, err)
		return m, m.quit()
	}
}

func (m *tuiModel) refreshVisibleDiff(msg diffFetchedMsg) {
	if e := m.inline; e != nil && e.target.thread == "" && !e.target.matchesDiff(msg) {
		// Keep the original lines behind the draft until its author can reselect.
		e.err = action.ErrInlineHeadChanged.Error()
		return
	}
	if m.inline != nil && msg.patch == nil {
		// Keep a reply visible even when a retarget leaves no native patch.
		return
	}
	m.setDiffContent(msg)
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

func diffPRCount(count int) string { return fmt.Sprintf("%d PRs", count) }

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
