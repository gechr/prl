package tui

import (
	"slices"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/tui/pointer"
)

func (m tuiModel) pointerLayer() any {
	switch {
	case m.help != nil:
		return m.help
	case m.showOptions:
		return m.optionsPicker
	case m.confirmUsesDialog():
		return m.screen.dialog
	case m.presetMenu.open:
		return m.presetMenu.rowPrefix()
	case m.view != tuiViewList:
		return m.activeReviewViewport()
	default:
		return m.screen
	}
}

func (m tuiModel) pointerView(root *bloom.Root, page bloom.Child) tea.View {
	s := m.ensureScreen()
	v := root.View(m.width, m.height, page)
	f := &pointer.Frame{
		Bloom:   root.Frame(),
		Root:    root,
		Layer:   m.pointerLayer(),
		Content: v.Content,
		OnMouse: v.OnMouse,
	}
	if d := s.dialog; d != nil && d.form != nil {
		f.FormRows, f.FormOffset = slices.Clone(d.formRows), d.offset
	}
	s.latest = f
	v.OnMouse = func(tea.MouseMsg) tea.Cmd {
		// The renderer can retain a view indefinitely when its content is
		// identical. Keep the equivalent frame for later events too, so a
		// pending redraw cannot send a release back to a retired root.
		if s.latest.Content == f.Content {
			f = s.latest
		}
		s.painted = f
		return nil
	}
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	m.applyRepaintMarker(&v)
	return v
}

func (s *tuiScreen) inputFrame(root *bloom.Root) *bloom.Frame {
	if s != nil && s.painted != nil {
		return s.painted.Bloom
	}
	return root.Frame()
}

func (s *tuiScreen) hitID(x, y int) bloom.ID {
	return pointer.Hit(s.inputFrame(s.root), x, y)
}
