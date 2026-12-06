package tui //nolint:testpackage // exercises unexported internals

import (
	"image/color"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bloomfx.dev/bloom/anim"
	tea "charm.land/bubbletea/v2"
	"getsteep.dev/steep/reel"
	"getsteep.dev/steep/reel/vt"
	"github.com/charmbracelet/x/ansi"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/plugin/plugintest"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/bar"
	"github.com/gechr/prl/internal/tui/slide"
	"github.com/stretchr/testify/require"
)

func TestInlineGutterAndComposerGeometry(t *testing.T) {
	const width = 171
	for _, theme := range []string{config.ThemeDark, config.ThemeLight} {
		t.Run(theme, func(t *testing.T) {
			m := inlineDiffModel(t, width, theme, func(req *http.Request) (*http.Response, error) {
				return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
			})
			h := newTUIHarness(t, m)
			for _, target := range []struct {
				text, side  string
				left, right int
			}{
				{"new version", "R1", (width - 2) / 2, width - 3},
				{"old version", "L1", 0, (width-2)/2 - 1},
			} {
				code := h.Locate(reel.Contains(target.text))
				normal := cellStyle(h, code).Bg
				code.Hover().Wait("[+]")
				badge := h.Locate(reel.Contains("[+]"))
				h.Assert("1[+]" + target.text)
				want := diffOptions(m.diffConfig()).Comment
				for x := range 3 {
					style := cellStyle(h, badge.Offset(x, 0))
					requireScreenColor(t, style.Fg, want.GetForeground())
					requireScreenColor(t, style.Bg, want.GetBackground())
				}
				require.Equal(t, normal, cellStyle(h, badge.Offset(3, 0)).Bg)
				require.Equal(t, code.X, h.Locate(reel.Contains(target.text)).X)
				badge.Offset(-1, 0).LeftClick().WaitSettle().AssertNot("Write a comment")
				badge.Offset(3, 0).LeftClick().WaitSettle().AssertNot("Write a comment")
				badge.Offset(2, 0).LeftClick().Wait("sample.txt · " + target.side)
				title := h.Locate(reel.Contains("sample.txt · " + target.side))
				screen := h.Session().Screen().Cells
				require.Equal(t, "╭", screen[title.Y][target.left].Content)
				require.Equal(t, "╮", screen[title.Y][target.right].Content)
				for x := target.left; x <= target.right; x++ {
					requireScreenColor(
						t,
						screen[title.Y][x].Style.Bg,
						diffOptions(m.diffConfig()).Panel.GetBackground(),
					)
				}
				body := h.Locate(reel.Contains("Write a comment"))
				require.Equal(t, title.Y+2, body.Y)
				require.Equal(t, title.X+1, body.X)
				requireScreenColor(t, cellStyle(h, title).Fg, render.ColorAccent)
				cancel := h.Locate(reel.Contains(" Cancel ")).Offset(1, 0)
				post := h.Locate(reel.Contains(" Comment ")).Offset(1, 0)
				plain, focused := cellStyle(h, cancel), cellStyle(h, post)
				requireScreenColor(t, focused.Bg, render.ColorTitle)
				cancel.Hover()
				waitCellStyle(t, h, cancel, func(s reel.CellStyle) bool { return s == focused })
				require.Equal(t, plain, cellStyle(h, post))
				cancel.Offset(0, -1).Hover()
				waitCellStyle(t, h, post, func(s reel.CellStyle) bool { return s == focused })
				require.Equal(t, plain, cellStyle(h, cancel))
				h.KeyEsc().WaitNot("Write a comment").Wait(target.text)
			}
		})
	}
}

