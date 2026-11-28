package main

import (
	"strings"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/diff"
)

const reviewBodyID bloom.ID = "review-body"

const diffScrollbarGap = 1

func reviewBarStyle() bloom.ScrollbarStyle {
	return bloom.ScrollbarStyle{
		Thumb: "█", ThumbStyle: lg.NewStyle().Foreground(colorAccent),
		Track: "┃", TrackStyle: lg.NewStyle().Foreground(colorAccent).Faint(true),
	}
}

// Each document owns its root so a selection or queued drag tick cannot follow
// navigation to a different PR. The position is shared by mouse and keyboard.
type reviewViewport struct {
	patch              *diff.Document
	projection         *diff.View
	root               *bloom.Root
	measure            *bloom.Root
	buffer             *bloom.Buffer
	measured           bloom.ViewportView
	pos                bloom.ViewportPos
	key                prKey
	text               string
	wrap               bloom.WrapMode
	method             ansi.Method
	width              int
	barGap             int
	rawWidest          int
	height             int
	animations         bool
	fileScroll         anim.Value
	fileScrollGeometry bloom.ViewportView
	pointer            scrollPointer
}

func (m tuiModel) reviewWidthMethod() ansi.Method {
	if m.p == nil {
		return ansi.WcWidth
	}
	return m.p.widthMethod()
}

func (m *tuiModel) syncDiffView() {
	m.diffView = m.reviewViewport(
		m.diffView,
		m.diffKey,
		m.diff,
		m.patch,
		m.diffConfig().wrapMode(),
		m.diffContentViewport(),
		diffScrollbarGap,
	)
}

func (m *tuiModel) syncDetailView() {
	m.detailView = m.reviewViewport(
		m.detailView,
		m.detailKey,
		strings.Join(m.detailLines, nl),
		nil,
		bloom.WrapNone,
		m.detailViewport(),
		0,
	)
}

func (m tuiModel) reviewViewport(
	old *reviewViewport,
	key prKey,
	text string,
	patch *diff.Document,
	wrap bloom.WrapMode,
	height, requestedGap int,
) *reviewViewport {
	width, method := max(0, m.width-tuiScrollbarWidth), m.reviewWidthMethod()
	barGap := min(requestedGap, max(0, width-1))
	width -= barGap
	if old != nil && old.key == key && old.patch == patch && old.text == text &&
		old.method == method && old.wrap == wrap &&
		(patch == nil || old.width == width) {
		old.width, old.barGap = width, barGap
		old.sizeBody(height)
		return old
	}
	v := &reviewViewport{
		patch: patch, text: text, key: key,
		measure: bloom.New(bloom.WithWidthMethod(method)),
		width:   width, height: height, barGap: barGap, method: method, wrap: wrap,
		animations: m.cfg == nil || m.cfg.TUI.Animations.Enabled,
	}
	if patch == nil {
		v.buffer = bloom.NewBuffer(text)
		if wrap == bloom.WrapNone && requestedGap != 0 {
			v.measure.Render(1, 1, bloom.Viewport(v.buffer).ID(reviewBodyID))
			geo, _ := v.measure.Frame().Viewport(reviewBodyID)
			v.rawWidest = geo.Widest
		}
	} else {
		v.projection = patch.Project(width, method, m.diffConfig().options())
		v.projection.OnFileClick = v.jumpToFile
		v.fileScroll = navigationMotion()
	}
	if old != nil && old.key == key {
		v.pos = old.pos
		if patch != nil && old.patch == patch {
			v.pos = v.projection.Reflow(old.projection, old.pos)
		}
	}
	v.resetInput()
	v.sizeBody(height)
	return v
}

func (v *reviewViewport) resetInput() {
	v.pointer = scrollPointer{}
	v.root = bloom.New(
		bloom.WithWidthMethod(v.method),
		bloom.WithClipboard(copyToClipboard),
		bloom.WithCopyFlash(v.animations),
		// Diff headers jump on release. There is no double-click action to disambiguate.
		bloom.WithClickDelay(v.projection == nil),
		bloom.WithSelectionStyle(lg.NewStyle().Background(colorSelectionBG)),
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
	bar := bloom.ScrollbarOf(reviewBodyID).Style(reviewBarStyle())
	return bloom.Row(
		bloom.Fill(body),
		bloom.Fixed(v.barGap, bloom.Space()),
		bloom.Fixed(tuiScrollbarWidth, bar),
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
	// The projection shares one horizontal offset across its panes.
	if v.projection != nil {
		pos.X = 0
	}
	v.pos = pos
	return nil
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
		v.scrollTo(v.measured.Pos)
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

func (v *reviewViewport) jumpToFile(row int) tea.Cmd {
	geo := v.geometry()
	target := min(row, max(0, geo.TotalRows-geo.Rows))
	if !v.animations || !anim.Animates() {
		return v.scrollTo(geo.AtRow(target))
	}
	v.fileScrollGeometry = geo
	return v.fileScroll.Play(float64(geo.Row), float64(target))
}

func (v *reviewViewport) updateFileScroll(msg anim.FrameMsg) tea.Cmd {
	if v == nil || !v.fileScroll.Animating() {
		return nil
	}
	cmd := v.fileScroll.Update(msg)
	v.scrollTo(v.fileScrollGeometry.AtRow(v.fileScroll.Int()))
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
