package tui

import (
	"slices"
	"strings"

	"bloomfx.dev/bloom"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/layout"
	"github.com/gechr/primer/scrollbar"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/pointer"
)

const (
	footerKeyPrefix          = "footer-key/"
	filterKeyPrefix          = "filter-key/"
	shortcutBarID   bloom.ID = "shortcut-bar"
)

type shortcutLayout struct {
	width, height int
	method        ansi.Method
	hints         []key.Hint
	labels        []string
	frame         *bloom.Frame
}

func (l *shortcutLayout) buttons(m tuiModel, enabled bool) []bloom.Child {
	buttons := make([]bloom.Child, 0, len(l.hints))
	for i, hint := range l.hints {
		button := footerButton(
			l.labels[i],
			bloom.ID(footerKeyPrefix+hint.Key),
			enabled && m.footerKeyEnabled(hint.Key),
		)
		var item bloom.Child = button
		if i == 0 {
			item = bloom.Row(bloom.Fixed(1, bloom.Space()), button)
		}
		buttons = append(buttons, item)
	}
	return buttons
}

func (m tuiModel) footerRoot() *bloom.Root {
	if reader := m.activeReviewViewport(); reader != nil {
		return reader.root
	}
	if m.screen != nil && m.listMouseActive() &&
		(m.filterInput.Focused() || m.canOpenPresetMenu(m.listSeparatorY())) {
		return m.screen.root
	}
	return nil
}

// The scroll legend describes two keys. During review navigation only the
// dismiss shortcut can act while the next PR is loading.
func (m tuiModel) footerKeyEnabled(binding string) bool {
	if binding == key.ArrowsVertical {
		return false
	}
	switch m.view {
	case tuiViewDiff:
		return !m.diffLoading || binding == tuiKeybindDiff || binding == tuiKeybindQuit
	case tuiViewDetail:
		return (!m.diffLoading && !m.detailLoading) || binding == tuiKeybindQuit
	case tuiViewList:
		return true
	}
	return false
}

func (m tuiModel) footerKeyAt(x, y int) (string, bool) {
	root := m.footerRoot()
	if root == nil {
		return "", false
	}
	prefix := footerKeyPrefix
	if m.view == tuiViewList && m.filterInput.Focused() {
		prefix = filterKeyPrefix
	}
	binding, ok := strings.CutPrefix(string(pointer.Hit(m.screen.inputFrame(root), x, y)), prefix)
	if !ok || !m.footerKeyEnabled(binding) {
		return "", false
	}
	if m.view == tuiViewList && prefix == footerKeyPrefix {
		return binding, slices.ContainsFunc(m.listHelpPairs(), func(hint key.Hint) bool {
			return hint.Key == binding
		})
	}
	return binding, true
}

func (m tuiModel) shortcutRenderer() key.Renderer {
	return key.Renderer{
		Styles: key.Styles{Key: m.styles.helpKey, Text: m.styles.helpText},
		Inline: true, Prefix: new(""),
	}
}

// Use one natural-height frame for reserving viewport rows and fitting status.
// Only a resize, a width-mode change or different shortcuts needs another layout.
func (m tuiModel) shortcutLayout(hints []key.Hint) *shortcutLayout {
	method := m.reviewWidthMethod()
	if m.screen != nil {
		for i, l := range m.screen.shortcuts {
			if l != nil && l.width == m.width && l.method == method &&
				slices.Equal(l.hints, hints) {
				m.screen.shortcuts[0], m.screen.shortcuts[i] = l, m.screen.shortcuts[0]
				return l
			}
		}
	}
	l := &shortcutLayout{width: m.width, height: 1, method: method, hints: slices.Clone(hints)}
	renderer := m.shortcutRenderer()
	for _, hint := range hints {
		l.labels = append(l.labels, renderer.Render([]key.Hint{hint}))
	}
	if m.width > 0 {
		root := bloom.New(bloom.WithWidthMethod(method))
		root.Render(m.width, 0, shortcutFlow(l.buttons(m, false)).ID(shortcutBarID))
		l.frame = root.Frame()
		rect, _ := l.frame.Rect(shortcutBarID)
		l.height = max(1, rect.Dy())
	}
	if m.screen != nil {
		m.screen.shortcuts[1], m.screen.shortcuts[0] = m.screen.shortcuts[0], l
	}
	return l
}

func (m tuiModel) helpLines(hints []key.Hint) int {
	return m.shortcutLayout(hints).height
}

func (m tuiModel) shortcutFooter(hints []key.Hint, status string) bloom.Child {
	l := m.shortcutLayout(hints)
	buttons := l.buttons(m, m.footerRoot() != nil)
	flow := shortcutFlow(buttons)
	if status == "" || m.width <= 0 {
		return flow
	}

	// The status owns the right end of the last line. Drop whole shortcuts
	// that would touch it, keeping the other lines and their hit targets.
	usable := max(1, m.width-1)
	status = l.method.Truncate(status, usable, render.ValueEllipsis)
	start := usable - l.method.StringWidth(status)
	for i := range slices.Backward(buttons) {
		rect, ok := l.frame.Rect(bloom.ID(footerKeyPrefix + hints[i].Key))
		if ok && (rect.Min.Y < l.height-1 || rect.Max.X < start) {
			break
		}
		buttons = buttons[:i]
	}
	flow = shortcutFlow(buttons)
	last := bloom.Layer(bloom.Text(status).NoWrap()).Anchor(bloom.Start, bloom.End).Offset(start, 0)
	return bloom.Column(bloom.Fixed(l.height, bloom.Overlay(flow, last)))
}

