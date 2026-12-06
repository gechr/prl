package tui

import (
	"cmp"
	"image"
	"image/color"
	"sort"
	"strconv"
	"strings"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/canvas"
	"bloomfx.dev/bloom/flex"
	"bloomfx.dev/bloom/fx"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/form"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/titlebox"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/bar"
	"github.com/gechr/prl/internal/tui/pointer"
	"github.com/gechr/prl/internal/tui/textfield"
)

const (
	confirmPanelID  bloom.ID = "confirm-panel"
	confirmHandleID bloom.ID = "confirm-handle"
	confirmNoID     bloom.ID = "confirm-no"
	confirmYesID    bloom.ID = "confirm-yes"
	confirmOKID     bloom.ID = "confirm-ok"
	modalBodyID     bloom.ID = "modal-body"
	optionsModalID  bloom.ID = "filter-options"
	formHintPrefix           = "form-hint/"
	chevronPrefix            = "review-chevron/"
	modalDim                 = 0.5
)

type tuiScreen struct {
	root            *bloom.Root
	fg, bg          color.Color
	pointer         pointer.Scroll
	search          filterWindow
	latest, painted *pointer.Frame
	listClick       listRowClick
	listOffset      int                // set synchronously by the list scrollbar during Update
	shortcuts       [2]*shortcutLayout // Review and underlying list both need their viewport geometry.

	focus  bloom.Focus
	dialog *confirmDialog
}

func newTUIScreen(method ansi.Method) *tuiScreen {
	bg := lg.LightDark(!render.PaletteIsLight)(color.White, color.Black)
	s := &tuiScreen{fg: render.ColorText, bg: bg}
	s.resetRoot(method)
	return s
}

func (s *tuiScreen) resetRoot(method ansi.Method) {
	s.root = bloom.New(
		bloom.WithWidthMethod(method),
		bloom.WithTooltips(bloom.Tooltips{}),
		bloom.WithColors(s.fg, s.bg),
		bloom.WithFocus(&s.focus),
	)
	s.pointer = pointer.Scroll{}
}

func (s *tuiScreen) panelLayer(content bloom.Child) bloom.LayerNode {
	// Paint the whole panel so a highlighted PR row cannot show through it.
	panel := bloom.Box(lg.NewStyle().Background(s.bg), content)
	return bloom.Layer(panel)
}

func (s *tuiScreen) modalLayer(content bloom.Child) bloom.LayerNode {
	return s.panelLayer(content).Modal().Backdrop(fx.Dim{Amount: modalDim})
}

func (s *tuiScreen) focusFormAt(click tea.MouseClickMsg) {
	rect, ok := s.inputFrame(s.root).Rect(modalBodyID)
	point := image.Pt(click.X, click.Y)
	if ok && click.Button == tea.MouseLeft && point.In(rect) {
		local := point.Sub(rect.Min)
		d := s.dialog
		rows, offset := d.formRows, d.offset
		if f := s.painted; f != nil {
			rows, offset = f.FormRows, f.FormOffset
		}
		row := sort.SearchInts(rows, local.Y+offset+1) - 1
		d.form.FocusAt(local.X, row)
	}
}

type confirmDialog struct {
	action, prompt string
	info           bool
	form           *form.Model
	field          *textfield.Field
	options        []filterOptionDef
	provider       config.ReviewProvider
	pressed        bloom.ID
	hovered        bloom.ID
	position       *image.Point // nil centers a newly opened dialog
	grab           *image.Point // pointer offset while the handle is held
	limit          image.Point  // furthest visible top-left corner
	cramped        bool
	measuredAt     image.Point
	offset         int
	maxOffset      int
	manualScroll   bool
	fieldTop       int   // wrapped row where the multiline field interior starts
	formRows       []int // rendered row where each logical form line starts, plus the end
}

