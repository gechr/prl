package main

import (
	"reflect"
	"slices"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
)

type threadSnapshot struct {
	threadFolds

	head    string
	threads []diff.Thread
}

func (s *threadSnapshot) allCollapsed() bool {
	return !slices.ContainsFunc(s.threads, func(t diff.Thread) bool {
		return !s.collapsed(t.ID, t.Resolved)
	})
}

func (s *threadSnapshot) withoutComment(req deleteCommentRequest) *threadSnapshot {
	for i, thread := range s.threads {
		if thread.ID != req.thread {
			continue
		}
		j := slices.IndexFunc(thread.Comments, func(c diff.Comment) bool { return c.ID == req.id })
		if j < 0 {
			break
		}
		next := *s
		next.threads = slices.Clone(s.threads)
		if len(thread.Comments) == 1 {
			next.threads = slices.Delete(next.threads, i, i+1)
		} else {
			thread.Comments = slices.Delete(slices.Clone(thread.Comments), j, j+1)
			if thread.RootID == req.id {
				// Wait for GitHub to report the new reply target.
				thread.RootID, thread.CanReply = 0, false
			}
			next.threads[i] = thread
		}
		return &next
	}
	return s
}

type threadCacheEntry struct {
	snapshot      *threadSnapshot
	readAt        time.Time
	requestedHead string
	loading       bool
	gen           int
}

type inlineThreadsMsg struct {
	key           github.PRKey
	head          string
	requestedHead string
	gen           int
	threads       []diff.Thread
	err           error
}

type deleteCommentRequest struct {
	key    github.PRKey
	thread string
	id     int64
}

type deleteCommentResult struct {
	deleteCommentRequest

	err error
}

type threadResolutionRequest struct {
	key      github.PRKey
	thread   string
	resolved bool
}

type threadResolutionResult struct {
	threadResolutionRequest

	canChange bool
	err       error
}

func (m *tuiModel) toggleThreadFold(id string) tea.Cmd {
	s := m.threadSnapshot(m.diffKey)
	if s == nil || m.diffView == nil || m.diffView.threads != s || m.diffLoading {
		return nil
	}
	var collapse bool
	if id == "" {
		collapse = !s.allCollapsed()
	} else {
		thread := m.findThread(id)
		if thread == nil {
			return nil
		}
		collapse = !s.collapsed(id, thread.Resolved)
	}
	var notice tea.Cmd
	if id != "" && m.inline != nil && m.inline.target.thread == id {
		if m.inline.sending {
			return nil
		}
		notice = m.dismissInlineEditor(true)
		collapse = true
	}
	next := *s
	next.threadFolds = s.withFold(id, collapse)
	m.threadCache[m.diffKey].snapshot = &next
	m.syncDiffView()
	if err := m.saveThreadFold(m.diffKey, id, collapse); err != nil && notice == nil {
		notice = tuiFlashMessage(m, "Could not save thread folds: "+err.Error(), true)
	}
	return notice
}

func (m *tuiModel) invalidateRetargetedThreads(d diffFetchedMsg) {
	previous := m.diffCache[d.key]
	if entry := m.threadCache[d.key]; entry != nil &&
		(previous.base.Ref != d.base.Ref || previous.patchDigest != d.patchDigest) {
		m.invalidateThreads(d.key)
		entry.snapshot = nil
	}
}

func (m tuiModel) threadSnapshot(key github.PRKey) *threadSnapshot {
	entry := m.threadCache[key]
	if entry != nil && entry.snapshot != nil && len(entry.snapshot.threads) > 0 &&
		entry.snapshot.head == m.diffCache[key].headSHA {
		return entry.snapshot
	}
	return nil
}

func (m tuiModel) currentThreads(key github.PRKey) []diff.Thread {
	if snapshot := m.threadSnapshot(key); snapshot != nil {
		return snapshot.threads
	}
	return nil
}

func (m tuiModel) findThread(id string) *diff.Thread {
	for i, t := range m.currentThreads(m.diffKey) {
		if t.ID == id {
			return &m.threadCache[m.diffKey].snapshot.threads[i]
		}
	}
	return nil
}

func (m *tuiModel) invalidateThreads(key github.PRKey) {
	if entry := m.threadCache[key]; entry != nil {
		entry.gen++
		entry.readAt = time.Time{}
	}
}

func (m tuiModel) canReplyTo(id string) bool {
	t := m.findThread(id)
	return t != nil && t.CanReply
}

