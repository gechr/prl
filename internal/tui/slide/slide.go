package slide

import (
	"math"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
)

const Duration = 200 * time.Millisecond

type Slide struct {
	Previous string       `json:"-"`
	From     fx.Direction `json:"-"`
	Progress anim.Value   `json:"-"`
}

func (s Slide) Layout(width, height int, current bloom.Child) bloom.Child {
	// Both layers must share a cell boundary, including at half-cell positions.
	cells := float64(width)
	t := math.Round(s.Progress.Float()*cells) / cells
	exit := fx.Left
	if s.From == fx.Left {
		exit = fx.Right
	}
	outgoing := bloom.Layer(bloom.Text(s.Previous).NoWrap()).Size(width, height).
		Transition(1-t, fx.Slide{From: exit})
	incoming := bloom.Layer(current).Size(width, height).
		Transition(t, fx.Slide{From: s.From})
	return bloom.Overlay(bloom.Text(""), outgoing, incoming)
}

func Motion() anim.Value {
	return anim.NewValue(0, anim.Duration(Duration), anim.Ease(anim.InOutQuad))
}
