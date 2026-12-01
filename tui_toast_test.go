package main

import (
	"strings"
	"testing"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep/reel"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestStatusToastUsesFormBackground(t *testing.T) {
	for name, background := range map[string]string{"dark": "#17212b", "light": "#f1f4f7"} {
		t.Run(name, func(t *testing.T) {
			m := nativeDiffModel(t, 90, TUIDiffConfig{})
			bg := lg.Color(background)
			m, _ = updateModel(t, m, tea.BackgroundColorMsg{Color: bg})
			m.flash.Set("Saved draft", false)
			h := newTUIHarness(t, m)
			label := h.Locate(reel.Contains("│ Saved draft │"))
			for dy := -1; dy <= 1; dy++ {
				for dx := range ansi.StringWidth("│ Saved draft │") {
					requireScreenColor(t, cellStyle(h, label.Offset(dx, dy)).Bg, bg)
				}
			}
		})
	}
}

func TestStatusToastEllipsisMarksTruncation(t *testing.T) {
	for name, tc := range map[string]struct {
		msg    string
		height int
		want   []string
	}{
		"bare line": {
			msg:    "Could not reach the server in time",
			height: 1,
			want:   []string{"Could not reach the ser…"},
		},
		"boxed line": {
			msg:    "Could not reach the server in time",
			height: 3,
			want: []string{
				"╭──────────────────────╮",
				"│ Could not reach the… │",
				"╰──────────────────────╯",
			},
		},
		"wrapped lines": {
			msg:    "Could not save the draft today",
			height: 6,
			want: []string{
				"                        ",
				" ╭────────────────────╮ ",
				" │ Could not save the │ ",
				" │ draft today        │ ",
				" ╰────────────────────╯ ",
				"                        ",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := listTUIModel(approvalTestPR(1))
			m.width = 24
			m.flash.Msg = tc.msg
			toast := m.withStatusToast(bloom.Space(), tc.height)
			got := strings.Split(ansi.Strip(bloom.Render(m.width, tc.height, toast)), nl)
			require.Equal(t, tc.want, got)
		})
	}
}
