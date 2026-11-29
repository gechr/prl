package diff

import (
	"image"
	"slices"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
)

const commentMark = "[+]"

type commentLine struct {
	Anchor

	hunk, row, id int
	right         bool
}

type commentSelection struct {
	hover, start, end commentLine
	drag, keyboard    bool
}

type threadPosition struct {
	id  string
	row int
}

func (v *View) EditorRow() int { return v.editorRow }

func (v *View) ThreadRow(id string) (int, bool) {
	if id == "" {
		return 0, false
	}
	for _, t := range v.threads {
		if t.id == id {
			return t.row, true
		}
	}
	return 0, false
}

func (v *View) NextThread(row, step int) (string, int, bool) {
	i, found := slices.BinarySearchFunc(
		v.threads,
		row,
		func(t threadPosition, n int) int { return t.row - n },
	)
	if step < 0 {
		i--
	} else if found {
		i++
	}
	if i < 0 || i >= len(v.threads) {
		return "", 0, false
	}
	t := v.threads[i]
	return t.id, t.row, true
}

func (c *commentSelection) lines() LineRange {
	if c.start.Line == 0 || c.end.Line == 0 {
		return LineRange{}
	}
	if c.start.id > c.end.id {
		return LineRange{Start: c.end.Anchor, End: c.start.Anchor}
	}
	return LineRange{Start: c.start.Anchor, End: c.end.Anchor}
}

func (v *View) KeyboardComment() bool { return v.comment.keyboard }

func (v *View) ClearComment() { v.comment = commentSelection{} }

func (v *View) buttonAt(c sourceLine, p *pane) bool {
	h := v.comment.hover
	return h.Line != 0 && c.Path == h.Path && (p == &v.right) == h.right &&
		(c.Anchor == h.Anchor || (h.Old && c.oldLine == h.Line))
}

func (v *View) draftAt(c sourceLine) (Draft, bool) {
	if d, ok := v.options.Drafts[c.Anchor]; ok {
		return d, true
	}
	if c.oldLine > 0 {
		d, ok := v.options.Drafts[Anchor{Path: c.Path, Old: true, Line: c.oldLine}]
		return d, ok
	}
	return Draft{}, false
}

func (v *View) selected(c sourceLine) bool {
	lines := v.comment.lines()
	first, last := min(
		v.comment.start.id,
		v.comment.end.id,
	), max(
		v.comment.start.id,
		v.comment.end.id,
	)
	if e := v.options.Composer; lines.End.Line == 0 && e != nil && e.Thread == "" {
		lines = e.Range
		first, last = v.composerFirst, v.composerLast
	}
	if first == 0 || c.Line == 0 || c.Path != lines.End.Path {
		return false
	}
	if v.Split && lines.Start.Old == lines.End.Old {
		return c.Old == lines.End.Old && c.Line >= lines.Start.Line && c.Line <= lines.End.Line
	}
	return c.ID >= first && c.ID <= last
}

func (v *View) lineAtRow(row int, right, oldContext bool) commentLine {
	p := &v.left
	if right && v.Split {
		p = &v.right
	}
	if row < 0 || row >= p.starts[len(p.cells)] {
		return commentLine{}
	}
	pos := p.at(row)
	c := p.cells[pos.Line]
	if c.Line == 0 {
		return commentLine{}
	}
	a := c.Anchor
	if oldContext && c.oldLine != 0 {
		a.Old, a.Line = true, c.oldLine
	}
	return commentLine{
		Anchor: a,
		hunk:   c.hunk,
		id:     c.ID,
		row:    p.starts[pos.Line],
		right:  right && v.Split,
	}
}

// A context line can carry its old coordinate in a unified projection.
func (v *View) locate(a Anchor) (*pane, int) {
	if a.Line == 0 {
		return nil, 0
	}
	p := &v.left
	if v.Split && !a.Old {
		p = &v.right
	}
	for i, c := range p.cells {
		if c.Anchor == a || (a.Old && c.Path == a.Path && c.oldLine == a.Line) {
			return p, i
		}
	}
	return nil, 0
}

func (v *View) restoreComment(c commentSelection) {
	if !v.options.Commentable || (!c.keyboard && !c.drag) {
		return
	}
	restore := func(a Anchor) commentLine {
		if p, i := v.locate(a); p != nil {
			return v.lineAtRow(p.starts[i], p == &v.right, a.Old)
		}
		return commentLine{}
	}
	c.start, c.end = restore(c.start.Anchor), restore(c.end.Anchor)
	if c.start.Line != 0 {
		c.hover = c.end
		v.comment = c
	}
}

