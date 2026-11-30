package diff_test

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"bloomfx.dev/bloom"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/diff"
	"github.com/stretchr/testify/require"
)

const sample = "diff --git a/sample.go b/sample.go\n--- a/sample.go\n+++ b/sample.go\n" +
	"@@ -8,3 +8,4 @@\n func sample() {\n-\toldValue()\n+\tnewValue()\n+\tadded()\n }\n"

func TestReviewAnchorsAcrossLayouts(t *testing.T) {
	doc := diff.Parse(sample, "github", nil)
	require.NotNil(t, doc)
	root := bloom.New()
	const id bloom.ID = "body"
	const height = 13
	for _, width := range []int{160, 159, 160} {
		view := doc.Project(width, ansi.WcWidth, diff.Options{LineNumbers: true})
		rendered := ansi.Strip(
			root.Render(width, height, view.Node(id, bloom.ViewportPos{}, height, nil)),
		)
		frame := root.Frame()
		check := func(x, y int, old bool, line int) {
			t.Helper()
			a, ok := view.AnchorAt(frame, id, image.Pt(x, y))
			if line == 0 {
				require.False(t, ok)
				return
			}
			require.True(t, ok)
			require.Equal(t, diff.Anchor{Path: "sample.go", Old: old, Line: line}, a)
		}
		require.Equal(t, width >= 160, view.Split)
		lines := strings.Split(rendered, "\n")
		row := func(text string) int {
			t.Helper()
			for y, s := range lines {
				if strings.Contains(s, text) {
					return y
				}
			}
			t.Fatalf("missing %q in %q", text, rendered)
			return 0
		}
		y := row("oldValue")
		check(2, y, true, 9)
		check(2, row("sample.go"), false, 0)
		check(2, height-1, false, 0)
		if view.Split {
			require.Equal(t, y, row("newValue"))
			check(width/2+4, y, false, 9)
			check(2, row("added"), false, 0)
			check(width/2+4, row("added"), false, 10)
			check(width/2, y, false, 0)
		} else {
			require.Equal(t, y+1, row("newValue"))
			check(2, y+1, false, 9)
			check(2, row("added"), false, 10)
		}
	}
}

func TestPatchBoundaries(t *testing.T) {
	const header = "diff --git a/log.txt b/log.txt\n--- a/log.txt\n+++ b/log.txt\n"
	for _, tc := range []struct{ name, raw, want string }{
		{"insertion gap", header + "@@ -3,0 +4 @@\n+one\n@@ -6,0 +8 @@\n+two\n", "⋯ 3 unchanged lines ⋯"},
		{"bare empty context", header + "@@ -1,3 +1,3 @@\n first\n\n-old\n+new\n", "+ new"},
		{"missing newline", header + "@@ -1 +1 @@\n-before\n\\ No newline at end of file\n+after\n", "\\ No newline at end of file"},
		{"mode only", "diff --git a/task.sh b/task.sh\nold mode 100644\nnew mode 100755\n", "task.sh 100644 → 100755"},
		{"executable added", "diff --git a/task.sh b/task.sh\nnew file mode 100755\n--- /dev/null\n+++ b/task.sh\n@@ -0,0 +1 @@\n+run\n", "task.sh (new) 100755 +1 -0"},
		{"deleted", "diff --git a/log.txt b/log.txt\ndeleted file mode 100644\n--- a/log.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-entry\n", "log.txt -1"},
		{"binary", "diff --git a/icon.bin b/icon.bin\nindex 1234567..2345678 100644\nBinary files a/icon.bin and b/icon.bin differ\n", "Binary files a/icon.bin and b/icon.bin differ"},
		{"rename only", "diff --git a/old.txt b/new.txt\nsimilarity index 100%\nrename from old.txt\nrename to new.txt\n", "old.txt → new.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := diff.Parse(tc.raw, "github", nil)
			require.NotNil(t, d)
			v := d.Project(80, ansi.WcWidth, diff.Options{})
			rendered := ansi.Strip(
				bloom.New().Render(80, 12, v.Node("body", bloom.ViewportPos{}, 12, nil)),
			)
			var lines []string
			for line := range strings.SplitSeq(rendered, "\n") {
				lines = append(
					lines,
					strings.Join(strings.Fields(strings.TrimPrefix(line, "▌")), " "),
				)
			}
			require.Contains(t, lines, tc.want)
		})
	}
	require.Nil(t, diff.Parse("no patch", "github", nil))
	require.Nil(t, diff.Parse(header+"@@ -1,9 +1,9 @@\n fewer\n", "github", nil))
}