func TestInlineRangeDraftAndPost(t *testing.T) {
	var posts atomic.Int32
	submitted := make(chan string, 1)
	m := inlineDiffModel(t, 170, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"head":{"sha":"revision-one"},"base":{"ref":"main","sha":"base-one"}}`,
			), nil
		}
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/comments") {
			if posts.Add(1) == 1 {
				return githubtest.JSONResponse(
					req,
					http.StatusForbidden,
					`{"message":"Posting paused"}`,
				), nil
			}
			submitted <- githubtest.ReadBody(t, req.Body)
			return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
		}
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	h := newTUIHarness(t, m)
	right := h.Locate(reel.Contains("new version"))
	last := right.Offset(-3, 3)
	last.LeftDrag(right.Offset(-3, 0)).Wait("sample.txt · R1-R4")
	h.Paste("First observation").Key("enter").Paste("Another line").Resize(85, 25).
		Wait("Another line").Assert("sample.txt · R1-R4").
		Key(inlinePostKey).Wait("Posting paused").
		KeyEsc().
		WaitNot("Another line").
		Resize(170, 24).WaitFor(reel.Matches(regexp.MustCompile(`old version.*new version`)))
	right = h.Locate(reel.Contains("new version"))
	right.Offset(-3, 0).
		LeftDrag(right.Offset(-3, 3)).
		Wait("First observation").
		Assert("Another line")
	h.Key(inlinePostKey).Wait("Comment posted").WaitNot("First observation")
	select {
	case body := <-submitted:
		require.JSONEq(
			t,
			`{"body":"First observation\nAnother line","commit_id":"revision-one","path":"sample.txt","line":4,"side":"RIGHT","start_line":1,"start_side":"RIGHT"}`,
			body,
		)
	default:
		t.Fatal("missing inline comment")
	}
	require.EqualValues(t, 2, posts.Load())
}

func TestInlineKeyboardAndReply(t *testing.T) {
	replied := make(chan string, 1)
	m := inlineDiffModel(
		t,
		170,
		config.ThemeLight,
		func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodPost &&
				strings.HasSuffix(req.URL.Path, "/comments/93/replies") {
				replied <- githubtest.ReadBody(t, req.Body)
				return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
			}
			return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
		},
	)
	at := diff.Anchor{Path: "sample.txt", Line: 2}
	m.threadCache = map[github.PRKey]*threadCacheEntry{
		m.diffKey: {
			snapshot: &threadSnapshot{
				head: "revision-one",
				threads: []diff.Thread{
					{
						ID:       "thread-a",
						Range:    diff.LineRange{Start: at, End: at},
						CanReply: true,
						RootID:   93,
						Comments: []diff.Comment{
							{
								Author: "reader",
								Body:   "**Earlier observation** about <em>weather</em>.",
							},
						},
					},
				},
			},
		},
	}
	m.syncDiffView()
	h := newTUIHarness(t, m)
	h.Key(inlineKey).Wait("extend").Key(inlineKey).WaitNot("extend").AssertNot("Write a comment")
	h.Key(inlineKey).
		Key("shift+down").
		Key("enter").
		Wait("sample.txt · R1-R2").
		Key("i").Key("n").Key("k").Wait("ink").
		KeyEsc().
		Wait("Earlier observation about weather.").
		AssertNot("**Earlier").AssertNot("<em>")
	h.Key("]").Key("enter").Wait("Reply to sample.txt · R2")
	h.Paste("Follow-up").Key(inlinePostKey).Wait("Comment posted")
	select {
	case body := <-replied:
		require.JSONEq(t, `{"body":"Follow-up"}`, body)
	default:
		t.Fatal("missing reply")
	}
}

func TestFoldInlineThreads(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := inlineDiffModel(t, 170, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	first := diff.Anchor{Path: "sample.txt", Line: 1}
	second := diff.Anchor{Path: "sample.txt", Line: 2}
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {snapshot: &threadSnapshot{
		head: "revision-one",
		threads: []diff.Thread{
			{
				ID:       "one",
				Range:    diff.LineRange{Start: first, End: first},
				CanReply: true,
				RootID:   1,
				Comments: []diff.Comment{{Body: "First observation"}},
			},
			{
				ID: "two", Range: diff.LineRange{Start: second, End: second}, Resolved: true,
				Comments: []diff.Comment{{Body: "Second observation"}},
			},
		},
	}}}
	m.applyWindowSize(170, 38)
	h := newTUIHarness(t, m)
	h.Wait("First observation").
		Assert("▸ sample.txt · R2 · resolved").
		AssertNot("Second observation")
	h.Locate(reel.Contains("resolved")).LeftClick().Wait("Second observation")
	arrow := h.Locate(reel.Contains("▾ sample.txt · R1"))
	normal := cellStyle(h, arrow)
	left := arrow.Offset(-1, 0)
	left.Hover()
	waitCellStyle(t, h, arrow, func(style reel.CellStyle) bool { return style != normal })
	require.Equal(t, cellStyle(h, arrow.Offset(1, 0)), cellStyle(h, left))
	corner := h.Locate(reel.Contains("╌╮")).Offset(1, 0)
	require.Equal(t, arrow.Y, corner.Y)
	corner.Offset(0, 1).Hover()
	waitCellStyle(t, h, arrow, func(style reel.CellStyle) bool { return style == normal })
	last := corner.Offset(-1, 0)
	last.Hover()
	waitCellStyle(t, h, last, func(style reel.CellStyle) bool {
		return style != normal && style == cellStyle(h, arrow)
	})
	highlighted := cellStyle(h, arrow)
	require.Equal(t, highlighted, cellStyle(h, corner))
	corner.LeftClick().
		Wait("▸ sample.txt · R1").
		AssertNot("First observation").
		Assert("Second observation")
	require.Equal(t, highlighted, cellStyle(h, arrow))
	corner.LeftClick().Wait("First observation")
	require.Equal(t, highlighted, cellStyle(h, arrow))
	corner.Offset(0, 1).Hover()
	waitCellStyle(t, h, arrow, func(style reel.CellStyle) bool { return style == normal })
	h.Key("z").Wait("▸ sample.txt · R2 · resolved").AssertNot("Second observation").
		Assert("z expand threads").AssertNot("╭").AssertNot("╮")
	h.Resize(90, 38).Wait("▸ sample.txt · R1").AssertNot("First observation").
		AssertNot("╭").AssertNot("╮")
	h.Locate(reel.Contains("resolved")).LeftClick().Wait("Second observation").
		AssertNot("First observation")
	h.Key("z").WaitNot("Second observation").Key("z").Wait("First observation").
		Assert("Second observation").Assert("z collapse threads")

	h.Key("]").Wait("enter reply").Key("z").Wait("▸ sample.txt · R1").Assert("enter reply")
	h.Key("enter").Wait("Write a reply").Assert("First observation")
	h.Paste("Draft").Key("z").Wait("Draftz")
	h.Locate(reel.Contains("▾ sample.txt · R1")).LeftClick().Wait("▸ sample.txt · R1").
		AssertNot("Draftz")
	h.Key(inlineDraftKey).Wait("Draftz").Assert("First observation")
}

func TestFoldStackedThreadsKeepsScroll(t *testing.T) {
	for _, layout := range []string{"unified", "split"} {
		t.Run(layout, func(t *testing.T) {
			m := inlineDiffModel(
				t,
				120,
				config.ThemeDark,
				func(req *http.Request) (*http.Response, error) {
					return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
				},
			)
			m.cfg.TUI.Diff.Layout = layout
			at := diff.Anchor{Path: "sample.txt", Line: 5}
			lines := diff.LineRange{Start: at, End: at}
			m.threadCache = map[github.PRKey]*threadCacheEntry{
				m.diffKey: {snapshot: &threadSnapshot{
					head: "revision-one",
					threads: []diff.Thread{
						{
							ID:       "earlier",
							Range:    lines,
							CanReply: true,
							RootID:   2,
							Comments: []diff.Comment{
								{Body: strings.Repeat("A paragraph.\n\n", 10)},
							},
						},
						{
							ID:       "later",
							Range:    lines,
							Comments: []diff.Comment{{Body: "A follow-up."}},
						},
					},
				}},
			}
			m.syncDiffView()
			row, ok := m.diffView.projection.ThreadRow("later")
			require.True(t, ok)
			m.diffView.setOffset(row - 1)
			m.toggleThreadFold("later")
			require.Equal(
				t,
				row-1,
				m.diffView.offset(),
				"keep the disclosure below the pinned file",
			)

			m.showInlineEditor(lines, "earlier")
			row = m.diffView.projection.EditorRow() + 3
			m.diffView.setOffset(row)
			m.toggleThreadFold("later")
			require.Equal(t, row, m.diffView.offset(), "keep the reply editor in place")
		})
	}
}

func TestRefreshPreservesThreadFolds(t *testing.T) {
	m := inlineDiffModel(t, 100, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	key := m.diffKey
	m.threadCache = map[github.PRKey]*threadCacheEntry{key: {}}
	at := diff.Anchor{Path: "sample.txt", Line: 14}
	msg := inlineThreadsMsg{
		key: key, head: "revision-one", requestedHead: "revision-one",
		threads: []diff.Thread{{ID: "one", Range: diff.LineRange{Start: at, End: at}}, {ID: "two"}},
	}
	m.receiveThreads(msg)
	row, ok := m.diffView.projection.ThreadRow("one")
	require.True(t, ok)
	m.diffView.setOffset(row) // The pinned filename covers the thread heading here.
	m.toggleThreadFold("")
	row, ok = m.diffView.projection.ThreadRow("one")
	require.True(t, ok)
	require.Equal(t, row-1, m.diffView.offset())
	m.toggleThreadFold("two")
	msg.threads = append(msg.threads, diff.Thread{ID: "three"})
	m.receiveThreads(msg)
	s := m.threadSnapshot(key)
	require.True(t, s.collapsed("one", false))
	require.False(t, s.collapsed("two", false))
	require.True(t, s.collapsed("three", false))
	m.toggleThreadFold("")
	require.True(t, m.threadSnapshot(key).allCollapsed())
	m.toggleThreadFold("")
	require.False(t, m.threadSnapshot(key).collapsed("one", false))
}

func TestThreadNavigationStopsAtEachEnd(t *testing.T) {
	m := inlineDiffModel(t, 120, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	hints := func(previous, next bool) {
		t.Helper()
		screen := ansi.Strip(m.View().Content)
		require.Equal(t, previous, strings.Contains(screen, "[ previous thread"))
		require.Equal(t, next, strings.Contains(screen, "] next thread"))
	}
	hints(false, false)
	var threads []diff.Thread
	for i, id := range []string{"first", "middle", "last"} {
		at := diff.Anchor{Path: "sample.txt", Line: 5 + i*8}
		threads = append(threads, diff.Thread{
			ID: id, Range: diff.LineRange{Start: at, End: at}, CanReply: true,
		})
	}
	m.threadCache = map[github.PRKey]*threadCacheEntry{
		m.diffKey: {snapshot: &threadSnapshot{head: "revision-one", threads: threads}},
	}
	m.syncDiffView()
	v := m.diffView
	v.animations = true
	now := time.Unix(0, 0)
	v.scrollMotion = anim.NewValue(0, anim.Duration(slide.Duration), anim.Ease(anim.InOutQuad),
		anim.Clock(func() time.Time { return now }))
	hints(false, true)
	m, _ = pressKey(t, m, "[")
	require.Empty(t, v.threadFocus)
	require.Zero(t, v.offset())

	hint, ok := v.root.Frame().Rect(footerKeyPrefix + "]")
	require.True(t, ok)
	mouse := tea.Mouse{X: hint.Min.X, Y: hint.Min.Y, Button: tea.MouseLeft}
	m, next := updateModel(t, m, tea.MouseClickMsg(mouse))
	m, _ = updateModel(t, m, tea.MouseReleaseMsg(mouse))
	require.Equal(t, "first", v.threadFocus)
	hints(false, true)
	require.NotNil(t, next)
	frame := next()
	now = now.Add(slide.Duration / 2)
	m, _ = updateModel(t, m, frame)
	require.Positive(t, v.offset())
	require.Less(t, v.offset(), v.threadRow-1)

	m, _ = pressKey(t, m, "]")
	require.Equal(t, "middle", v.threadFocus)
	hints(true, true)
	m, next = pressKey(t, m, "]")
	require.Equal(t, "last", v.threadFocus)
	hints(true, false)
	m, _ = pressKey(t, m, "]")
	m, _ = updateModel(t, m, tea.KeyReleaseMsg{Code: ']'})
	require.Equal(t, "last", v.threadFocus)
	require.True(t, v.scrollMotion.Animating())
	require.NotNil(t, next)
	frame = next()
	now = now.Add(slide.Duration)
	m, _ = updateModel(t, m, frame)
	require.False(t, v.scrollMotion.Animating())
	geo := v.geometry()
	require.Equal(t, min(v.threadRow-1, geo.TotalRows-geo.Rows), geo.Row)

	v.animations = false
	m, _ = pressKey(t, m, "[")
	require.Equal(t, "middle", v.threadFocus)
	require.Equal(t, v.threadRow-1, v.offset())
	hints(true, true)
	m, _ = pressKey(t, m, "[")
	m, _ = pressKey(t, m, "[")
	require.Equal(t, "first", v.threadFocus)
	hints(false, true)
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	require.Empty(t, v.threadFocus)
	m, _ = pressKey(t, m, "G")
	hints(true, false)

	v.animations = true
	bottom := v.offset()
	m, next = pressKey(t, m, "[")
	require.Equal(t, "last", v.threadFocus)
	require.NotNil(t, next)
	frame = next()
	now = now.Add(slide.Duration / 2)
	m, _ = updateModel(t, m, frame)
	require.Less(t, v.offset(), bottom)
	require.Greater(t, v.offset(), v.threadRow-1)
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, m.inline)
	require.Equal(t, "last", m.inline.target.thread)

	m, _ = pressKey(t, m, "esc")
	m, _ = pressKey(t, m, "g")
	m.diffView.animations = true
	m, _ = pressKey(t, m, "]")
	m, _ = pressKey(t, m, "]")
	require.Equal(t, "middle", m.diffView.threadFocus)
	require.True(t, m.diffView.scrollMotion.Animating())
	require.Zero(t, m.diffView.offset())
	m, _ = pressKey(t, m, inlineFoldKey)
	require.Equal(t, "middle", m.diffView.threadFocus)
	require.False(t, m.diffView.scrollMotion.Animating())
	geo = m.diffView.geometry()
	require.Equal(t, min(m.diffView.threadRow-1, geo.TotalRows-geo.Rows), geo.Row)
}

func TestInlinePostKeepsScrollPosition(t *testing.T) {
	for _, width := range []int{80, 170} {
		m := inlineDiffModel(t, width, config.ThemeDark, nil)
		m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {}}
		m.diffView.setOffset(18)
		a := diff.Anchor{Path: "sample.txt", Line: 24}
		lines := diff.LineRange{Start: a, End: a}
		m.showInlineEditor(lines, "")
		require.NotNil(t, m.inline)
		m.View()
		top := m.diffView.offset()
		require.Positive(t, top)

		m, _ = updateModel(t, m, inlinePostedMsg{editor: m.inline})
		require.Equal(t, "Comment posted", m.toasts.Latest().Text)
		m.View()
		panel, ok := m.diffView.root.Frame().Rect(m.toasts.Latest().LayerID())
		require.True(t, ok)
		require.Equal(t, m.width-2, panel.Max.X)
		require.Equal(t, top, m.diffView.offset())

		head := m.diffCache[m.diffKey].headSHA
		m, _ = updateModel(t, m, inlineThreadsMsg{
			key: m.diffKey, gen: m.threadCache[m.diffKey].gen,
			head: head, requestedHead: head,
			threads: []diff.Thread{{ID: "posted", Range: lines}},
		})
		m.View()
		require.Equal(t, top, m.diffView.offset())
	}
}

func TestInlineRefusesChangedHead(t *testing.T) {
	m := inlineDiffModel(t, 90, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, req.Method)
		return githubtest.JSONResponse(req, http.StatusOK, `{"head":{"sha":"revised-head"}}`), nil
	})
	a := diff.Anchor{Path: "sample.txt", Line: 1}
	m.showInlineEditor(diff.LineRange{Start: a, End: a}, "")
	m.updateInlineInput(tea.PasteMsg{Content: "Keep this draft"})
	cmd := m.postInlineComment()
	require.NotNil(t, cmd)
	require.Nil(t, m.postInlineComment())
	done, ok := cmd().(actionDoneMsg)
	require.True(t, ok)
	result, ok := done.msg.(inlinePostedMsg)
	require.True(t, ok)
	require.ErrorIs(t, result.err, action.ErrInlineHeadChanged)
	m.finishInlinePost(result)
	require.Equal(t, "Keep this draft", m.inline.Input.Value())
	require.Equal(t, action.ErrInlineHeadChanged.Error(), m.inline.err)
}

func TestInlineDragClaimsSelectionAndShowsRail(t *testing.T) {
	const width = 172
	for _, old := range []bool{false, true} {
		m := inlineDiffModel(
			t,
			width,
			config.ThemeDark,
			func(req *http.Request) (*http.Response, error) {
				return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
			},
		)
		h := newTUIHarness(t, m)
		word, railX := "new version", (width-2)/2
		if old {
			word, railX = "old version", 0
		}
		code := h.Locate(reel.Contains(word))
		// Start with an ordinary text selection so the badge press must clear it.
		code.LeftDrag(code.Offset(4, 0))
		badge := code.Offset(-3, 0)
		end := code.Offset(5, 1)
		cfg := diffOptions(m.diffConfig())
		rail := code.Offset(railX-code.X, 0)
		lastRail := rail.Offset(0, 1)
		unselected := cellStyle(h, lastRail)
		h.Mouse(vt.MousePress, vt.MouseLeft, badge.X, badge.Y).
			Mouse(vt.MouseMotion, vt.MouseLeft, end.X, end.Y)
		waitCellStyle(t, h, lastRail, func(s reel.CellStyle) bool { return s.Fg != unselected.Fg })
		for offset := range 2 {
			requireScreenColor(
				t,
				cellStyle(h, rail.Offset(0, offset)).Fg,
				cfg.Comment.GetBackground(),
			)
			requireScreenColor(
				t,
				cellStyle(h, code.Offset(5, offset)).Bg,
				cfg.Selected.GetBackground(),
			)
		}
		h.Mouse(vt.MouseRelease, vt.MouseLeft, end.X, end.Y).Wait("Write a comment")
	}
}

func TestInlineSwitchDraftFromAnotherComposer(t *testing.T) {
	m := inlineDiffModel(t, 170, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	h := newTUIHarness(t, m)
	n := h.Locate(reel.Contains("new version"))
	n.Offset(-3, 0).LeftClick().Wait("sample.txt · R1").Paste("First draft")
	context := h.Locate(reel.Contains("shared context"))
	context.Offset(-3, 0).LeftClick().Wait("sample.txt · L2").Paste("Second draft")
	h.KeyEsc().Wait("2 drafts")
	marker := h.Locate(reel.Contains("new version")).Offset(-3, 0)
	requireScreenColor(
		t,
		cellStyle(h, marker).Bg,
		diffOptions(m.diffConfig()).DraftMark.GetBackground(),
	)
	marker.LeftClick().Wait("First draft").AssertNot("Second draft")
	h.KeyEsc().Wait("2 drafts").Key(inlineDraftKey).Wait("First draft")
	h.KeyEsc().Wait("2 drafts").Key(inlineDraftKey).Wait("Second draft")
}

func TestInlineComposerResumesAfterDialog(t *testing.T) {
	m := inlineDiffModel(t, 100, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	a := diff.Anchor{Path: "sample.txt", Line: 1}
	m.showInlineEditor(diff.LineRange{Start: a, End: a}, "")
	m.updateInlineInput(tea.PasteMsg{Content: "unfinished"})
	m.showInfo("Notice")
	m.syncConfirmDialog()
	h := newTUIHarness(t, m)
	h.Wait("Notice").KeyEsc().WaitNot("Notice").Assert("unfinished").KeyEsc().Wait("1 draft")
}

func TestInlineUnifiedMixedRange(t *testing.T) {
	posted := make(chan string, 1)
	m := inlineDiffModel(t, 94, config.ThemeLight, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return githubtest.JSONResponse(
				r,
				http.StatusOK,
				`{"head":{"sha":"revision-one"},"base":{"ref":"main","sha":"base-one"}}`,
			), nil
		}
		posted <- githubtest.ReadBody(t, r.Body)
		return githubtest.JSONResponse(r, http.StatusCreated, "{}"), nil
	})
	h := newTUIHarness(t, m)
	first, last := h.Locate(reel.Contains("old version")), h.Locate(reel.Contains("new version"))
	last.Offset(-3, 0).LeftDrag(first.Offset(-3, 0)).Wait("sample.txt · L1-R1")
	h.Paste("Compare these lines").
		KeyEsc().
		Wait("1 draft").
		Key(inlineDraftKey).
		Wait("Compare these lines")
	h.Key(inlinePostKey).Wait("Comment posted")
	require.JSONEq(
		t,
		`{"body":"Compare these lines","commit_id":"revision-one","path":"sample.txt","line":1,"side":"RIGHT","start_line":1,"start_side":"LEFT"}`,
		<-posted,
	)
}

func TestInlineConversationMarkdownReflows(t *testing.T) {
	m := inlineDiffModel(t, 170, config.ThemeDark, func(r *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(r, http.StatusNotFound, "{}"), nil
	})
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	m.threadCache = map[github.PRKey]*threadCacheEntry{
		m.diffKey: {snapshot: &threadSnapshot{head: "revision-one", threads: []diff.Thread{
			{
				ID:    "thread-weather",
				Range: diff.LineRange{Start: at, End: at},
				Comments: []diff.Comment{
					{
						Author: "reader",
						Body:   "**Weekend plans**\n\n- Outside <em>weather</em> [forecast](https://example.org/forecast).\n\n~~~python\nsky = 3\n~~~",
					},
				},
			},
		}}},
	}
	m.syncDiffView()
	h := newTUIHarness(t, m)
	for _, w := range []int{170, 88} {
		h.Resize(w, 24).
			Wait("Weekend plans").
			Assert("• Outside weather forecast.").
			AssertNot("example.org").
			AssertNot("**Weekend").
			AssertNot("<em>")
		code := h.Locate(reel.Contains("sky = 3"))
		edge := h.Locate(reel.Contains("╭─ python "))
		require.Equal(t, edge.Y+1, code.Y)
		require.NotZero(t, cellStyle(h, edge).Attrs&vt.AttrFaint)
		require.NotEqual(t, cellStyle(h, code).Fg, cellStyle(h, code.Offset(6, 0)).Fg)
		link := h.Locate(reel.Contains("forecast"))
		require.Equal(
			t,
			"https://example.org/forecast",
			h.Session().Screen().Cells[link.Y][link.X].Link.URL,
		)
		title := h.Locate(reel.Contains("Weekend plans"))
		require.NotZero(t, cellStyle(h, title).Attrs&vt.AttrBold)
		if w == 170 {
			require.Greater(t, title.X, w/2)
		} else {
			require.Less(t, title.X, w/2)
		}
	}
}

func TestInlineThreadPresentation(t *testing.T) {
	plugintest.ResetCache(t)
	pluginPath := plugintest.WriteExecutable(
		t,
		t.TempDir(),
		"prl-plugin-people",
		"#!/bin/sh\nprintf 'reader\\tRiver Finch\\n'\n",
	)
	resolver := author.NewResolver(&config.Config{Plugin: pluginPath})
	for _, tc := range []struct {
		theme string
		width int
		icons config.IconMode
	}{{config.ThemeDark, 170, config.IconNerd}, {config.ThemeLight, 90, config.IconUnicode}} {
		t.Run(tc.theme, func(t *testing.T) {
			previous := render.ActiveIcons
			render.UseIcons(render.IconsFor(tc.icons))
			t.Cleanup(func() { render.UseIcons(previous) })
			m := inlineDiffModel(
				t,
				tc.width,
				tc.theme,
				func(req *http.Request) (*http.Response, error) {
					return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
				},
			)
			m.resolver = resolver
			m.tty = true
			at := diff.Anchor{Path: "sample.txt", Line: 1}
			lines := diff.LineRange{Start: at, End: at}
			const firstURL = "https://example.org/reviews/1"
			const secondURL = "https://example.org/reviews/2"
			firstAt := time.Now().Add(-37 * time.Minute)
			secondAt := time.Now().Add(-9 * time.Hour)
			m.threadCache = map[github.PRKey]*threadCacheEntry{
				m.diffKey: {snapshot: &threadSnapshot{head: "revision-one", threads: []diff.Thread{
					{
						ID:       "first",
						Range:    lines,
						Outdated: true,
						RootID:   8,
						CanReply: true,
						Comments: []diff.Comment{
							{
								ID:        8,
								CanDelete: true,
								Author:    "reader",
								Body:      "One observation",
								URL:       firstURL,
								CreatedAt: firstAt,
							},
						},
					},
					{
						ID:       "second",
						Range:    lines,
						Outdated: true,
						Resolved: true,
						Comments: []diff.Comment{
							{
								Author:    "visitor",
								Body:      "Another observation",
								URL:       secondURL,
								CreatedAt: secondAt,
							},
						},
					},
				}}},
			}
			m.syncDiffView()
			h := newTUIHarness(t, m)
			h.Wait("· resolved")
			h.Locate(reel.Contains("▸ sample.txt")).LeftClick().Wait("Another observation")
			name := h.Locate(reel.Contains("River Finch (reader)"))
			login := h.Locate(reel.Contains("(reader)"))
			visitor := h.Locate(reel.Contains("@visitor"))
			body := h.Locate(reel.Contains("One observation"))
			reply := h.Locate(reel.Contains("Reply"))
			next := h.Locate(reel.Contains("· resolved"))
			palette := diffOptions(m.diffConfig())
			for part, fg := range map[string]color.Color{
				"· R1 · outdated": palette.ThreadLine,
				"· outdated":      palette.ThreadOutdated,
				"· resolved":      palette.ThreadResolved,
			} {
				dot := h.Locate(reel.Contains(part))
				style := cellStyle(h, dot)
				word := cellStyle(h, dot.Offset(2, 0))
				requireScreenColor(t, style.Fg, palette.ThreadTitle.GetForeground())
				requireScreenColor(t, word.Fg, fg)
				require.NotZero(t, style.Attrs&vt.AttrFaint)
				require.Zero(t, word.Attrs&vt.AttrFaint)
			}
			railColor := palette.ThreadRail.GetForeground()
			screen := h.Session().Screen().Cells
			right := tc.width - bar.Width - diffScrollbarGap - 1
			require.Equal(t, name.Y+2, body.Y)
			require.Equal(t, body.Y+2, reply.Y)
			require.Equal(t, reply.Y+2, next.Y)
			for _, x := range []int{name.X, next.X} {
				require.NotZero(t, screen[next.Y][x].Style.Attrs&vt.AttrBold)
				requireScreenColor(
					t,
					screen[next.Y][x].Style.Fg,
					railColor,
				)
				requireScreenColor(
					t,
					screen[next.Y][x].Style.Bg,
					palette.ThreadPanel.GetBackground(),
				)
			}
			require.Equal(t, screen[next.Y][name.X].Style.Fg, screen[next.Y][name.X-2].Style.Fg)
			require.Equal(t, "╭", screen[name.Y-2][name.X-2].Content)
			for _, y := range []int{name.Y - 1, name.Y + 1, reply.Y - 1} {
				require.Equal(t, "¦", screen[y][name.X-2].Content)
				requireScreenColor(t, screen[y][name.X-2].Style.Fg, railColor)
				require.Empty(t, strings.TrimSpace(screen[y][name.X].Content))
			}
			require.Equal(t, "╌", screen[name.Y-2][right-1].Content)
			require.Equal(t, "╌", screen[name.Y-2][right-2].Content)
			require.Equal(t, "╌", screen[reply.Y][name.X-1].Content)
			require.Equal(t, "╌", screen[reply.Y][right-1].Content)
			rightCap := m.reviewWidthMethod().StringWidth(render.ActiveIcons.PillRight)
			gapX := reply.X + len("Reply") + 1 + rightCap
			require.Equal(t, right-2, gapX)
			require.Empty(t, strings.TrimSpace(screen[reply.Y][gapX].Content))
			for _, y := range []int{name.Y - 2, reply.Y} {
				requireScreenColor(t, screen[y][right].Style.Fg, railColor)
				require.Empty(t, screen[y][right].Link.URL)
			}
			require.Equal(t, "╮", screen[name.Y-2][right].Content)
			require.Equal(t, "╯", screen[reply.Y][right].Content)
			end := h.Locate(reel.Contains("Another observation")).Y + 1
			require.Equal(t, "╰", screen[end][name.X-2].Content)
			require.Equal(t, "╯", screen[end][right].Content)
			for y := name.Y - 1; y < reply.Y; y++ {
				require.Equal(t, "¦", screen[y][right].Content)
				requireScreenColor(t, screen[y][right].Style.Fg, railColor)
				requireScreenColor(
					t,
					screen[y][right].Style.Bg,
					palette.ThreadPanel.GetBackground(),
				)
			}
			require.Equal(t, "╰", screen[reply.Y][name.X-2].Content)
			requireScreenColor(t, screen[reply.Y][name.X-2].Style.Fg, railColor)
			requireScreenColor(
				t,
				screen[name.Y][name.X-2].Style.Bg,
				palette.ThreadPanel.GetBackground(),
			)
			for _, x := range []int{name.X - 2, name.X - 1, right - 1, right} {
				require.Empty(t, screen[name.Y][x].Link.URL)
			}
			requireScreenColor(t, cellStyle(h, body).Bg, palette.ThreadPanel.GetBackground())
			authorStyle := m.p.AuthorStyle(render.BuildAuthorModel("reader", resolver))
			nameStyle := screen[name.Y][name.X].Style
			requireScreenColor(t, nameStyle.Fg, authorStyle.GetForeground())
			requireScreenColor(t, cellStyle(h, login).Fg, authorStyle.GetForeground())
			require.NotZero(t, nameStyle.Attrs&vt.AttrBold)
			require.Zero(t, cellStyle(h, login).Attrs&vt.AttrBold)
			require.Empty(t, screen[name.Y][name.X].Link.URL)
			require.Empty(t, screen[login.Y][login.X].Link.URL)
			require.Empty(t, screen[visitor.Y][visitor.X].Link.URL)
			for _, comment := range []struct {
				author string
				row    int
				stamp  time.Time
				url    string
			}{{"River Finch (reader)", name.Y, firstAt, firstURL}, {"@visitor", visitor.Y, secondAt, secondURL}} {
				compact := render.CompactTimeAtWidth(tc.width - m.listPrefixWidth())
				stampText := m.p.RenderTimeAgo(comment.stamp, compact, false)
				row := screen[comment.row]
				h.Assert(comment.author + " · " + stampText)
				start := name.X + len(comment.author) + 3
				require.Equal(t, row[name.X].Style.Fg, row[start].Style.Fg)
				require.Zero(t, row[start].Style.Attrs&vt.AttrBold)
				for i, ch := range stampText {
					require.Equal(t, string(ch), row[start+i].Content)
					require.Equal(t, comment.url, row[start+i].Link.URL)
				}
				require.Empty(t, row[start-1].Link.URL)
				exact := comment.stamp.Format("2006-01-02 15:04:05 MST")
				h.Locate(reel.Contains(stampText)).Hover().Wait(exact)
				body.Hover().WaitNot(exact)
			}
			require.NotEqual(t, nameStyle.Bg, cellStyle(h, body).Bg)
			require.NotEqual(t, nameStyle.Bg, cellStyle(h, visitor).Bg)
			deletePill := h.Locate(reel.Contains("Delete"))
			require.Equal(t, name.Y, deletePill.Y)
			require.Equal(t, reply.X+len("Reply"), deletePill.X+len("Delete"))
			leftCap := m.reviewWidthMethod().StringWidth(render.ActiveIcons.PillLeft)
			for x := name.X - 1; x < deletePill.X-1-leftCap; x++ {
				require.Equal(t, nameStyle.Bg, screen[name.Y][x].Style.Bg, "author column %d", x)
			}
			require.Equal(t, nameStyle.Bg, screen[name.Y][gapX].Style.Bg)
			require.Equal(t, screen[reply.Y][gapX-1].Content, screen[name.Y][gapX-1].Content)
			require.Empty(t, screen[name.Y][right].Link.URL)
			require.Empty(t, strings.TrimSpace(screen[reply.Y+1][name.X-2].Content))
			normal := cellStyle(h, reply)
			requireScreenColor(t, normal.Fg, render.ColorReplyText)
			requireScreenColor(t, normal.Bg, railColor)
			reply.Hover()
			waitCellStyle(t, h, reply, func(s reel.CellStyle) bool { return s.Bg != normal.Bg })
			requireScreenColor(t, cellStyle(h, reply).Fg, render.ColorReplyText)
			requireScreenColor(t, cellStyle(h, reply).Bg, render.ColorAccent)
			reply.Offset(gapX-reply.X, 0).LeftClick()
			waitCellStyle(t, h, reply, func(s reel.CellStyle) bool { return s.Bg == normal.Bg })
			h.AssertNot("Write a reply")
			edge := reply.Offset(-1, 0)
			if tc.icons == config.IconNerd {
				h.Assert(render.IconsNerd.PillLeft + " Reply " + render.IconsNerd.PillRight)
				edge = reply.Offset(-2, 0)
			}
			edge.LeftClick().Wait("Write a reply")
			divider := h.Locate(reel.Contains("Reply to sample.txt · R1"))
			lastBody := h.Locate(reel.Contains("One observation"))
			screen = h.Session().Screen().Cells
			require.Equal(t, lastBody.Y+2, divider.Y)
			require.Empty(t, strings.TrimSpace(screen[divider.Y-1][lastBody.X].Content))
			require.Equal(t, "¦", screen[divider.Y-1][right].Content)
			require.Equal(t, "¦", screen[divider.Y][name.X-2].Content)
			require.Equal(t, "¦", screen[divider.Y][right].Content)
			require.Equal(t, "╌", screen[divider.Y][right-2].Content)
			require.Equal(t, "¦", screen[divider.Y+1][right].Content)
			for _, y := range []int{divider.Y, divider.Y + 1, divider.Y + inlineEditorHeight - 1} {
				requireScreenColor(t, screen[y][right].Style.Fg, railColor)
			}
			requireScreenColor(t, screen[divider.Y][right-1].Style.Fg, railColor)
			requireScreenColor(t, screen[divider.Y][divider.X].Style.Fg, railColor)
			post := h.Locate(reel.Nth(-1, reel.Contains(" Reply "))).Offset(1, 0)
			require.Equal(t, divider.Y+inlineEditorHeight-2, post.Y)
			requireScreenColor(t, cellStyle(h, post).Bg, railColor)
			require.Equal(t, "╌", screen[divider.Y+inlineEditorHeight-1][right-2].Content)
			requireScreenColor(
				t,
				screen[divider.Y][divider.X].Style.Bg,
				palette.ThreadPanel.GetBackground(),
			)
			requireScreenColor(
				t,
				screen[divider.Y+1][name.X].Style.Bg,
				palette.ThreadPanel.GetBackground(),
			)
			require.Equal(t, "╯", screen[divider.Y+inlineEditorHeight-1][right].Content)
			h.KeyEsc().WaitNot("Write a reply").Wait("Reply")
		})
	}
}

func TestInlineReplyClosesThreadOnShortTerminal(t *testing.T) {
	m := inlineDiffModel(t, 170, config.ThemeDark, func(r *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(r, http.StatusNotFound, "{}"), nil
	})
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	lines := diff.LineRange{Start: at, End: at}
	m.threadCache = map[github.PRKey]*threadCacheEntry{
		m.diffKey: {snapshot: &threadSnapshot{head: "revision-one", threads: []diff.Thread{{
			ID: "latest", Range: lines, RootID: 5, CanReply: true,
			Comments: []diff.Comment{{Author: "reader", Body: "A small detail."}},
		}}}},
	}
	m.applyWindowSize(170, 9)
	m.showInlineEditor(lines, "latest")
	h := newTUIHarness(t, m)
	h.Wait("A small detail.")
	field := h.Locate(reel.Contains("Write a reply"))
	screen := h.Session().Screen().Cells
	require.Equal(t, "╰", screen[field.Y-1][field.X].Content)
	require.Equal(t, "╯", screen[field.Y-1][m.width-diffScrollbarGap-bar.Width-1].Content)
}

func TestOpenReplyAfterDeletingThreadRoot(t *testing.T) {
	var postedTo string
	m := inlineDiffModel(t, 100, config.ThemeDark, func(r *http.Request) (*http.Response, error) {
		postedTo = r.URL.Path
		return githubtest.JSONResponse(r, http.StatusCreated, "{}"), nil
	})
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	thread := diff.Thread{
		ID: "topic", Range: diff.LineRange{Start: at, End: at}, CanReply: true,
		RootID: 71, Comments: []diff.Comment{{ID: 71}, {ID: 72}},
	}
	cached := m.diffCache[m.diffKey]
	entry := &threadCacheEntry{
		snapshot: &threadSnapshot{head: cached.headSHA, threads: []diff.Thread{thread}},
	}
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: entry}
	m.showInlineEditor(thread.Range, thread.ID)
	m.inline.Input.SetValue("Draft reply")
	deleted := deleteCommentRequest{key: m.diffKey, thread: thread.ID, id: 71}
	m.finishDeleteComment(deleteCommentResult{deleteCommentRequest: deleted})
	require.Nil(t, m.postInlineComment())
	require.Equal(t, "Draft reply", m.inline.Input.Value())

	thread.RootID, thread.Comments = 72, thread.Comments[1:]
	m.receiveThreads(inlineThreadsMsg{
		key: m.diffKey, head: cached.headSHA, requestedHead: cached.headSHA, gen: entry.gen,
		threads: []diff.Thread{thread},
	})
	post := m.postInlineComment()
	require.NotNil(t, post)
	post()
	require.Equal(t, "/repos/owner/repo/pulls/42/comments/72/replies", postedTo)
}

func TestEditInlineComment(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var attempts atomic.Int32
	newModel := func(t *testing.T) tuiModel {
		t.Helper()
		m := inlineDiffModel(
			t,
			110,
			config.ThemeDark,
			func(req *http.Request) (*http.Response, error) {
				require.Equal(t, http.MethodPatch, req.Method)
				require.Equal(t, "/repos/owner/repo/pulls/comments/202", req.URL.Path)
				require.JSONEq(
					t,
					`{"body":"Second note revised"}`,
					githubtest.ReadBody(t, req.Body),
				)
				if attempts.Add(1) == 1 {
					return githubtest.JSONResponse(
						req,
						http.StatusForbidden,
						`{"message":"permission changed"}`,
					), nil
				}
				return githubtest.JSONResponse(req, http.StatusOK, "{}"), nil
			},
		)
		at := diff.Anchor{Path: "sample.txt", Line: 1}
		m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {snapshot: &threadSnapshot{
			head: "revision-one", threads: []diff.Thread{{
				ID: "conversation", Range: diff.LineRange{Start: at, End: at}, RootID: 201,
				Comments: []diff.Comment{
					{ID: 201, Author: "reader", Body: "First note"},
					{
						ID:        202,
						Author:    "writer",
						Body:      "Second note",
						CanEdit:   true,
						CanDelete: true,
					},
				},
			}},
		}}}
		require.NoError(t, m.loadInlineState("reviewer"))
		m.applyWindowSize(110, 40)
		m.syncDiffView()
		return m
	}

	const title = "Edit comment on"
	t.Run("toggle keeps edit", func(t *testing.T) {
		m := newModel(t)
		h := newTUIHarness(t, m)
		screen := h.Wait("Second note").View()
		require.Equal(t, 1, strings.Count(screen, "Edit"))
		edit := h.Locate(reel.Contains("Edit"))
		require.Equal(t, h.Locate(reel.Contains("@writer")).Y, edit.Y)
		require.Less(t, edit.X, h.Locate(reel.Contains("Delete")).X)
		require.NotEqual(
			t,
			cellStyle(h, h.Locate(reel.Contains("Delete"))).Bg,
			cellStyle(h, edit).Bg,
		)
		edit.LeftClick().Wait(title).Assert("Cancel").Assert("Update").Assert("Second note")
		require.NotZero(t, cellStyle(h, h.Locate(reel.Contains("Cancel"))).Attrs&vt.AttrBold)
		update := h.Locate(reel.Contains("Update"))
		updateNormal := cellStyle(h, update)
		update.Hover()
		waitCellStyle(t, h, update, func(s reel.CellStyle) bool { return s.Bg != updateNormal.Bg })
		requireScreenColor(t, cellStyle(h, update).Bg, render.ColorTitle)
		h.Paste(" discarded").Wait("Second note discarded")
		h.Locate(reel.Contains("Cancel")).LeftClick().WaitNot(title).AssertNot("discarded")
		h.Locate(reel.Contains("Edit")).LeftClick().Wait(title)
		h.Paste(" revised").Wait("Second note revised")
		h.Locate(reel.Contains("Edit")).
			LeftClick().
			WaitNot(title).
			Assert("Second note").
			AssertNot("revised")
		require.Zero(t, attempts.Load())
	})
	t.Run("resume and update", func(t *testing.T) {
		resumed := newModel(t)
		require.Len(t, resumed.inlineDrafts, 1)
		h := newTUIHarness(t, resumed)
		h.Wait("Second note").Key(inlineDraftKey).Wait(title).Assert("Second note revised")
		h.Key(inlinePostKey).Wait("permission changed").Assert("Second note revised")
		h.Locate(reel.Contains("Update")).LeftClick().Wait("Comment updated").WaitNot(title)
		h.Assert("First note").Assert("Second note revised")
		require.EqualValues(t, 2, attempts.Load())
	})
	require.Empty(t, newModel(t).inlineDrafts)
}

func TestDeleteInlineComment(t *testing.T) {
	var attempts atomic.Int32
	m := inlineDiffModel(t, 100, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodDelete, req.Method)
		require.Equal(t, "/repos/owner/repo/pulls/comments/102", req.URL.Path)
		if attempts.Add(1) == 1 {
			return githubtest.JSONResponse(
				req,
				http.StatusForbidden,
				`{"message":"permission changed"}`,
			), nil
		}
		return githubtest.JSONResponse(req, http.StatusNoContent, ""), nil
	})
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {snapshot: &threadSnapshot{
		head: "revision-one", threads: []diff.Thread{
			{
				ID:       "conversation",
				Range:    diff.LineRange{Start: at, End: at},
				RootID:   101,
				CanReply: true,
				Comments: []diff.Comment{
					{ID: 101, Author: "reader", Body: "First note"},
					{ID: 102, Author: "writer", Body: "Second note", CanDelete: true},
					{ID: 103, Author: "editor", Body: "Third note", CanDelete: true},
				},
			},
		},
	}}}
	m.applyWindowSize(100, 38)
	m.syncDiffView()
	h := newTUIHarness(t, m)
	screen := h.Wait("Third note").View()
	require.Equal(t, 2, strings.Count(screen, "Delete"))
	button := h.Locate(reel.Contains("Delete"))
	writer := h.Locate(reel.Contains("@writer"))
	require.Equal(t, writer.Y, button.Y)
	require.Greater(t, button.X, m.width/2)
	normal := cellStyle(h, button)
	button.Hover()
	waitCellStyle(t, h, button, func(s reel.CellStyle) bool { return s.Bg != normal.Bg })
	const prompt = "Are you sure you want to delete this comment?"
	button.LeftClick().Wait(prompt).Assert(" Yes ")
	h.Locate(reel.Contains(" No ")).LeftClick().WaitNot(prompt).Assert("Second note")
	require.Zero(t, attempts.Load())
	button.LeftClick().Wait(prompt).Key("y").Wait("permission changed").Assert("Second note")
	button.LeftClick().Wait(prompt)
	h.Locate(reel.Contains(" Yes ")).LeftClick().Wait("Comment deleted").WaitNot("Second note")
	h.Assert("First note").Assert("Third note").Assert("Reply")
	require.EqualValues(t, 2, attempts.Load())
}

func TestResolveInlineThread(t *testing.T) {
	var resolved atomic.Bool
	var fail atomic.Bool
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		g := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
		if strings.Contains(g.Query, "mutation SetThreadResolution") {
			require.Equal(t, "thread-one", g.Variables["id"])
			if fail.Load() {
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"permission changed"}]}`,
				), nil
			}
			switch {
			case strings.Contains(g.Query, "update: resolveReviewThread(input: {threadId: $id})"):
				resolved.Store(true)
			case strings.Contains(g.Query, "update: unresolveReviewThread(input: {threadId: $id})"):
				resolved.Store(false)
			default:
				t.Error("unexpected thread mutation")
			}
			node := `{"id":"thread-one","viewerCanResolve":true}`
			if resolved.Load() {
				node = `{"id":"thread-one","isResolved":true,"viewerCanUnresolve":true}`
			}
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"update":{"thread":`+node+`}}}`,
			), nil
		}
		node := `{"id":"thread-one","path":"sample.txt","line":1,"viewerCanResolve":true}`
		if resolved.Load() {
			node = `{"id":"thread-one","path":"sample.txt","line":1,"isResolved":true,"viewerCanUnresolve":true}`
		}
		return githubtest.JSONResponse(
			req,
			http.StatusOK,
			`{"data":{"repository":{"pullRequest":{"headRefOid":"revision-one","reviewThreads":{"nodes":[`+node+`]}}}}}`,
		), nil
	})
	m := inlineDiffModel(t, 100, config.ThemeDark, transport)
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	m.actions.GQL = gql
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {snapshot: &threadSnapshot{
		head: "revision-one", threads: []diff.Thread{
			{
				ID:                  "thread-one",
				Range:               diff.LineRange{Start: at, End: at},
				CanChangeResolution: true,
			},
		},
	}}}
	m.syncDiffView()
	h := newTUIHarness(t, m)
	h.Wait("Resolve").AssertNot("Unresolve")
	h.Locate(reel.Contains("Resolve")).LeftClick().
		Wait("▸ sample.txt · R1 · resolved").AssertNot("Unresolve")
	h.Locate(reel.Contains("▸ sample.txt")).LeftClick().Wait("Unresolve")
	h.Locate(reel.Contains("Unresolve")).LeftClick().Wait("Resolve").AssertNot("R1 · resolved")
	fail.Store(true)
	h.Locate(reel.Contains("Resolve")).
		LeftClick().
		Wait("permission changed").
		Assert("Resolve").
		AssertNot("Unresolve")
}

func inlineDiffModel(
	t *testing.T,
	width int,
	theme string,
	transport githubtest.RoundTripFunc,
) tuiModel {
	t.Helper()
	m := nativeDiffModel(t, width, config.TUIDiffConfig{Theme: theme})
	m.applyWindowSize(width, 24)
	m.actions = actiontest.Runner(t, transport)
	m.diffCache = map[github.PRKey]diffFetchedMsg{
		m.diffKey: {
			key:         m.diffKey,
			diff:        m.diff,
			patch:       m.patch,
			headSHA:     "revision-one",
			base:        action.DiffBase{Ref: "main", SHA: "base-one"},
			patchDigest: search.HashString(m.diff),
			fetchedAt:   time.Now(),
		},
	}
	m.syncDiffView()
	return m
}
