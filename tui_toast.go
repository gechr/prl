package main

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/x/ansi"
)

const (
	statusToastPrefix  = "status-toast/"
	maxStatusToasts    = 5
	toastBorderPeriod  = time.Second
	toastSlideDuration = 150 * time.Millisecond
)

var flashLineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", constant.Newline, " ")

type toastID uint64

type toastExpiredMsg toastID

type statusToast struct {
	id       toastID
	text     string
	isErr    bool
	pending  bool
	entrance anim.Value
}

func (t statusToast) layerID() bloom.ID {
	return bloom.ID(fmt.Sprintf("%s%d", statusToastPrefix, t.id))
}

// Keep the entries in the model by value so Bubble Tea model copies are independent.
type toastStack struct {
	entries [maxStatusToasts]statusToast // newest first
	count   int
	nextID  toastID
}

func (s *toastStack) latest() statusToast { return s.entries[0] }

func (s *toastStack) push(text string, isErr, pending bool) toastID {
	s.nextID++
	s.insert(statusToast{id: s.nextID, text: text, isErr: isErr, pending: pending})
	return s.nextID
}

func (s *toastStack) insert(toast statusToast) {
	s.count = min(s.count+1, len(s.entries))
	copy(s.entries[1:s.count], s.entries[:s.count-1])
	s.entries[0] = toast
}

func (s *toastStack) finish(id toastID, text string, isErr bool) toastID {
	if id == 0 {
		return s.push(text, isErr, false)
	}
	result := statusToast{id: id, text: text, isErr: isErr}
	for i, toast := range s.entries[:s.count] {
		if toast.id == id {
			result.entrance = toast.entrance
			s.entries[i] = result
			return id
		}
	}
	// A long-running operation may have scrolled out of the stack.
	s.insert(result)
	return id
}

func (s *toastStack) failed(id toastID) bool {
	for _, toast := range s.entries[:s.count] {
		if toast.id == id {
			return toast.isErr
		}
	}
	return false
}

func (s *toastStack) hasError() bool {
	return slices.ContainsFunc(
		s.entries[:s.count],
		func(toast statusToast) bool { return toast.isErr },
	)
}

func (s *toastStack) remove(id toastID) {
	for i, toast := range s.entries[:s.count] {
		if toast.id == id {
			s.count = len(slices.Delete(s.entries[:s.count], i, i+1))
			return
		}
	}
}

func (m *tuiModel) setPendingToast(verb, subject, url string) toastID {
	text := m.styles.statusPending.Render(verb)
	if subject != "" {
		text += " " + toastSubject(subject, url)
	}
	id := m.toasts.push(text, false, true)
	if m.toastBorder == nil && m.animateToasts() {
		m.toastBorder = new(anim.NewLoop(toastBorderPeriod, anim.FPS(tuiRenderFPS)))
	}
	return id
}

func (m *tuiModel) dismissToast(id toastID) {
	if id == 0 {
		return
	}
	m.toasts.remove(id)
	m.stopToastBorderIfIdle()
}

func (m *tuiModel) stopToastBorderIfIdle() {
	if m.toastBorder != nil &&
		!slices.ContainsFunc(
			m.toasts.entries[:m.toasts.count],
			func(t statusToast) bool { return t.pending },
		) {
		m.toastBorder = nil
	}
}

func (m tuiModel) updateToastBorder(msg tea.Msg) tea.Cmd {
	if m.toastBorder == nil {
		return nil
	}
	if !m.toastBorder.Animating() {
		return m.toastBorder.Loop()
	}
	return m.toastBorder.Update(msg)
}

func (m tuiModel) animateToasts() bool {
	return anim.Animates() && (m.cfg == nil || m.cfg.TUI.Animations.Enabled)
}

func (m *tuiModel) updateToastAnimations(msg tea.Msg) tea.Cmd {
	var cmds [1 + maxStatusToasts]tea.Cmd
	cmds[0] = m.updateToastBorder(msg)
	animate := m.animateToasts()
	for i := range m.toasts.count {
		entrance := &m.toasts.entries[i].entrance
		if animate && entrance.Target() == 0 {
			*entrance = anim.NewValue(0, anim.Duration(toastSlideDuration), anim.FPS(tuiRenderFPS))
			cmds[i+1] = entrance.To(1)
		} else {
			cmds[i+1] = entrance.Update(msg)
		}
	}
	return tea.Batch(cmds[:m.toasts.count+1]...)
}

