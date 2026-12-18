package tui //nolint:testpackage // exercises unexported internals

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep"
	"getsteep.dev/steep/reel"
	"getsteep.dev/steep/reel/vt"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/bar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeDiffClipboardAndResize(t *testing.T) {
	const width = 170
	m := nativeDiffModel(t, width, config.TUIDiffConfig{})
	h := newTUIHarness(t, m)
	old := h.Locate(reel.Contains("old version"))
	fresh := h.Locate(reel.Contains("new version"))
	h.Assert("1 - old version").Assert("1 + new version")
	require.Equal(t, old.Y, fresh.Y)
	require.Zero(t, cellStyle(h, old).Attrs&vt.AttrBold)
	require.Zero(t, cellStyle(h, old).Underline)
	require.NotEqual(t, cellStyle(h, old).Bg, cellStyle(h, old.Offset(5, 0)).Bg)
	require.Zero(t, cellStyle(h, old.Offset(5, 0)).Attrs&vt.AttrBold)
	require.Greater(t, fresh.X, width/2)
	file := h.Locate(reel.Contains("sample.txt"))
	fileURL := fmt.Sprintf(
		"%s/files#diff-%x",
		prtest.Review().URL,
		sha256.Sum256([]byte("sample.txt")),
	)
	screen := h.Session().Screen()
	stats := h.Locate(reel.Contains("+1 -1"))
	require.Equal(t, 2, width-1-(stats.X+len("+1 -1")))
	require.NotZero(t, cellStyle(h, file).Attrs&vt.AttrBold)
	require.Equal(t, fileURL, screen.Cells[file.Y][file.X].Link.URL)
	require.Equal(t, fileURL+"L1", screen.Cells[old.Y][old.X-4].Link.URL)
	require.Equal(t, fileURL+"R1", screen.Cells[fresh.Y][fresh.X-4].Link.URL)
	for _, at := range []struct {
		start steep.Location
		want  string
	}{{old, "old version"}, {fresh, "new version"}} {
		at.start.LeftDrag(at.start.Offset(len(at.want)-1, 0)).KeyCtrlC()
		require.Eventually(
			t,
			func() bool { return h.Clipboard().Text == at.want },
			steep.DefaultTimeout,
			10*time.Millisecond,
		)
	}
	h.Resize(90, 16).Wait("1 + new version").Assert("1    - old version")
	require.Greater(
		t,
		h.Locate(reel.Contains("new version")).Y,
		h.Locate(reel.Contains("old version")).Y,
	)
	h.Key(" ").WaitNot("new version")
	first := h.Locate(reel.Contains("line "))
	before := strings.TrimSpace(strings.Split(h.View(), constant.Newline)[first.Y])
	_, label, found := strings.Cut(before, "line ")
	require.True(t, found)
	h.Resize(width, 16).Wait("line " + strings.TrimSpace(label))
	after := h.Locate(reel.Contains("line " + strings.TrimSpace(label)))
	require.Equal(t, first.Y, after.Y)
}

