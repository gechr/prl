package bar

import (
	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/canvas"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/render"
)

const (
	ID bloom.ID = "scrollbar"
)

const (
	Width = 1
)

// Shorten the two outer track strokes while preserving Bloom's native hit targets. The thumb keeps
// its full length, so it holds its shape as it scrolls to either end.
type scrollbarCaps struct {
	horizontal bool
}

func (caps scrollbarCaps) Apply(s *canvas.Surface, _ float64) {
	if s.Width() == 0 || s.Height() == 0 {
		return
	}
	first, last := s.Cell(0, 0), s.Cell(s.Width()-1, s.Height()-1)
	if first == last {
		return
	}
	if caps.horizontal {
		first.Content = scrollbarEnd(first.Content, "╶")
		last.Content = scrollbarEnd(last.Content, "╴")
	} else {
		first.Content = scrollbarEnd(first.Content, "╷")
		last.Content = scrollbarEnd(last.Content, "╵")
	}
}

func Horizontal(target bloom.ID) bloom.Child {
	bar := bloom.ScrollbarOf(target).Horizontal().Style(Style("─", "━"))
	return bloom.Transition(1, bar, scrollbarCaps{horizontal: true})
}

func Vertical(bar bloom.ScrollbarNode) bloom.Child {
	return bloom.Transition(1, bar.Style(Style("│", "┃")), scrollbarCaps{})
}

func Style(track, thumb string) bloom.ScrollbarStyle {
	return bloom.ScrollbarStyle{
		Thumb: thumb, ThumbStyle: lg.NewStyle().Foreground(render.ColorAccent),
		Track: track, TrackStyle: lg.NewStyle().Foreground(render.ColorAccent).Faint(true),
	}
}

func scrollbarEnd(stroke, end string) string {
	if stroke == "─" || stroke == "│" {
		return end
	}
	return stroke // the thumb, or blank when all the content fits
}
