package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/canvas"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/x/terminal/emulator"
)

const (
	diffBannerPrefix = "\x1b_prl-diff-banner;"
	diffBannerEnd    = "\x1b\\"
	diffBannerScale  = 2
	diffBannerHeight = 4

	decDoubleHeightTop    = "\x1b#3"
	decDoubleHeightBottom = "\x1b#4"
	decNormalLine         = "\x1b#5"
	decDoubleWidthLine    = "\x1b#6"
)

func supportsDECDiffBanner() bool {
	term := os.Getenv("TERM")
	switch emulator.Detect() {
	case emulator.Herdr, emulator.Screen, emulator.Tmux:
		return false
	}
	if term == "dumb" || strings.HasPrefix(term, "tmux") || strings.HasPrefix(term, "screen") {
		return false
	}
	switch os.Getenv("TERM_PROGRAM") {
	case "Apple_Terminal":
		return true
	case "iTerm.app":
		// iTerm2 added DEC line sizes in 3.7.0beta1.
		const requiredMajor, requiredMinor = 3, 7
		var major, minor int
		_, err := fmt.Sscanf(os.Getenv("TERM_PROGRAM_VERSION"), "%d.%d", &major, &minor)
		return err == nil &&
			(major > requiredMajor || major == requiredMajor && minor >= requiredMinor)
	}
	return false
}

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
		v.Content = diffBannerPrefix + diffBannerEnd + v.Content
	}
	return v
}

func (m tuiModel) diffBannerMarker() string {
	if m.view != tuiViewDiff || m.diffKey != "" || !m.diffLoading || m.toasts.count != 1 ||
		m.quitting {
		return ""
	}
	toast := m.toasts.latest()
	message := toast.text
	label := ansi.Strip(message)
	if !toast.pending || !strings.HasPrefix(label, statusDiffing+" ") ||
		strings.ContainsFunc(label, func(r rune) bool {
			return r < ' ' || r > '~'
		}) {
		return ""
	}
	box := m.styles.overlayBox.Padding(0, 1)
	width := len(label) + box.GetHorizontalFrameSize()
	columns := m.width / diffBannerScale
	// Leave an unused column so writing the panel cannot trigger autowrap.
	if width >= columns || m.height <= diffBannerHeight {
		return ""
	}
	text := bloom.Text(message).NoWrap().Style(m.styles.statusOK)
	panel := bloom.Render(
		width,
		box.GetVerticalFrameSize()+1,
		m.statusToastPanel(box, text, toast.pending),
	)
	if !m.tty {
		panel = ansi.Strip(panel)
	}
	row := (m.height-diffBannerHeight)/diffBannerScale + 1
	column := (columns-width)/diffBannerScale + 1
	return fmt.Sprintf("%s%d;%d;%q%s", diffBannerPrefix, row, column, panel, diffBannerEnd)
}

// diffBannerOutput expands the private frame marker after Bubble Tea finishes
// composing its output. The double-width lines only occupy rows the renderer
// considers blank. Restore those rows before it draws any replacement frame.
type diffBannerOutput struct {
	*os.File

	mu       sync.Mutex
	position diffBannerPosition
}

type diffBannerPosition struct {
	row, column, width int
}

func (o *diffBannerOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	frame := o.rewrite(p)
	n, err := o.File.Write(frame)
	if err != nil {
		return 0, fmt.Errorf("write TUI frame: %w", err)
	}
	if n != len(frame) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func (o *diffBannerOutput) rewrite(p []byte) []byte {
	before, marked, found := bytes.Cut(p, []byte(diffBannerPrefix))
	payload, after, complete := bytes.Cut(marked, []byte(diffBannerEnd))
	if !found || !complete {
		if o.position.row == 0 || !bytes.Contains(p, []byte(ansi.ResetModeAltScreenSaveCursor)) {
			return p
		}
		before, payload, after = p, nil, nil
	}
	position, lines := decodeDiffBanner(payload)
	frame := make([]byte, 0, len(p))
	if o.position.row != 0 && o.position != position {
		frame = append(frame, (ansi.SaveCursor + ansi.ResetStyle)...)
		for row := o.position.row; row < o.position.row+diffBannerHeight; row++ {
			frame = append(
				frame,
				(ansi.CursorPosition(1, row) + decNormalLine + ansi.EraseEntireLine)...)
		}
		frame = append(frame, ansi.RestoreCursor...)
	}
	o.position = position
	frame = append(frame, before...)
	frame = append(frame, after...)
	if position.row == 0 {
		return frame
	}
	frame = append(frame, (ansi.SaveCursor + ansi.ResetStyle)...)
	modes := [...]string{
		decDoubleWidthLine,
		decDoubleHeightTop,
		decDoubleHeightBottom,
		decDoubleWidthLine,
	}
	for offset, mode := range modes {
		row := position.row + offset
		frame = append(
			frame,
			(ansi.CursorPosition(1, row) + mode + ansi.CursorPosition(position.column, row))...)
		frame = append(frame, lines[offset]...)
		frame = append(frame, ansi.ResetStyle...)
	}
	return append(frame, ansi.RestoreCursor...)
}

func decodeDiffBanner(payload []byte) (diffBannerPosition, [diffBannerHeight]string) {
	const fields = 3
	var lines [diffBannerHeight]string
	parts := strings.SplitN(string(payload), ";", fields)
	if len(parts) != fields {
		return diffBannerPosition{}, lines
	}
	row, rowErr := strconv.Atoi(parts[0])
	column, columnErr := strconv.Atoi(parts[1])
	panel, panelErr := strconv.Unquote(parts[2])
	if rowErr != nil || columnErr != nil || panelErr != nil || row < 1 || column < 1 {
		return diffBannerPosition{}, lines
	}
	rows := strings.Split(canvas.Sanitize(panel), constant.Newline)
	if len(rows) != diffBannerHeight-1 {
		return diffBannerPosition{}, lines
	}
	lines = [diffBannerHeight]string{rows[0], rows[1], rows[1], rows[2]}
	return diffBannerPosition{row: row, column: column, width: ansi.StringWidth(rows[0])}, lines
}
