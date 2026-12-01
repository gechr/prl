package diff

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/canvas"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/markdown"
	"github.com/gechr/prl/internal/timefmt"
)

// LineRange uses GitHub file coordinates, inclusive at both ends.
type LineRange struct {
	Start Anchor `json:"start"`
	End   Anchor `json:"end"`
}

func (r LineRange) Label() string {
	path := clean(r.End.Path)
	if ref := r.lineReference(); ref != "" {
		return path + threadSeparator + ref
	}
	return path
}

func (r LineRange) lineReference() string {
	if r.End.Line == 0 {
		return ""
	}
	line := func(a Anchor) string {
		side := "R"
		if a.Old {
			side = "L"
		}
		return fmt.Sprintf("%s%d", side, a.Line)
	}
	if r.Start.Line != 0 && r.Start != r.End {
		return line(r.Start) + "-" + line(r.End)
	}
	return line(r.End)
}

type Comment struct {
	ID                 int64
	CanEdit, CanDelete bool
	Author, Body, URL  string
	CreatedAt          time.Time
}

type Thread struct {
	Range                        LineRange
	ID                           string
	RootID                       int64
	Comments                     []Comment
	Outdated, Resolved, CanReply bool
	CanChangeResolution          bool
}

func (t *Thread) Comment(id int64) *Comment {
	for i := range t.Comments {
		if t.Comments[i].ID == id {
			return &t.Comments[i]
		}
	}
	return nil
}

// Draft identifies the line whose gutter button reopens a saved comment.
type Draft struct {
	CommentID int64
	Range     LineRange
	Thread    string
}

// Composer follows its line range when the panes reflow.
type Composer struct {
	CommentID int64
	Range     LineRange
	Thread    string
	Height    int
	Render    func(width, height int, replyTo *LineRange) bloom.Child
}

// MinComposerFrameHeight leaves room for a border, input and actions.
const MinComposerFrameHeight = 5

// ComposerFrameFits reports whether the editor has room for its titled border.
func ComposerFrameFits(width, height int) bool {
	const minWidth = 8
	return width >= minWidth && height >= MinComposerFrameHeight
}

const (
	discussionIndent     = 2 // rail and space on each side of a conversation
	threadSeparator      = " · "
	threadOutdatedLabel  = "outdated"
	threadResolvedLabel  = "resolved"
	threadExpandedArrow  = "▾"
	threadCollapsedArrow = "▸"
)

type threadRow uint8

const (
	threadBody threadRow = iota + 1
	threadHeading
	threadFooter
)

// discussionLayout keeps paired code aligned around inline conversations.
// These rows have no code anchor, so copying a patch omits discussion text.
type discussionLayout struct {
	view          *View
	method        ansi.Method
	mixer         canvas.Mixer
	threads       []Thread
	after         map[Anchor][]int
	placed        map[int]bool
	editor        *Composer
	editorPlaced  bool
	replyUnloaded bool
	emit          func(headerRow, int)
}

func (l *discussionLayout) afterLine(a Anchor, source int) {
	if a.Line == 0 {
		return
	}
	for _, i := range l.after[a] {
		l.thread(i, source)
	}
	if e := l.editor; e != nil && (e.Thread == "" || l.replyUnloaded) && e.Range.End == a {
		l.composer(source, "")
	}
}

func (l *discussionLayout) composer(source int, thread string) {
	l.editorPlaced = true
	for i := range l.editor.Height {
		l.emit(headerRow{editorStart: i == 0, thread: thread}, source)
	}
}

func (l *discussionLayout) author(c *Comment) headerRow {
	panel := l.view.options.ThreadPanel
	login := clean(c.Author)
	if login == "" {
		login = "Ghost"
	}
	name, suffix := "@"+login, ""
	style := panel
	if resolve := l.view.options.ThreadAuthor; resolve != nil {
		display, author := resolve(login)
		if display = clean(display); display != "" && display != login {
			name, suffix = display, " ("+login+")"
		}
		const tint = 0.13
		style = author.Background(l.mixer.Mix(panel.GetBackground(), author.GetForeground(), tint))
	}
	label := style.Bold(true).Render(name) + style.Render(suffix)
	return headerRow{text: label, style: style, comment: c}
}

