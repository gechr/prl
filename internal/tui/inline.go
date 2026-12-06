package tui

import (
	"cmp"
	"errors"
	"image"
	"slices"
	"strings"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/flex"
	"bloomfx.dev/bloom/on"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/titlebox"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/pointer"
	"github.com/gechr/prl/internal/tui/textfield"
	"github.com/gechr/prl/internal/tui/toast"
)

const (
	inlineKey             = "i"
	inlineDraftKey        = "I"
	inlinePrevThreadKey   = "["
	inlineNextThreadKey   = "]"
	inlineFoldKey         = "z"
	inlineButtonGap       = 2
	inlineMinFieldHeight  = 5
	inlineContextRows     = 2 // sticky file header and the selected source line
	inlinePostKey         = "ctrl+s"
	inlineEditorHeight    = 11
	inlineEditUnavailable = "Cannot edit this comment"
)

type inlineTarget struct {
	key         github.PRKey
	head        string
	base        action.DiffBase // a tip SHA exists only on older, digest-less drafts
	patchDigest string
	lines       diff.LineRange
	thread      string
	commentID   int64 // nonzero when editing an existing review comment
	rootID      int64
}

func (t inlineTarget) matchesDiff(d diffFetchedMsg) bool {
	return d.patch != nil && t.head == d.headSHA && t.base.Ref != "" && t.base.Ref == d.base.Ref &&
		t.patchDigest != "" && t.patchDigest == d.patchDigest
}

// The editor is owned by the selected range or thread, independently of the
// viewport projection. Reflowing the patch preserves the text and cursor.
type inlineComposer struct {
	textfield.Field

	target       inlineTarget
	palette      diff.Options
	frame        lg.Style
	hovered      bloom.ID
	original     *diff.Comment
	originalText string
	saved        string
	err          string
	sending      bool
}

func newInlineComposer(
	target inlineTarget,
	draft string,
	palette diff.Options,
	frame lg.Style,
) *inlineComposer {
	input := textarea.New()
	input.Prompt = ""
	input.ShowLineNumbers = false
	input.EndOfBufferCharacter = ' '
	input.DynamicHeight = true
	input.MaxWidth = 0
	input.MaxHeight = 0
	input.Placeholder = "Write a comment…"
	if target.thread != "" && target.commentID == 0 {
		input.Placeholder = "Write a reply…"
	}
	styles := input.Styles()
	styles.Focused = textarea.StyleState{
		Base:        palette.Base,
		Placeholder: palette.Number,
		Selection:   palette.Selected,
	}
	styles.Cursor.Blink = false
	styles.Cursor.Color = render.ColorAccent
	input.SetStyles(styles)
	input.SetValue(draft)
	input.Focus()
	return &inlineComposer{target: target, Input: input, palette: palette, frame: frame}
}

func (e *inlineComposer) button(label string, post bool) bloom.Child {
	id := bloom.ID("inline-" + label)
	style := pillButtonStyle(
		render.StyleAccent.Bold(!post && e.target.thread != "").Padding(0, 1),
		render.ColorAccent,
		true,
	)
	if e.hovered == id || (post && e.hovered == "") {
		switch {
		case post && e.target.commentID != 0 && e.hovered == "":
			style = e.palette.EditButton
		case post && e.target.thread != "" && e.target.commentID == 0:
			style = e.palette.ReplyButton
		default:
			style = formPill(render.ColorBlack, render.ColorTitle)
		}
	}
	button := bloom.Text(label).NoWrap().Style(style).ID(id)
	if e.sending {
		return button
	}
	return button.On(buttonHover(&e.hovered, id), on.Click(func() tea.Cmd {
		return func() tea.Msg { return inlineButtonMsg{editor: e, post: post} }
	}))
}