func TestNativeDiffEdgeAndGapLabels(t *testing.T) {
	for _, width := range []int{90, 170} {
		for _, theme := range []string{config.ThemeDark, config.ThemeLight} {
			t.Run(fmt.Sprintf("%s/%d", theme, width), func(t *testing.T) {
				cfg := config.TUIDiffConfig{Theme: theme}
				m := nativeDiffModel(t, width, cfg)
				raw := "diff --git a/notes.txt b/notes.txt\n--- a/notes.txt\n+++ b/notes.txt\n@@ -2 +2 @@\n-short\n+" + strings.Repeat(
					"x",
					width*16,
				) + "\n"
				m.setDiffContent(
					diffFetchedMsg{key: m.diffKey, diff: raw, patch: parseDiff(cfg, raw, "")},
				)
				h := newTUIHarness(t, m)
				const gapLabel = "⋯ 1 unchanged line ⋯"
				gap := h.Locate(reel.Contains(gapLabel))
				opening := cellStyle(h, gap)
				closing := cellStyle(h, gap.Offset(lg.Width(gapLabel)-1, 0))
				requireScreenColor(t, opening.Bg, diffOptions(cfg).Gap.GetBackground())
				header := h.Locate(reel.Contains("@@"))
				require.NotEqual(t, cellStyle(h, header).Bg, opening.Bg)
				requireScreenColor(t, opening.Fg, diffOptions(cfg).Header.GetForeground())
				require.Equal(t, opening, closing)
				require.Zero(t, opening.Attrs&vt.AttrItalic)
				require.NotZero(t, cellStyle(h, gap.Offset(2, 0)).Attrs&vt.AttrItalic)
				require.Zero(t, cellStyle(h, header).Attrs&vt.AttrItalic)
				code := h.Locate(reel.Contains("xxxx"))
				screen := h.Session().Screen()
				for _, y := range []int{code.Y, code.Y + 1} {
					require.Equal(t, "x", screen.Cells[y][width-3].Content)
					require.Equal(t, " ", screen.Cells[y][width-2].Content)
					require.Contains(
						t,
						[]string{"│", "┃"},
						screen.Cells[y][width-1].Content,
					)
					require.Nil(t, screen.Cells[y][width-2].Style.Bg.Color)
				}
			})
		}
	}
}

func TestNativeDiffTheme(t *testing.T) {
	for _, tc := range []struct {
		theme                string
		terminalLight        bool
		added, removed, base string
	}{
		{"auto", false, "#173322", "#3c1e21", "#0d1117"},
		{"auto", true, "#e4f0e7", "#f9e4e6", "#ffffff"},
		{"light", false, "#e4f0e7", "#f9e4e6", "#ffffff"},
		{"dark", true, "#173322", "#3c1e21", "#0d1117"},
	} {
		t.Run(fmt.Sprintf("%s/%t", tc.theme, tc.terminalLight), func(t *testing.T) {
			previous := render.PaletteIsLight
			render.InitPalette(tc.terminalLight)
			t.Cleanup(func() { render.InitPalette(previous) })
			m := nativeDiffModel(t, 100, config.TUIDiffConfig{Theme: tc.theme})
			p := *m.p
			p.TerminalTheme = config.ThemeDark
			if tc.terminalLight {
				p.TerminalTheme = config.ThemeLight
			}
			m.p = &p
			m.diffView = nil
			m.syncDiffView()
			h := newTUIHarness(t, m)
			for _, line := range []struct{ label, bg string }{{"new version", tc.added}, {"old version", tc.removed}, {"shared context", tc.base}} {
				at := h.Locate(reel.Contains(line.label))
				requireScreenColor(t, cellStyle(h, at.Offset(5, 0)).Bg, lg.Color(line.bg))
				requireScreenColor(t, cellStyle(h, at.Offset(35, 0)).Bg, lg.Color(line.bg))
			}
		})
	}
}

