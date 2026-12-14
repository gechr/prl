package tui

import (
	"fmt"
	"image"
	"slices"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/toast"
)

func (m *tuiModel) setPendingToast(verb, subject, url string) toast.ID {
	text := m.styles.statusPending.Render(verb)
	if subject != "" {
		text += " " + toast.Subject(subject, url)
	}
	id := m.toasts.Push(text, false, true)
	if m.toastBorder == nil && m.animateToasts() {
		m.toastBorder = new(anim.NewLoop(toast.BorderPeriod, anim.FPS(tuiRenderFPS)))
	}
	return id
}

func (m *tuiModel) dismissToast(id toast.ID) {
	if id == 0 {
		return
	}
	m.toasts.Remove(id)
	m.stopToastBorderIfIdle()
}

func (m *tuiModel) stopToastBorderIfIdle() {
	if m.toastBorder != nil &&
		!slices.ContainsFunc(
			m.toasts.Entries[:m.toasts.Count],
			func(t toast.Toast) bool { return t.Pending },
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
	var cmds [1 + toast.MaxShown]tea.Cmd
	cmds[0] = m.updateToastBorder(msg)
	animate := m.animateToasts()
	for i := range m.toasts.Count {
		entrance := &m.toasts.Entries[i].Entrance
		if animate && entrance.Target() == 0 {
			*entrance = anim.NewValue(0, anim.Duration(toast.SlideDuration), anim.FPS(tuiRenderFPS))
			cmds[i+1] = entrance.To(1)
		} else {
			cmds[i+1] = entrance.Update(msg)
		}
	}
	return tea.Batch(cmds[:m.toasts.Count+1]...)
}

func (m tuiModel) toastResultText(action, ref, url string, isErr bool) string {
	if isErr {
		return fmt.Sprintf("%s %s", action, ref)
	}
	style := m.styles.statusAction
	if action == tuiActionEnqueued.String() {
		style = style.Foreground(render.ColorGitHubQueued)
	}
	return style.Render(action) + " " + toast.Subject(ref, url)
}

func (m *tuiModel) finishToast(id toast.ID, text string, isErr bool) tea.Cmd {
	id = m.toasts.Finish(id, text, isErr)
	m.stopToastBorderIfIdle()
	return scheduleTick(tuiStatusFlash, toast.ExpiredMsg(id))
}

func (m tuiModel) withStatusToast(body bloom.Child, height int) bloom.Child {
	if m.toasts.Count == 0 || height <= 0 || m.width <= 0 {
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
	var panels [toast.MaxShown]toastPanel
	count, stackHeight := 0, 0
	for _, entry := range m.toasts.Entries[:m.toasts.Count] {
		remaining := available - stackHeight
		if remaining <= box.GetVerticalFrameSize() {
			break
		}
		style, frame := m.styles.statusOK, box
		if entry.IsErr {
			style = m.styles.statusErr
			frame = frame.BorderForeground(style.GetForeground())
		}
		label := bloom.Text(toast.LineBreaks.Replace(entry.Text)).Style(style)
		size := bloom.Measure(width, 0, bloom.Box(frame, label))
		if size.H > remaining {
			label = label.Truncate()
			size.H = frame.GetVerticalFrameSize() + 1
		}
		panel := m.statusToastPanel(frame, label, entry.Pending)
		layer := screen.panelLayer(panel).ID(entry.LayerID())
		if animate && entry.Entrance.Float() < 1 {
			layer = layer.Transition(entry.Entrance.Float(), fx.Slide{From: fx.Right})
		}
		panels[count] = toastPanel{layer: layer, size: size}
		count++
		stackHeight += size.H
	}

	var layers [toast.MaxShown]bloom.LayerNode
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

func flashPending(m *tuiModel, verb string, pr *github.PullRequest) toast.ID {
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
