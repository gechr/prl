// Package diff builds unified and split review views from a Git patch.
package diff

import (
	"fmt"
	"io"
	"iter"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/alecthomas/chroma/v3"
	"github.com/alecthomas/chroma/v3/lexers"
	"github.com/alecthomas/chroma/v3/styles"
	"github.com/aymanbagabas/go-udiff/lcs"
	"github.com/charmbracelet/x/ansi"
	xhuman "github.com/gechr/x/human"
	patch "github.com/sourcegraph/go-diff/diff"
)

// Anchor identifies one side of a line in the patch. Line zero is a header or spacer.
type Anchor struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Old  bool   `json:"old,omitempty"`
}

type sourceLine struct {
	Anchor

	hunk      int
	oldLine   int // old coordinate of a context line in unified view
	Text      string
	Sign      byte
	emphasis  [][2]int
	noNewline bool
	ID        int // same source row across layouts, including non-commentable headers
}

const missingNewline = `\ No newline at end of file`

type block struct {
	left, right    []*sourceLine
	meta, mode     string
	added, removed int64
	filePath       string
	id             int
	gap            bool
	newFile        bool
}

type Document struct {
	links   map[string]string
	blocks  []block
	maxLine int
	nextID  int
}

// Parse keeps Git's hunk boundaries and highlights the old and new code independently.
// A nil document lets the caller display an unrecognized patch verbatim.
func Parse(raw, syntaxTheme string, fileLink func(string) string) *Document {
	files, err := patch.ParseMultiFileDiff([]byte(raw))
	if err != nil || len(files) == 0 {
		return nil
	}
	d := &Document{links: make(map[string]string)}
	style := styles.Get(syntaxTheme)
	for i, f := range files {
		if i > 0 {
			d.header("")
		}
		oldName := fileName(f.OrigName, "a/")
		newName := fileName(f.NewName, "b/")
		name := newName
		if name == "" {
			name = oldName
		}
		if name == "" {
			return nil
		}
		title := clean(name)
		if oldName != "" && newName != "" && oldName != newName {
			title = clean(oldName) + " → " + title
		}
		if fileLink != nil {
			if link := fileLink(name); link != "" {
				d.links[name] = link
				title = ansi.SetHyperlink(link) + title + ansi.ResetHyperlink()
			}
		}
		mode, metadata := fileMetadata(f.Extended)
		stat := f.Stat()
		d.nextID++
		d.blocks = append(d.blocks, block{
			id:       d.nextID,
			meta:     title,
			filePath: name,
			mode:     mode,
			newFile:  oldName == "",
			added:    int64(stat.Added) + int64(stat.Changed),
			removed:  int64(stat.Deleted) + int64(stat.Changed),
		})
		for _, meta := range metadata {
			d.header(meta)
		}
		var previous int
		for _, h := range f.Hunks {
			before := int(h.OrigStartLine)
			if h.OrigLines > 0 {
				before--
			}
			if skipped := before - previous; skipped > 0 {
				unit := xhuman.Plural(skipped, "line", "lines")
				d.nextID++
				d.blocks = append(
					d.blocks,
					block{
						id:   d.nextID,
						gap:  true,
						meta: xhuman.FormatNumber(int64(skipped), ",") + " unchanged " + unit,
					},
				)
			}
			wholeNewFile := oldName == "" && len(f.Hunks) == 1 && h.OrigLines == 0 &&
				h.NewStartLine == 1 &&
				h.Section == ""
			if !d.hunk(name, h, style, wholeNewFile) {
				return nil
			}
			previous = before + int(h.OrigLines)
		}
	}
	return d
}