func (e *inlineComposer) render(width, height int, replyTo *diff.LineRange) bloom.Child {
	action := tuiActionCommented.Verb()
	panel := e.palette.Panel
	if e.target.thread != "" {
		action = "Reply"
		panel = e.palette.ThreadPanel
	}
	if e.target.commentID != 0 {
		action = "Update"
		if e.sending {
			action = "Updating…"
		}
	} else if e.sending {
		action = "Posting…"
	}
	frame := e.frame
	framed := diff.ComposerFrameFits(width, height)
	if !framed {
		frame = lg.NewStyle()
	} else if e.target.thread != "" {
		frame = frame.BorderStyle(diff.ThreadBorder()).
			BorderForeground(e.palette.ThreadRail.GetForeground())
	}
	w := max(1, width-frame.GetHorizontalFrameSize())
	h := max(1, height-frame.GetVerticalFrameSize())
	field := panel
	if h >= inlineMinFieldHeight && w > inlineButtonGap {
		field = field.Padding(1)
	}
	bodyHeight := h
	if h > 1 {
		bodyHeight--
	}
	if e.err != "" && h > inlineContextRows {
		bodyHeight--
	}
	inputWidth := max(1, w-field.GetHorizontalFrameSize())
	bodyHeight = max(1, bodyHeight-field.GetVerticalFrameSize())
	body := e.Render(inputWidth, bodyHeight, e.palette.Base, e.sending)
	var rows []bloom.Child
	if e.err != "" && h > inlineContextRows {
		rows = append(rows, bloom.Fixed(1, bloom.Text(e.err).Truncate().Style(render.StyleDanger)))
	}
	rows = append(rows, bloom.Fill(bloom.Box(field, body)))
	if h > 1 {
		buttons := bloom.Row(bloom.Auto(e.button("Cancel", false)), bloom.Auto(e.button(action, true))).
			Gap(inlineButtonGap).
			Justify(flex.Center)
		rows = append(rows, bloom.Fixed(1, buttons))
	}
	background := panel.GetBackground()
	box := bloom.Box(
		frame.Background(background).BorderBackground(background),
		bloom.Column(rows...),
	)
	var child bloom.Child = box
	if framed {
		top := e.titleRow(width, replyTo, render.StyleAccent.Bold(true).Background(background))
		child = bloom.Overlay(
			box,
			bloom.Layer(bloom.Text(top).NoWrap()).Place(image.Rect(0, 0, width, 1)),
		)
	}
	return bloom.Box(panel, child).ID("inline-composer")
}

func (e *inlineComposer) titleRow(width int, replyTo *diff.LineRange, accent lg.Style) string {
	lines := e.target.lines
	if replyTo != nil {
		lines = *replyTo
	}
	title := lines.Label()
	if e.target.commentID != 0 {
		title = "Edit comment on " + title
	} else if e.target.thread != "" {
		title = "Reply to " + title
	}
	if over := lg.Width(title) - (width - titlebox.Chrome); over > 0 {
		title = ansi.TruncateLeft(title, over+1, "…")
	}
	if e.target.thread == "" {
		box := titlebox.Render(title, "", width, titlebox.Styles{Border: accent, Title: accent})
		top, _, _ := strings.Cut(box, constant.Newline)
		return top
	}
	border := diff.ThreadBorder()
	left, right := border.TopLeft, border.TopRight
	if replyTo != nil {
		left, right = border.Left, border.Right
	}
	rule := strings.Repeat(border.Top, max(0, width-lg.Width(title)-titlebox.Chrome))
	rail := e.palette.ThreadRail.Background(accent.GetBackground())
	return rail.Render(left+" ") + e.palette.ThreadTitle.Render(title) + rail.Render(" "+rule+right)
}

func (e *inlineComposer) draftBody() string {
	body := e.Input.Value()
	if strings.TrimSpace(body) == "" || (e.original != nil && body == e.originalText) {
		return ""
	}
	return body
}

type inlineButtonMsg struct {
	editor *inlineComposer
	post   bool
}

type inlineFoldMsg struct {
	key    github.PRKey
	thread string
}

type inlineReplyMsg struct {
	key    github.PRKey
	thread string
}

type inlineEditMsg struct {
	key    github.PRKey
	thread string
	id     int64
}

type inlinePostedMsg struct {
	editor *inlineComposer
	err    error
}

