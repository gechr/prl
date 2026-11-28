package diff

import (
	"image"
	"strings"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Bloom's viewport copies every buffer line, including empty rows used to
// align split panes and reserve space for headers. Remove this TextSource
// adapter once Bloom lets a viewport exclude display-only rows from selection.
type paneSelection struct {
	p                  *pane
	body               bloom.Child
	top, height, total int
	floor              *int
}

func (s paneSelection) Layout(bloom.Context) bloom.Child {
	// Bloom asks the laid-out text leaves for word boundaries on double-click.
	// A viewport nested in a TextSource supplies no such leaf. Put the visible
	// text underneath it for hit testing; the viewport paints the styled code.
	words := bloom.Row(
		bloom.Fixed(s.p.gutter, bloom.Space()),
		bloom.Fill(bloom.Text(s.p.wordCells).NoWrap()),
	)
	body := bloom.Overlay(words, bloom.Layer(s.body).Place(image.Rect(0, 0, s.p.width, s.height)))
	var visible bloom.Child = body
	if s.p.wrap == bloom.WrapNone && s.p.maxColumn() > 0 {
		// Keep selections in document columns as the visible pane pans.
		visible = bloom.Row(
			bloom.Fixed(s.p.wordX, bloom.Space()),
			bloom.Fixed(s.p.width, body),
			bloom.Fixed(s.p.maxColumn()-s.p.wordX, bloom.Space()),
		)
	}
	return bloom.Column(
		bloom.Fixed(s.top, bloom.Space()),
		bloom.Fixed(s.height, visible),
		bloom.Fixed(max(0, s.total-s.top-s.height), bloom.Space()),
	)
}

// The surrounding Scroll gives Bloom document-relative selection coordinates.
// Only the visible viewport is drawn, even when a drag spans many screens.
func (s paneSelection) SelectedText(span bloom.Span) string {
	p := s.p
	// A drag ending on the pinned header reaches the start of the visible code.
	if floor := *s.floor; floor > 0 && span.Start.Y == floor-1 && span.End.Y >= floor {
		span.Start.Y = floor
		if !span.Block {
			span.Start.X = p.gutter
		}
	}
	span.Start.X -= p.gutter
	span.End.X -= p.gutter
	at := func(cell image.Point) bloom.Pos { return p.geometry.PosAt(cell) }
	end := func(cell image.Point) bloom.Pos {
		pos := at(cell)
		if pos.Col >= len(p.buffer.Text(pos.Line)) || cell.X < 0 {
			return pos
		}
		// A click past a soft wrap already points at the start of the next
		// visual row. Only include the grapheme actually under the pointer.
		if at(image.Pt(0, cell.Y+1)) == pos {
			return pos
		}
		return p.buffer.Next(pos)
	}
	var lines []string
	if span.Block {
		for y := span.Start.Y; y <= span.End.Y && y < s.total; y++ {
			from := at(image.Pt(span.Start.X, y))
			to := end(image.Pt(span.End.X, y))
			if p.cells[from.Line].Line != 0 {
				lines = append(lines, strings.TrimRight(p.buffer.TextIn(from, to), " "))
			}
		}
		return strings.Join(lines, "\n")
	}
	from, to := at(span.Start), end(span.End)
	for i := from.Line; i <= to.Line && i < len(p.cells); i++ {
		if p.cells[i].Line == 0 {
			continue
		}
		line := p.buffer.Text(i)
		if i == to.Line {
			line = line[:to.Col]
		}
		if i == from.Line {
			line = line[from.Col:]
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// TrackSelection remembers the drag endpoint in document rows. Scrolling after
// release must never change which text an existing selection copies.
func (v *View) TrackSelection(frame *bloom.Frame, leftID bloom.ID, msg tea.MouseMsg) {
	mouse := msg.Mouse()
	switch msg.(type) {
	case tea.MouseClickMsg:
		v.selectionFloor = 0
		return
	case tea.MouseMotionMsg:
		if mouse.Button != tea.MouseLeft {
			return
		}
	case tea.MouseReleaseMsg:
		if mouse.Button != tea.MouseLeft && mouse.Button != tea.MouseNone {
			return
		}
	default:
		return
	}
	v.selectionFloor = 0
	if rect, ok := frame.Rect(pinnedHeaderID); ok && image.Pt(mouse.X, mouse.Y).In(rect) {
		geo, _ := frame.Viewport(leftID)
		v.selectionFloor = geo.Row + 1
	}
}

func (p *pane) prepareSelection(method ansi.Method) {
	// Reuse Bloom's own tab stops, grapheme widths and soft-wrap boundaries.
	p.reader = bloom.New(bloom.WithWidthMethod(method))
	const id bloom.ID = "source"
	p.reader.Render(p.TextWidth(), 1, bloom.Viewport(p.buffer).Wrap(p.wrap).ID(id))
	p.geometry, _ = p.reader.Frame().Viewport(id)
}

func (p *pane) selectable(body bloom.Child, top, height, column int, floor *int) bloom.Child {
	column = min(column, p.maxColumn())
	if p.wordTop != top || p.wordHeight != height || p.wordX != column {
		p.wordTop, p.wordHeight, p.wordX = top, height, column
		pos := p.at(top)
		pos.X = column
		p.wordCells = p.reader.Render(
			p.TextWidth(),
			height,
			bloom.Viewport(p.buffer).Wrap(p.wrap).At(pos),
		)
	}
	total := p.starts[len(p.cells)]
	view := bloom.Scroll(
		paneSelection{p: p, body: body, top: top, height: height, total: total, floor: floor},
		top,
	)
	if p.wrap == bloom.WrapNone && p.maxColumn() > 0 {
		return view.X(column)
	}
	return view
}
