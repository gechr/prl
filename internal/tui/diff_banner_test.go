package tui //nolint:testpackage // exercises unexported internals

import (
	"strings"
	"testing"

	"bloomfx.dev/bloom/canvas"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestNativeDiffBanner(t *testing.T) {
	pr := prtest.PR(1)
	m := listTUIModel(pr)
	m.cli.Diff, m.nativeDiffText, m.tty = true, true, true
	key := github.MakePRKey(pr)
	m.diffInFlight = github.PRKeys{key: true}
	require.True(t, m.startInDiff())

	markedView := strings.TrimPrefix(m.View().Content, diffBannerPrefix)
	payload, body, ok := strings.Cut(markedView, diffBannerEnd)
	require.True(t, ok)
	position, lines := decodeDiffBanner([]byte(payload))
	require.Equal(t, diffBannerPosition{row: 9, column: 9, width: 24}, position)
	require.Equal(t, "╭──────────────────────╮", ansi.Strip(lines[0]))
	require.Equal(t, "│ Diffing owner/repo#1 │", ansi.Strip(lines[1]))
	require.Equal(t, lines[1], lines[2])
	require.Equal(t, "╰──────────────────────╯", ansi.Strip(lines[3]))
	label := canvas.Parse(lines[1], ansi.GraphemeWidth)
	verb, ref := label.CellAt(2, 0), label.CellAt(10, 0)
	require.NotNil(t, verb.Style.Fg)
	require.NotNil(t, ref.Style.Fg)
	require.NotEqual(t, verb.Style.Fg, ref.Style.Fg)

	var output diffBannerOutput
	frame := output.rewrite([]byte(m.View().Content))
	_, draw, ok := strings.Cut(string(frame), body)
	require.True(t, ok)
	require.Equal(t, 2, strings.Count(draw, decDoubleWidthLine))
	require.Equal(t, 1, strings.Count(draw, decDoubleHeightTop))
	require.Equal(t, 1, strings.Count(draw, decDoubleHeightBottom))
	require.Equal(t, 2, strings.Count(draw, lines[1]))

	compact := m
	compact.width = 30
	compactView := compact.View().Content
	compact.nativeDiffText = false
	require.Equal(t, diffBannerPrefix+diffBannerEnd+compact.View().Content, compactView)

	m, _ = updateModel(t, m, diffFetchedMsg{key: key, diff: "+loaded"})
	next := m.View().Content
	cleared, drawn, ok := strings.Cut(string(output.rewrite([]byte(next))), ansi.RestoreCursor)
	require.True(t, ok)
	require.Equal(t, diffBannerHeight, strings.Count(cleared, decNormalLine))
	require.Equal(t, strings.TrimPrefix(next, diffBannerPrefix+diffBannerEnd), drawn)
}