type inlinePasteMsg struct {
	editor *inlineComposer
	msg    tea.Msg
}

func (m tuiModel) draftTargets(key github.PRKey) []inlineTarget {
	var targets []inlineTarget
	for t := range m.inlineDrafts {
		if t.key == key {
			targets = append(targets, t)
		}
	}
	slices.SortFunc(targets, func(a, b inlineTarget) int {
		return cmp.Or(
			strings.Compare(a.lines.End.Path, b.lines.End.Path),
			cmp.Compare(a.lines.End.Line, b.lines.End.Line),
			cmp.Compare(
				a.lines.Start.Line,
				b.lines.Start.Line,
			),
			strings.Compare(a.lines.Label(), b.lines.Label()),
			strings.Compare(a.thread, b.thread),
			cmp.Compare(a.commentID, b.commentID),
			strings.Compare(a.head, b.head),
			strings.Compare(a.base.Ref, b.base.Ref),
			strings.Compare(a.base.SHA, b.base.SHA),
			strings.Compare(a.patchDigest, b.patchDigest),
		)
	})
	return targets
}

func (m tuiModel) diffDrafts(key github.PRKey) map[diff.Anchor]diff.Draft {
	targets := m.draftTargets(key)
	if len(targets) == 0 {
		return nil
	}
	marks := make(map[diff.Anchor]diff.Draft, len(targets))
	for _, t := range targets {
		lines := t.lines
		if t.thread != "" {
			thread := m.findThread(t.thread)
			if thread == nil || thread.Outdated {
				continue
			}
			lines = thread.Range
		} else if !t.matchesDiff(m.diffCache[key]) {
			continue
		}
		marks[lines.End] = diff.Draft{Range: lines, Thread: t.thread, CommentID: t.commentID}
	}
	return marks
}

func (m *tuiModel) inlineMouse(reader *reviewViewport, mouse tea.MouseMsg) (tea.Cmd, bool) {
	if (m.inline != nil && m.inline.sending) || !m.inlineAvailable() || m.help != nil {
		return nil, false
	}
	frame := m.screen.inputFrame(reader.root)
	if at := mouse.Mouse(); strings.HasPrefix(
		string(pointer.Hit(frame, at.X, at.Y)),
		toast.Prefix,
	) {
		// The gutter handles raw coordinates. Treat the toast like a point outside the diff.
		frame = nil
	}
	d, handled := reader.projection.CommentMouse(frame, reviewBodyID, mouse)
	if !handled {
		return nil, false
	}
	if _, pressed := mouse.(tea.MouseClickMsg); pressed {
		reader.root.ClearSelection()
	}
	m.touchInteraction()
	if d.CommentID != 0 {
		return m.openInlineComposer(
			inlineTarget{key: m.diffKey, thread: d.Thread, lines: d.Range, commentID: d.CommentID},
		), true
	}
	return m.showInlineEditor(d.Range, d.Thread), true
}

func (m tuiModel) canCommentOnDiff(key github.PRKey) bool {
	return m.diffConfig().ReviewCommentsEnabled() && m.actions != nil && m.actions.REST != nil &&
		m.diffCache[key].headSHA != ""
}

func (m tuiModel) inlineAvailable() bool {
	return m.patch != nil && !m.diffLoading && m.canCommentOnDiff(m.diffKey)
}

func (m *tuiModel) showInlineEditor(lines diff.LineRange, thread string) tea.Cmd {
	if !m.inlineAvailable() || m.view != tuiViewDiff || (m.inline != nil && m.inline.sending) {
		return nil
	}
	target := inlineTarget{key: m.diffKey, lines: lines, thread: thread}
	if thread != "" {
		t := m.findThread(thread)
		if t == nil || !t.CanReply {
			return nil
		}
		target.lines, target.rootID = t.Range, t.RootID
		return m.openInlineComposer(target)
	}
	if lines.End.Line == 0 {
		return nil
	}
	cached := m.diffCache[m.diffKey]
	if m.reviewOutdated() || m.patch != cached.patch {
		return tea.Batch(
			tuiFlashMessage(m, "Refreshing changed diff", false),
			m.refreshCachedDiff(m.diffKey),
		)
	}
	target.head, target.base.Ref, target.patchDigest = cached.headSHA, cached.base.Ref, cached.patchDigest
	if !target.matchesDiff(cached) {
		return tuiFlashMessage(m, "Diff comparison unavailable", true)
	}
	return m.openInlineComposer(target)
}

