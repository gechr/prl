package tui

import (
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/scrollwheel"
	"github.com/gechr/prl/internal/tui/slide"
)

func (m *tuiModel) interruptNavigation(msg tea.Msg) {
	v := m.diffView
	jumping := v != nil && v.scrollMotion.Animating()
	if !jumping && !m.slide.Progress.Animating() {
		return
	}
	var binding string
	switch e := msg.(type) {
	case tea.KeyPressMsg:
		binding = e.String()
	case tea.MouseClickMsg:
		if e.Button == tea.MouseLeft {
			binding, _ = m.footerKeyAt(e.X, e.Y)
		}
	case tea.MouseMotionMsg:
		if e.Button == tea.MouseNone {
			return
		}
	case tea.MouseWheelMsg, scrollwheel.Msg[wheelTarget], tea.WindowSizeMsg, tea.BlurMsg:
	default:
		return
	}
	m.slide = slide.Slide{}
	if jumping {
		// A second jump or an immediate reply acts on the selected thread mid-scroll.
		if v.threadFocus != "" {
			switch binding {
			case inlinePrevThreadKey, inlineNextThreadKey, key.Enter:
				return
			case inlineFoldKey:
				// Finish the jump so folding keeps its heading in view.
				v.setPosition(v.scrollGeometry.AtRow(max(0, v.threadRow-1)))
			default:
				v.threadFocus = ""
			}
		}
		v.scrollMotion.Set(v.scrollMotion.Float())
	}
}

func (m *tuiModel) startPRSlide(from fx.Direction, vp *reviewViewport) tea.Cmd {
	if m.cfg != nil && !m.cfg.TUI.Animations.Enabled {
		return nil
	}
	if from == 0 || !anim.Animates() || vp == nil || vp.width <= 0 || vp.height <= 0 {
		return nil
	}
	m.slide = slide.Slide{
		Previous: vp.snapshot(),
		From:     from,
		Progress: slide.Motion(),
	}
	return m.slide.Progress.To(1)
}

// detailNeighbors follows the current list order and skips folded stack headers.
func (m tuiModel) detailNeighbors() (int, int) {
	idx := m.resolveIndex(m.detailKey, -1)
	if idx < 0 {
		return -1, -1
	}
	prev := -1
	for _, i := range m.visibleIndices() {
		if m.isCollapsedRow(i) {
			continue
		}
		if i > idx {
			return prev, i
		}
		if i < idx {
			prev = i
		}
	}
	return prev, -1
}