// Wrap long prompts and selector values while retaining Primer's logical row
// coordinates for mouse input and for keeping the editor's caret in view.
func (d *confirmDialog) wrapForm(width int, method ansi.Method) (string, []bloom.LayerNode) {
	body := strings.TrimSuffix(d.form.Body(), constant.Newline)
	d.formRows = append(d.formRows[:0], 0)
	lines := strings.Split(body, constant.Newline)
	var chevrons []bloom.LayerNode
	focused, _, _ := d.form.FocusRegion()
	option := 0
	for i, line := range lines {
		if method.StringWidth(line) > width {
			lines[i] = method.Wrap(line, width, "")
		}
		if d.action == tuiActionReview && option < len(d.options) &&
			strings.HasPrefix(ansi.Strip(line), d.options[option].label) {
			chevrons = append(
				chevrons,
				reviewChevronLayers(
					lines[i],
					d.options[option].label,
					d.formRows[i],
					method,
					confirmFieldStyle(i == focused),
				)...)
			option++
		}
		d.formRows = append(d.formRows, d.formRows[i]+1+strings.Count(lines[i], constant.Newline))
	}
	// Primer draws the frame and handles focus. The shared editor paints its interior.
	boxTop := len(lines) - textfield.ConfirmRows - textfield.ConfirmBorders
	fieldWidth := min(width, method.StringWidth(lines[boxTop])) - titlebox.Chrome
	y := d.formRows[boxTop+1]
	d.fieldTop = y
	if fieldWidth > 0 {
		field := d.field.Render(fieldWidth, textfield.ConfirmRows, lg.NewStyle(), false)
		chevrons = append(
			chevrons,
			bloom.Layer(field).
				Place(image.Rect(titlebox.Inset, y, titlebox.Inset+fieldWidth, y+textfield.ConfirmRows)),
		)
	}
	return strings.Join(lines, constant.Newline), chevrons
}

func (d *confirmDialog) scrollTo(offset int) tea.Cmd {
	if d.maxOffset > 0 {
		d.offset = max(0, min(offset, d.maxOffset))
		d.manualScroll = true
	}
	return nil
}

func (d *confirmDialog) followFormFocus(height int) {
	top, rows, ok := d.form.FocusRegion()
	if !ok {
		return
	}
	start := d.formRows[top]
	bottom := d.formRows[min(top+rows, len(d.formRows)-1)]
	if bottom-start > height {
		if caret, focused := d.field.CaretRow(); focused {
			start = d.fieldTop + min(textfield.ConfirmRows-1, max(0, caret-d.field.Offset))
		} else {
			row, _ := d.form.FocusedRow()
			start = d.formRows[row]
		}
		bottom = start + 1
	}
	d.offset = min(d.maxOffset, max(0, bottom-height, min(start, d.offset)))
}

func (d *confirmDialog) clamp(p image.Point) image.Point {
	p.X = max(0, min(p.X, d.limit.X))
	p.Y = max(0, min(p.Y, d.limit.Y))
	return p
}

func (d *confirmDialog) drag(e on.Event) tea.Cmd {
	switch e.Msg.(type) {
	case tea.MouseClickMsg:
		if !e.Done {
			d.grab = new(image.Pt(e.X, e.Y))
		}
	case tea.MouseReleaseMsg, tea.MouseMotionMsg:
		if d.grab != nil && (e.Screen != e.Start || d.position != nil) {
			d.position = new(d.clamp(e.Screen.Sub(*d.grab)))
		}
	}
	if e.Done {
		d.grab = nil
	}
	return nil
}

func (m *tuiModel) ensureScreen() *tuiScreen {
	if m.screen == nil {
		m.screen = newTUIScreen(m.reviewWidthMethod())
	}
	return m.screen
}

func (m tuiModel) confirmFits() bool {
	d := m.screen.dialog
	if d.measuredAt != image.Pt(m.width, m.height) {
		// Resize and keyboard events can arrive before the next frame is drawn.
		m.confirmLayer()
	}
	return !d.cramped && m.width > 0 && m.height > 0
}