func TestWrappedReviewAnchors(t *testing.T) {
	const width = 25
	raw := "diff --git a/data.txt b/data.txt\n--- a/data.txt\n+++ b/data.txt\n@@ -1,2 +1,2 @@\n-short\n+\t" + strings.Repeat(
		"\u754c",
		12,
	) + "\n next\n"
	doc := diff.Parse(raw, "github-dark", nil)
	require.NotNil(t, doc)
	v := doc.Project(width, ansi.GraphemeWidth, diff.Options{Layout: "split", LineNumbers: true})
	root := bloom.New(bloom.WithWidthMethod(ansi.GraphemeWidth))
	const height = 14
	const id bloom.ID = "left"
	display := ansi.Strip(root.Render(width, height, v.Node(id, bloom.ViewportPos{}, height, nil)))
	first, next := -1, -1
	for y, line := range strings.Split(display, "\n") {
		switch {
		case strings.Contains(line, "short"):
			first = y
		case strings.Contains(line, "next"):
			next = y
		}
	}
	require.Positive(t, first)
	require.Greater(t, next, first+1)
	for y := first; y < next; y++ {
		a, ok := v.AnchorAt(root.Frame(), id, image.Pt(width-1, y))
		require.True(t, ok)
		require.Equal(t, diff.Anchor{Path: "data.txt", Line: 1}, a)
		a, ok = v.AnchorAt(root.Frame(), id, image.Pt(1, y))
		require.Equal(t, y == first, ok)
		if ok {
			require.Equal(t, diff.Anchor{Path: "data.txt", Line: 1, Old: true}, a)
		}
	}
}

func TestMissingNewlinesStayWithTheirSourceSide(t *testing.T) {
	const note = `\ No newline at end of file`
	const header = "diff --git a/text b/text\n--- a/text\n+++ b/text\n@@ -1 +1 @@\n"
	for _, tc := range []struct {
		name, patch      string
		oldNote, newNote bool
	}{
		{"both", "-old tail\n" + note + "\n+new tail\n" + note + "\n", true, true},
		{"old", "-old tail\n" + note + "\n+new tail\n", true, false},
		{"new", "-old tail\n+new tail\n" + note + "\n", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := diff.Parse(header+tc.patch, "github", nil)
			require.NotNil(t, d)
			const width, height = 90, 12
			v := d.Project(width, ansi.WcWidth, diff.Options{Layout: "split"})
			root := bloom.New()
			out := ansi.Strip(
				root.Render(width, height, v.Node("body", bloom.ViewportPos{}, height, nil)),
			)
			lines := strings.Split(out, "\n")
			for y, line := range lines {
				if !strings.Contains(line, "old tail") {
					continue
				}
				require.Equal(t, "▌+ new tail", strings.TrimSpace(ansi.Cut(line, width/2, width)))
				require.Equal(
					t,
					tc.oldNote,
					strings.Contains(ansi.Cut(lines[y+1], 0, width/2), note),
				)
				require.Equal(
					t,
					tc.newNote,
					strings.Contains(ansi.Cut(lines[y+1], width/2, width), note),
				)
				for _, x := range []int{2, width/2 + 2} {
					_, ok := v.AnchorAt(root.Frame(), "body", image.Pt(x, y+1))
					require.False(t, ok)
				}
				return
			}
			t.Fatal("missing source row")
		})
	}
}

