package diff

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	DefaultSplitWidth = 160
	panes             = 2
	signWidth         = 2                           // sign and following space
	minSplitWidth     = panes * (1 + signWidth + 1) // rail, sign, space and text per pane
)

type ChangeStyle struct {
	Line, Word, Gutter lg.Style
}

type Options struct {
	Layout                      string
	SplitMinWidth               int
	LineNumbers                 bool
	NoWrap                      bool
	Base, Panel, Header, Number lg.Style
	Added, Removed              ChangeStyle
}

type headerRow struct {
	text  string
	style lg.Style
	file  bool
}

type pane struct {
	cells                      []sourceLine
	starts                     []int // visual row of each buffer line, followed by total height
	buffer                     *bloom.Buffer
	geometry                   bloom.ViewportView
	reader                     *bloom.Root
	wordTop, wordHeight, wordX int
	wordCells                  string
	wrap                       bloom.WrapMode
	width, gutter              int
}

type View struct {
	OnFileClick    func(row int) tea.Cmd
	selectionFloor int // first visible row when a drag ends on the pinned header
	left, right    pane
	Split          bool
	options        Options
	links          map[string]string
	digits         int
	column         int               // shared horizontal offset in an unwrapped diff
	headers        map[int]headerRow // full-width labels by visual row
	fileRows       []int             // sorted visual rows at which a new file begins
}

// Project rebuilds only geometry on resize. Both layouts reference the same source lines.
func (d *Document) Project(width int, method ansi.Method, opts Options) *View {
	minWidth := opts.SplitMinWidth
	if minWidth <= 0 {
		minWidth = DefaultSplitWidth
	}
	v := &View{
		Split:   opts.Layout == "split" || (opts.Layout != "unified" && width >= minWidth),
		options: opts, links: d.links,
	}
	// Each pane needs a content cell even if the user explicitly requests split.
	v.Split = v.Split && width >= minSplitWidth
	v.left.wrap, v.right.wrap = bloom.WrapChars, bloom.WrapChars
	if opts.NoWrap {
		v.left.wrap, v.right.wrap = bloom.WrapNone, bloom.WrapNone
	}
	v.left.width = width
	if v.Split {
		v.left.width = width / panes
		v.right.width = width - v.left.width
	}
	v.headers = make(map[int]headerRow)
	v.digits = len(strconv.Itoa(d.maxLine))
	gutter := 1 + signWidth // rail, sign and space
	if opts.LineNumbers {
		gutter += v.digits + 1
		if !v.Split {
			gutter += v.digits + 1
		}
	}
	v.left.gutter = min(gutter, max(0, v.left.width-1))
	v.right.gutter = min(gutter, max(0, v.right.width-1))
	headers := make(map[int]headerRow)
	var left, right []sourceLine
	// A missing final newline belongs to its source side. Pair the code first,
	// then show the annotation on the affected side without a review anchor.
	appendRow := func(l, r sourceLine) {
		left = append(left, l)
		if v.Split {
			right = append(right, r)
		}
		if !l.noNewline && !r.noNewline {
			return
		}
		annotation := func(c sourceLine) sourceLine {
			note := sourceLine{ID: c.ID}
			if c.noNewline {
				note.Text = missingNewline
			}
			return note
		}
		left = append(left, annotation(l))
		if v.Split {
			right = append(right, annotation(r))
		}
	}
	for _, b := range d.blocks {
		if b.id != 0 {
			headers[len(left)] = b.heading(width, method, opts)
			left = append(left, sourceLine{ID: b.id})
			if v.Split {
				right = append(right, sourceLine{ID: b.id})
			}
			continue
		}
		if !v.Split {
			if len(b.right) > 0 && b.right[0].Sign == ' ' {
				context := *b.right[0]
				context.oldLine = b.left[0].Line
				appendRow(context, sourceLine{})
				continue
			}
			for _, c := range b.left {
				appendRow(*c, sourceLine{})
			}
			for _, c := range b.right {
				appendRow(*c, sourceLine{})
			}
			continue
		}
		for i := range max(len(b.left), len(b.right)) {
			var l, r sourceLine
			if i < len(b.left) {
				l = *b.left[i]
			}
			if i < len(b.right) {
				r = *b.right[i]
			}
			if l.ID == 0 {
				l.ID = r.ID
			}
			if r.ID == 0 {
				r.ID = l.ID
			}
			appendRow(l, r)
		}
	}

	lh := v.left.heights(left, method)
	var rh []int
	if v.Split {
		rh = v.right.heights(right, method)
	}
	row := 0
	for i, l := range left {
		if header, ok := headers[i]; ok {
			v.headers[row] = header
			if header.file {
				v.fileRows = append(v.fileRows, row)
			}
		}
		n := lh[i]
		if v.Split {
			n = max(n, rh[i])
			v.right.append(right[i], row, rh[i], n)
		}
		v.left.append(l, row, lh[i], n)
		row += n
	}
	v.left.finish(row)
	v.left.prepareSelection(method)
	if v.Split {
		v.right.finish(row)
		v.right.prepareSelection(method)
	}
	return v
}

