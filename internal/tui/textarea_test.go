package tui //nolint:testpackage // exercises unexported internals

import (
	"fmt"
	"strings"
	"testing"

	"bloomfx.dev/bloom/on"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep/reel"
	"getsteep.dev/steep/reel/vt"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/stretchr/testify/require"
)

func TestMultilineInputScrollAndSelection(t *testing.T) {
	lines := make([]string, 22)
	for i := range lines {
		lines[i] = fmt.Sprintf("Draft line %02d", i)
	}
	draft := strings.Join(lines, constant.Newline)

	for _, mode := range []string{"dialog", "reply"} {
		t.Run(mode, func(t *testing.T) {
			var m tuiModel
			switch mode {
			case "dialog":
				m = plainConfirmModel()
				m.confirmHasInput = true
				m.confirmInputValue = draft
				m.syncConfirmDialog()
			case "reply":
				m = inlineDiffModel(t, 110, config.ThemeDark, nil)
				line := diff.Anchor{Path: "sample.txt", Line: 1}
				m.threadCache = map[github.PRKey]*threadCacheEntry{
					m.diffKey: {snapshot: &threadSnapshot{
						head: "revision-one", threads: []diff.Thread{
							{
								ID:       "conversation",
								Range:    diff.LineRange{Start: line, End: line},
								CanReply: true,
								Comments: []diff.Comment{{Body: "Original note"}},
							},
						},
					}},
				}
				m.applyWindowSize(110, 30)
				m.showInlineEditor(diff.LineRange{}, "conversation")
				m.inline.input.SetValue(draft)
			}
			h := newTUIHarness(t, m)
			last := h.Locate(reel.Contains(lines[len(lines)-1]))
			if mode == "reply" {
				require.NotZero(
					t,
					cellStyle(h, h.Locate(reel.Contains("Cancel"))).Attrs&vt.AttrBold,
				)
			}
			require.Positive(
				t,
				strings.Count(strings.Split(h.View(), constant.Newline)[last.Y], "┃"),
			)
			h.AssertNot(lines[0])
			last.Wheel(vt.MouseWheelUp, reel.Repeat(len(lines))).
				Wait(lines[0]).
				AssertNot(lines[len(lines)-1])
			start := h.Locate(reel.Contains(lines[0]))
			require.Positive(
				t,
				strings.Count(strings.Split(h.View(), constant.Newline)[start.Y], "┃"),
			)
			if mode == "reply" {
				h.Assert("Original note")
			}
			end := h.Locate(reel.Contains(lines[2]))
			if mode == "reply" {
				end = h.Locate(reel.Contains("Cancel")).Offset(0, -1)
			}
			h.Mouse(vt.MousePress, vt.MouseLeft, start.X, start.Y).
				Mouse(vt.MouseMotion, vt.MouseLeft, start.X+len(lines[0]), end.Y+1).
				Wait(lines[len(lines)-1]).
				Mouse(vt.MouseRelease, vt.MouseLeft, start.X+len(lines[0]), end.Y+1).
				Paste("Selected and replaced").
				Wait("Selected and replaced").
				AssertNot(lines[0]).
				AssertNot(lines[len(lines)-1])
		})
	}
}

func TestInactiveDragTickAllowsAnotherDrag(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	m = openPlainConfirm(t, m)
	field := m.screen.dialog.field
	field.setValue(strings.Repeat("draft\n", 8))
	field.render(30, 3, lg.NewStyle(), false)
	field.selectText(on.Event{Y: 1})
	cmd := field.selectText(on.Event{Y: 4})
	require.NotNil(t, cmd)
	model := m.clearConfirm()
	updateModel(t, model, textDragTick{field: field})
	require.False(t, field.selecting)
	field.selectText(on.Event{Y: 1})
	require.NotNil(t, field.selectText(on.Event{Y: 4}))
}

func TestFieldScrollFollowsCaretOnTextReplacement(t *testing.T) {
	field := newConfirmTextField("", "short draft")
	field.input.Focus()
	field.render(30, 3, lg.NewStyle(), false)
	field.scrollTo(1)
	require.False(t, field.manual)

	field.setValue(strings.Repeat("draft\n", 8))
	field.render(30, 3, lg.NewStyle(), false)
	field.scrollTo(0)
	require.True(t, field.manual)
	field.setValue(strings.Repeat("replacement\n", 9))
	field.render(30, 3, lg.NewStyle(), false)
	require.Equal(t, field.input.Height()-field.visible, field.offset)
}