func TestWholeNewFileHeader(t *testing.T) {
	const file = "diff --git a/data.txt b/data.txt\nnew file mode 100644\n--- /dev/null\n+++ b/data.txt\n"
	d := diff.Parse(file+"@@ -0,0 +1,2 @@\n+first\n+second\n", "github", nil)
	require.NotNil(t, d)
	for _, layout := range []string{"unified", "split"} {
		v := d.Project(100, ansi.WcWidth, diff.Options{Layout: layout})
		root := bloom.New()
		rows := strings.Split(
			ansi.Strip(root.Render(100, 4, v.Node("body", bloom.ViewportPos{}, 4, nil))),
			"\n",
		)
		require.Equal(t, "data.txt (new) +2 -0", strings.Join(strings.Fields(rows[0]), " "))
		require.Contains(t, strings.Fields(rows[1]), "first")
		require.Contains(t, strings.Fields(rows[2]), "second")
	}
}

func TestFileChangeCounts(t *testing.T) {
	const removed, added = 1250, 2084
	raw := fmt.Sprintf(
		"diff --git a/data.txt b/data.txt\n--- a/data.txt\n+++ b/data.txt\n@@ -1,%d +1,%d @@\n",
		removed,
		added,
	) +
		strings.Repeat(
			"-one\n",
			removed,
		) + strings.Repeat(
		"+two\n",
		added,
	)
	d := diff.Parse(raw, "github", nil)
	require.NotNil(t, d)
	v := d.Project(80, ansi.WcWidth, diff.Options{NoWrap: true})
	view := ansi.Strip(bloom.New().Render(80, 1, v.Node("body", bloom.ViewportPos{}, 1, nil)))
	require.Equal(t, "data.txt +2,084 -1,250", strings.Join(strings.Fields(view), " "))
}

func TestFileHeadersDisplaceOnScroll(t *testing.T) {
	first := "diff --git a/one.txt b/one.txt\n--- a/one.txt\n+++ b/one.txt\n@@ -1 +1 @@\n-old\n+" + strings.Repeat(
		"a",
		140,
	) + "\n"
	second := "diff --git a/two.txt b/two.txt\n--- a/two.txt\n+++ b/two.txt\n@@ -1,7 +1,7 @@\n" + strings.Repeat(
		" context\n",
		7,
	)
	doc := diff.Parse(first+second, "github", nil)
	require.NotNil(t, doc)
	for _, layout := range []string{"unified", "split"} {
		t.Run(layout, func(t *testing.T) {
			const width, height = 64, 4
			v := doc.Project(width, ansi.WcWidth, diff.Options{Layout: layout, LineNumbers: true})
			root := bloom.New()
			const body bloom.ID = "body"
			render := func(pos bloom.ViewportPos, h int) []string {
				return strings.Split(
					ansi.Strip(root.Render(width, h, v.Node(body, pos, h, nil))),
					"\n",
				)
			}
			render(bloom.ViewportPos{}, height)
			geo, ok := root.Frame().Viewport(body)
			require.True(t, ok)
			// Locate the second file in the unpinned one-row viewport.
			boundary := -1
			for row := range geo.TotalRows {
				if strings.Contains(render(geo.AtRow(row), 1)[0], "two.txt") {
					boundary = row
					break
				}
			}
			require.Greater(t, boundary, 2)
			require.Contains(t, strings.Fields(render(geo.AtRow(boundary+2), 1)[0]), "context")
			for _, top := range []int{0, 2, boundary - 1, boundary, boundary + 2, geo.TotalRows - height, boundary - 1, 0} {
				rows := render(geo.AtRow(top), height)
				file := "one.txt"
				if top >= boundary {
					file = "two.txt"
				}
				want := file + " +1 -1"
				if top >= boundary {
					want = file
				}
				require.Equal(
					t,
					want,
					strings.Join(strings.Fields(rows[0]), " "),
					"scroll row %d",
					top,
				)
				require.Equal(t, 1, strings.Count(strings.Join(rows, "\n"), file))
				if top == boundary-1 {
					require.Equal(t, "two.txt", strings.Join(strings.Fields(rows[1]), " "))
				}
				for _, x := range []int{3, width/2 + 3} {
					_, found := v.AnchorAt(root.Frame(), body, image.Pt(x, 0))
					require.False(t, found)
				}
				if top == boundary+2 {
					a, found := v.AnchorAt(root.Frame(), body, image.Pt(18, 1))
					require.True(t, found)
					require.Equal(t, "two.txt", a.Path)
					require.Equal(t, 2, a.Line)
				}
			}
		})
	}
}

