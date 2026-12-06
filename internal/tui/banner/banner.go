package banner

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"bloomfx.dev/bloom/canvas"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/x/terminal/emulator"
)

const (
	Prefix = "\x1b_prl-diff-banner;"
	End    = "\x1b\\"
	Scale  = 2
	Height = 4

	DECDoubleHeightTop    = "\x1b#3"
	DECDoubleHeightBottom = "\x1b#4"
	DECNormalLine         = "\x1b#5"
	DECDoubleWidthLine    = "\x1b#6"
)

// Output expands the private frame marker after Bubble Tea finishes
// composing its output. The double-width lines only occupy rows the renderer
// considers blank. Restore those rows before it draws any replacement frame.
type Output struct {
	*os.File

	mu       sync.Mutex
	position Position
}

func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	frame := o.Rewrite(p)
	n, err := o.File.Write(frame)
	if err != nil {
		return 0, fmt.Errorf("write TUI frame: %w", err)
	}
	if n != len(frame) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func (o *Output) Rewrite(p []byte) []byte {
	before, marked, found := bytes.Cut(p, []byte(Prefix))
	payload, after, complete := bytes.Cut(marked, []byte(End))
	if !found || !complete {
		if o.position.Row == 0 || !bytes.Contains(p, []byte(ansi.ResetModeAltScreenSaveCursor)) {
			return p
		}
		before, payload, after = p, nil, nil
	}
	position, lines := Decode(payload)
	frame := make([]byte, 0, len(p))
	if o.position.Row != 0 && o.position != position {
		frame = append(frame, (ansi.SaveCursor + ansi.ResetStyle)...)
		for row := o.position.Row; row < o.position.Row+Height; row++ {
			frame = append(
				frame,
				(ansi.CursorPosition(1, row) + DECNormalLine + ansi.EraseEntireLine)...)
		}
		frame = append(frame, ansi.RestoreCursor...)
	}
	o.position = position
	frame = append(frame, before...)
	frame = append(frame, after...)
	if position.Row == 0 {
		return frame
	}
	frame = append(frame, (ansi.SaveCursor + ansi.ResetStyle)...)
	modes := [...]string{
		DECDoubleWidthLine,
		DECDoubleHeightTop,
		DECDoubleHeightBottom,
		DECDoubleWidthLine,
	}
	for offset, mode := range modes {
		row := position.Row + offset
		frame = append(
			frame,
			(ansi.CursorPosition(1, row) + mode + ansi.CursorPosition(position.Column, row))...)
		frame = append(frame, lines[offset]...)
		frame = append(frame, ansi.ResetStyle...)
	}
	return append(frame, ansi.RestoreCursor...)
}

type Position struct {
	Row, Column, Width int `json:"-"`
}

func Supported() bool {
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

func Decode(payload []byte) (Position, [Height]string) {
	const fields = 3
	var lines [Height]string
	parts := strings.SplitN(string(payload), ";", fields)
	if len(parts) != fields {
		return Position{}, lines
	}
	row, rowErr := strconv.Atoi(parts[0])
	column, columnErr := strconv.Atoi(parts[1])
	panel, panelErr := strconv.Unquote(parts[2])
	if rowErr != nil || columnErr != nil || panelErr != nil || row < 1 || column < 1 {
		return Position{}, lines
	}
	rows := strings.Split(canvas.Sanitize(panel), constant.Newline)
	if len(rows) != Height-1 {
		return Position{}, lines
	}
	lines = [Height]string{rows[0], rows[1], rows[1], rows[2]}
	return Position{Row: row, Column: column, Width: ansi.StringWidth(rows[0])}, lines
}
