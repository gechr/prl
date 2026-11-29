// Package markdown renders GitHub Markdown in terminal review views.
package markdown

import (
	"strings"
	"unicode"

	"charm.land/glamour/v2"
	gansi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/primer/render"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	tuiLinks = render.WithGlamourOptions(
		glamour.WithHyperlinkMode(gansi.HyperlinkModeInline),
		glamour.WithInlineTableLinks(true),
	)
	darkRenderer  = newRenderer(styles.DraculaStyleConfig)
	lightRenderer = newRenderer(styles.LightStyleConfig)
)

func newRenderer(style gansi.StyleConfig) *render.MarkdownRenderer {
	// Place the code frame at Glamour's list or quote indentation. Rendering
	// its source separately lets the viewport wrap highlighted code once at the
	// inner width. clean strips the marker from incoming Markdown.
	style.CodeBlock = gansi.StyleCodeBlock{
		Format: codeMarker + "\n",
	}
	return render.NewMarkdownRenderer(style, tuiLinks)
}

// Lines uses the same Primer renderer for pull request descriptions and inline comments.
func Lines(id, body string, width int, method ansi.Method, light bool) []string {
	renderer := darkRenderer
	if light {
		renderer = lightRenderer
	}
	body = clean(strings.ReplaceAll(body, "\r\n", "\n"))
	const defaultWidth = 80
	if width <= 0 {
		width = defaultWidth
	}
	rendered := renderer.Render(id, width, body)
	if strings.TrimSpace(ansi.Strip(rendered)) == "" {
		// Embedded images may be the entire comment. Primer removes their
		// markup, so show their accessible descriptions when there is no prose.
		return imageLabels(body, width, method)
	}
	lines := strings.Split(rendered, "\n")
	if strings.Contains(rendered, codeMarker) {
		return frameCodeBlocks(lines, body, width, method, light)
	}
	return lines
}

func clean(body string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(body))
}

func imageLabels(body string, width int, method ansi.Method) []string {
	var labels []string
	tokens := html.NewTokenizer(strings.NewReader(body))
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := tokens.Token()
		if tag.DataAtom != atom.Img {
			continue
		}
		for _, attr := range tag.Attr {
			if attr.Key == "alt" {
				label := strings.Join(strings.Fields(clean(attr.Val)), " ")
				if label != "" {
					labels = append(labels, strings.Split(method.Wrap(label, width, ""), "\n")...)
				}
				break
			}
		}
	}
	return labels
}
