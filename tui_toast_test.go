package main

import (
	"strings"
	"testing"

	"bloomfx.dev/bloom"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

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