func (m *tuiModel) toggleInlineEdit(msg inlineEditMsg) tea.Cmd {
	if m.view != tuiViewDiff || m.diffKey != msg.key || !m.inlineAvailable() ||
		m.confirmUsesDialog() ||
		m.help != nil ||
		m.deletingComments[msg.id] ||
		(m.inline != nil && m.inline.sending) {
		return nil
	}
	if e := m.inline; e != nil && e.target.key == msg.key && e.target.commentID == msg.id {
		return m.dismissInlineEditor(true)
	}
	thread := m.findThread(msg.thread)
	if thread == nil {
		return nil
	}
	comment := thread.Comment(msg.id)
	if comment == nil || !comment.CanEdit {
		return nil
	}
	return m.openInlineComposer(
		inlineTarget{key: msg.key, lines: thread.Range, thread: msg.thread, commentID: msg.id},
	)
}

func (m *tuiModel) openInlineComposer(target inlineTarget) tea.Cmd {
	if target.commentID != 0 && m.deletingComments[target.commentID] {
		return nil
	}
	var notice tea.Cmd
	if m.inline != nil {
		if target == m.inline.target {
			m.revealInlineEditor()
			return nil
		}
		notice = m.dismissInlineEditor(true)
	}
	if posting := m.inlinePosts[target.fileName()]; posting != nil {
		m.inline = posting
		m.syncDiffView()
		m.revealInlineEditor()
		return notice
	}
	draft := m.inlineDrafts[target]
	if target.thread != "" {
		for saved, body := range m.inlineDrafts {
			if saved.key == target.key && saved.thread == target.thread &&
				saved.commentID == target.commentID {
				draft = body
				delete(m.inlineDrafts, saved)
				break
			}
		}
	}
	delete(m.inlineDrafts, target)
	if previous, ok := m.reanchorDrafts[target.key]; ok && draft.body == "" && target.thread == "" {
		var err error
		draft, err = m.moveInlineDraft(previous, target)
		if err != nil {
			return tuiFlashMessage(m, "Could not move draft: "+err.Error(), true)
		}
	}
	m.inline = newInlineComposer(
		target,
		draft.body,
		diffOptions(m.diffConfig()),
		m.styles.overlayBox.Padding(0, 1),
	)
	m.inline.saved = draft.saved
	if target.commentID != 0 {
		m.bindInlineEdit(m.inline, draft.body == "")
	}
	m.syncDiffView()
	m.revealInlineEditor()
	return notice
}

func (m *tuiModel) moveInlineDraft(previous, target inlineTarget) (inlineDraft, error) {
	draft := m.inlineDrafts[previous]
	if previous == target {
		delete(m.reanchorDrafts, target.key)
		return draft, nil
	}
	if err := m.relocateInlineDraft(previous, target, draft); err != nil {
		_, conflict := errors.AsType[*draftConflictError](err)
		if conflict && draft.body == draft.saved {
			delete(m.inlineDrafts, previous)
			delete(m.reanchorDrafts, previous.key)
			m.restoreConflictingDraft(previous, err)
			m.inlineDraftGen++
			m.syncDiffView()
		}
		return inlineDraft{}, err
	}
	delete(m.inlineDrafts, previous)
	delete(m.reanchorDrafts, target.key)
	draft.saved = draft.body
	return draft, nil
}