// Keep permission changes with the filename. Preserve any other extended headers.
func fileMetadata(extended []string) (string, []string) {
	var mode string
	var metadata []string
	for i := 0; i < len(extended); i++ {
		line := clean(extended[i])
		switch {
		case strings.HasPrefix(line, "diff --git "), strings.HasPrefix(line, "index "):
		case strings.HasPrefix(line, "new file mode "):
			if value := strings.TrimPrefix(line, "new file mode "); value != "100644" {
				mode = value
			}
		case strings.HasPrefix(line, "old mode ") && i+1 < len(extended) && strings.HasPrefix(extended[i+1], "new mode "):
			i++
			mode = strings.TrimPrefix(
				line,
				"old mode ",
			) + " → " + clean(
				strings.TrimPrefix(extended[i], "new mode "),
			)
		default:
			metadata = append(metadata, line)
		}
	}
	return mode, metadata
}

func fileName(name, prefix string) string {
	if name == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(name, prefix)
}

// Only the renderer emits terminal control sequences. Keep tabs for Bloom.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// ReviewRange anchors unchanged context on the right, including when its old
// coordinate was selected in the left pane. Deleted lines keep their old side.
func (d *Document) ReviewRange(lines LineRange) (LineRange, bool) {
	first, start := d.reviewLine(lines.Start)
	last, end := d.reviewLine(lines.End)
	if first == nil || last == nil || first.hunk != last.hunk || first.ID > last.ID {
		return LineRange{}, false
	}
	return LineRange{Start: start, End: end}, true
}

func (d *Document) reviewLine(a Anchor) (*sourceLine, Anchor) {
	for _, b := range d.blocks {
		side := b.right
		if a.Old {
			side = b.left
		}
		for _, line := range side {
			if line.Anchor == a {
				if a.Old && line.Sign == ' ' {
					return line, b.right[0].Anchor
				}
				return line, a
			}
		}
	}
	return nil, Anchor{}
}

func (d *Document) header(text string) {
	d.nextID++
	d.blocks = append(d.blocks, block{id: d.nextID, meta: text})
}

func (d *Document) hunk(name string, h *patch.Hunk, style *chroma.Style, wholeNewFile bool) bool {
	printed, err := patch.PrintHunks([]*patch.Hunk{h})
	if err != nil {
		return false
	}
	title, body, _ := strings.Cut(string(printed), "\n")
	if !wholeNewFile {
		d.header(clean(title))
	}
	hunkID := d.nextID + 1
	oldLine, newLine := int(h.OrigStartLine), int(h.NewStartLine)
	var changes block
	var left, right []*sourceLine
	flush := func() {
		if len(changes.left)+len(changes.right) > 0 {
			for i := range min(len(changes.left), len(changes.right)) {
				emphasize(changes.left[i], changes.right[i])
			}
			d.blocks = append(d.blocks, changes)
			changes = block{}
		}
	}
	var lastSign byte
	// Tokenize whole hunk sides so comments and strings can span changed lines.
	for s := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
		if body == "" {
			break
		}
		if s == "" {
			s = " " // A bare empty line in the hunk body is blank context.
		}
		if s == missingNewline {
			if lastSign == '-' || lastSign == ' ' {
				left[len(left)-1].noNewline = true
			}
			if lastSign == '+' || lastSign == ' ' {
				right[len(right)-1].noNewline = true
			}
			continue
		}
		lastSign = s[0]
		d.nextID++
		cell := sourceLine{hunk: hunkID, Text: clean(s[1:]), ID: d.nextID, Sign: s[0], Path: name}
		switch cell.Sign {
		case ' ', '-':
			cell.Old, cell.Line = true, oldLine
			oldLine++
			left = append(left, new(cell))
		case '+':
		default:
			return false
		}
		switch cell.Sign {
		case ' ', '+':
			cell.Old, cell.Line = false, newLine
			newLine++
			right = append(right, new(cell))
		}
		switch cell.Sign {
		case ' ':
			flush()
			d.blocks = append(
				d.blocks,
				block{
					left:  []*sourceLine{left[len(left)-1]},
					right: []*sourceLine{right[len(right)-1]},
				},
			)
		case '-':
			changes.left = append(changes.left, left[len(left)-1])
		case '+':
			changes.right = append(changes.right, right[len(right)-1])
		}
	}
	flush()
	if oldLine != int(h.OrigStartLine+h.OrigLines) || newLine != int(h.NewStartLine+h.NewLines) {
		return false
	}
	d.maxLine = max(d.maxLine, oldLine-1, newLine-1)
	lexer := lexers.Match(path.Base(name))
	if lexer != nil {
		paint(left, lexer, style)
		paint(right, lexer, style)
	}
	return true
}

