package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/gechr/primer/scrollwheel"
)

const diffWheelAxisWindow = 50 * time.Millisecond

type deferredDiffWheel struct {
	view   *reviewViewport
	event  tea.MouseWheelMsg
	cutoff time.Time
}

func newWheelFilter(send func(tea.Msg)) (func(tea.Model, tea.Msg) tea.Msg, func()) {
	wheel := scrollwheel.New(resolveWheelTarget, send)
	return diffWheelFilter(textFieldWheelFilter(wheel.Filter), send), wheel.Stop
}

// Terminals report the two axes as separate wheel events. Give a horizontal
// event a short window to see if it belongs to a vertical scroll burst.
func diffWheelFilter(
	next func(tea.Model, tea.Msg) tea.Msg,
	send func(tea.Msg),
) func(tea.Model, tea.Msg) tea.Msg {
	var view *reviewViewport
	var lastVertical time.Time

	return func(model tea.Model, msg tea.Msg) tea.Msg {
		wheel, raw := msg.(tea.MouseWheelMsg)
		pending, replay := msg.(deferredDiffWheel)
		if !raw && !replay {
			return next(model, msg)
		}
		active := diffWheelView(model)
		if view != active {
			view = active
			lastVertical = time.Time{}
		}
		if replay {
			if pending.view == view && lastVertical.Before(pending.cutoff) {
				return next(model, pending.event)
			}
			return nil
		}
		if view == nil {
			return next(model, msg)
		}

		switch wheel.Button { //nolint:exhaustive // Only wheel buttons affect the scroll axis.
		case tea.MouseWheelUp, tea.MouseWheelDown:
			lastVertical = time.Now()
		case tea.MouseWheelLeft, tea.MouseWheelRight:
			cutoff := time.Now().Add(-diffWheelAxisWindow)
			if lastVertical.Before(cutoff) {
				event := deferredDiffWheel{view: view, event: wheel, cutoff: cutoff}
				time.AfterFunc(diffWheelAxisWindow, func() { send(event) })
			}
			return nil
		}
		return next(model, msg)
	}
}

func diffWheelView(model tea.Model) *reviewViewport {
	if m, ok := model.(tuiModel); ok {
		if target, _ := m.wheelScrollTarget(); target == wheelTargetDiff {
			return m.diffView
		}
	}
	return nil
}
