package diff

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/x/human"
)

const (
	DefaultSplitWidth = 160
	panes             = 2
	signWidth         = 2                           // sign and following space
	minSplitWidth     = panes * (1 + signWidth + 1) // rail, sign, space and text per pane
	wheelColumns      = 3                           // match Bloom's viewport wheel step
)

type ChangeStyle struct {
	Line, Word, Gutter lg.Style
}

type Options struct {
	Layout                      string
	SplitMinWidth               int
	LineNumbers                 bool
	Light                       bool
	NoWrap                      bool
	Commentable                 bool
	Base, Panel, Header, Number lg.Style
	Gap                         lg.Style
	FileTitle                   lg.Style
	Added, Removed              ChangeStyle
	Comment, Selected           lg.Style
	ThreadPanel, ThreadRail     lg.Style
	ThreadTitle                 lg.Style
	ThreadLine                  color.Color
	ThreadOutdated              color.Color
	ThreadResolved              color.Color
	ReplyButton, ReplyHover     lg.Style
	EditButton, EditHover       lg.Style
	DeleteButton, DeleteHover   lg.Style
	ThreadAuthor                func(login string) (string, lg.Style)
	ThreadTime                  func(time.Time) string
	ThreadCollapsed             func(id string, resolved bool) bool
	Threads                     []Thread
	Drafts                      map[Anchor]Draft
	DraftMark                   lg.Style
	Composer                    *Composer
}

type headerRow struct {
	text         string
	style        lg.Style
	file         bool
	thread       string
	footerThread *Thread
	comment      *Comment
	editorStart  bool
	collapsed    bool
	discussion   threadRow
	old          bool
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
	composerFirst, composerLast int // inclusive source IDs in unified diff order
	OnFileClick                 func(row int) tea.Cmd
	OnReply                     func(string) tea.Cmd
	OnResolve                   func(string, bool) tea.Cmd
	OnEditComment               func(thread string, id int64) tea.Cmd
	OnDeleteComment             func(thread string, id int64) tea.Cmd
	OnThreadToggle              func(string) tea.Cmd
	comment                     commentSelection
	threads                     []threadPosition
	editorRow                   int
	replyTo                     *LineRange // live anchor while the reply editor is attached to its thread
	selectionFloor              int        // first visible row when a drag ends on the pinned header
	left, right                 pane
	Split                       bool
	options                     Options
	links                       map[string]string
	digits                      int
	column                      int               // shared horizontal offset in an unwrapped diff
	headers                     map[int]headerRow // full-width labels by visual row
	fileRows                    []int             // sorted visual rows at which a new file begins
}