// Diff complete identifiers, whitespace runs, and punctuation. A shared letter
// inside two different identifiers does not make a useful unchanged span.
var wordPattern = regexp.MustCompile(`[\p{L}\p{M}\p{N}_]+|[[:space:]]+|.`)

func words(text string) ([]string, []int) {
	parts := wordPattern.FindAllString(text, -1)
	offsets := make([]int, len(parts)+1)
	for i, s := range parts {
		offsets[i+1] = offsets[i] + len(s)
	}
	return parts, offsets
}

// Bound work on long generated source lines.
func emphasize(left, right *sourceLine) {
	const maxLineBytes = 2048
	if len(left.Text) > maxLineBytes || len(right.Text) > maxLineBytes {
		return
	}
	oldWords, oldOffsets := words(left.Text)
	newWords, newOffsets := words(right.Text)
	for _, e := range lcs.DiffLines(oldWords, newWords) {
		if e.Start < e.End {
			left.emphasis = append(left.emphasis, [2]int{oldOffsets[e.Start], oldOffsets[e.End]})
		}
		if e.ReplStart < e.ReplEnd {
			right.emphasis = append(
				right.emphasis,
				[2]int{newOffsets[e.ReplStart], newOffsets[e.ReplEnd]},
			)
		}
	}
}

func paint(cells []*sourceLine, lexer chroma.Lexer, style *chroma.Style) {
	if len(cells) == 0 {
		return
	}
	var source strings.Builder
	for _, c := range cells {
		source.WriteString(c.Text)
		source.WriteByte('\n')
	}
	tokens, err := lexer.Tokenise(source.String())
	if err != nil {
		return
	}
	var rendered strings.Builder
	// FormatterFunc turns a lexer timeout midway through iteration into an error.
	if err := chroma.FormatterFunc(writeForeground).Format(&rendered, style, tokens); err != nil {
		return
	}
	lines := strings.Split(strings.TrimSuffix(rendered.String(), "\n"), "\n")
	if len(lines) != len(cells) {
		return
	}
	for i, line := range lines {
		if ansi.Strip(line) == cells[i].Text {
			cells[i].Text = line
		}
	}
}

func writeForeground(w io.Writer, style *chroma.Style, tokens iter.Seq[chroma.Token]) error {
	const defaultForeground = "\x1b[39m"
	colors := make(map[chroma.TokenType]string)
	for line := range chroma.SplitTokensIntoLines(tokens) {
		var out strings.Builder
		active := defaultForeground
		for _, t := range line {
			value := strings.TrimSuffix(t.Value, "\n")
			if value == "" {
				continue
			}
			color, ok := colors[t.Type]
			if !ok {
				color = defaultForeground
				entry := style.Get(t.Type)
				if entry.Colour.IsSet() {
					color = fmt.Sprintf(
						"\x1b[38;2;%d;%d;%dm",
						entry.Colour.Red(),
						entry.Colour.Green(),
						entry.Colour.Blue(),
					)
				}
				colors[t.Type] = color
			}
			if color != active {
				out.WriteString(color)
				active = color
			}
			out.WriteString(value)
		}
		if active != defaultForeground {
			out.WriteString(defaultForeground)
		}
		if _, err := fmt.Fprintln(w, out.String()); err != nil {
			return err
		}
	}
	return nil
}