func (m *tuiModel) resumeInlineDraft(t inlineTarget) tea.Cmd {
	if !m.inlineAvailable() || m.view != tuiViewDiff || t.key != m.diffKey {
		return nil
	}
	if t.commentID != 0 {
		thread := m.findThread(t.thread)
		if thread != nil {
			t.lines = thread.Range
		}
		cmd := m.openInlineComposer(t)
		return tea.Batch(cmd, m.refreshThreads())
	}
	if t.thread != "" {
		if thread := m.findThread(t.thread); thread != nil && thread.CanReply {
			return m.showInlineEditor(t.lines, t.thread)
		}
		entry := m.threadCache[t.key]
		if t.rootID > 0 && (entry == nil || entry.snapshot == nil ||
			entry.snapshot.head != m.diffCache[t.key].headSHA) {
			// A reply belongs to the original comment even before the thread list arrives.
			return tea.Batch(m.openInlineComposer(t), m.refreshThreads())
		}
		// A closed or deleted thread can still have a draft to copy or discard.
		cmd := m.openInlineComposer(t)
		m.inline.err = "Cannot reply to this review thread"
		return cmd
	} else if _, ok := m.patch.ReviewRange(t.lines); ok && t.matchesDiff(m.diffCache[t.key]) {
		return m.showInlineEditor(t.lines, "")
	}
	m.reanchorInline(t)
	return tuiFlashMessage(m, "Draft location unavailable: select new lines to resume", false)
}

func (m *tuiModel) revealInlineEditor() {
	if m.inline == nil || m.diffView == nil || m.diffView.projection == nil {
		return
	}
	row := m.diffView.projection.EditorRow()
	if row >= 0 {
		first := row
		if m.inline.target.commentID != 0 {
			first-- // Keep the Edit toggle above the input visible.
		}
		m.diffView.reveal(first, row+m.diffView.editorHeight-1)
	}
}

func (m *tuiModel) reanchorInline(t inlineTarget) {
	if m.reanchorDrafts == nil {
		m.reanchorDrafts = make(map[github.PRKey]inlineTarget)
	}
	m.reanchorDrafts[t.key] = t
}

func (m *tuiModel) rememberInlineDraft(t inlineTarget, d inlineDraft) {
	if m.inlineDrafts == nil {
		m.inlineDrafts = make(map[inlineTarget]inlineDraft)
	}
	m.inlineDrafts[t] = d
}

func (m *tuiModel) dismissInlineEditor(keep bool) tea.Cmd {
	e := m.inline
	var err error
	if keep {
		err = m.saveInlineInput(e)
	} else {
		err = m.writeInlineDraft(e.target, e.saved, "")
	}
	m.closeInlineEditor(keep)
	if !keep {
		m.restoreConflictingDraft(e.target, err)
	}
	m.syncDiffView()
	if err == nil {
		return nil
	}
	if keep {
		return tuiFlashMessage(m, "Draft kept in this session only: "+err.Error(), true)
	}
	return tuiFlashMessage(
		m,
		"Closed editor (saved draft could not be cleared): "+err.Error(),
		true,
	)
}

func (m *tuiModel) restoreConflictingDraft(t inlineTarget, err error) {
	if conflict, ok := errors.AsType[*draftConflictError](err); ok && conflict.current != "" {
		m.rememberInlineDraft(t, inlineDraft{body: conflict.current, saved: conflict.current})
	}
}

func (m *tuiModel) closeInlineEditor(keep bool) {
	e := m.inline
	if e == nil {
		return
	}
	body := e.draftBody()
	if keep && !e.sending && body != "" {
		m.rememberInlineDraft(e.target, inlineDraft{body: body, saved: e.saved})
		if e.target.thread == "" && !e.target.matchesDiff(m.diffCache[e.target.key]) {
			m.reanchorInline(e.target)
		}
	} else {
		delete(m.inlineDrafts, e.target)
	}
	m.inlineDraftGen++
	m.inline = nil
	if cached, ok := m.diffCache[m.diffKey]; ok && cached.patch != m.patch {
		m.setDiffContent(cached)
	}
}