func (l *discussionLayout) thread(i, source int) {
	if l.placed[i] {
		return
	}
	l.placed[i] = true
	t := l.threads[i]
	rect := l.view.discussionRect(t.Range.End.Old)
	width := max(1, rect.Dx()-2*discussionIndent)
	emit := func(h headerRow) {
		if h.discussion == 0 {
			h.discussion = threadBody
		}
		h.thread = t.ID
		h.old = t.Range.End.Old
		l.emit(h, source)
	}
	editing := l.editor != nil && l.editor.Thread == t.ID
	collapsed := !editing && l.view.options.ThreadCollapsed != nil &&
		l.view.options.ThreadCollapsed(t.ID, t.Resolved)
	panel := l.view.options.ThreadPanel
	emit(l.heading(t, rect.Dx(), collapsed))
	if collapsed {
		return
	}
	for j, c := range t.Comments {
		emit(headerRow{style: panel})
		emit(l.author(&t.Comments[j]))
		if editing && l.editor.CommentID != 0 && l.editor.CommentID == c.ID {
			l.view.replyTo = &l.threads[i].Range
			l.composer(source, t.ID)
			continue
		}
		lines := markdown.Lines(
			t.ID+"/"+strconv.Itoa(j),
			c.Body,
			width,
			l.method,
			l.view.options.Light,
		)
		for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
			lines = lines[1:]
		}
		for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
			lines = lines[:len(lines)-1]
		}
		if len(lines) != 0 {
			emit(headerRow{style: panel})
		}
		for _, line := range lines {
			for wrapped := range strings.SplitSeq(l.method.Hardwrap(line, width, true), "\n") {
				emit(headerRow{text: wrapped, style: panel})
			}
		}
	}
	if editing && !l.editorPlaced {
		l.view.replyTo = &l.threads[i].Range
		if ComposerFrameFits(rect.Dx(), l.editor.Height) {
			emit(headerRow{style: panel})
		} else {
			emit(headerRow{style: panel, discussion: threadFooter})
		}
		l.composer(source, t.ID)
		return
	}
	footer := headerRow{style: panel, discussion: threadFooter}
	if t.CanReply || t.CanChangeResolution {
		footer.footerThread = &l.threads[i]
		emit(headerRow{style: panel})
	}
	emit(footer)
}

func (l *discussionLayout) heading(t Thread, width int, collapsed bool) headerRow {
	const headingChrome = 6 // two corners, arrow and three spaces
	titleStyle := l.view.options.ThreadTitle
	parts := []string{clean(t.Range.End.Path)}
	appendPart := func(label string, fg color.Color) {
		if fg != nil {
			label = ansi.NewStyle().ForegroundColor(fg).String() + label +
				ansi.NewStyle().ForegroundColor(titleStyle.GetForeground()).String()
		}
		parts = append(parts, label)
	}
	if ref := t.Range.lineReference(); ref != "" {
		appendPart(ref, l.view.options.ThreadLine)
	}
	if t.Outdated {
		appendPart(threadOutdatedLabel, l.view.options.ThreadOutdated)
	}
	if t.Resolved {
		appendPart(threadResolvedLabel, l.view.options.ThreadResolved)
	}
	// Reset only intensity after each separator so the hover colours span the title.
	intensity := ansi.NewStyle().Normal()
	if titleStyle.GetBold() {
		intensity = intensity.Bold()
	}
	separator := ansi.NewStyle().Faint().String() + threadSeparator + intensity.String()
	title := strings.Join(parts, separator)
	if over := l.method.StringWidth(title) - max(1, width-headingChrome); over > 0 {
		title = l.method.TruncateLeft(title, over+1, "…")
	}
	border := ThreadBorder()
	arrow := threadExpandedArrow
	if collapsed {
		arrow = threadCollapsedArrow
		border.TopLeft, border.TopRight = " ", " "
	}
	prefix := border.TopLeft + " " + arrow + " " + title + " "
	rule := strings.Repeat(border.Top, max(0, width-l.method.StringWidth(prefix)-1))
	return headerRow{
		text:       prefix + rule + border.TopRight,
		style:      titleStyle,
		collapsed:  collapsed,
		discussion: threadHeading,
	}
}

// ThreadBorder frames both a review conversation and its attached reply editor.
func ThreadBorder() lg.Border {
	border := lg.RoundedBorder()
	border.Top, border.Bottom = "╌", "╌"
	border.Left, border.Right = "¦", "¦"
	return border
}