func TestNativeDiffCopiesOnlySourceLines(t *testing.T) {
	const first = "diff --git a/sample.txt b/sample.txt\n--- a/sample.txt\n+++ b/sample.txt\n@@ -1,4 +1,4 @@\n"
	const next = "diff --git a/other.txt b/other.txt\n--- a/other.txt\n+++ b/other.txt\n@@ -1 +1 @@\n-asleep\n+awake\n"
	raw := first + " begin\n-" + strings.Repeat("q", 130) + "\n+short\n \n done\n" + next
	for _, layout := range []string{"split", "unified"} {
		t.Run(layout, func(t *testing.T) {
			cfg := config.TUIDiffConfig{Layout: layout}
			m := nativeDiffModel(t, 90, cfg)
			m.applyWindowSize(90, 24)
			m.setDiffContent(
				diffFetchedMsg{key: m.diffKey, diff: raw, patch: parseDiff(cfg, raw, "")},
			)
			m.diffView.root = bloom.New(bloom.WithWidthMethod(m.reviewWidthMethod()))
			h := newTUIHarness(t, m)
			begin := h.Locate(reel.Nth(-1, reel.Contains("begin")))
			awake := h.Locate(reel.Contains("awake")).Offset(4, 0)
			want := "begin\nshort\n\ndone\nawake"
			if layout == "unified" {
				want = "begin\n" + strings.Repeat("q", 130) + "\nshort\n\ndone\nasleep\nawake"
			}
			awake.LeftDrag(begin).KeyCtrlC()
			require.Eventually(
				t,
				func() bool { return h.Clipboard().Text == want },
				steep.DefaultTimeout,
				10*time.Millisecond,
			)
			short := h.Locate(reel.Contains("short")).Offset(2, 0)
			short.LeftClick(reel.Repeat(2)).KeyCtrlC()
			require.Eventually(
				t,
				func() bool { return h.Clipboard().Text == "short" },
				steep.DefaultTimeout,
				10*time.Millisecond,
			)
			if layout == "split" {
				// A rectangular drag spans both display-only padding and a true empty line.
				last := h.Locate(reel.Nth(-1, reel.Contains("done"))).Offset(1, 0)
				h.SendProgram(tea.MouseClickMsg{X: begin.X, Y: begin.Y, Button: tea.MouseLeft, Mod: tea.ModAlt}).
					SendProgram(tea.MouseMotionMsg{X: last.X, Y: last.Y, Button: tea.MouseLeft, Mod: tea.ModAlt}).
					SendProgram(tea.MouseReleaseMsg{X: last.X, Y: last.Y, Button: tea.MouseLeft, Mod: tea.ModAlt}).
					KeyCtrlC()
				require.Eventually(
					t,
					func() bool { return h.Clipboard().Text == "be\nsh\n\ndo" },
					steep.DefaultTimeout,
					10*time.Millisecond,
				)
			}
		})
	}
}

func TestNativeDiffDragScrollAndScrollbarGap(t *testing.T) {
	const width = 90
	m := nativeDiffModel(t, width, config.TUIDiffConfig{})
	h := newTUIHarness(t, m)
	track := scrollbarBottom(h)
	track.Offset(-1, 0).LeftClick().Assert("new version")
	track.LeftClick().Wait("line 39")
	h.Key("g").Wait("new version")
	start := h.Locate(reel.Contains("new version"))
	last := track.Offset(-2, 1)
	h.Mouse(vt.MousePress, vt.MouseLeft, start.X, start.Y).
		Mouse(vt.MouseMotion, vt.MouseLeft, last.X, last.Y).
		Wait("line 39").
		Mouse(vt.MouseRelease, vt.MouseLeft, last.X, last.Y).KeyCtrlC()
	var want strings.Builder
	want.WriteString("new version\nshared context")
	for i := range 40 {
		fmt.Fprintf(&want, "\nline %02d", i)
	}
	require.Eventually(
		t,
		func() bool { return h.Clipboard().Text == want.String() },
		steep.DefaultTimeout,
		10*time.Millisecond,
	)
}

