package markdown_test

import (
	"image/color"
	"strings"
	"testing"

	"bloomfx.dev/bloom/canvas"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/markdown"
	"github.com/stretchr/testify/require"
)

func TestHTMLImagesAndMarkdown(t *testing.T) {
	const body = "<img alt='Sunny' src='weather.svg'> **Forecast**\n\nMeet at `noon`.\n\n- Bring a hat."
	for _, light := range []bool{false, true} {
		lines := markdown.Lines("forecast", body, 32, light)
		visible := make([]string, 0, len(lines))
		for _, line := range lines {
			if s := strings.TrimSpace(ansi.Strip(line)); s != "" {
				visible = append(visible, strings.ReplaceAll(s, "\u00a0", ""))
			}
		}
		require.Equal(t, []string{"Forecast", "Meet at noon.", "• Bring a hat."}, visible)
	}
	require.Empty(t, markdown.Lines("decorative", "<img src='decoration.svg'>", 32, false))
	require.Equal(t, []string{"Sunny"}, markdown.Lines("weather", "<img alt='Sunny'>", 32, false))
	code := strings.TrimSpace(
		ansi.Strip(
			strings.Join(
				markdown.Lines("literal", "```html\n<img alt='literal'>\n```", 40, true),
				"\n",
			),
		),
	)
	require.Equal(t, []string{
		"╭─ html " + strings.Repeat("─", 29) + "╮",
		"  │ <img alt='literal'>" + strings.Repeat(" ", 16) + "│",
		"  ╰" + strings.Repeat("─", 36) + "╯",
	}, strings.Split(code, "\n"))
}

func TestMarkdownLinkLabels(t *testing.T) {
	const destination = "https://example.org/map"
	const bare = "https://example.org"
	const body = "[Trail guide](" + destination + ")\n\n| Route |\n| --- |\n| [Map](" + destination + ") |\n\n<" + bare + ">"
	for _, light := range []bool{false, true} {
		out := strings.Join(markdown.Lines("links", body, 50, light), "\n")
		plain := ansi.Strip(out)
		require.Equal(t, 1, strings.Count(plain, "Trail guide"))
		require.Equal(t, 1, strings.Count(plain, "Map"))
		require.Zero(t, strings.Count(plain, destination))
		require.Equal(t, 1, strings.Count(plain, bare))
		screen := canvas.Parse(out, ansi.WcWidth)
		linked := make(map[string]string)
		for y := range screen.Height() {
			for x := range screen.Width() {
				cell := screen.CellAt(x, y)
				if cell.Link.URL != "" {
					linked[cell.Link.URL] += cell.Content
				}
			}
		}
		require.Equal(t, map[string]string{destination: "Trail guideMap", bare: bare}, linked)
	}
}

func TestCodeBlockFrames(t *testing.T) {
	const source = "  ~~~python options\nmap_value = 4\n  ~~~\n\n    indented\n\n> ~~~go\n> x := 1\n> ~~~\n\n~~~\nlast"
	for _, light := range []bool{true, false} {
		for _, width := range []int{22, 47} {
			lines := markdown.Lines("frames", source, width, light)
			var headings, code []string
			var bottoms int
			for _, line := range lines {
				plain := ansi.Strip(line)
				require.False(t, strings.ContainsAny(plain, "\x02\x03"))
				require.LessOrEqual(t, ansi.StringWidth(line), width)
				switch {
				case strings.Contains(plain, "╭"):
					_, title, _ := strings.Cut(plain, "╭")
					headings = append(headings, strings.Trim(title, "─╮ "))
				case strings.Contains(plain, "╰"):
					bottoms++
				case strings.Contains(plain, "│"):
					code = append(code, strings.Trim(plain, " │"))
				}
			}
			require.Equal(t, []string{"python", "", "go", ""}, headings)
			require.Equal(t, len(headings), bottoms)
			for _, line := range []string{"map_value = 4", "indented", "x := 1", "last"} {
				require.Contains(t, code, line)
			}
		}
	}
}

func TestWrappedCodeStaysInsideFrame(t *testing.T) {
	const word = "abcdefghijklmnopqrstuvwxyz\u96ea\u5c71"
	const source = "> ~~~txt\n> " + word + "\n> ~~~"
	for _, light := range []bool{false, true} {
		const width = 18
		var body strings.Builder
		inside := false
		for _, row := range markdown.Lines("wrapped", source, width, light) {
			plain := ansi.Strip(row)
			switch {
			case strings.Contains(plain, "╭"):
				inside = true
			case strings.Contains(plain, "╰"):
				inside = false
			case inside:
				require.True(t, strings.HasSuffix(plain, " │"))
				require.Equal(t, width, ansi.StringWidth(plain))
				body.WriteString(strings.Trim(plain, " │"))
			}
		}
		require.Equal(t, word, body.String())
	}
}

func TestCodeFrameIndentationAndTokenWrapping(t *testing.T) {
	const width = 30
	code := "~~~go\n\tswitch {\n\t\tbreak\n}\nmsg := \"" + strings.Repeat("q", 38) + "\"\n~~~"
	for _, light := range []bool{false, true} {
		var contents []string
		var ink color.Color
		tokens := 0
		for _, row := range markdown.Lines("shapes", code, width, light) {
			plain := ansi.Strip(row)
			line, framed := strings.CutPrefix(plain, "  │ ")
			if !framed {
				continue
			}
			line, framed = strings.CutSuffix(line, " │")
			require.True(t, framed)
			contents = append(contents, strings.TrimRight(line, " "))
			rendered := canvas.Parse(row, ansi.WcWidth)
			for x := range rendered.Width() {
				cell := rendered.CellAt(x, 0)
				if cell.Content == "q" {
					require.NotNil(t, cell.Style.Fg)
					if tokens == 0 {
						ink = cell.Style.Fg
					}
					require.Equal(t, ink, cell.Style.Fg)
					tokens++
				}
			}
		}
		require.Equal(t, 38, tokens)
		require.Equal(
			t,
			[]string{
				"    switch {",
				"        break",
				"}",
				"msg := \"" + strings.Repeat("q", 16),
				strings.Repeat("q", 22) + "\"",
			},
			contents,
		)
	}
}