func (v *View) commentHit(
	frame *bloom.Frame,
	leftID bloom.ID,
	mouse tea.Mouse,
) (commentLine, bool) {
	point := image.Pt(mouse.X, mouse.Y)
	if rect, ok := frame.Rect(pinnedHeaderID); ok && point.In(rect) {
		return commentLine{}, false
	}
	for _, id := range []bloom.ID{leftID, rightID} {
		rect, ok := frame.Rect(id)
		if !ok || !point.In(rect) {
			continue
		}
		geo, ok := frame.Viewport(id)
		if !ok {
			return commentLine{}, false
		}
		p := &v.left
		if id == rightID {
			p = &v.right
		}
		x := point.X - rect.Min.X
		hit := v.lineAtRow(
			geo.Row+point.Y-rect.Min.Y,
			id == rightID,
			v.comment.drag && v.comment.start.Old,
		)
		return hit, v.options.Commentable && x >= p.gutter-len(commentMark)-1 && x < p.gutter-1 &&
			p.gutter > len(commentMark)
	}
	return commentLine{}, false
}

func (c *commentSelection) extend(to commentLine, split bool) bool {
	from := c.start
	if to.Line == 0 || to.Path != from.Path || to.hunk != from.hunk ||
		(split && to.right != from.right) {
		return false
	}
	c.end = to
	return true
}

// CommentMouse claims only gestures which start on the gutter button.
func (v *View) CommentMouse(
	frame *bloom.Frame,
	leftID bloom.ID,
	msg tea.MouseMsg,
) (Draft, bool) {
	mouse := msg.Mouse()
	at, button := v.commentHit(frame, leftID, mouse)
	c := &v.comment
	switch msg.(type) {
	case tea.MouseClickMsg:
		if mouse.Button != tea.MouseLeft {
			return Draft{}, false
		}
		v.ClearComment()
		if button && at.Line != 0 {
			*c = commentSelection{start: at, end: at, hover: at, drag: true}
			return Draft{}, true
		}
	case tea.MouseMotionMsg:
		if mouse.Button == tea.MouseNone {
			if c.drag {
				v.ClearComment()
			}
			if !c.keyboard {
				c.hover = at
			}
		} else if c.drag {
			if !c.extend(at, v.Split) {
				c.end = commentLine{}
			}
			return Draft{}, true
		}
	case tea.MouseReleaseMsg:
		if !c.drag || (mouse.Button != tea.MouseLeft && mouse.Button != tea.MouseNone) {
			break
		}
		defer v.ClearComment()
		if !c.extend(at, v.Split) {
			return Draft{}, true
		}
		lines := c.lines()
		if lines.Start == lines.End {
			p := &v.left
			if at.right {
				p = &v.right
			}
			if d, ok := v.draftAt(p.cells[p.at(at.row).Line]); ok {
				return d, true
			}
		}
		return Draft{Range: lines}, true
	}
	return Draft{}, false
}

// SelectLine starts at a visible source line, preferring the new side.
func (v *View) SelectLine(top, height int) bool {
	_, pinned := v.pinnedHeader(top, height)
	first := top
	if pinned {
		first++
	}
	for row := first; row < top+height; row++ {
		at := v.lineAtRow(row, v.Split, false)
		if at.Line == 0 && v.Split {
			at = v.lineAtRow(row, false, false)
		}
		if at.Line != 0 {
			v.comment = commentSelection{start: at, end: at, hover: at, keyboard: true}
			return true
		}
	}
	return false
}

func (v *View) SelectedRange() LineRange { return v.comment.lines() }

func (v *View) MoveComment(step int, extend, swap bool) int {
	c := &v.comment
	at := c.end
	row := at.row + step
	total := v.left.starts[len(v.left.cells)]
	for row >= 0 && row < total {
		right := at.right
		if swap {
			right = !right
		}
		next := v.lineAtRow(row, right, extend && at.Old)
		if v.Split && step != 0 && !extend && next.Line == 0 {
			other := v.lineAtRow(row, !right, false)
			if other.row != at.row {
				next = other
			}
		}
		if next.Line != 0 && next.Anchor != at.Anchor {
			if extend {
				if !c.extend(next, v.Split) {
					return at.row
				}
			} else {
				c.start, c.end = next, next
			}
			c.hover = next
			return next.row
		}
		if step == 0 {
			break
		}
		row += step
	}
	return at.row
}