func (b block) heading(width int, method ansi.Method, opts Options) headerRow {
	switch {
	case b.gap:
		return headerRow{
			text:  "▌⋯ " + lg.NewStyle().Italic(true).Render(b.meta) + " ⋯",
			style: opts.Header,
		}
	case b.meta == "":
		return headerRow{
			text:  strings.Repeat("─", max(0, width)),
			style: opts.Panel.Foreground(opts.Number.GetForeground()).Faint(true),
		}
	case b.counts == "":
		return headerRow{text: "▌" + b.meta, style: opts.Header}
	}
	add, remove, _ := strings.Cut(b.counts, " ")
	const headerPadding = 1
	titleWidth := max(0, width-len(b.counts)-headerPadding-1)
	var suffix string
	if b.mode != "" && titleWidth > method.StringWidth(b.mode)+1 {
		suffix = " " + b.mode
		titleWidth -= method.StringWidth(suffix)
	}
	const newLabel = "(new)"
	if b.newFile && titleWidth > len(newLabel)+1 {
		suffix = " " + lg.NewStyle().Italic(true).Render(newLabel) + suffix
		titleWidth -= 1 + len(newLabel)
	}
	title := lg.NewStyle().Bold(true).Render(method.Truncate(" "+b.meta, titleWidth, "…")) + suffix
	gap := max(1, width-method.StringWidth(title)-len(b.counts)-headerPadding)
	addStyle := lg.NewStyle().Foreground(opts.Added.Gutter.GetForeground())
	removeStyle := lg.NewStyle().Foreground(opts.Removed.Gutter.GetForeground())
	counts := addStyle.Render(add) + " " + removeStyle.Render(remove)
	return headerRow{text: title + strings.Repeat(" ", gap) + counts, style: opts.Panel, file: true}
}

func (p *pane) maxColumn() int {
	return max(0, p.geometry.Widest-p.TextWidth())
}

// HorizontalTarget binds the scrollbar to the pane with the furthest content.
func (v *View) HorizontalTarget(leftID bloom.ID) (bloom.ID, bool) {
	if !v.options.NoWrap {
		return "", false
	}
	if v.Split && v.right.maxColumn() > v.left.maxColumn() {
		return rightID, true
	}
	return leftID, v.left.maxColumn() > 0
}

func (v *View) TextWidth() int { return v.left.TextWidth() }

func (p *pane) TextWidth() int { return max(1, p.width-p.gutter) }

// Ask Bloom how it wraps tabs and graphemes, using the same width method as the live view.
func (p *pane) heights(cells []sourceLine, method ansi.Method) []int {
	result := make([]int, len(cells))
	if p.wrap == bloom.WrapNone {
		for i := range result {
			result[i] = 1
		}
		return result
	}
	lines := make([]string, len(cells))
	for i, c := range cells {
		lines[i] = c.Text
	}
	buffer := new(bloom.Buffer)
	buffer.SetLines(lines...)
	root := bloom.New(bloom.WithWidthMethod(method))
	const id bloom.ID = "measure"
	root.Render(p.TextWidth(), 1, bloom.Viewport(buffer).ID(id).Wrap(p.wrap))
	geo, _ := root.Frame().Viewport(id)
	for row := range geo.TotalRows {
		result[geo.AtRow(row).Line]++
	}
	return result
}

func (p *pane) append(c sourceLine, start, height, total int) {
	p.cells = append(p.cells, c)
	p.starts = append(p.starts, start)
	for i := height; i < total; i++ {
		p.cells = append(p.cells, sourceLine{ID: c.ID})
		p.starts = append(p.starts, start+i)
	}
}

func (p *pane) finish(total int) {
	lines := make([]string, len(p.cells))
	for i, c := range p.cells {
		lines[i] = c.Text
	}
	p.buffer = new(bloom.Buffer)
	p.buffer.SetLines(lines...)
	p.starts = append(p.starts, total)
}