func (m tuiModel) replyRoot(target inlineTarget) int64 {
	entry := m.threadCache[target.key]
	if entry == nil || entry.snapshot == nil ||
		entry.snapshot.head != m.diffCache[target.key].headSHA {
		// A restored draft can be opened before the thread list arrives.
		return target.rootID
	}
	for _, thread := range entry.snapshot.threads {
		if thread.ID == target.thread && thread.CanReply {
			return thread.RootID
		}
	}
	return 0
}

func (m *tuiModel) refreshThreads() tea.Cmd {
	if m.view != tuiViewDiff || !m.inlineAvailable() || m.actions.GQL == nil || m.reviewOutdated() {
		return nil
	}
	key := m.diffKey
	pr := m.prForKey(key)
	if pr == nil {
		return nil
	}
	if m.threadCache == nil {
		m.threadCache = make(map[github.PRKey]*threadCacheEntry)
	}
	entry := m.threadCache[key]
	if entry == nil {
		entry = &threadCacheEntry{}
		m.threadCache[key] = entry
	}
	head := m.diffCache[key].headSHA
	if entry.loading || (head == entry.requestedHead && m.reviewReadFresh(key, entry.readAt)) {
		return nil
	}
	entry.loading = true
	actions, pull, gen := m.actions, *pr, entry.gen
	return m.trackRead(func() tea.Msg {
		threads, remoteHead, err := actions.FetchThreads(pull)
		return inlineThreadsMsg{
			key:           key,
			requestedHead: head,
			gen:           gen,
			threads:       threads,
			head:          remoteHead,
			err:           err,
		}
	})
}

func (m *tuiModel) receiveThreads(msg inlineThreadsMsg) tea.Cmd {
	entry := m.threadCache[msg.key]
	if entry == nil {
		return nil
	}
	entry.loading = false
	active := m.view == tuiViewDiff && m.diffKey == msg.key && !m.diffLoading
	if entry.gen != msg.gen || m.diffCache[msg.key].headSHA != msg.requestedHead {
		if active {
			return m.refreshThreads()
		}
		return nil
	}
	if msg.err != nil {
		if active {
			return tuiFlashMessage(m, "Could not load review threads: "+msg.err.Error(), true)
		}
		return nil
	}
	entry.readAt, entry.requestedHead = time.Now(), msg.requestedHead
	if entry.snapshot == nil || entry.snapshot.head != msg.head ||
		!reflect.DeepEqual(entry.snapshot.threads, msg.threads) {
		next := &threadSnapshot{head: msg.head, threads: msg.threads}
		if entry.snapshot != nil {
			next.threadFolds = entry.snapshot.threadFolds
		} else {
			next.threadFolds = m.loadThreadFolds(msg.key)
		}
		entry.snapshot = next
	}
	if msg.head != msg.requestedHead {
		m.invalidateDiffHead(msg.key)
		if active {
			return m.refreshCachedDiff(msg.key)
		}
		return nil
	}
	if active {
		if e := m.inline; e != nil && e.target.commentID != 0 && e.original == nil {
			m.bindInlineEdit(e, false)
		}
		m.syncDiffView()
	}
	return nil
}

func (m *tuiModel) bindInlineEdit(e *inlineComposer, prefill bool) {
	entry := m.threadCache[e.target.key]
	if entry == nil || entry.snapshot == nil ||
		entry.snapshot.head != m.diffCache[e.target.key].headSHA {
		return
	}
	var comment *diff.Comment
	if thread := m.findThread(e.target.thread); thread != nil {
		comment = thread.Comment(e.target.commentID)
	}
	if comment == nil || !comment.CanEdit {
		e.err = inlineEditUnavailable
		return
	}
	// The textarea normalizes input, including tabs and carriage returns.
	// Compare drafts against the text it loaded, and use the raw body to detect remote changes.
	e.original = comment
	if prefill {
		e.input.SetValue(comment.Body)
		e.originalText = e.input.Value()
	} else {
		input := textarea.New()
		input.MaxHeight = 0
		input.SetValue(comment.Body)
		e.originalText = input.Value()
	}
	if e.err == inlineEditUnavailable {
		e.err = ""
	}
}

func (m *tuiModel) updateCachedComment(target inlineTarget, body string) {
	snapshot := m.threadSnapshot(target.key)
	if snapshot == nil {
		return
	}
	for i, thread := range snapshot.threads {
		if thread.ID != target.thread {
			continue
		}
		thread.Comments = slices.Clone(thread.Comments)
		if comment := thread.Comment(target.commentID); comment != nil {
			comment.Body = body
			next := *snapshot
			next.threads = slices.Clone(snapshot.threads)
			next.threads[i] = thread
			m.threadCache[target.key].snapshot = &next
		}
		return
	}
}