// Keep the syntax divider on a single line. When the hints wrap, put the
// actions first so a short window can clip the legends without hiding them.
func (m tuiModel) filterHints(maxRows int) (bloom.WrapNode, bloom.WrapNode, int) {
	method := m.reviewWidthMethod()
	gap := len(helpGap)
	renderer := m.shortcutRenderer()
	renderHint := func(binding, desc string) string {
		return renderer.Render([]key.Hint{{Key: binding, Desc: desc}})
	}
	enabled := m.listMouseActive()
	applyText, exitText := renderHint(key.Enter, "apply"), renderHint(key.Esc, "exit")
	if m.width < method.StringWidth(applyText) ||
		(maxRows == 1 && m.width < method.StringWidth(applyText+exitText)+gap) {
		applyText = renderer.Styles.Key.Render("apply")
		exitText = renderer.Styles.Key.Render("exit")
	}
	apply := footerButton(applyText, filterKeyPrefix+key.Enter, enabled)
	exit := footerButton(exitText, filterKeyPrefix+key.Esc, enabled)
	navigate := bloom.Text(renderHint(key.ArrowsVertical, "prev/next")).NoWrap()
	renderer.Styles = key.Styles{Key: render.StyleHeading.Bold(true), Text: render.StyleFilter}
	start := bloom.Text(renderHint("^", "start")).NoWrap()
	end := bloom.Text(renderHint("$", "end")).NoWrap()
	negate := bloom.Text(renderHint("!", "negate")).NoWrap()

	syntax := bloom.Row(bloom.Fixed(1, bloom.Space()), bloom.Wrap(start, end, negate).Gap(gap, 0))
	pipe := bloom.Text(m.styles.separator.Render("│")).NoWrap()
	actions := bloom.Wrap(apply, exit).Gap(gap, 0)
	hints := bloom.Wrap(syntax, pipe, navigate, apply, exit).Gap(gap, 0)
	if bloom.Measure(0, 0, hints).W <= m.width {
		return hints, actions, bloom.Measure(0, 0, syntax).W + gap
	}
	return bloom.Wrap(apply, exit, navigate, start, end, negate).Gap(gap, 0), actions, -1
}

func (m tuiModel) filterFooter(lines []tuiListLine) (bloom.Child, int, int) {
	room := m.height - m.listHeaderAndFilterRows() - 1 // Leave room for the separator.
	maxRows := max(1, room-1)                          // Keep one PR visible while editing.
	hints, actions, junction := m.filterHints(maxRows)
	size := bloom.Measure(m.width, 0, hints)
	rows := min(size.H, maxRows)
	viewport := max(1, room-rows)
	status := m.listScrollPosition(lines, viewport)
	if status == "" || m.width <= 0 {
		return hints, viewport, junction
	}

	method := m.reviewWidthMethod()
	usable := max(1, m.width-1)
	free := usable - size.W - len(helpGap)
	// Keep the viewport height stable as the range gains digits during a scroll.
	total := lines[len(lines)-1].group
	statusWidth := len(scrollbar.Position(total-1, total, total))
	if statusWidth > free {
		actionSize := bloom.Measure(m.width, 0, actions)
		if maxRows > actionSize.H {
			// The range includes only the PR rows above the final footer.
			rows = min(rows, maxRows-1)
			viewport = max(1, room-rows-1)
			status = method.Truncate(
				m.listScrollPosition(lines, viewport),
				usable,
				render.ValueEllipsis,
			)
			last := bloom.Row(
				bloom.Space(),
				bloom.Text(status).NoWrap(),
				bloom.Fixed(1, bloom.Space()),
			)
			return bloom.Column(bloom.Fixed(rows, hints), bloom.Fixed(1, last)), viewport, junction
		}
		hints, junction = actions, -1
		free = usable - actionSize.W - len(helpGap)
		if free <= 0 {
			return hints, viewport, junction
		}
		status = method.Truncate(status, free, render.ValueEllipsis)
	}
	last := bloom.Layer(bloom.Text(status).NoWrap()).Anchor(bloom.End, bloom.End).Offset(-1, 0)
	return bloom.Overlay(hints, last), viewport, junction
}

func footerButton(text string, id bloom.ID, enabled bool) bloom.TextNode {
	// Register hover even while hidden so the first motion after a keypress
	// can paint the control using the preceding frame's hit targets.
	style := lg.NewStyle().Inline(true)
	if enabled {
		style = footerHover(render.HoverBG)
	}
	return bloom.Text(text).NoWrap().ID(id).HoverStyle(style)
}

func footerHover(bg string) lg.Style {
	return lg.NewStyle().Inline(true).Transform(func(text string) string {
		return layout.PreserveBackground(text, bg)
	})
}

func shortcutFlow(buttons []bloom.Child) bloom.WrapNode {
	return bloom.Wrap(buttons...).Gap(len(helpGap), 0)
}