func TestNativeDiffClipsAndPansLongLines(t *testing.T) {
	for _, layout := range []string{"split", "unified"} {
		t.Run(layout, func(t *testing.T) {
			cfg := config.TUIDiffConfig{Layout: layout, WordWrap: new(false)}
			m := nativeDiffModel(t, 84, cfg)
			const start = "diff --git a/sample.txt b/sample.txt\n--- a/sample.txt\n+++ b/sample.txt\n@@ -1,2 +1,2 @@\n"
			raw := start + "-before " + strings.Repeat(
				"a",
				75,
			) + " old-end\n+after " + strings.Repeat(
				"b",
				110,
			) + " new-end\n next row\n"
			m.setDiffContent(
				diffFetchedMsg{key: m.diffKey, diff: raw, patch: parseDiff(cfg, raw, "")},
			)
			m.diffView.root = bloom.New(bloom.WithWidthMethod(m.reviewWidthMethod()))
			h := newTUIHarness(t, m)
			first := h.Locate(reel.Contains("before "))
			last := h.Locate(reel.Contains("after "))
			h.Assert("next row").AssertNot("new-end").AssertNot("old-end")
			next := h.Locate(reel.Contains("next row"))
			require.Equal(t, last.Y+1, next.Y)
			if layout == "split" {
				require.Equal(t, first.Y, last.Y)
			}
			track := h.Locate(reel.Contains("━"))
			h.LeftClick(m.width-3, track.Y).Wait("new-end").Assert("old-end")
			require.Equal(t, last.Y, h.Locate(reel.Contains("new-end")).Y)
			at := h.Locate(reel.Contains("new-end"))
			at.LeftDrag(at.Offset(len("new-end")-1, 0)).KeyCtrlC()
			require.Eventually(
				t,
				func() bool { return h.Clipboard().Text == "new-end" },
				steep.DefaultTimeout,
				10*time.Millisecond,
			)
			h.LeftClick(0, track.Y).Wait("before ").AssertNot("new-end")
			if layout == "split" {
				first.Wheel(vt.MouseWheelRight, reel.Repeat(50)).
					Wait("new-end")
				require.Equal(t, "━", h.Session().Screen().Cells[track.Y][m.width-3].Content)
				h.LeftClick(0, track.Y).Wait("before ").AssertNot("new-end")
			}
			h.Assert("wrap (soft)").Key("w").Wait("new-end").Assert("wrap (hard)").AssertNot("━")
			h.Key("w").Wait("━").Assert("wrap (soft)").AssertNot("new-end")
			h.Resize(320, m.height).Wait("new-end").AssertNot("━")
		})
	}
}

func TestNativeDiffNewFileHeading(t *testing.T) {
	const raw = "diff --git a/sample.txt b/sample.txt\nnew file mode 100755\n--- /dev/null\n+++ b/sample.txt\n@@ -0,0 +1 @@\n+example\n"
	for _, theme := range []string{config.ThemeLight, config.ThemeDark} {
		t.Run(theme, func(t *testing.T) {
			cfg := config.TUIDiffConfig{Theme: theme}
			m := nativeDiffModel(t, 90, cfg)
			m.setDiffContent(
				diffFetchedMsg{key: m.diffKey, diff: raw, patch: parseDiff(cfg, raw, "")},
			)
			h := newTUIHarness(t, m)
			name := h.Locate(reel.Contains("sample.txt"))
			marker := h.Locate(reel.Contains("(new)"))
			mode := h.Locate(reel.Contains("100755"))
			stats := h.Locate(reel.Contains("+1"))
			palette := diffOptions(cfg)
			for _, at := range []steep.Location{name, marker, mode} {
				requireScreenColor(t, cellStyle(h, at).Fg, palette.FileTitle.GetForeground())
			}
			requireScreenColor(t, cellStyle(h, stats).Fg, palette.Added.Gutter.GetForeground())
			require.NotZero(t, cellStyle(h, name).Attrs&vt.AttrBold)
			require.Zero(t, cellStyle(h, name).Attrs&vt.AttrItalic)
			require.NotZero(t, cellStyle(h, marker).Attrs&vt.AttrItalic)
			require.Zero(t, cellStyle(h, marker).Attrs&vt.AttrBold)
			require.Zero(t, cellStyle(h, stats).Attrs&(vt.AttrBold|vt.AttrItalic))
			require.Equal(t, name.Y+1, h.Locate(reel.Contains("example")).Y)
		})
	}
}

func TestNativeDiffFileHeaderBackground(t *testing.T) {
	for _, theme := range []string{config.ThemeLight, config.ThemeDark} {
		t.Run(theme, func(t *testing.T) {
			const width = 174
			cfg := config.TUIDiffConfig{Theme: theme}
			m := nativeDiffModel(t, width, cfg)
			const first = "diff --git a/one.txt b/one.txt\n--- a/one.txt\n+++ b/one.txt\n@@ -1 +1 @@\n-old\n+new\n"
			const second = "diff --git a/two.txt b/two.txt\n--- a/two.txt\n+++ b/two.txt\n@@ -1 +1 @@\n-left\n+right\n"
			m.setDiffContent(
				diffFetchedMsg{
					key:   m.diffKey,
					diff:  first + second,
					patch: parseDiff(cfg, first+second, ""),
				},
			)
			h := newTUIHarness(t, m)
			file := h.Locate(reel.Contains("two.txt"))
			screen := h.Session().Screen()
			panel := diffOptions(cfg).Panel.GetBackground()
			length := width - diffScrollbarGap - bar.Width
			rule := strings.Split(h.View(), constant.Newline)[file.Y-1]
			require.Equal(t, strings.Repeat("─", length), strings.TrimSpace(rule))
			require.NotZero(t, cellStyle(h, file.Offset(0, -1)).Attrs&vt.AttrFaint)
			for x := range width - diffScrollbarGap - bar.Width {
				requireScreenColor(t, screen.Cells[file.Y][x].Style.Bg, panel)
			}
		})
	}
}