// Project rebuilds only geometry on resize. Both layouts reference the same source lines.
func (d *Document) Project(width int, method ansi.Method, opts Options) *View {
	minWidth := opts.SplitMinWidth
	if minWidth <= 0 {
		minWidth = DefaultSplitWidth
	}
	v := &View{
		Split:   opts.Layout == "split" || (opts.Layout != "unified" && width >= minWidth),
		options: opts, links: d.links, editorRow: -1,
	}
	if e := opts.Composer; e != nil && e.Thread == "" {
		first, _ := d.reviewLine(e.Range.Start)
		last, _ := d.reviewLine(e.Range.End)
		if first != nil && last != nil {
			v.composerFirst, v.composerLast = first.ID, last.ID
		}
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
	if opts.Commentable || opts.LineNumbers {
		gutter = 1 + len(commentMark) // rail and a three-cell sign or comment button
	}
	if opts.LineNumbers {
		gutter += v.digits
		if !v.Split {
			gutter += v.digits + 1
		}
	}
	v.left.gutter = min(gutter, max(0, v.left.width-1))
	v.right.gutter = min(gutter, max(0, v.right.width-1))
	headers := make(map[int]headerRow)
	var left, right []sourceLine
	discussions := discussionLayout{
		view:    v,
		method:  method,
		threads: opts.Threads,
		after:   make(map[Anchor][]int),
		placed:  make(map[int]bool),
		editor:  opts.Composer,
	}
	fileThreads := make(map[string][]int)
	discussions.replyUnloaded = opts.Composer != nil && opts.Composer.Thread != ""
	for i, t := range opts.Threads {
		if opts.Composer != nil && t.ID == opts.Composer.Thread {
			discussions.replyUnloaded = false
		}
		if t.Outdated || t.Range.End.Line == 0 {
			path := t.Range.End.Path
			fileThreads[path] = append(fileThreads[path], i)
		} else {
			discussions.after[t.Range.End] = append(discussions.after[t.Range.End], i)
		}
	}
	appendHeader := func(h headerRow, source int) {
		headers[len(left)] = h
		left = append(left, sourceLine{ID: source})
		if v.Split {
			right = append(right, sourceLine{ID: source})
		}
	}
	discussionEnd := -1
	discussions.emit = func(h headerRow, source int) {
		if h.discussion == threadHeading && len(left) == discussionEnd &&
			(!h.collapsed || !headers[len(left)-1].collapsed) {
			appendHeader(headerRow{style: opts.Base, thread: h.thread}, source)
		}
		appendHeader(h, source)
		discussionEnd = len(left)
	}
	// A missing final newline belongs to its source side. Pair the code first,
	// then show the annotation on the affected side without a review anchor.
	appendRow := func(l, r sourceLine) {
		left = append(left, l)
		if v.Split {
			right = append(right, r)
		}
		if l.noNewline || r.noNewline {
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
		discussions.afterLine(l.Anchor, l.ID)
		discussions.afterLine(r.Anchor, r.ID)
		if l.oldLine > 0 {
			discussions.afterLine(Anchor{Path: l.Path, Line: l.oldLine, Old: true}, l.ID)
		}
	}
	for _, b := range d.blocks {
		if b.id != 0 {
			appendHeader(b.heading(width, method, opts), b.id)
			for _, i := range fileThreads[b.filePath] {
				discussions.thread(i, b.id)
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

	// Threads whose file or line disappeared from the patch remain readable.
	for i := range opts.Threads {
		if !discussions.placed[i] {
			discussions.thread(i, 0)
		}
	}
	if opts.Composer != nil && !discussions.editorPlaced {
		discussions.composer(0, "")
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
			switch {
			case header.file:
				v.fileRows = append(v.fileRows, row)
			case header.discussion == threadHeading:
				v.threads = append(v.threads, threadPosition{id: header.thread, row: row})
			case header.editorStart:
				v.editorRow = row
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
		label := ansi.SGR(ansi.AttrItalic) + b.meta + ansi.SGR(ansi.AttrNoItalic)
		return headerRow{
			text:  "▌⋯ " + label + " ⋯",
			style: opts.Gap,
		}
	case b.meta == "":
		return headerRow{
			text:  strings.Repeat("─", max(0, width)),
			style: opts.Panel.Foreground(opts.Number.GetForeground()).Faint(true),
		}
	case b.filePath == "":
		return headerRow{text: "▌" + b.meta, style: opts.Header}
	}
	add := lg.NewStyle().Foreground(opts.Added.Gutter.GetForeground())
	remove := lg.NewStyle().Foreground(opts.Removed.Gutter.GetForeground())
	counts := LineStats(b.added, b.removed, add, remove)
	countWidth := method.StringWidth(counts)
	const headerPadding = 1
	titleWidth := max(0, width-countWidth-headerPadding-1)
	var suffix string
	if b.mode != "" && titleWidth > method.StringWidth(b.mode)+1 {
		suffix = " " + opts.FileTitle.Render(b.mode)
		titleWidth -= method.StringWidth(suffix)
	}
	const newLabel = "(new)"
	if b.newFile && titleWidth > len(newLabel)+1 {
		suffix = " " + opts.FileTitle.Italic(true).Render(newLabel) + suffix
		titleWidth -= 1 + len(newLabel)
	}
	title := opts.FileTitle.Bold(true).Render(method.Truncate(" "+b.meta, titleWidth, "…")) + suffix
	gap := max(1, width-method.StringWidth(title)-countWidth-headerPadding)
	return headerRow{text: title + strings.Repeat(" ", gap) + counts, style: opts.Panel, file: true}
}

// LineStats formats file counts. An additions-only file keeps its zero deletion count.
func LineStats(added, removed int64, add, remove lg.Style) string {
	var counts []string
	if added > 0 {
		counts = append(counts, add.Render("+"+human.FormatNumber(added, ",")))
	}
	if removed > 0 || added > 0 {
		counts = append(counts, remove.Render("-"+human.FormatNumber(removed, ",")))
	}
	return strings.Join(counts, " ")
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
	v.restoreComment(old.comment)
	v.column = min(old.column, max(v.left.maxColumn(), v.right.maxColumn()))
	if pos.Line >= len(old.left.cells) {
		return bloom.ViewportEnd
	}
	row := old.left.visual(pos)
	if prev := old.headers[row]; prev.thread != "" {
		start, ok := v.ThreadRow(prev.thread)
		if ok {
			previous, _ := old.ThreadRow(prev.thread)
			target := start + row - previous
			if next := v.headers[target]; next.thread != prev.thread ||
				(next.collapsed && !prev.collapsed) {
				// Keep the folded heading below the pinned file header.
				target = max(0, start-1)
			}
			return v.left.at(target)
		}
	}
	// A split pane may show padding while its peer is still wrapping. Anchor
	// to the first source character visible on that row in the populated pane.
	p := &old.left
	if old.Split && p.cells[pos.Line].Line == 0 {
		p = &old.right
	}
	src := p.geometry.PosAt(image.Pt(0, row))
	if target, i := v.locate(p.cells[src.Line].Anchor); target != nil {
		cell, _ := target.geometry.CellOf(bloom.Pos{Line: i, Col: src.Col})
		return v.left.at(cell.Y)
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
	return v.left.at(row)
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
	maxColumn := p.maxColumn()
	sharedLimit := max(v.left.maxColumn(), v.right.maxColumn())
	pos.X = min(v.column, maxColumn)
	node := bloom.Viewport(p.buffer).Style(v.options.Panel).
		ID(id).
		At(pos).
		Wrap(p.wrap).
		OnScroll(func(next bloom.ViewportPos) tea.Cmd {
			if next.X != pos.X {
				if maxColumn == sharedLimit {
					v.column = next.X
				}
				return nil
			}
			if scroll == nil {
				return nil
			}
			next.X = 0
			return scroll(next)
		}).
		Gutter(p.gutter, func(r bloom.GutterRow) string {
			return v.gutter(p, r)
		}).
		Marks(func(i int, _ string) []bloom.Mark {
			if i < 0 || i >= len(p.cells) {
				return nil
			}
			if v.selected(p.cells[i]) {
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
			if v.selected(p.cells[i]) {
				return v.options.Selected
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
	if v.options.NoWrap && maxColumn < sharedLimit {
		// The narrower pane uses the same wheel range as the native scrollbar.
		return node.On(on.Scroll(func(dx, _ int) tea.Cmd {
			if dx == 0 {
				return on.Pass
			}
			v.column = min(max(v.column+dx*wheelColumns, 0), sharedLimit)
			return nil
		}))
	}
	return node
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
	if v.Split && c.Sign == 0 && c.Text == "" {
		return v.options.Header.Render(strings.Repeat(" ", p.gutter))
	}
	style := v.options.Number
	if c.Sign == '+' || c.Sign == '-' {
		style = v.change(c.Sign).Gutter
	}
	railStyle := v.options.Panel.Foreground(style.GetForeground())
	if v.selected(c) {
		style = style.Background(v.options.Selected.GetBackground())
		railStyle = style.Foreground(v.options.Comment.GetBackground())
	}
	rail := railStyle.Render("▌")
	markStyle := v.options.Comment
	_, saved := v.draftAt(c)
	if saved {
		markStyle = v.options.DraftMark
	}
	mark := v.options.Commentable && (saved || v.buttonAt(c, p)) &&
		p.gutter > len(commentMark)
	if r.Continued && mark {
		padding := strings.Repeat(" ", p.gutter-1-len(commentMark))
		return rail + style.Render(padding) + markStyle.Render(commentMark)
	}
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
			numbers = num(c.Line, c.Old)
		} else {
			old, newLine := c.oldLine, c.Line
			if c.Old {
				old, newLine = c.Line, 0
			}
			numbers = num(old, true) + gap + num(newLine, false)
		}
	}
	sign := string(c.Sign) + " "
	if v.options.Commentable || v.options.LineNumbers {
		sign = " " + sign
	}
	if mark {
		return rail + numbers + markStyle.Render(commentMark)
	}
	return rail + numbers + style.Render(sign)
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

func (v *View) discussionRect(old bool) image.Rectangle {
	if v.Split && !old {
		return image.Rect(v.left.width, 0, v.left.width+v.right.width, 1)
	}
	return image.Rect(0, 0, v.left.width, 1)
}

func (v *View) headerLayer(row, y int, pinned bool) bloom.LayerNode {
	label := v.headers[row]
	var content bloom.Child = bloom.Text(label.text).Truncate().Style(label.style).Selectable()
	if label.discussion != 0 {
		content = v.discussionRow(label, content)
	}
	// Inline SGR resets leave transparent spaces. Paint the panel beneath them
	// so neither pane's line-number gutter shows through the heading.
	box := bloom.Box(lg.NewStyle().Background(label.style.GetBackground()), content)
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
	bounds := image.Rect(0, 0, v.left.width+v.right.width, 1)
	if label.discussion != 0 {
		bounds = v.discussionRect(label.old)
	}
	return layer.Place(bounds.Add(image.Pt(0, y)))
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
	if e := v.options.Composer; e != nil && v.editorRow >= 0 && v.editorRow < top+height &&
		v.editorRow+e.Height > top {
		lines := e.Range
		if v.replyTo != nil {
			lines = *v.replyTo
		}
		rect := v.discussionRect(lines.End.Old)
		rect.Min.Y = v.editorRow - top
		rect.Max.Y = rect.Min.Y + e.Height
		labels = append(labels, bloom.Layer(e.Render(rect.Dx(), e.Height, v.replyTo)).Place(rect))
	}
	start := 0
	if pinned {
		labels = append(labels, v.headerLayer(pinnedRow, 0, true))
		start = 1
	}
	for y := start; y < min(height, total-top); y++ {
		if e := v.options.Composer; e != nil && top+y >= v.editorRow &&
			top+y < v.editorRow+e.Height {
			continue
		}
		if _, ok := v.headers[top+y]; ok {
			labels = append(labels, v.headerLayer(top+y, y, false))
		}
	}
	return bloom.Overlay(base, labels...)
}