func (p *pane) visual(pos bloom.ViewportPos) int {
	line := min(max(0, pos.Line), len(p.cells))
	if line == len(p.cells) {
		return p.starts[line]
	}
	return p.starts[line] + min(pos.Row, p.starts[line+1]-p.starts[line]-1)
}

func (p *pane) at(row int) bloom.ViewportPos {
	row = min(max(0, row), max(0, p.starts[len(p.cells)]-1))
	line, ok := slices.BinarySearch(p.starts, row)
	if !ok {
		line--
	}
	return bloom.ViewportPos{Line: line, Row: row - p.starts[line]}
}

// Reflow keeps the source at the top when paired and sequential rows change places.
func (v *View) Reflow(old *View, pos bloom.ViewportPos) bloom.ViewportPos {
	v.column = min(old.column, max(v.left.maxColumn(), v.right.maxColumn()))
	if pos.Line >= len(old.left.cells) {
		return bloom.ViewportEnd
	}
	id := old.left.cells[pos.Line].ID
	for i, c := range v.left.cells {
		if c.ID == id {
			return v.left.at(v.left.starts[i] + min(pos.Row, v.left.starts[i+1]-v.left.starts[i]-1))
		}
	}
	if v.Split {
		for i, c := range v.right.cells {
			if c.ID == id {
				return v.left.at(v.right.starts[i])
			}
		}
	}
	return v.left.at(old.left.visual(pos))
}

// AnchorAt maps a terminal cell to a GitHub review line in either layout.
func (v *View) AnchorAt(frame *bloom.Frame, leftID bloom.ID, point image.Point) (Anchor, bool) {
	if rect, ok := frame.Rect(pinnedHeaderID); ok && point.In(rect) {
		return Anchor{}, false
	}
	for _, pane := range []struct {
		id bloom.ID
		p  *pane
	}{{leftID, &v.left}, {rightID, &v.right}} {
		rect, ok := frame.Rect(pane.id)
		if !ok || !point.In(rect) {
			continue
		}
		geo, ok := frame.Viewport(pane.id)
		cell := point.Sub(rect.Min)
		if !ok || geo.Row+cell.Y >= geo.TotalRows {
			break
		}
		line := geo.PosAt(cell).Line
		a, found := pane.p.AnchorAt(line)
		if !found || cell.X == 0 {
			break
		}
		if !v.Split && v.options.LineNumbers && cell.X <= v.digits &&
			pane.p.cells[line].oldLine > 0 {
			a.Old, a.Line = true, pane.p.cells[line].oldLine
		}
		return a, true
	}
	return Anchor{}, false
}

// AnchorAt uses the pane's buffer line returned by Bloom's PosAt. Headers and padding have no anchor.
func (p *pane) AnchorAt(line int) (Anchor, bool) {
	if line < 0 || line >= len(p.cells) {
		return Anchor{}, false
	}
	a := p.cells[line].Anchor
	return a, a.Line != 0
}

func (v *View) pane(
	p *pane,
	id bloom.ID,
	pos bloom.ViewportPos,
	scroll func(bloom.ViewportPos) tea.Cmd,
) bloom.ViewportNode {
	pos.X = min(v.column, p.maxColumn())
	return bloom.Viewport(p.buffer).Style(v.options.Panel).
		ID(id).
		At(pos).
		Wrap(p.wrap).
		OnScroll(func(next bloom.ViewportPos) tea.Cmd {
			if next.X != pos.X {
				v.column = next.X
			}
			next.X = 0
			if scroll == nil {
				return nil
			}
			return scroll(next)
		}).
		Gutter(p.gutter, func(r bloom.GutterRow) string {
			return v.gutter(p, r)
		}).
		Marks(func(i int, _ string) []bloom.Mark {
			if i < 0 || i >= len(p.cells) {
				return nil
			}
			var marks []bloom.Mark
			for _, span := range p.cells[i].emphasis {
				marks = append(
					marks,
					bloom.Mark{Start: span[0], End: span[1], Style: v.change(p.cells[i].Sign).Word},
				)
			}
			return marks
		}).
		LineStyle(func(i int) lg.Style {
			if i < 0 || i >= len(p.cells) {
				return lg.Style{}
			}
			switch sign := p.cells[i].Sign; sign {
			case '+', '-':
				return v.change(sign).Line
			case 0:
				return v.options.Header
			default:
				return v.options.Base
			}
		})
}