func TestNativeDiffClickFileHeader(t *testing.T) {
	for _, width := range []int{88, 174} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			cfg := config.TUIDiffConfig{}
			m := nativeDiffModel(t, width, cfg)
			var raw strings.Builder
			for _, name := range []string{"one", "two"} {
				fmt.Fprintf(
					&raw,
					"diff --git a/%[1]s.txt b/%[1]s.txt\n--- a/%[1]s.txt\n+++ b/%[1]s.txt\n@@ -1,21 +1,21 @@\n",
					name,
				)
				fmt.Fprintf(&raw, "-old %s\n+new %s\n", name, name)
				for i := range 20 {
					fmt.Fprintf(&raw, " %s note %02d\n", name, i)
				}
			}
			patch := raw.String()
			m.setDiffContent(
				diffFetchedMsg{key: m.diffKey, diff: patch, patch: parseDiff(cfg, patch, "")},
			)
			h := newTUIHarness(t, m)
			first := h.Locate(reel.Contains("one.txt"))
			h.Key(" ").WaitNot("new one")
			pinned := h.Locate(reel.Contains("one.txt"))
			require.Equal(t, first.Y, pinned.Y)
			// Dragging the filename selects it without following the header.
			pinned.LeftDrag(pinned.Offset(3, 0)).AssertNot("new one")
			pinned.LeftClick().Wait("new one")
			h.Key(" ").Key(" ").Wait("two.txt")
			upcoming := h.Locate(reel.Contains("two.txt"))
			require.Greater(t, upcoming.Y, first.Y)
			// The full row accepts clicks, including the gap before its stats.
			h.LeftClick(width/2, upcoming.Y).WaitNot("one.txt").Assert("new two")
			require.Equal(t, first.Y, h.Locate(reel.Contains("two.txt")).Y)
			h.Key("G").Wait("two note 19").AssertNot("new two")
			h.Locate(reel.Contains("two.txt")).LeftClick().Wait("new two")
			require.Equal(t, first.Y, h.Locate(reel.Contains("two.txt")).Y)
		})
	}
}

func TestNativeDiffFileJumpOnRelease(t *testing.T) {
	m := nativeDiffModel(t, 100, config.TUIDiffConfig{})
	v := m.diffView
	v.resetInput()
	v.setOffset(10)
	m.View()
	body, ok := v.root.Frame().Rect(reviewBodyID)
	require.True(t, ok)
	at := tea.Mouse{X: body.Min.X + 2, Y: body.Min.Y, Button: tea.MouseLeft}
	before := v.pos
	v.root.Update(tea.MouseClickMsg(at))
	require.Equal(t, before, v.pos)
	v.root.Update(tea.MouseReleaseMsg(at))
	require.Equal(t, bloom.ViewportPos{}, v.pos)
}

