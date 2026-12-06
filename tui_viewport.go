package main

import (
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/desktop"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/render"
)

const reviewBodyID bloom.ID = "review-body"

const diffScrollbarGap = 1

// Each document owns its root so a selection or queued drag tick cannot follow
// navigation to a different PR. The position is shared by mouse and keyboard.
type reviewViewport struct {
	patch          *diff.Document
	projection     *diff.View
	root           *bloom.Root
	measure        *bloom.Root
	buffer         *bloom.Buffer
	measured       bloom.ViewportView
	pos            bloom.ViewportPos
	threads        *threadSnapshot
	composer       *inlineComposer
	editorHeight   int
	commentable    bool
	draftGen       int
	threadFocus    string
	threadRow      int
	key            github.PRKey
	text           string
	wrap           bloom.WrapMode
	method         ansi.Method
	width          int
	barGap         int
	rawWidest      int
	height         int
	animations     bool
	scrollMotion   anim.Value
	scrollGeometry bloom.ViewportView
	pointer        scrollPointer
}

func (v *reviewViewport) resetInput() {
	v.pointer = scrollPointer{}
	v.root = bloom.New(
		bloom.WithWidthMethod(v.method),
		bloom.WithTooltips(bloom.Tooltips{}),
		bloom.WithClipboard(desktop.Copy),
		bloom.WithCopyFlash(v.animations),
		// Diff headers jump on release. There is no double-click action to disambiguate.
		bloom.WithClickDelay(v.projection == nil),
		bloom.WithSelectionStyle(lg.NewStyle().Background(render.ColorSelectionBG)),
	)
}

// Reserve a horizontal track only while a clipped diff has hidden columns.
func (v *reviewViewport) sizeBody(height int) (bloom.ID, bool) {
	v.height = max(0, height)
	if height < 2 || v.barGap == 0 || v.wrap != bloom.WrapNone {
		return "", false
	}
	id, overflow := reviewBodyID, v.rawWidest > v.width
	if v.projection != nil {
		id, overflow = v.projection.HorizontalTarget(reviewBodyID)
	}
	if overflow {
		v.height--
	}
	return id, overflow
}

func (v *reviewViewport) withScrollbar(body bloom.Child) bloom.Child {
	bar := bloom.ScrollbarOf(reviewBodyID)
	return bloom.Row(
		bloom.Fill(body),
		bloom.Fixed(v.barGap, bloom.Space()),
		bloom.Fixed(tuiScrollbarWidth, verticalScrollbar(bar)),
	)
}

func (v *reviewViewport) node() bloom.Child {
	if v.projection != nil {
		return v.projection.Node(
			reviewBodyID,
			v.pos,
			v.height,
			v.scrollTo,
		)
	}
	return bloom.Viewport(v.buffer).Wrap(v.wrap).ID(reviewBodyID).At(v.pos).Selectable().
		OnScroll(v.scrollTo)
}

func (v *reviewViewport) scrollTo(pos bloom.ViewportPos) tea.Cmd {
	before := v.pos
	v.setPosition(pos)
	if v.pos != before {
		v.threadFocus = ""
	}
	return nil
}

func (v *reviewViewport) setPosition(pos bloom.ViewportPos) {
	// The projection shares one horizontal offset across its panes.
	if v.projection != nil {
		pos.X = 0
	}
	v.pos = pos
}

// Before the first frame, and between a scroll and the following View, the
// geometry is needed for paging and session snapshots at the new position.
func (v *reviewViewport) geometry() bloom.ViewportView {
	if v == nil || v.width <= 0 || v.height <= 0 {
		return bloom.ViewportView{}
	}
	if geo, ok := v.root.Frame().Viewport(reviewBodyID); ok && v.matches(geo) {
		return geo
	}
	if !v.matches(v.measured) {
		v.measure.Render(v.width, v.height, v.node())
		v.measured, _ = v.measure.Frame().Viewport(reviewBodyID)
		v.setPosition(v.measured.Pos)
	}
	return v.measured
}

func (v *reviewViewport) matches(geo bloom.ViewportView) bool {
	width := v.width
	if v.projection != nil {
		width = v.projection.TextWidth()
	}
	pos := geo.Pos
	if v.projection != nil {
		pos.X = 0
	}
	return pos == v.pos && geo.Width == width && geo.Rows == v.height
}

func (v *reviewViewport) offset() int { return v.geometry().Row }