func (v *View) change(sign byte) ChangeStyle {
	if sign == '-' {
		return v.options.Removed
	}
	return v.options.Added
}

func (v *View) gutter(p *pane, r bloom.GutterRow) string {
	if r.Line < 0 || r.Line >= len(p.cells) {
		return v.options.Panel.Render(strings.Repeat(" ", p.gutter))
	}
	c := p.cells[r.Line]
	style := v.options.Number
	if c.Sign == '+' || c.Sign == '-' {
		style = v.change(c.Sign).Gutter
	}
	rail := v.options.Panel.Foreground(style.GetForeground()).Render("▌")
	if c.Line == 0 || r.Continued {
		return rail + style.Render(strings.Repeat(" ", max(0, p.gutter-1)))
	}
	num := func(line int, old bool) string {
		if line == 0 {
			return style.Render(strings.Repeat(" ", v.digits))
		}
		numStyle := style
		if link := v.links[c.Path]; link != "" {
			side := "R"
			if old {
				side = "L"
			}
			numStyle = numStyle.Hyperlink(link + side + strconv.Itoa(line))
		}
		return numStyle.Render(lg.PlaceHorizontal(v.digits, lg.Right, strconv.Itoa(line)))
	}
	var numbers string
	gap := style.Render(" ")
	if v.options.LineNumbers {
		if v.Split {
			numbers = num(c.Line, c.Old) + gap
		} else {
			old, newLine := c.oldLine, c.Line
			if c.Old {
				old, newLine = c.Line, 0
			}
			numbers = num(old, true) + gap + num(newLine, false) + gap
		}
	}
	return rail + numbers + style.Render(string(c.Sign)+" ")
}

const (
	rightID        bloom.ID = "diff-right"
	pinnedHeaderID bloom.ID = "diff-pinned-file"
)

// A one-row viewport keeps its only row available for reading source.
func (v *View) pinnedHeader(top, height int) (int, bool) {
	if top == 0 || height < 2 {
		return 0, false
	}
	i, exact := slices.BinarySearch(v.fileRows, top)
	if exact || i == 0 {
		return 0, false
	}
	return v.fileRows[i-1], true
}

func (v *View) headerLayer(row, y int, pinned bool) bloom.LayerNode {
	label := v.headers[row]
	text := bloom.Text(label.text).Truncate().Style(label.style).Selectable()
	// Inline SGR resets leave transparent spaces. Paint the panel beneath them
	// so neither pane's line-number gutter shows through the heading.
	box := bloom.Box(lg.NewStyle().Background(label.style.GetBackground()), text)
	if label.file && v.OnFileClick != nil {
		box = box.ID(bloom.ID("diff-file-" + strconv.Itoa(row))).On(on.Click(func() tea.Cmd {
			v.column = 0
			return v.OnFileClick(row)
		}))
	}
	layer := bloom.Layer(box)
	if pinned {
		layer = layer.ID(pinnedHeaderID)
	}
	return layer.Place(image.Rect(0, y, v.left.width+v.right.width, y+1))
}

func (v *View) Node(
	leftID bloom.ID,
	pos bloom.ViewportPos,
	height int,
	scroll func(bloom.ViewportPos) tea.Cmd,
) bloom.Child {
	left := v.pane(&v.left, leftID, pos, scroll)
	total := v.left.starts[len(v.left.cells)]
	top := min(v.left.visual(pos), max(0, total-height))
	pinnedRow, pinned := v.pinnedHeader(top, height)
	base := v.left.selectable(left, top, height, v.column, &v.selectionFloor)
	if v.Split {
		right := v.pane(&v.right, rightID, v.right.at(top), func(next bloom.ViewportPos) tea.Cmd {
			if scroll == nil {
				return nil
			}
			return scroll(v.left.at(v.right.visual(next)))
		})
		base = bloom.Row(
			bloom.Fixed(v.left.width, base),
			bloom.Fill(v.right.selectable(right, top, height, v.column, &v.selectionFloor)),
		)
	}
	var labels []bloom.LayerNode
	start := 0
	if pinned {
		labels = append(labels, v.headerLayer(pinnedRow, 0, true))
		start = 1
	}
	for y := start; y < min(height, total-top); y++ {
		if _, ok := v.headers[top+y]; ok {
			labels = append(labels, v.headerLayer(top+y, y, false))
		}
	}
	return bloom.Overlay(base, labels...)
}
