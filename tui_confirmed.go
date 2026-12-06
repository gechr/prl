package main

import (
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/render"
)

// confirmedPRList retains search order for disk snapshots and addresses individual updates by key.
// Optimistic approvals are applied only when projecting these values into display rows.
type confirmedPRList struct {
	prs   []github.PullRequest
	index map[github.PRKey]int
}

func newConfirmedPRList(items []render.PRRowModel) confirmedPRList {
	list := confirmedPRList{prs: prItems(items), index: make(map[github.PRKey]int, len(items))}
	for i, pr := range list.prs {
		list.index[github.MakePRKey(pr)] = i
	}
	return list
}

func (l confirmedPRList) get(key github.PRKey) *github.PullRequest {
	i, ok := l.index[key]
	if !ok {
		return nil
	}
	return &l.prs[i]
}

func (m *tuiModel) replaceListItems(items []render.PRRowModel) {
	m.contentRevision++
	m.items = items
	m.confirmed = newConfirmedPRList(items)
	m.filterHidden = nil
}

func (m *tuiModel) projectPR(key github.PRKey) {
	confirmed := m.confirmed.get(key)
	display := m.itemForKey(key)
	if confirmed == nil || display == nil {
		return
	}
	m.contentRevision++
	pr := *confirmed
	if pending, ok := m.pendingApprovals[key]; ok && pending.head == pr.HeadSHA {
		pr.ViewerApproved = !pending.remove
		pr.ViewerApprovalLoaded = true
	}
	display.SetPR(pr)
	item := *display
	if idx := m.resolveIndex(key, -1); idx >= 0 {
		row := &m.rows[idx].Item
		item.StackKey, item.StackHeader = row.StackKey, row.StackHeader
		*row = item
	}
}

func (m *tuiModel) updateConfirmed(key github.PRKey, change func(*github.PullRequest)) {
	if pr := m.confirmed.get(key); pr != nil {
		change(pr)
		m.projectPR(key)
	}
}
