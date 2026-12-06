package pointer

import (
	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
)

// Frame records the layers of one rendered view for hit testing. Bubble Tea
// can build several views before repainting. Its OnMouse callback
// identifies the one on screen before Update receives the same event.
type Frame struct {
	Bloom      *bloom.Frame               `json:"-"`
	Root       *bloom.Root                `json:"-"`
	Layer      any                        `json:"-"`
	Content    string                     `json:"-"`
	OnMouse    func(tea.MouseMsg) tea.Cmd `json:"-"`
	FormRows   []int                      `json:"-"`
	FormOffset int                        `json:"-"`
}

func (f *Frame) update(root *bloom.Root, msg tea.Msg) tea.Cmd {
	if mouse, ok := msg.(tea.MouseMsg); ok && f != nil {
		// Bloom remembers events routed by OnMouse and skips their mouse
		// handlers in Update, while still running its other update work.
		cmd := f.OnMouse(mouse)
		return tea.Batch(cmd, f.Root.Update(msg))
	}
	return root.Update(msg)
}

// Scroll tracks a scrollbar drag. A terminal can lose a release outside its
// window, so Scroll ends the gesture at the last held cell before Bloom handles
// the event that reveals the release.
type Scroll struct {
	Last tea.Mouse `json:"-"`
}

func (p *Scroll) Update(root *bloom.Root, frame *Frame, msg tea.Msg) tea.Cmd {
	last := p.Last
	var interrupted bool
	switch e := msg.(type) {
	case tea.BlurMsg:
		interrupted = true
		p.Last.Button = tea.MouseNone
	case tea.MouseClickMsg:
		if e.Button == tea.MouseLeft {
			interrupted = true
			p.Last = e.Mouse()
		}
	case tea.MouseMotionMsg:
		interrupted = e.Button == tea.MouseNone
		p.Last = e.Mouse()
		if last.Button == tea.MouseLeft && !interrupted {
			// Bloom delivers motion from any held button to the active drag.
			p.Last.Button = tea.MouseLeft
		}
	case tea.MouseReleaseMsg:
		if e.Button == tea.MouseLeft || e.Button == tea.MouseNone {
			p.Last.Button = tea.MouseNone
		}
	}
	if interrupted && last.Button == tea.MouseLeft {
		last.Button = tea.MouseNone
		end := frame.update(root, tea.MouseMotionMsg(last))
		return tea.Batch(end, frame.update(root, msg))
	}
	return frame.update(root, msg)
}

func Hit(frame *bloom.Frame, x, y int) bloom.ID {
	path := frame.Hit(x, y)
	if len(path) == 0 {
		return ""
	}
	return path[len(path)-1]
}
