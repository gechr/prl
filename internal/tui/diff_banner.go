package tui

import (
	"fmt"
	"strings"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/tui/banner"
)

func (m tuiModel) renderViewWithDiffBanner() tea.View {
	if !m.nativeDiffText {
		return m.renderView()
	}
	if marker := m.diffBannerMarker(); marker != "" {
		v := m.pointerView(m.ensureScreen().root, bloom.Space())
		v.Content = marker + v.Content
		return v
	}
	v := m.renderView()
	if v.Content != "" {
		// The marker rides on the first cell of each frame. Changing it clears
		// any double-height rows before Bubble Tea draws the new frame.
		v.Content = banner.Prefix + banner.End + v.Content
	}
	return v
}

func (m tuiModel) diffBannerMarker() string {
	if m.view != tuiViewDiff || m.diffKey != "" || !m.diffLoading || m.toasts.Count != 1 ||
		m.quitting {
		return ""
	}
	toast := m.toasts.Latest()
	message := toast.Text
	label := ansi.Strip(message)
	if !toast.Pending || !strings.HasPrefix(label, statusDiffing+" ") ||
		strings.ContainsFunc(label, func(r rune) bool {
			return r < ' ' || r > '~'
		}) {
		return ""
	}
	box := m.styles.overlayBox.Padding(0, 1)
	width := len(label) + box.GetHorizontalFrameSize()
	columns := m.width / banner.Scale
	// Leave an unused column so writing the panel cannot trigger autowrap.
	if width >= columns || m.height <= banner.Height {
		return ""
	}
	text := bloom.Text(message).NoWrap().Style(m.styles.statusOK)
	panel := bloom.Render(
		width,
		box.GetVerticalFrameSize()+1,
		m.statusToastPanel(box, text, toast.Pending),
	)
	if !m.tty {
		panel = ansi.Strip(panel)
	}
	row := (m.height-banner.Height)/banner.Scale + 1
	column := (columns-width)/banner.Scale + 1
	return fmt.Sprintf("%s%d;%d;%q%s", banner.Prefix, row, column, panel, banner.End)
}
