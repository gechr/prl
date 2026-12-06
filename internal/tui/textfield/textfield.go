package textfield

import (
	"image"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/tui/bar"
)

const (
	textDragInterval          = 35 * time.Millisecond
	ID               bloom.ID = "inline-body"
	BarID            bloom.ID = "text-field-scrollbar"
)

const (
	ConfirmRows    = 3
	ConfirmBorders = 2
)

// Field is a scrollable text input. It lets the textarea measure its wrapped
// content, and a separate viewport lets the pointer scroll away from the caret
// without moving the insertion point.
type Field struct {
	Input           textarea.Model `json:"-"`
	Offset, Visible int            `json:"-"`
	width           int
	layoutValue     string
	overflow        bool
	Manual          bool `json:"-"`
	Selecting       bool `json:"-"`
	drag            image.Point
	Ticking         bool `json:"-"`
}

func NewConfirm(placeholder, value string) *Field {
	input := textarea.New()
	input.Prompt = ""
	input.ShowLineNumbers = false
	input.EndOfBufferCharacter = ' '
	input.MaxWidth = 0
	input.MaxHeight = 0
	input.DynamicHeight = true
	input.Placeholder = placeholder
	input.SetValue(value)
	return &Field{Input: input}
}

func (f *Field) ScrollTo(offset int) tea.Cmd {
	offset = min(max(0, f.Input.Height()-f.Visible), max(0, offset))
	if f.Offset != offset {
		f.Offset, f.Manual = offset, true
	}
	return nil
}

func (f *Field) Render(width, height int, style lg.Style, readOnly bool) bloom.Child {
	width = max(1, width)
	value := f.Input.Value()
	if f.width != width || f.Visible != height || f.layoutValue != value {
		f.width, f.Visible, f.layoutValue = width, height, value
		if f.Input.Width() != width {
			f.Input.SetWidth(width)
		}
		f.overflow = width > bar.Width && f.Input.Height() > height
		if f.overflow {
			f.Input.SetWidth(width - bar.Width)
		}
	}
	if !f.Manual {
		if row, ok := f.CaretRow(); ok {
			f.Offset = min(row, max(f.Offset, row-height+1))
		}
	}
	f.Offset = max(0, min(f.Offset, f.Input.Height()-height))
	body := bloom.Box(style, bloom.Scroll(bloom.Text(f.Input.View()).NoWrap(), f.Offset)).
		ID(ID)
	if !readOnly {
		body = body.On(on.Drag(f.SelectText))
	}
	if !f.overflow {
		return body
	}
	sb := bloom.Scrollbar(f.Input.Height(), height, f.Offset).ID(BarID).
		Style(bar.Style("│", "┃")).OnScroll(f.ScrollTo)
	return bloom.Row(bloom.Fill(body), bloom.Fixed(bar.Width, sb))
}

func (f *Field) CaretRow() (int, bool) {
	input := f.Input
	input.SetVirtualCursor(false)
	if caret := input.Cursor(); caret != nil {
		return caret.Y, true
	}
	return 0, false
}

func (f *Field) SetValue(value string) {
	f.Input.SetValue(value)
	f.Manual = false
}

func (f *Field) EndSelection() {
	f.Input.EndSelection()
	f.Selecting = false
}

func (f *Field) SelectText(event on.Event) tea.Cmd {
	f.drag = image.Pt(event.X, event.Y)
	y := f.Offset + min(f.Visible-1, max(0, event.Y))
	switch {
	case event.Done:
		f.Input.ExtendSelection(event.X, y)
		f.EndSelection()
	case f.Selecting:
		f.Input.ExtendSelection(event.X, y)
		return f.scheduleDrag()
	default:
		f.Input.BeginSelection(event.X, y)
		f.Selecting = true
	}
	return nil
}

func (f *Field) ContinueDrag() tea.Cmd {
	if !f.Selecting {
		return nil
	}
	row := min(f.Visible-1, max(0, f.drag.Y))
	old := f.Offset
	f.ScrollTo(f.Offset + f.drag.Y - row)
	if old == f.Offset {
		return nil
	}
	f.Input.ExtendSelection(f.drag.X, f.Offset+row)
	return f.scheduleDrag()
}

func (f *Field) scheduleDrag() tea.Cmd {
	if !f.Selecting || f.Ticking || (f.drag.Y >= 0 && f.drag.Y < f.Visible) {
		return nil
	}
	f.Ticking = true
	return tea.Tick(textDragInterval, func(time.Time) tea.Msg { return DragTick{Field: f} })
}

type DragTick struct {
	Field *Field `json:"-"`
}