func (m tuiModel) confirmLayer() bloom.LayerNode {
	d := m.screen.dialog
	box := m.styles.overlayBox.Padding(1, tuiConfirmPadX-1)
	innerW := max(1, m.width-box.GetHorizontalFrameSize())
	innerH := m.height - box.GetVerticalFrameSize()
	body := d.prompt
	var chevrons []bloom.LayerNode
	var footer bloom.Child
	var footerWidth, footerHeight, gap int
	method := m.reviewWidthMethod()
	if d.form == nil {
		footer, footerWidth = m.confirmButtons()
		footerHeight, gap = 1, 1
	} else {
		d.form.SetWidth(min(innerW, m.confirmInputWidth()))
		body, chevrons = d.wrapForm(innerW, method)
		footer = m.formFooter(innerW)
		size := bloom.Measure(innerW, 0, footer)
		footerWidth, footerHeight = size.W, size.H
	}
	width, total := canvas.Measure(body, method)
	if d.form == nil && width > innerW {
		body = method.Wrap(body, innerW, "")
		width, total = canvas.Measure(body, method)
	}
	if innerH < 1+gap+footerHeight {
		box = box.PaddingTop(0).PaddingBottom(0)
		innerH = m.height - box.GetVerticalFrameSize()
		gap = min(gap, max(0, innerH-footerHeight-1))
	}
	d.cramped = width > innerW || footerWidth > innerW || innerH <= footerHeight ||
		(d.form != nil && innerW <= titlebox.Chrome)
	if d.cramped {
		d.offset, d.maxOffset = 0, 0
		notice := "terminal too narrow"
		if innerH <= footerHeight {
			notice = "terminal too short"
			box = lg.NewStyle()
		}
		return m.positionConfirm(box, bloom.Text(m.styles.helpText.Render(notice)), len(notice), 1)
	}

	height := min(total, innerH-footerHeight-gap)
	d.maxOffset = total - height
	d.offset = min(d.offset, d.maxOffset)
	if d.maxOffset == 0 {
		d.manualScroll = false
	} else if d.form != nil && !d.manualScroll {
		d.followFormFocus(height)
	}

	var content bloom.Child = bloom.Text(body).NoWrap()
	if len(chevrons) > 0 {
		content = bloom.Overlay(content, chevrons...)
	}
	viewport := bloom.Scroll(content, d.offset).ID(modalBodyID)
	var columns []bloom.Child
	if d.maxOffset > 0 {
		width = max(width, footerWidth-bar.Width)
		if width+bar.Width > innerW {
			// Borrow right padding so the bar does not clip the last column of a form field.
			box = box.PaddingRight(box.GetPaddingRight() - bar.Width)
		}
		sb := bloom.Scrollbar(total, height, d.offset).OnScroll(d.scrollTo)
		columns = append(
			columns,
			bloom.Fixed(width, viewport),
			bloom.Fixed(bar.Width, bar.Vertical(sb)),
		)
		width += bar.Width
	} else {
		columns = append(columns, bloom.Fixed(width, viewport))
	}
	rows := []bloom.Child{bloom.Fixed(height, bloom.Row(columns...))}
	if gap > 0 {
		rows = append(rows, bloom.Fixed(gap, bloom.Space()))
	}
	if footerHeight > 0 {
		rows = append(rows, bloom.Fixed(footerHeight, footer))
	}
	return m.positionConfirm(
		box,
		bloom.Column(rows...),
		max(width, footerWidth),
		height+gap+footerHeight,
	)
}

func (m tuiModel) formFooter(width int) bloom.Child {
	message, hints := m.screen.dialog.footer()
	renderer := m.shortcutRenderer()
	buttons := make([]bloom.Child, 0, len(hints))
	method := m.reviewWidthMethod()
	for i, hint := range hints {
		labelWidth := width
		if i == 0 {
			labelWidth = max(1, width-1)
		}
		label := renderer.Render([]key.Hint{hint.Hint})
		button := formFooterHint(hint, label, labelWidth)
		if i == 0 {
			button = bloom.Row(bloom.Fixed(1, bloom.Space()), button)
		}
		buttons = append(buttons, button)
	}
	flow := shortcutFlow(buttons)
	if message == "" {
		return flow
	}
	wrapped := method.Wrap(message, width, "")
	noteWidth, _ := canvas.Measure(wrapped, method)
	note := bloom.Row(bloom.Fixed(noteWidth, bloom.Text(wrapped).NoWrap()))
	if len(buttons) == 0 {
		return note
	}
	return bloom.Column(note, flow)
}

func (m tuiModel) confirmButtons() (bloom.Child, int) {
	s := m.screen
	d := s.dialog
	var buttons []bloom.Child
	width := 0
	add := func(id bloom.ID, label string, style lg.Style) {
		w := m.reviewWidthMethod().StringWidth(style.Render(label))
		button := bloom.Text(label).NoWrap().Style(style).ID(id).Focusable().
			On(buttonHover(&d.hovered, id), on.Press(func() tea.Cmd {
				d.pressed = id
				return nil
			}))
		buttons = append(buttons, bloom.Fixed(w, button))
		width += w
	}
	const gap = 2
	if d.info {
		add(confirmOKID, "OK", formPill(render.ColorBlack, render.ColorTitle))
	} else {
		no, yes := m.styles.confirmNoDim, m.styles.confirmYesDim
		if cmp.Or(d.hovered, s.focus.Current()) == confirmYesID {
			yes = m.styles.confirmYes
		} else {
			no = m.styles.confirmNo
		}
		add(confirmNoID, "No", no)
		add(confirmYesID, "Yes", yes)
		width += gap
	}
	row := bloom.Row(buttons...).Gap(gap).Justify(flex.Center)
	return row, width
}

