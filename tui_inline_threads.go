package main

import (
	"reflect"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/diff"
)

type threadSnapshot struct {
	head    string
	threads []diff.Thread
}

type threadCacheEntry struct {
	snapshot      *threadSnapshot
	readAt        time.Time
	requestedHead string
	loading       bool
	gen           int
}

type inlineThreadsMsg struct {
	key           prKey
	head          string
	requestedHead string
	gen           int
	threads       []diff.Thread
	err           error
}

func (m tuiModel) threadSnapshot(key prKey) *threadSnapshot {
	entry := m.threadCache[key]
	if entry != nil && entry.snapshot != nil && len(entry.snapshot.threads) > 0 &&
		entry.snapshot.head == m.diffCache[key].headSHA {
		return entry.snapshot
	}
	return nil
}

func (m tuiModel) currentThreads(key prKey) []diff.Thread {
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

func (m *tuiModel) invalidateThreads(key prKey) {
	if entry := m.threadCache[key]; entry != nil {
		entry.gen++
		entry.readAt = time.Time{}
	}
}

func (m *tuiModel) refreshThreads() tea.Cmd {
	if m.view != tuiViewDiff || !m.inlineAvailable() || m.actions.gql == nil || m.reviewOutdated() {
		return nil
	}
	key := m.diffKey
	pr := m.prForKey(key)
	if pr == nil {
		return nil
	}
	if m.threadCache == nil {
		m.threadCache = make(map[prKey]*threadCacheEntry)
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
		threads, remoteHead, err := actions.fetchThreads(pull)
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
	entry.readAt, entry.requestedHead = time.Now(), msg.requestedHead
	if msg.err != nil {
		if active {
			return tuiFlashMessage(m, "Could not load review threads: "+msg.err.Error(), true)
		}
		return nil
	}
	if entry.snapshot == nil || entry.snapshot.head != msg.head ||
		!reflect.DeepEqual(entry.snapshot.threads, msg.threads) {
		entry.snapshot = &threadSnapshot{head: msg.head, threads: msg.threads}
	}
	if msg.head != msg.requestedHead {
		m.invalidateDiffHead(msg.key)
		if active {
			return m.refreshCachedDiff(msg.key)
		}
		return nil
	}
	if active {
		m.syncDiffView()
	}
	return nil
}
