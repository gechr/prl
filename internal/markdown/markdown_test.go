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
		lines := markdown.Lines("forecast", body, 32, ansi.WcWidth, light)
		visible := make([]string, 0, len(lines))
		for _, line := range lines {
			if s := strings.TrimSpace(ansi.Strip(line)); s != "" {
				visible = append(visible, strings.ReplaceAll(s, "\u00a0", ""))
			}
		}
		require.Equal(t, []string{"Forecast", "Meet at noon.", "• Bring a hat."}, visible)
	}
	require.Empty(
		t,
		markdown.Lines("decorative", "<img src='decoration.svg'>", 32, ansi.WcWidth, false),
	)
	require.Equal(
		t,
		[]string{"Sunny"},
		markdown.Lines("weather", "<img alt='Sunny'>", 32, ansi.WcWidth, false),
	)
	code := strings.TrimSpace(
		ansi.Strip(
			strings.Join(
				markdown.Lines(
					"literal",
					"```html\n<img alt='literal'>\n```",
					40,
					ansi.WcWidth,
					true,
				),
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
		out := strings.Join(markdown.Lines("links", body, 50, ansi.WcWidth, light), "\n")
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
			lines := markdown.Lines("frames", source, width, ansi.WcWidth, light)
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
		for _, row := range markdown.Lines("wrapped", source, width, ansi.WcWidth, light) {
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
		for _, row := range markdown.Lines("shapes", code, width, ansi.WcWidth, light) {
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

func TestCodeAndImageDescriptionsUseViewportWidthMethod(t *testing.T) {
	const width = 18
	const sun = "\u2600\ufe0f"
	text := strings.Repeat(sun, width)
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		rows := markdown.Lines("symbols", "~~~text\n"+text+"\n~~~", width, method, false)
		var code strings.Builder
		for _, row := range rows {
			plain := ansi.Strip(row)
			if strings.TrimSpace(plain) == "" {
				continue
			}
			require.Equal(t, width, method.StringWidth(plain))
			if inner, ok := strings.CutPrefix(plain, "  │ "); ok {
				content, found := strings.CutSuffix(inner, " │")
				require.True(t, found)
				code.WriteString(strings.TrimRight(content, " "))
			}
		}
		require.Equal(t, text, code.String())

		const labelWidth = 6
		rows = markdown.Lines("description", "<img alt='"+text+"'>", labelWidth, method, false)
		require.Equal(t, text, strings.Join(rows, ""))
		for _, row := range rows {
			require.Equal(t, labelWidth, method.StringWidth(row))
		}
	}
}

func TestCodeFrameWideLanguageLabel(t *testing.T) {
	const glyph = "👩‍💻"
	language := strings.Repeat(glyph, 5)
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		for width := 8; width <= 32; width++ {
			rows := markdown.Lines("wide-language", "~~~"+language+"\nx\n~~~", width, method, false)
			var heading string
			for _, row := range rows {
				plain := ansi.Strip(row)
				if strings.HasPrefix(plain, "  ╭") {
					heading = plain
				}
				if strings.TrimSpace(plain) != "" {
					require.Equal(t, width, method.StringWidth(plain))
				}
			}
			label := ""
			if room := width - 8; room > 0 {
				shown := language
				if method.StringWidth(language) > room {
					shown = strings.Repeat(glyph, (room-1)/method.StringWidth(glyph)) + "…"
				}
				label = "─ " + shown + " "
			}
			require.Equal(
				t,
				"  ╭"+label+strings.Repeat("─", width-4-method.StringWidth(label))+"╮",
				heading,
			)
		}
	}
}
