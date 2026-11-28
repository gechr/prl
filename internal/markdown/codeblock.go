package markdown

import (
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v3/quick"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/layout"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

const (
	codeMarker        = "\x02"
	codeFrameRails    = 2
	codeFrameChrome   = codeFrameRails + 2  // two rails and one space inside each rail
	minCodeFrameWidth = codeFrameChrome + 2 // room for a wide grapheme
	codeLabelChrome   = 6                   // two corners, two spaces and a dash on either side
)

var codeParser = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.DefinitionList)).
	Parser()

type codeBlock struct {
	language, source string
}

// Read the same fenced and indented blocks that Glamour placed in the document.
func codeBlocks(body string) []codeBlock {
	source := []byte(body)
	doc := codeParser.Parse(text.NewReader(source))
	var blocks []codeBlock
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var language string
		switch n := node.(type) {
		case *ast.FencedCodeBlock:
			language = string(n.Language(source))
		case *ast.CodeBlock:
		default:
			return ast.WalkContinue, nil
		}
		blocks = append(blocks, codeBlock{language, string(node.Lines().Value(source))})
		return ast.WalkSkipChildren, nil
	})
	return blocks
}

func frameCodeBlocks(lines []string, body string, width int, light bool) []string {
	blocks := codeBlocks(body)
	theme := "dracula"
	if light {
		theme = "github"
	}
	edge := lg.NewStyle().Faint(true).
		Foreground(lg.LightDark(!light)(lg.Color("#637080"), lg.Color("#94a0ae")))
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		before, _, found := strings.Cut(line, codeMarker)
		if !found {
			out = append(out, line)
			continue
		}
		if len(blocks) == 0 {
			continue
		}
		inset := min(ansi.StringWidth(before), max(0, width-minCodeFrameWidth))
		indent := ansi.Cut(before, 0, inset)
		out = blocks[0].appendTo(out, indent, width-inset, theme, edge)
		blocks = blocks[1:]
	}
	return out
}

func (b codeBlock) appendTo(
	out []string,
	indent string,
	width int,
	theme string,
	edge lg.Style,
) []string {
	inner := width
	left, right := indent, ""
	framed := width >= minCodeFrameWidth
	if framed {
		inner -= codeFrameChrome
		label := ""
		if b.language != "" && width > codeLabelChrome {
			label = "─ " + ansi.Truncate(b.language, width-codeLabelChrome, "…") + " "
		}
		out = append(
			out,
			indent+edge.Render(
				"╭"+label+strings.Repeat("─", width-codeFrameRails-ansi.StringWidth(label))+"╮",
			),
		)
		rail := edge.Render("│")
		left, right = indent+rail+" ", " "+rail
	}
	if b.source != "" {
		code := strings.TrimSuffix(b.source, "\n")
		var styled strings.Builder
		if err := quick.Highlight(&styled, code, b.language, "terminal16m", theme); err == nil {
			code = styled.String()
		}
		for _, row := range layout.WrapLines(code, inner) {
			out = append(
				out,
				left+row+strings.Repeat(" ", max(0, inner-ansi.StringWidth(row)))+right,
			)
		}
	}
	if framed {
		out = append(out, indent+edge.Render("╰"+strings.Repeat("─", width-codeFrameRails)+"╯"))
	}
	return out
}