func (m *tuiModel) updateInlineInput(msg tea.Msg) tea.Cmd {
	e := m.inline
	m.touchInteraction()
	if e.sending {
		return nil
	}
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case key.Esc:
			return m.dismissInlineEditor(true)
		case inlinePostKey, "ctrl+enter":
			return m.postInlineComment()
		case "ctrl+v":
			return func() tea.Msg { return inlinePasteMsg{editor: e, msg: textarea.Paste()} }
		}
	}
	var cmd tea.Cmd
	before := e.Input.Value()
	e.Manual = false
	e.Input, cmd = e.Input.Update(msg)
	if before != e.Input.Value() {
		e.err = ""
		if err := m.saveInlineInput(e); err != nil {
			e.err = "Could not save draft: " + err.Error()
		}
	}
	return cmd
}

func (m *tuiModel) postInlineComment() tea.Cmd {
	e := m.inline
	if e == nil || e.sending {
		return nil
	}
	body := e.Input.Value()
	if strings.TrimSpace(body) == "" {
		e.err = "Write a comment before posting"
		if e.target.commentID != 0 {
			e.err = "Comment cannot be empty"
		}
		return nil
	}
	target := e.target
	pr := m.prForKey(target.key)
	if pr == nil {
		e.err = "Pull request unavailable"
		return nil
	}
	if target.thread == "" &&
		(m.reviewOutdated() || !target.matchesDiff(m.diffCache[target.key]) || m.patch == nil) {
		e.err = action.ErrInlineHeadChanged.Error()
		return m.refreshCachedDiff(target.key)
	}
	actions, pull := m.actions, *pr
	lines := target.lines
	var replyID int64
	switch {
	case target.commentID != 0:
		thread := m.findThread(target.thread)
		if thread == nil || m.deletingComments[target.commentID] {
			e.err = inlineEditUnavailable
			return nil
		}
		comment := thread.Comment(target.commentID)
		if comment == nil || !comment.CanEdit {
			e.err = inlineEditUnavailable
			return nil
		}
		if body == comment.Body || (e.original != nil && body == e.originalText) {
			return m.dismissInlineEditor(false)
		}
		if e.original != nil && comment.Body != e.original.Body {
			e.err = "Comment changed. Reopen this edit to review your draft."
			return nil
		}
	case target.thread == "":
		var ok bool
		lines, ok = m.patch.ReviewRange(lines)
		if !ok {
			e.err = action.ErrInlineHeadChanged.Error()
			return nil
		}
	default:
		replyID = m.replyRoot(target)
		if replyID == 0 {
			e.err = "Cannot reply to this review thread"
			return nil
		}
	}
	e.sending, e.err = true, ""
	if m.inlinePosts == nil {
		m.inlinePosts = make(map[string]*inlineComposer)
	}
	m.inlinePosts[target.fileName()] = e
	comparison := action.NewDiffComparison(
		target.head,
		m.diffCache[target.key].base,
		target.patchDigest,
	)
	return m.trackAction(func() tea.Msg {
		var err error
		if target.commentID != 0 {
			err = actions.EditInlineComment(pull, target.commentID, body)
		} else {
			err = actions.PostInline(pull, comparison, lines, replyID, body)
		}
		return inlinePostedMsg{editor: e, err: err}
	})
}

func (m *tuiModel) finishInlinePost(msg inlinePostedMsg) tea.Cmd {
	e := msg.editor
	e.sending = false
	delete(m.inlinePosts, e.target.fileName())
	if msg.err != nil {
		e.err = msg.err.Error()
		var notice tea.Cmd
		if m.inline != e {
			m.rememberInlineDraft(e.target, inlineDraft{body: e.Input.Value(), saved: e.saved})
			m.inlineDraftGen++
			if m.view == tuiViewDiff && m.diffKey == e.target.key {
				m.syncDiffView()
			}
			notice = tuiFlashMessage(m, "Could not submit comment: "+msg.err.Error(), true)
		}
		if errors.Is(msg.err, action.ErrInlineHeadChanged) {
			m.invalidateDiffHead(e.target.key)
			return tea.Batch(notice, m.refreshCachedDiff(e.target.key))
		}
		return notice
	}
	status := "Comment posted"
	if e.target.commentID != 0 {
		status = "Comment updated"
		m.updateCachedComment(e.target, e.Input.Value())
	}
	cleanupErr := m.writeInlineDraft(e.target, e.saved, "")
	if m.inline == e {
		m.closeInlineEditor(false)
	}
	m.restoreConflictingDraft(e.target, cleanupErr)
	if m.view == tuiViewDiff && m.diffKey == e.target.key {
		m.inlineDraftGen++
		m.syncDiffView()
	}
	m.markPRChanged(e.target.key)
	m.invalidateThreads(e.target.key)
	if cleanupErr != nil {
		status += " (saved draft could not be cleared)"
	}
	return tea.Batch(tuiFlashMessage(m, status, cleanupErr != nil), m.refreshThreads())
}