func TestNativeDiffCopyUpToPinnedHeader(t *testing.T) {
	for _, width := range []int{88, 174} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := nativeDiffModel(t, width, config.TUIDiffConfig{})
			m.diffView.setOffset(10)
			h := newTUIHarness(t, m)
			pinned := h.Locate(reel.Contains("sample.txt"))
			first := h.Locate(reel.Contains("line "))
			require.Equal(t, pinned.Y+1, first.Y)
			lines := strings.Split(h.View(), constant.Newline)
			label := func(y int) string {
				s := lines[y]
				i := strings.Index(s, "line ")
				require.NotEqual(t, -1, i)
				return s[i : i+len("line 00")]
			}
			from := first.Offset(2, 2)
			from.LeftDrag(first.Offset(0, -1)).KeyCtrlC()
			want := label(first.Y) + "\n" + label(first.Y+1) + "\nlin"
			require.EventuallyWithT(
				t,
				func(c *assert.CollectT) { assert.Equal(c, want, h.Clipboard().Text) },
				steep.DefaultTimeout,
				10*time.Millisecond,
			)
		})
	}
}

func TestNativeDiffPagingShowsEveryRow(t *testing.T) {
	m := nativeDiffModel(t, 88, config.TUIDiffConfig{})
	h := newTUIHarness(t, m)
	for _, key := range []string{" ", "ctrl+b"} {
		seen := map[string]bool{}
		for range 7 {
			for row := range strings.SplitSeq(h.View(), constant.Newline) {
				if i := strings.Index(row, "line "); i >= 0 {
					seen[row[i:i+len("line 00")]] = true
				}
			}
			h.Key(key).WaitSettle()
		}
		for line := range 40 {
			require.True(
				t,
				seen[fmt.Sprintf("line %02d", line)],
				"missing row %d going %q",
				line,
				key,
			)
		}
	}
}

func TestNativeDiffCopyAfterScrollingSelection(t *testing.T) {
	m := nativeDiffModel(t, 88, config.TUIDiffConfig{})
	h := newTUIHarness(t, m)
	first := h.Locate(reel.Contains("line 00"))
	last := h.Locate(reel.Contains("line 02"))
	first.LeftDrag(last.Offset(len("line 02")-1, 0))
	header := h.Locate(reel.Contains("sample.txt"))
	h.Key("j", reel.Repeat(first.Y-header.Y)).WaitNot("line 00").KeyCtrlC()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, "line 00\nline 01\nline 02", h.Clipboard().Text)
	}, steep.DefaultTimeout, 10*time.Millisecond)
}

func TestNativeDiffEmptyPaneBackground(t *testing.T) {
	const width = 170
	const patch = "diff --git a/fresh.txt b/fresh.txt\nnew file mode 100644\n--- /dev/null\n+++ b/fresh.txt\n@@ -0,0 +1 @@\n+arrival\n" +
		"diff --git a/past.txt b/past.txt\ndeleted file mode 100644\n--- a/past.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-departure\n"
	for _, theme := range []string{config.ThemeDark, config.ThemeLight} {
		t.Run(theme, func(t *testing.T) {
			cfg := config.TUIDiffConfig{Theme: theme}
			m := nativeDiffModel(t, width, cfg)
			m.setDiffContent(
				diffFetchedMsg{key: m.diffKey, diff: patch, patch: parseDiff(cfg, patch, "")},
			)
			h := newTUIHarness(t, m)
			rows := strings.Split(h.View(), constant.Newline)
			require.Equal(
				t,
				[]string{"fresh.txt", "(new)", "+1", "-0"},
				strings.Fields(rows[h.Locate(reel.Contains("fresh.txt")).Y]),
			)
			require.Equal(
				t,
				[]string{"past.txt", "-1"},
				strings.Fields(rows[h.Locate(reel.Contains("past.txt")).Y]),
			)
			background := diffOptions(cfg).Header.GetBackground()
			contentWidth := width - diffScrollbarGap - bar.Width
			split := contentWidth / 2
			for _, side := range []struct {
				line       string
				start, end int
			}{{"arrival", 0, split}, {"departure", split, contentWidth}} {
				at := h.Locate(reel.Contains(side.line))
				screen := h.Session().Screen()
				for x := side.start; x < side.end; x++ {
					requireScreenColor(t, screen.Cells[at.Y][x].Style.Bg, background)
				}
			}
		})
	}
}