func (v *View) discussionRow(label headerRow, text bloom.Child) bloom.Child {
	border := ThreadBorder()
	rail := v.options.ThreadRail
	edge := func(glyphs string) bloom.SlotNode {
		return bloom.Fixed(
			discussionIndent,
			bloom.Box(v.options.ThreadPanel, bloom.Text(glyphs).NoWrap().Style(rail)),
		)
	}
	if label.discussion == threadBody {
		if label.comment != nil {
			text = v.commentHeader(label, text)
		}
		bar := bloom.Fixed(
			1,
			bloom.Text(border.Left).Style(rail.Background(v.options.ThreadPanel.GetBackground())),
		)
		pad := bloom.Fixed(1, bloom.Space())
		return bloom.Row(bar, pad, bloom.Fill(text), pad, bar)
	}
	rule := lg.NewStyle().Border(border, true, false, false, false).
		BorderForeground(rail.GetForeground())
	if label.discussion == threadFooter {
		t := label.footerThread
		if t == nil {
			return bloom.Row(
				edge(border.BottomLeft+border.Bottom),
				bloom.Fill(bloom.Box(rule, nil)),
				edge(border.Bottom+border.BottomRight),
			)
		}
		return bloom.Row(
			edge(border.BottomLeft+border.Bottom),
			bloom.Fill(bloom.Box(rule.MarginRight(1), nil)),
			bloom.Auto(v.threadButtons(t)),
			bloom.Fixed(1, bloom.Space()),
			edge(border.Bottom+border.BottomRight),
		)
	}
	toggle := bloom.Text(label.text).NoWrap().Selectable().
		ID(bloom.ID("diff-fold-" + label.thread)).
		Style(label.style).HoverStyle(label.style.Reverse(true))
	if v.OnThreadToggle != nil {
		toggle = toggle.On(on.Click(func() tea.Cmd { return v.OnThreadToggle(label.thread) }))
	}
	return toggle
}

func (v *View) commentHeader(label headerRow, author bloom.Child) bloom.Child {
	c := label.comment
	if !c.CreatedAt.IsZero() && v.options.ThreadTime != nil {
		stamp := v.options.ThreadTime(c.CreatedAt)
		if url := clean(c.URL); url != "" {
			stamp = ansi.SetHyperlink(url) + stamp + ansi.ResetHyperlink()
		}
		style := label.style.Bold(false)
		timestamp := bloom.Text(stamp).Truncate().Selectable().Style(style).
			Tooltip(timefmt.Tooltip(c.CreatedAt, time.Now()))
		author = bloom.Row(bloom.Auto(author), bloom.Auto(bloom.Text("·").Style(style)), bloom.Auto(timestamp)).
			Gap(1)
	}
	gap := bloom.Fixed(1, bloom.Space())
	items := []bloom.Child{bloom.Fill(author)}
	button := func(title, prefix string, style, hover lg.Style, click func(string, int64) tea.Cmd) {
		node := bloom.Text(title).NoWrap().ID(bloom.ID(prefix + strconv.FormatInt(c.ID, 10))).
			Style(style).HoverStyle(hover).
			On(on.Click(func() tea.Cmd { return click(label.thread, c.ID) }))
		items = append(items, gap, bloom.Auto(node))
	}
	if c.CanEdit && v.OnEditComment != nil {
		button("Edit", "diff-edit-", v.options.EditButton, v.options.EditHover, v.OnEditComment)
	}
	if c.CanDelete && v.OnDeleteComment != nil {
		button(
			"Delete",
			"diff-delete-",
			v.options.DeleteButton,
			v.options.DeleteHover,
			v.OnDeleteComment,
		)
	}
	// Match the inset of the rightmost thread-footer pill.
	if len(items) == 1 {
		return author
	}
	return bloom.Row(append(items, gap)...)
}

func (v *View) threadButtons(t *Thread) bloom.Child {
	var buttons []bloom.Child
	button := func(title, id string) bloom.TextNode {
		return bloom.Text(title).NoWrap().ID(bloom.ID(id + t.ID)).
			Style(v.options.ReplyButton).HoverStyle(v.options.ReplyHover)
	}
	if t.CanChangeResolution {
		title := "Resolve"
		if t.Resolved {
			title = "Unresolve"
		}
		control := button(title, "diff-resolve-")
		if v.OnResolve != nil {
			control = control.On(
				on.Click(func() tea.Cmd { return v.OnResolve(t.ID, !t.Resolved) }),
			)
		}
		buttons = append(buttons, bloom.Auto(control))
	}
	if t.CanReply {
		control := button("Reply", "diff-reply-")
		if v.OnReply != nil {
			control = control.On(on.Click(func() tea.Cmd { return v.OnReply(t.ID) }))
		}
		buttons = append(buttons, bloom.Auto(control))
	}
	return bloom.Row(buttons...).Gap(1)
}