func (v *reviewViewport) setOffset(row int) {
	if v != nil {
		v.scrollTo(v.geometry().AtRow(row))
	}
}

// Keep the first row free for the pinned file header.
func (v *reviewViewport) reveal(first, last int) {
	geo := v.geometry()
	if first <= geo.Row {
		v.setOffset(max(0, first-1))
	} else if last >= geo.Row+geo.Rows {
		v.setOffset(last - geo.Rows + 1)
	}
}

func (v *reviewViewport) nextThread(step int) (string, int, bool) {
	if v.threadFocus != "" {
		return v.projection.NextThread(v.threadRow, step)
	}
	return v.projection.NextThread(v.offset(), step)
}

func (v *reviewViewport) jumpToRow(row int) tea.Cmd {
	v.threadFocus = ""
	geo := v.geometry()
	target := max(0, min(row, geo.TotalRows-geo.Rows))
	if !v.animations || !anim.Animates() {
		return v.scrollTo(geo.AtRow(target))
	}
	v.scrollGeometry = geo
	return v.scrollMotion.Play(float64(geo.Row), float64(target))
}

func (v *reviewViewport) updateScrollMotion(msg anim.FrameMsg) tea.Cmd {
	if v == nil || !v.scrollMotion.Animating() {
		return nil
	}
	cmd := v.scrollMotion.Update(msg)
	v.setPosition(v.scrollGeometry.AtRow(v.scrollMotion.Int()))
	return cmd
}

func (v *reviewViewport) pageRows() int {
	rows := v.geometry().Rows
	if v != nil && v.projection != nil {
		return max(1, rows-1) // The pinned file header occupies the first row.
	}
	return rows
}

func (v *reviewViewport) scroll(delta int) {
	if v != nil {
		v.scrollTo(v.geometry().Down(delta))
	}
}

func (v *reviewViewport) snapshot() string {
	return v.measure.Render(v.width, v.height, v.node())
}

func (m tuiModel) reviewWidthMethod() ansi.Method {
	if m.p == nil {
		return ansi.WcWidth
	}
	return m.p.WidthMethod()
}

func (m *tuiModel) syncDiffView() {
	m.diffView = m.reviewViewport(
		m.diffView,
		m.diffKey,
		m.diff,
		m.patch,
		m.diffConfig().WrapMode(),
		m.diffContentViewport(),
		diffScrollbarGap,
	)
}

func (m *tuiModel) syncDetailView() {
	m.detailView = m.reviewViewport(
		m.detailView,
		m.detailKey,
		strings.Join(m.detailLines, constant.Newline),
		nil,
		bloom.WrapNone,
		m.detailViewport(),
		0,
	)
}

func (m tuiModel) diffOptions(threads *threadSnapshot) diff.Options {
	opts := diffOptions(m.diffConfig())
	if threads == nil {
		return opts
	}
	opts.Threads = threads.threads
	opts.ThreadCollapsed = threads.collapsed
	if p, resolver := m.p, m.resolver; p != nil {
		compact := render.CompactTimeAtWidth(m.width - m.listPrefixWidth())
		opts.ThreadTime = func(stamp time.Time) string { return p.RenderTimeAgo(stamp, compact, false) }
		opts.ThreadAuthor = func(login string) (string, lg.Style) {
			author := render.BuildAuthorModel(login, resolver)
			return author.Display, p.AuthorStyle(author)
		}
	}
	return opts
}