func TestInlineSelectionSurvivesThreadRefresh(t *testing.T) {
	for _, grapheme := range []bool{false, true} {
		m := inlineDiffModel(t, 170, config.ThemeLight, nil)
		if grapheme {
			m.p = m.p.WithGraphemeWidth()
			m.syncDiffView()
		}
		view := m.diffView.projection
		require.True(t, view.SelectLine(0, 10))
		view.MoveComment(1, true, false)
		selection := view.SelectedRange()
		require.Equal(t, 2, selection.End.Line)
		head := m.diffCache[m.diffKey].headSHA
		m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {loading: true}}
		m.receiveThreads(inlineThreadsMsg{
			key:           m.diffKey,
			requestedHead: head,
			head:          head,
			threads: []diff.Thread{
				{ID: "conversation", Range: diff.LineRange{End: selection.Start}},
			},
		})
		require.True(t, m.diffView.projection.KeyboardComment())
		require.Equal(t, selection, m.diffView.projection.SelectedRange())
		m.applyWindowSize(80, 24)
		require.False(t, m.diffView.projection.Split)
		require.Equal(t, selection, m.diffView.projection.SelectedRange())
		_, handled := m.inlineDiffKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		require.True(t, handled)
		require.NotNil(t, m.inline)
		require.Equal(t, selection, m.inline.target.lines)
	}
}

func TestDiffScrollbarsReachTrackEnds(t *testing.T) {
	previous := render.ActiveIcons
	render.UseIcons(render.IconsNerd)
	t.Cleanup(func() { render.UseIcons(previous) })
	cfg := config.TUIDiffConfig{Layout: "unified", WordWrap: new(false)}
	m := nativeDiffModel(t, 64, cfg)
	raw := "diff --git a/sample.txt b/sample.txt\n--- a/sample.txt\n+++ b/sample.txt\n@@ -1,36 +1,36 @@\n-old\n+new\n" +
		strings.Repeat(
			" "+strings.Repeat("wide ", 28)+"end\n",
			35,
		)
	m.setDiffContent(diffFetchedMsg{key: m.diffKey, diff: raw, patch: parseDiff(cfg, raw, "")})
	h := newTUIHarness(t, m)
	h.Wait("┃").Assert("│").Assert("━━")
	top := h.Locate(reel.Contains("┃"))
	bottom := scrollbarBottom(h)
	left := h.Locate(reel.Contains("━"))
	right := left.Offset(m.width-3, 0)
	require.Equal(t, cellStyle(h, top), cellStyle(h, left))
	require.Equal(t, cellStyle(h, bottom), cellStyle(h, right))
	right.LeftClick().Wait("end")
	require.Equal(t, "━", h.Session().Screen().Cells[right.Y][right.X].Content)
	left.LeftClick().Wait("old")
	require.Equal(t, "━", h.Session().Screen().Cells[left.Y][left.X].Content)

	bottom.LeftClick().WaitNot("old")
	require.Equal(t, "┃", h.Session().Screen().Cells[bottom.Y][bottom.X].Content)
	top.LeftClick().Wait("old")
	require.Equal(t, "┃", h.Session().Screen().Cells[top.Y][top.X].Content)
}

func nativeDiffModel(t *testing.T, width int, cfg config.TUIDiffConfig) tuiModel {
	t.Helper()
	pr := prtest.Review()
	m := diffTestModel(pr)
	m.cfg = &config.Config{TUI: config.TUIConfig{Diff: cfg}}
	var body strings.Builder
	body.WriteString(
		"diff --git a/sample.txt b/sample.txt\n--- a/sample.txt\n+++ b/sample.txt\n@@ -1,42 +1,42 @@\n",
	)
	body.WriteString("-old version\n+new version\n shared context\n")
	for i := range 40 {
		fmt.Fprintf(&body, " line %02d\n", i)
	}
	raw := body.String()
	m.applyWindowSize(width, 16)
	patch := parseDiff(cfg, raw, pr.URL)
	require.NotNil(t, patch)
	m.setDiffContent(diffFetchedMsg{key: m.diffKey, diff: raw, patch: patch})
	// Capture OSC 52 in Steep.
	m.diffView.root = bloom.New(bloom.WithWidthMethod(m.reviewWidthMethod()))
	return m
}
