package main

import (
	"slices"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
)

// Bubble Tea can build several views before repainting. Its OnMouse callback
// identifies the one on screen before Update receives the same event.
type pointerFrame struct {
	frame      *bloom.Frame
	root       *bloom.Root
	layer      any
	content    string
	onMouse    func(tea.MouseMsg) tea.Cmd
	formRows   []int
	formOffset int
}

func (f *pointerFrame) update(root *bloom.Root, msg tea.Msg) tea.Cmd {
	if mouse, ok := msg.(tea.MouseMsg); ok && f != nil {
		// Bloom remembers events routed by OnMouse and skips their mouse
		// handlers in Update, while still running its other update work.
		cmd := f.onMouse(mouse)
		return tea.Batch(cmd, f.root.Update(msg))
	}
	return root.Update(msg)
}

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
	f := &pointerFrame{
		frame:   root.Frame(),
		root:    root,
		layer:   m.pointerLayer(),
		content: v.Content,
		onMouse: v.OnMouse,
	}
	if d := s.dialog; d != nil && d.form != nil {
		f.formRows, f.formOffset = slices.Clone(d.formRows), d.offset
	}
	s.latest = f
	v.OnMouse = func(tea.MouseMsg) tea.Cmd {
		// The renderer can retain a view indefinitely when its content is
		// identical. Keep the equivalent frame for later events too, so a
		// pending redraw cannot send a release back to a retired root.
		if s.latest.content == f.content {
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
		return s.painted.frame
	}
	return root.Frame()
}

func (s *tuiScreen) hitID(x, y int) bloom.ID {
	return frameHit(s.inputFrame(s.root), x, y)
}

func frameHit(frame *bloom.Frame, x, y int) bloom.ID {
	path := frame.Hit(x, y)
	if len(path) == 0 {
		return ""
	}
	return path[len(path)-1]
}