func (m tuiModel) reviewViewport(
	old *reviewViewport,
	key github.PRKey,
	text string,
	patch *diff.Document,
	wrap bloom.WrapMode,
	height, requestedGap int,
) *reviewViewport {
	width, method := max(0, m.width-tuiScrollbarWidth), m.reviewWidthMethod()
	barGap := min(requestedGap, max(0, width-1))
	width -= barGap
	commentable := patch != nil && m.canCommentOnDiff(key)
	var threads *threadSnapshot
	var editor *inlineComposer
	var editorHeight int
	if commentable {
		if patch == m.diffCache[key].patch {
			threads = m.threadSnapshot(key)
		}
		if m.inline != nil && m.inline.target.key == key {
			editor = m.inline
			editorHeight = max(1, min(inlineEditorHeight, height-inlineContextRows))
			if editor.target.thread != "" && editorHeight < diff.MinComposerFrameHeight {
				// The compact editor gets a separate closing rail. Keep the
				// comment it belongs to visible above that rail.
				editorHeight = max(1, editorHeight-1)
			}
		}
	}
	if old != nil && old.key == key && old.patch == patch && old.text == text &&
		old.method == method && old.wrap == wrap && old.threads == threads &&
		old.commentable == commentable && (patch == nil || old.draftGen == m.inlineDraftGen) &&
		old.composer == editor && old.editorHeight == editorHeight &&
		(patch == nil || old.width == width) {
		old.width, old.barGap = width, barGap
		old.sizeBody(height)
		return old
	}
	v := &reviewViewport{
		patch:        patch,
		text:         text,
		key:          key,
		threads:      threads,
		composer:     editor,
		editorHeight: editorHeight,
		measure:      bloom.New(bloom.WithWidthMethod(method)),
		width:        width,
		height:       height,
		barGap:       barGap,
		method:       method,
		wrap:         wrap,
		animations:   m.cfg == nil || m.cfg.TUI.Animations.Enabled,
	}
	if patch == nil {
		v.buffer = bloom.NewBuffer(text)
		if wrap == bloom.WrapNone && requestedGap != 0 {
			v.measure.Render(1, 1, bloom.Viewport(v.buffer).ID(reviewBodyID))
			geo, _ := v.measure.Frame().Viewport(reviewBodyID)
			v.rawWidest = geo.Widest
		}
	} else {
		opts := m.diffOptions(threads)
		opts.Commentable = commentable
		if commentable {
			opts.Drafts = m.diffDrafts(key)
		}
		v.draftGen = m.inlineDraftGen
		if editor != nil {
			opts.Composer = &diff.Composer{
				CommentID: editor.target.commentID,
				Range:     editor.target.lines,
				Thread:    editor.target.thread,
				Height:    editorHeight,
				Render:    editor.render,
			}
		}
		v.commentable = opts.Commentable
		v.projection = patch.Project(width, method, opts)
		v.projection.OnReply = func(thread string) tea.Cmd { return func() tea.Msg { return inlineReplyMsg{key: key, thread: thread} } }
		v.projection.OnThreadToggle = func(thread string) tea.Cmd { return func() tea.Msg { return inlineFoldMsg{key: key, thread: thread} } }
		v.projection.OnResolve = func(thread string, resolved bool) tea.Cmd {
			return func() tea.Msg { return threadResolutionRequest{key: key, thread: thread, resolved: resolved} }
		}
		v.projection.OnEditComment = func(thread string, id int64) tea.Cmd {
			return func() tea.Msg { return inlineEditMsg{key: key, thread: thread, id: id} }
		}
		v.projection.OnDeleteComment = func(thread string, id int64) tea.Cmd {
			return func() tea.Msg { return deleteCommentRequest{key: key, thread: thread, id: id} }
		}
		v.projection.OnFileClick = v.jumpToRow
		v.scrollMotion = navigationMotion()
	}
	if old != nil && old.key == key {
		v.pos = old.pos
		if patch != nil && old.patch == patch {
			v.pos = v.projection.Reflow(old.projection, old.pos)
			if row, ok := v.projection.ThreadRow(old.threadFocus); ok {
				v.threadFocus, v.threadRow = old.threadFocus, row
			}
		}
	}
	v.resetInput()
	v.sizeBody(height)
	if editor != nil && old != nil && old.composer == editor && old.projection != nil &&
		old.projection.EditorRow() != v.projection.EditorRow() {
		prev, geo := old.projection.EditorRow(), old.geometry()
		if prev >= 0 && prev < geo.Row+geo.Rows && prev+old.editorHeight > geo.Row {
			row := v.projection.EditorRow()
			v.reveal(row, row+editorHeight-1)
		}
	}
	return v
}

func (m tuiModel) activeReviewViewport() *reviewViewport {
	if m.confirmUsesDialog() {
		return nil
	}
	switch m.view {
	case tuiViewDiff:
		return m.diffView
	case tuiViewDetail:
		return m.detailView
	case tuiViewList:
		return nil
	}
	return nil
}

func reviewBarStyle(track, thumb string) bloom.ScrollbarStyle {
	return bloom.ScrollbarStyle{
		Thumb: thumb, ThumbStyle: lg.NewStyle().Foreground(render.ColorAccent),
		Track: track, TrackStyle: lg.NewStyle().Foreground(render.ColorAccent).Faint(true),
	}
}