func (m tuiModel) appendThreadHints(hints []key.Hint) []key.Hint {
	v := m.diffView
	if v == nil || v.projection == nil || v.threads == nil {
		return hints
	}
	label := "collapse threads"
	if v.threads.allCollapsed() {
		label = "expand threads"
	}
	hints = append(hints, key.Hint{Key: inlineFoldKey, Desc: label})
	if _, _, ok := v.nextThread(-1); ok {
		hints = append(hints, key.Hint{Key: inlinePrevThreadKey, Desc: "previous thread"})
	}
	if _, _, ok := v.nextThread(1); ok {
		hints = append(hints, key.Hint{Key: inlineNextThreadKey, Desc: "next thread"})
	}
	if v.threadFocus != "" && m.canReplyTo(v.threadFocus) {
		hints = append(hints, key.Hint{Key: key.Enter, Desc: "reply"})
	}
	return hints
}

func (m *tuiModel) inlineDiffKey(k tea.KeyMsg) (tea.Cmd, bool) {
	v := m.diffView
	if !m.inlineAvailable() || v == nil || v.projection == nil {
		return nil, false
	}
	if v.projection.KeyboardComment() {
		var row int
		switch k.String() {
		case key.Esc, inlineKey:
			v.projection.ClearComment()
		case key.Enter:
			lines := v.projection.SelectedRange()
			v.projection.ClearComment()
			return m.showInlineEditor(lines, ""), true
		case key.Down, tuiKeybindVimDown, "shift+down":
			row = v.projection.MoveComment(1, k.String() == "shift+down", false)
		case key.Up, tuiKeybindVimUp, "shift+up":
			row = v.projection.MoveComment(-1, k.String() == "shift+up", false)
		case key.Left, key.Right, tuiKeybindVimLeft, tuiKeybindVimRight:
			row = v.projection.MoveComment(0, false, true)
		default:
			return nil, true
		}
		if v.projection.KeyboardComment() {
			v.reveal(row, row)
		}
		return nil, true
	}
	switch k.String() {
	case inlineFoldKey:
		return m.toggleThreadFold(""), true
	case inlineDraftKey:
		targets := m.draftTargets(m.diffKey)
		if len(targets) == 0 {
			return nil, true
		}
		target := targets[(slices.Index(targets, m.lastInlineDraft)+1)%len(targets)]
		m.lastInlineDraft = target
		return m.resumeInlineDraft(target), true
	case inlineKey:
		geo := v.geometry()
		v.projection.SelectLine(geo.Row, geo.Rows)
		return nil, true
	case inlinePrevThreadKey, inlineNextThreadKey:
		step := 1
		if k.String() == inlinePrevThreadKey {
			step = -1
		}
		if len(m.currentThreads(m.diffKey)) == 0 {
			return m.refreshThreads(), true
		}
		id, row, ok := v.nextThread(step)
		if !ok {
			return nil, true
		}
		cmd := v.jumpToRow(row - 1) // Leave the pinned file header above the thread.
		v.threadFocus, v.threadRow = id, row
		return cmd, true
	case key.Enter:
		if v.threadFocus != "" && m.canReplyTo(v.threadFocus) {
			return m.showInlineEditor(diff.LineRange{}, v.threadFocus), true
		}
	}
	return nil, false
}
