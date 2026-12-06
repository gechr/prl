package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/tui/pointer"
	"github.com/gechr/prl/internal/tui/textfield"
)

func (m tuiModel) activeTextField() *textfield.Field {
	if m.help != nil || m.showOptions || m.presetMenu.open {
		return nil
	}
	if m.confirmUsesDialog() {
		if m.screen != nil && m.screen.dialog != nil {
			return m.screen.dialog.field
		}
		return nil
	}
	if m.view == tuiViewDiff && m.inline != nil {
		return &m.inline.Field
	}
	return nil
}

func (d *confirmDialog) textFieldFocused() bool {
	top, _, ok := d.form.FocusRegion()
	return ok && top >= strings.Count(d.form.Body(), constant.Newline)-textfield.ConfirmRows-3
}

func (d *confirmDialog) focusTextField() {
	d.form.FocusAt(0, strings.Count(d.form.Body(), constant.Newline)-textfield.ConfirmBorders)
}

func (d *confirmDialog) syncTextFieldFocus() {
	switch focused := d.textFieldFocused(); {
	case focused && !d.field.Input.Focused():
		d.field.Input.Focus()
	case !focused && d.field.Input.Focused():
		d.field.Input.Blur()
	}
}

func (m *tuiModel) scrollTextFieldWheel(wheel tea.MouseWheelMsg, reader *reviewViewport) bool {
	field := m.activeTextField()
	if field == nil || (wheel.Button != tea.MouseWheelUp && wheel.Button != tea.MouseWheelDown) {
		return false
	}
	root := m.ensureScreen().root
	if reader != nil {
		root = reader.root
	}
	id := pointer.Hit(m.screen.inputFrame(root), wheel.X, wheel.Y)
	delta := 1
	if wheel.Button == tea.MouseWheelUp {
		delta = -1
	}
	m.touchInteraction()
	if id == textfield.ID || id == textfield.BarID {
		field.ScrollTo(field.Offset + delta)
	} else if target, enabled := m.wheelScrollTarget(); enabled {
		m.applyWheelScroll(target, delta)
	}
	return true
}

// Coalescing by view loses the wheel coordinates. Keep them until Update can
// hit-test the painted frame whenever a multiline field is on screen.
func textFieldWheelFilter(next func(tea.Model, tea.Msg) tea.Msg) func(tea.Model, tea.Msg) tea.Msg {
	return func(model tea.Model, msg tea.Msg) tea.Msg {
		if wheel, ok := msg.(tea.MouseWheelMsg); ok &&
			(wheel.Button == tea.MouseWheelUp || wheel.Button == tea.MouseWheelDown) {
			if m, ok := model.(tuiModel); ok && m.activeTextField() != nil {
				return msg
			}
		}
		return next(model, msg)
	}
}
