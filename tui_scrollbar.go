package main

import (
	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
)

const scrollbarID bloom.ID = "scrollbar"

// A terminal can lose a release outside its window. End the gesture at the
// last held cell before Bloom handles the event that reveals the release.
type scrollPointer struct {
	last tea.Mouse
}

func (p *scrollPointer) update(root *bloom.Root, frame *pointerFrame, msg tea.Msg) tea.Cmd {
	last := p.last
	var interrupted bool
	switch e := msg.(type) {
	case tea.BlurMsg:
		interrupted = true
		p.last.Button = tea.MouseNone
	case tea.MouseClickMsg:
		if e.Button == tea.MouseLeft {
			interrupted = true
			p.last = e.Mouse()
		}
	case tea.MouseMotionMsg:
		interrupted = e.Button == tea.MouseNone
		p.last = e.Mouse()
		if last.Button == tea.MouseLeft && !interrupted {
			// Bloom delivers motion from any held button to the active drag.
			p.last.Button = tea.MouseLeft
		}
	case tea.MouseReleaseMsg:
		if e.Button == tea.MouseLeft || e.Button == tea.MouseNone {
			p.last.Button = tea.MouseNone
		}
	}
	if interrupted && last.Button == tea.MouseLeft {
		last.Button = tea.MouseNone
		end := frame.update(root, tea.MouseMotionMsg(last))
		return tea.Batch(end, frame.update(root, msg))
	}
	return frame.update(root, msg)
}

const prListID bloom.ID = "pr-list"

func (s *tuiScreen) listScrollbar() bloom.Child {
	return bloom.ScrollbarOf(prListID).Style(reviewBarStyle()).ID(scrollbarID).
		OnScroll(func(offset int) tea.Cmd {
			s.listOffset = offset
			return nil
		})
}

func (m tuiModel) listMouseActive() bool {
	return m.view == tuiViewList && !m.confirmUsesDialog() && m.help == nil && !m.showOptions &&
		!m.presetMenu.open
}

func (m *tuiModel) setListScrollOffset(offset int) {
	lines := m.listLines()
	height := m.listViewportFor(lines)
	m.offset = max(0, min(offset, len(lines)-height))
	if height == 1 && m.offset+1 < len(lines) && lines[m.offset].row < 0 {
		m.offset++ // an expanded stack header alone has no keyboard target
	}
	// Keep the current PR when it is still visible. Otherwise move to the
	// nearest visible row that can receive keyboard input.
	previous := m.cursor
	for _, line := range lines[m.offset:min(m.offset+height, len(lines))] {
		if line.row < 0 {
			continue
		}
		m.cursor = line.row
		if m.cursor >= previous {
			return
		}
	}
}