func (m tuiModel) toastResultText(action, ref, url string, isErr bool) string {
	if isErr {
		return fmt.Sprintf("%s %s", action, ref)
	}
	return m.styles.statusAction.Render(action) + " " + toastSubject(ref, url)
}

func (m *tuiModel) finishToast(id toastID, text string, isErr bool) tea.Cmd {
	id = m.toasts.finish(id, text, isErr)
	m.stopToastBorderIfIdle()
	return scheduleTick(tuiStatusFlash, toastExpiredMsg(id))
}

func (m tuiModel) withStatusToast(body bloom.Child, height int) bloom.Child {
	if m.toasts.count == 0 || height <= 0 || m.width <= 0 {
		return body
	}

	box := m.styles.overlayBox.Padding(0, 1)
	margin := 1
	// Give the message the available cells before spending them on its frame.
	if height <= box.GetVerticalFrameSize()+2 || m.width <= box.GetHorizontalFrameSize()+2 {
		margin = 0
	}
	if height <= box.GetVerticalFrameSize() || m.width <= box.GetHorizontalFrameSize() {
		box = lg.NewStyle()
	}
	// Centre the toast on the blank screen shown before the first diff loads.
	anchored := m.view != tuiViewDiff || m.diffKey != ""
	gap := 0
	if anchored {
		// Leave a column between the toast and the scrollbar.
		gap = margin
	}
	width := m.width - 2*margin - gap
	available := height - margin
	if !anchored {
		available -= margin
	}
	screen := m.ensureScreen()
	animate := m.animateToasts()
	type toastPanel struct {
		layer bloom.LayerNode
		size  bloom.Size
	}
	var panels [maxStatusToasts]toastPanel
	count, stackHeight := 0, 0
	for _, toast := range m.toasts.entries[:m.toasts.count] {
		remaining := available - stackHeight
		if remaining <= box.GetVerticalFrameSize() {
			break
		}
		style, frame := m.styles.statusOK, box
		if toast.isErr {
			style = m.styles.statusErr
			frame = frame.BorderForeground(style.GetForeground())
		}
		label := bloom.Text(flashLineBreaks.Replace(toast.text)).Style(style)
		size := bloom.Measure(width, 0, bloom.Box(frame, label))
		if size.H > remaining {
			label = label.Truncate()
			size.H = frame.GetVerticalFrameSize() + 1
		}
		panel := m.statusToastPanel(frame, label, toast.pending)
		layer := screen.panelLayer(panel).ID(toast.layerID())
		if animate && toast.entrance.Float() < 1 {
			layer = layer.Transition(toast.entrance.Float(), fx.Slide{From: fx.Right})
		}
		panels[count] = toastPanel{layer: layer, size: size}
		count++
		stackHeight += size.H
	}

	var layers [maxStatusToasts]bloom.LayerNode
	const centerDivisor = 2
	bottom := height
	if !anchored {
		bottom = (height + stackHeight) / centerDivisor
	}
	for i, panel := range panels[:count] {
		x := m.width - margin - gap - panel.size.W
		if !anchored {
			x = (m.width - panel.size.W) / centerDivisor
		}
		top := bottom - panel.size.H
		rect := image.Rect(x, top, x+panel.size.W, bottom)
		layers[i] = panel.layer.Place(rect)
		bottom = top
	}
	return bloom.Overlay(body, layers[:count]...)
}

func (m tuiModel) statusToastPanel(box lg.Style, content bloom.Child, pending bool) bloom.BoxNode {
	panel := bloom.Box(box, content)
	if pending && m.toastBorder != nil && box.GetVerticalFrameSize() > 0 {
		chase := fx.Chase{From: render.ColorAccent, To: render.ColorToastHighlight}
		panel = panel.BorderFx(m.toastBorder.Float(), chase)
	}
	return panel
}

func toastSubject(subject, url string) string {
	text := render.StyleRef.Render(subject)
	if url != "" {
		text = ansi.Force().Hyperlink(url, text)
	}
	return text
}

func flashPending(m *tuiModel, verb string, pr *github.PullRequest) toastID {
	return m.setPendingToast(verb, pr.Ref(), "")
}

func flashResult(m *tuiModel, action, ref, url string, isErr bool) tea.Cmd {
	return tuiFlashMessage(m, m.toastResultText(action, ref, url, isErr), isErr)
}

func tuiFlashMessage(m *tuiModel, text string, isErr bool) tea.Cmd {
	id := m.completingToast
	m.completingToast = 0
	return m.finishToast(id, text, isErr)
}