func TestReviewRangeUsesGitHubCoordinates(t *testing.T) {
	const patch = "--- a/note.txt\n+++ b/note.txt\n@@ -5,2 +8,2 @@\n-old\n+new\n shared\n@@ -20 +23 @@\n-gone\n+updated\n"
	doc := diff.Parse(patch, "", nil)
	require.NotNil(t, doc)
	at := func(n int, old bool) diff.Anchor {
		return diff.Anchor{Path: "note.txt", Line: n, Old: old}
	}
	for _, tc := range []struct {
		start, end, wantStart, wantEnd diff.Anchor
		valid                          bool
	}{
		{at(5, true), at(5, true), at(5, true), at(5, true), true},
		{at(6, true), at(6, true), at(9, false), at(9, false), true},
		{at(5, true), at(6, true), at(5, true), at(9, false), true},
		{at(8, false), at(23, false), diff.Anchor{}, diff.Anchor{}, false},
		{at(11, true), at(11, true), diff.Anchor{}, diff.Anchor{}, false},
	} {
		mapped, ok := doc.ReviewRange(diff.LineRange{Start: tc.start, End: tc.end})
		require.Equal(t, tc.valid, ok)
		if ok {
			require.Equal(t, diff.LineRange{Start: tc.wantStart, End: tc.wantEnd}, mapped)
		}
	}
}

func TestAdjacentCollapsedThreads(t *testing.T) {
	doc := diff.Parse(sample, "github", nil)
	require.NotNil(t, doc)
	for _, layout := range []string{"split", "unified"} {
		for _, tc := range []struct {
			first, second bool
			rows          int
		}{{true, true, 1}, {true, false, 2}, {false, true, 3}, {false, false, 3}} {
			folded := map[string]bool{"first": tc.first, "second": tc.second}
			view := doc.Project(100, ansi.WcWidth, diff.Options{
				Layout: layout, Threads: []diff.Thread{{ID: "first"}, {ID: "second"}},
				ThreadCollapsed: func(id string, _ bool) bool { return folded[id] },
			})
			first, ok := view.ThreadRow("first")
			require.True(t, ok)
			second, ok := view.ThreadRow("second")
			require.True(t, ok)
			require.Equal(t, tc.rows, second-first, "%s: %+v", layout, tc)
		}
	}
}

func TestThreadHeadingKeepsRangeAndState(t *testing.T) {
	doc := diff.Parse(sample, "github", nil)
	require.NotNil(t, doc)
	at := diff.Anchor{Path: strings.Repeat("routes/", 12) + "guide.go", Line: 5}
	threads := []diff.Thread{
		{ID: "earlier", Range: diff.LineRange{Start: at, End: at}, Outdated: true, Resolved: true},
	}
	for _, layout := range []string{"unified", "split"} {
		const width, height = 80, 24
		view := doc.Project(width, ansi.WcWidth, diff.Options{Layout: layout, Threads: threads})
		_, row, ok := view.NextThread(-1, 1)
		require.True(t, ok)
		frame := bloom.New().
			Render(width, height, view.Node("body", bloom.ViewportPos{}, height, nil))
		heading := strings.Split(ansi.Strip(frame), "\n")[row]
		_, suffix, found := strings.Cut(heading, "╭ ▾ …")
		require.True(t, found)
		_, status, found := strings.Cut(suffix, " · ")
		require.True(t, found)
		require.Equal(t, "R5 · outdated · resolved", strings.TrimRight(status, " ╌╮"))
	}
}
