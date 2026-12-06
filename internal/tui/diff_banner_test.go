package tui //nolint:testpackage // exercises unexported internals

import (
	"strings"
	"testing"

	"bloomfx.dev/bloom/canvas"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/tui/banner"
	"github.com/stretchr/testify/require"
)

func TestNativeDiffBanner(t *testing.T) {
	pr := prtest.PR(1)
	m := listTUIModel(pr)
	m.cli.Diff, m.nativeDiffText, m.tty = true, true, true
	key := github.MakePRKey(pr)
	m.diffInFlight = github.PRKeys{key: true}
	require.True(t, m.startInDiff())

	markedView := strings.TrimPrefix(m.View().Content, banner.Prefix)
	payload, body, ok := strings.Cut(markedView, banner.End)
	require.True(t, ok)
	position, lines := banner.Decode([]byte(payload))
	require.Equal(t, banner.Position{Row: 9, Column: 9, Width: 24}, position)
	require.Equal(t, "╭──────────────────────╮", ansi.Strip(lines[0]))
	require.Equal(t, "│ Diffing owner/repo#1 │", ansi.Strip(lines[1]))
	require.Equal(t, lines[1], lines[2])
	require.Equal(t, "╰──────────────────────╯", ansi.Strip(lines[3]))
	label := canvas.Parse(lines[1], ansi.GraphemeWidth)
	verb, ref := label.CellAt(2, 0), label.CellAt(10, 0)
	require.NotNil(t, verb.Style.Fg)
	require.NotNil(t, ref.Style.Fg)
	require.NotEqual(t, verb.Style.Fg, ref.Style.Fg)

	var output banner.Output
	frame := output.Rewrite([]byte(m.View().Content))
	_, draw, ok := strings.Cut(string(frame), body)
	require.True(t, ok)
	require.Equal(t, 2, strings.Count(draw, banner.DECDoubleWidthLine))
	require.Equal(t, 1, strings.Count(draw, banner.DECDoubleHeightTop))
	require.Equal(t, 1, strings.Count(draw, banner.DECDoubleHeightBottom))
	require.Equal(t, 2, strings.Count(draw, lines[1]))

	compact := m
	compact.width = 30
	compactView := compact.View().Content
	compact.nativeDiffText = false
	require.Equal(t, banner.Prefix+banner.End+compact.View().Content, compactView)

	m, _ = updateModel(t, m, diffFetchedMsg{key: key, diff: "+loaded"})
	next := m.View().Content
	cleared, drawn, ok := strings.Cut(string(output.Rewrite([]byte(next))), ansi.RestoreCursor)
	require.True(t, ok)
	require.Equal(t, banner.Height, strings.Count(cleared, banner.DECNormalLine))
	require.Equal(t, strings.TrimPrefix(next, banner.Prefix+banner.End), drawn)
}
