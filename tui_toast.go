package main

import (
	"fmt"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/x/ansi"
)

const (
	statusToastID     bloom.ID = "status-toast"
	toastBorderPeriod          = time.Second
)

func toastSubject(subject, url string) string {
	text := styleRef.Render(subject)
	if url != "" {
		text = ansi.Force().Hyperlink(url, text)
	}
	return text
}

func (m *tuiModel) setPendingToast(verb, subject, url string) {
	text := m.styles.statusPending.Render(verb)
	if subject != "" {
		text += " " + toastSubject(subject, url)
	}
	m.flash.Set(text, false)
	if m.toastBorder == nil && anim.Animates() && (m.cfg == nil || m.cfg.TUI.Animations.Enabled) {
		m.toastBorder = new(anim.NewLoop(toastBorderPeriod, anim.FPS(tuiRenderFPS)))
	}
}

func (m *tuiModel) clearToast() {
	m.toastBorder = nil
	m.flash.Set("", false)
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

func flashPending(m *tuiModel, verb string, pr *PullRequest) {
	m.setPendingToast(verb, pr.Ref(), "")
}

func flashResult(m *tuiModel, action, ref, url string, isErr bool) tea.Cmd {
	var msg string
	if isErr {
		msg = fmt.Sprintf("%s %s", action, ref)
	} else {
		msg = m.styles.statusAction.Render(action) + " " + toastSubject(ref, url)
	}
	return tuiFlashMessage(m, msg, isErr)
}

func tuiFlashMessage(m *tuiModel, text string, isErr bool) tea.Cmd {
	m.toastBorder = nil
	clearMsg := m.flash.Set(text, isErr)
	return tea.Tick(tuiStatusFlash, func(time.Time) tea.Msg { return clearMsg })
}

var flashLineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", nl, " ")

func (m tuiModel) withStatusToast(body bloom.Child, height int) bloom.Child {
	if m.flash.Msg == "" || height <= 0 || m.width <= 0 {
		return body
	}

	box := m.styles.overlayBox.Padding(0, 1)
	style := m.styles.statusOK
	if m.flash.Err {
		style = m.styles.statusErr
		box = box.BorderForeground(style.GetForeground())
	}
	text := bloom.Text(flashLineBreaks.Replace(m.flash.Msg)).Style(style)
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
	size := bloom.Measure(m.width-2*margin-gap, 0, bloom.Box(box, text))
	if size.H > height-2*margin {
		// Cut a message that would wrap past the space with an ellipsis.
		text = text.Truncate()
	}
	panel := m.statusToastPanel(box, text)
	toast := m.ensureScreen().panelLayer(panel).ID(statusToastID).Margin(margin)
	if anchored {
		// Sit on the bottom row, shifted clear of the scrollbar.
		toast = toast.Anchor(bloom.End, bloom.End).Size(size.W, 0).Offset(-gap, margin)
	}
	return bloom.Overlay(body, toast)
}

func (m tuiModel) statusToastPanel(box lg.Style, content bloom.Child) bloom.BoxNode {
	panel := bloom.Box(box, content)
	if m.toastBorder != nil && box.GetVerticalFrameSize() > 0 {
		chase := fx.Chase{From: colorAccent, To: colorToastHighlight}
		panel = panel.BorderFx(m.toastBorder.Float(), chase)
	}
	return panel
}