// Only the top border moves the panel. Its body, buttons and scrollbar keep their own input.
func (m tuiModel) positionConfirm(
	box lg.Style,
	body bloom.Child,
	width, height int,
) bloom.LayerNode {
	s := m.screen
	d := s.dialog
	width = min(m.width, width+box.GetHorizontalFrameSize())
	height = min(m.height, height+box.GetVerticalFrameSize())
	d.measuredAt = image.Pt(m.width, m.height)
	d.limit = image.Pt(m.width-width, m.height-height)
	handle := bloom.Layer(bloom.Space()).ID(confirmHandleID).Anchor(bloom.Start, bloom.Start).
		Size(width, 1).Transparent().On(on.Drag(d.drag))
	panel := bloom.Overlay(bloom.Box(box, body), handle)
	layer := s.modalLayer(panel).ID(confirmPanelID).Size(width, height)
	if p := d.position; p != nil {
		*p = d.clamp(*p)
		layer = layer.Anchor(bloom.Start, bloom.Start).Offset(p.X, p.Y)
	}
	return layer
}

// A selector can wrap across several rows. Measure its two glyphs in the
// wrapped text so padding and the value itself remain focus-only targets.
func reviewChevronLayers(
	line, label string,
	y int,
	method ansi.Method,
	style lg.Style,
) []bloom.LayerNode {
	left, right := reviewChevrons.Left, reviewChevrons.Right
	var layers []bloom.LayerNode
	rows := strings.Split(line, constant.Newline)
	add := func(row int, prefix, glyph, direction string) {
		x, w := method.StringWidth(prefix), method.StringWidth(glyph)
		node := bloom.Text(glyph).
			NoWrap().
			ID(bloom.ID(chevronPrefix + label + "/" + direction)).
			Style(style).
			HoverStyle(style.Foreground(render.ColorTitle))
		layers = append(layers, bloom.Layer(node).Place(image.Rect(x, y+row, x+w, y+row+1)))
	}
	for i, row := range rows {
		if prefix, _, ok := strings.Cut(ansi.Strip(row), left); ok {
			add(i, prefix, left, key.Left)
			break
		}
	}
	last := len(rows) - 1
	if prefix, ok := strings.CutSuffix(ansi.Strip(rows[last]), right); ok {
		add(last, prefix, right, key.Right)
	}
	return layers
}

func formHintID(hint form.FooterHint) bloom.ID {
	return bloom.ID(formHintPrefix + hint.Key + "/" + hint.Desc)
}

// Each painted line owns its hit target. The space beside a wrapped shortcut
// stays outside the button, and hovering one line preserves the others.
func formFooterHint(hint form.FooterHint, label string, width int) bloom.Child {
	var lines []bloom.Child
	for n, line := range strings.Split(lg.Wrap(label, width, ""), constant.Newline) {
		var node bloom.Child = bloom.Text(line).NoWrap()
		if hint.Enabled {
			id := formHintID(hint) + bloom.ID("/"+strconv.Itoa(n))
			node = bloom.Text(line).NoWrap().ID(id).HoverStyle(footerHover(render.CursorLineBG))
		}
		lines = append(lines, node)
	}
	return bloom.Column(lines...).Align(bloom.Start)
}

func formPill(foreground, background color.Color) lg.Style {
	body := lg.NewStyle().Background(background).Foreground(foreground).Bold(true).Padding(0, 1)
	return pillButtonStyle(body, background, false)
}

// Hover temporarily selects a button. Leaving its hit area restores the keyboard choice.
func buttonHover(hovered *bloom.ID, id bloom.ID) on.Handler {
	return on.Hover(func(over bool) tea.Cmd {
		if over {
			*hovered = id
		} else if *hovered == id {
			*hovered = ""
		}
		return nil
	})
}
