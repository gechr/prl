package bar

import (
	"bloomfx.dev/bloom"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/render"
)

const (
	ID bloom.ID = "scrollbar"
)

const (
	Width = 1
)

func Horizontal(target bloom.ID) bloom.ScrollbarNode {
	return bloom.ScrollbarOf(target).Horizontal().Style(Style("─", "━"))
}

func Vertical(bar bloom.ScrollbarNode) bloom.ScrollbarNode {
	return bar.Style(Style("│", "┃"))
}

func Style(track, thumb string) bloom.ScrollbarStyle {
	return bloom.ScrollbarStyle{
		Thumb: thumb, ThumbStyle: lg.NewStyle().Foreground(render.ColorAccent),
		Track: track, TrackStyle: lg.NewStyle().Foreground(render.ColorAccent).Faint(true),
	}
}
