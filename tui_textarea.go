package main

import (
	"image"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/constant"
)

const (
	textDragInterval          = 35 * time.Millisecond
	textFieldID      bloom.ID = "inline-body"
	textFieldBarID   bloom.ID = "text-field-scrollbar"
)

const (
	confirmTextRows    = 3
	confirmTextBorders = 2
)

// Let the textarea measure its wrapped content. A separate viewport lets the
// pointer scroll away from the caret without moving the insertion point.
type scrollableInput struct {
	input           textarea.Model
	offset, visible int
	width           int
	layoutValue     string
	overflow        bool
	manual          bool
	selecting       bool
	drag            image.Point
	dragTick        bool
}

func newConfirmTextField(placeholder, value string) *scrollableInput {
	input := textarea.New()
	input.Prompt = ""
	input.ShowLineNumbers = false
	input.EndOfBufferCharacter = ' '
	input.MaxWidth = 0
	input.MaxHeight = 0
	input.DynamicHeight = true
	input.Placeholder = placeholder
	input.SetValue(value)
	return &scrollableInput{input: input}
}

func (f *scrollableInput) scrollTo(offset int) tea.Cmd {
	offset = min(max(0, f.input.Height()-f.visible), max(0, offset))
	if f.offset != offset {
		f.offset, f.manual = offset, true
	}
	return nil
}

func (f *scrollableInput) render(width, height int, style lg.Style, readOnly bool) bloom.Child {
	width = max(1, width)
	value := f.input.Value()
	if f.width != width || f.visible != height || f.layoutValue != value {
		f.width, f.visible, f.layoutValue = width, height, value
		if f.input.Width() != width {
			f.input.SetWidth(width)
		}
		f.overflow = width > tuiScrollbarWidth && f.input.Height() > height
		if f.overflow {
			f.input.SetWidth(width - tuiScrollbarWidth)
		}
	}
	if !f.manual {
		if row, ok := f.caretRow(); ok {
			f.offset = min(row, max(f.offset, row-height+1))
		}
	}
	f.offset = max(0, min(f.offset, f.input.Height()-height))
	body := bloom.Box(style, bloom.Scroll(bloom.Text(f.input.View()).NoWrap(), f.offset)).
		ID(textFieldID)
	if !readOnly {
		body = body.On(on.Drag(f.selectText))
	}
	if !f.overflow {
		return body
	}
	bar := bloom.Scrollbar(f.input.Height(), height, f.offset).ID(textFieldBarID).
		Style(reviewBarStyle("│", "┃")).OnScroll(f.scrollTo)
	return bloom.Row(bloom.Fill(body), bloom.Fixed(tuiScrollbarWidth, bar))
}

func (f *scrollableInput) caretRow() (int, bool) {
	input := f.input
	input.SetVirtualCursor(false)
	if caret := input.Cursor(); caret != nil {
		return caret.Y, true
	}
	return 0, false
}

func (f *scrollableInput) setValue(value string) {
	f.input.SetValue(value)
	f.manual = false
}

func (f *scrollableInput) endSelection() {
	f.input.EndSelection()
	f.selecting = false
}

func (f *scrollableInput) selectText(event on.Event) tea.Cmd {
	f.drag = image.Pt(event.X, event.Y)
	y := f.offset + min(f.visible-1, max(0, event.Y))
	switch {
	case event.Done:
		f.input.ExtendSelection(event.X, y)
		f.endSelection()
	case f.selecting:
		f.input.ExtendSelection(event.X, y)
		return f.scheduleDrag()
	default:
		f.input.BeginSelection(event.X, y)
		f.selecting = true
	}
	return nil
}

func (f *scrollableInput) scheduleDrag() tea.Cmd {
	if !f.selecting || f.dragTick || (f.drag.Y >= 0 && f.drag.Y < f.visible) {
		return nil
	}
	f.dragTick = true
	return tea.Tick(textDragInterval, func(time.Time) tea.Msg { return textDragTick{field: f} })
}

func (f *scrollableInput) continueDrag() tea.Cmd {
	if !f.selecting {
		return nil
	}
	row := min(f.visible-1, max(0, f.drag.Y))
	old := f.offset
	f.scrollTo(f.offset + f.drag.Y - row)
	if old == f.offset {
		return nil
	}
	f.input.ExtendSelection(f.drag.X, f.offset+row)
	return f.scheduleDrag()
}

type textDragTick struct{ field *scrollableInput }

func (m tuiModel) activeTextField() *scrollableInput {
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
		return &m.inline.scrollableInput
	}
	return nil
}

func (d *confirmDialog) textFieldFocused() bool {
	top, _, ok := d.form.FocusRegion()
	return ok && top >= strings.Count(d.form.Body(), constant.Newline)-confirmTextRows-3
}

func (d *confirmDialog) focusTextField() {
	d.form.FocusAt(0, strings.Count(d.form.Body(), constant.Newline)-confirmTextBorders)
}

func (d *confirmDialog) syncTextFieldFocus() {
	switch focused := d.textFieldFocused(); {
	case focused && !d.field.input.Focused():
		d.field.input.Focus()
	case !focused && d.field.input.Focused():
		d.field.input.Blur()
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
	id := frameHit(m.screen.inputFrame(root), wheel.X, wheel.Y)
	delta := 1
	if wheel.Button == tea.MouseWheelUp {
		delta = -1
	}
	m.touchInteraction()
	if id == textFieldID || id == textFieldBarID {
		field.scrollTo(field.offset + delta)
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