func (m *tuiModel) confirmDeleteComment(req deleteCommentRequest) {
	if m.view != tuiViewDiff || m.diffKey != req.key || !m.inlineAvailable() ||
		m.confirmUsesDialog() || m.help != nil || m.deletingComments[req.id] {
		return
	}
	edit := inlineTarget{key: req.key, commentID: req.id}
	if (m.inline != nil && m.inline.target.commentID == req.id) ||
		m.inlinePosts[edit.fileName()] != nil {
		return
	}
	thread := m.findThread(req.thread)
	pr := m.prForKey(req.key)
	if pr == nil || thread == nil ||
		!slices.ContainsFunc(thread.Comments, func(c diff.Comment) bool {
			return c.ID == req.id && c.CanDelete
		}) {
		return
	}
	actions, pull := m.actions, *pr
	m.confirmAction = tuiActionDeleteComment
	m.confirmPrompt = "Are you sure you want to delete this comment?"
	m.confirmOnAccept = func(m *tuiModel) {
		if m.deletingComments == nil {
			m.deletingComments = make(map[int64]bool)
		}
		m.deletingComments[req.id] = true
	}
	m.confirmCmd = func() tea.Msg {
		return deleteCommentResult{
			deleteCommentRequest: req,
			err:                  actions.DeleteInlineComment(pull, req.id),
		}
	}
}

func (m *tuiModel) finishDeleteComment(msg deleteCommentResult) tea.Cmd {
	delete(m.deletingComments, msg.id)
	m.invalidateThreads(msg.key)
	if msg.err != nil {
		return tea.Batch(
			tuiFlashMessage(m, "Could not delete comment: "+msg.err.Error(), true),
			m.refreshThreads(),
		)
	}
	var cleanupErr error
	for target, draft := range m.inlineDrafts {
		if target.key == msg.key && target.commentID == msg.id {
			cleanupErr = m.writeInlineDraft(target, draft.saved, "")
			if cleanupErr == nil {
				delete(m.inlineDrafts, target)
				m.inlineDraftGen++
			}
			break
		}
	}
	m.markPRChanged(msg.key)
	if snapshot := m.threadSnapshot(msg.key); snapshot != nil {
		m.threadCache[msg.key].snapshot = snapshot.withoutComment(msg.deleteCommentRequest)
	}
	if m.view == tuiViewDiff && m.diffKey == msg.key {
		m.syncDiffView()
	}
	status := "Comment deleted"
	if cleanupErr != nil {
		status += " (saved draft could not be cleared)"
	}
	return tea.Batch(tuiFlashMessage(m, status, cleanupErr != nil), m.refreshThreads())
}

func (m *tuiModel) setThreadResolution(req threadResolutionRequest) tea.Cmd {
	if m.view != tuiViewDiff || m.diffKey != req.key || !m.inlineAvailable() ||
		m.actions.GQL == nil ||
		m.confirmUsesDialog() ||
		m.help != nil ||
		m.resolvingThreads[req.thread] {
		return nil
	}
	thread := m.findThread(req.thread)
	if thread == nil || !thread.CanChangeResolution || thread.Resolved == req.resolved {
		return nil
	}
	if m.resolvingThreads == nil {
		m.resolvingThreads = make(map[string]bool)
	}
	m.resolvingThreads[req.thread] = true
	actions := m.actions
	return m.trackAction(func() tea.Msg {
		node, err := actions.SetThreadResolution(req.thread, req.resolved)
		return threadResolutionResult{
			threadResolutionRequest: req,
			canChange:               node.CanChangeResolution(),
			err:                     err,
		}
	})
}

func (m *tuiModel) finishThreadResolution(msg threadResolutionResult) tea.Cmd {
	delete(m.resolvingThreads, msg.thread)
	m.invalidateThreads(msg.key)
	if msg.err != nil {
		return tea.Batch(
			tuiFlashMessage(m, "Could not update review thread: "+msg.err.Error(), true),
			m.refreshThreads(),
		)
	}
	m.markPRChanged(msg.key)
	if snapshot := m.threadSnapshot(msg.key); snapshot != nil {
		for i, t := range snapshot.threads {
			if t.ID == msg.thread {
				next := *snapshot
				next.threads = slices.Clone(snapshot.threads)
				next.threads[i].Resolved = msg.resolved
				next.threads[i].CanChangeResolution = msg.canChange
				m.threadCache[msg.key].snapshot = &next
				break
			}
		}
	}
	if m.view == tuiViewDiff && m.diffKey == msg.key {
		m.syncDiffView()
	}
	return m.refreshThreads()
}
