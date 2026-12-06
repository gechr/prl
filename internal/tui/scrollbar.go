package tui

import (
	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/tui/bar"
)

const (
	prListID bloom.ID = "pr-list"
)

func (s *tuiScreen) listScrollbar() bloom.ScrollbarNode {
	return bloom.ScrollbarOf(prListID).ID(bar.ID).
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
