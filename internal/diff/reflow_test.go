package diff_test

import (
	"strings"
	"testing"

	"bloomfx.dev/bloom"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/diff"
	"github.com/stretchr/testify/require"
)

func TestReflowKeepsWrappedSourceAtTop(t *testing.T) {
	const width = 80
	const raw = "--- a/example.txt\n+++ b/example.txt\n@@ -1,2 +1,2 @@\n-short\n+"
	// The marker starts the twenty-third visual row of the addition (37 text cells per pane).
	doc := diff.Parse(
		raw+strings.Repeat("a", 22*37)+"Z"+strings.Repeat("b", 200)+"\n shared\n",
		"",
		nil,
	)
	require.NotNil(t, doc)
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		opts := diff.Options{Layout: "split"}
		view := doc.Project(width, method, opts)
		root := bloom.New(bloom.WithWidthMethod(method))
		draw := func(v *diff.View, w int, pos bloom.ViewportPos) string {
			return ansi.Strip(root.Render(w, 1, v.Node("body", pos, 1, nil)))
		}
		draw(view, width, bloom.ViewportPos{})
		geo, ok := root.Frame().Viewport("body")
		require.True(t, ok)
		before := geo.AtRow(24)
		want := strings.Repeat(" ", width/2) + "▌  Z" + strings.Repeat("b", 36)
		require.Equal(t, want, draw(view, width, before))
		opts.Threads = []diff.Thread{
			{ID: "later", Range: diff.LineRange{End: diff.Anchor{Path: "example.txt", Line: 2}}},
		}
		refreshed := doc.Project(width, method, opts)
		require.Equal(t, want, draw(refreshed, width, refreshed.Reflow(view, before)))

		opts.Layout = "unified"
		const narrow = 30
		resized := doc.Project(narrow, method, opts)
		require.Equal(
			t,
			"▌  aaaaZ"+strings.Repeat("b", 22),
			draw(resized, narrow, resized.Reflow(view, before)),
		)
	}
}

func TestCommentNavigationAcrossOneSidedFiles(t *testing.T) {
	const raw = "--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1 @@\n+added\n" +
		"--- a/old.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-removed\n"
	doc := diff.Parse(raw, "", nil)
	require.NotNil(t, doc)
	add := diff.Anchor{Path: "new.txt", Line: 1}
	del := diff.Anchor{Path: "old.txt", Old: true, Line: 1}
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		view := doc.Project(80, method, diff.Options{Layout: "split", Commentable: true})
		require.True(t, view.SelectLine(0, 10))
		view.MoveComment(1, true, false)
		require.Equal(t, diff.LineRange{Start: add, End: add}, view.SelectedRange())
		view.MoveComment(1, false, false)
		require.Equal(t, diff.LineRange{Start: del, End: del}, view.SelectedRange())
		view.MoveComment(-1, false, false)
		require.Equal(t, diff.LineRange{Start: add, End: add}, view.SelectedRange())
	}
}

func TestReflowKeepsMixedRangeInPatchOrder(t *testing.T) {
	const raw = "--- a/example.txt\n+++ b/example.txt\n@@ -1,2 +1 @@\n-before\n-gone\n+after\n"
	doc := diff.Parse(raw, "", nil)
	require.NotNil(t, doc)
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		opts := diff.Options{Layout: "unified", Commentable: true}
		view := doc.Project(60, method, opts)
		require.True(t, view.SelectLine(0, 10))
		view.MoveComment(1, false, false)
		view.MoveComment(1, true, false)
		want := diff.LineRange{
			Start: diff.Anchor{Path: "example.txt", Old: true, Line: 2},
			End:   diff.Anchor{Path: "example.txt", Line: 1},
		}
		require.Equal(t, want, view.SelectedRange())
		opts.Layout = "split"
		next := doc.Project(60, method, opts)
		next.Reflow(view, bloom.ViewportPos{})
		require.True(t, next.KeyboardComment())
		require.Equal(t, want, next.SelectedRange())
	}
}
