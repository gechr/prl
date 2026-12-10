package render_test

import (
	"reflect"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func TestParseIconMode(t *testing.T) {
	tests := []struct {
		input string
		want  config.IconMode
		ok    bool
	}{
		{"auto", config.IconAuto, true},
		{"unicode", config.IconUnicode, true},
		{"nerd", config.IconNerd, true},
		{" NeRd ", config.IconNerd, true},
		{"UNICODE", config.IconUnicode, true},
		{"", 0, false},
		{"invalid", 0, false},
	}

	for _, tt := range tests {
		got, ok := config.ParseIconMode(tt.input)
		require.Equal(t, tt.ok, ok, "parseIconMode(%q) ok", tt.input)
		if ok {
			require.Equal(t, tt.want, got, "parseIconMode(%q)", tt.input)
			require.Equal(t, tt.want.String(), got.String())
		}
	}
}

func TestIconModeStringUnknown(t *testing.T) {
	require.Equal(t, constant.ValueUnknown, config.IconMode(-1).String())
}

// clearNerdFontEnv unsets every variable the auto icon mode reads, so the
// terminal running the tests can't change the result.
func clearNerdFontEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"NERD_FONTS", "NERDFONTS", "NERDFONT", "NF_FONTS",
		"KITTY_WINDOW_ID", "GHOSTTY_RESOURCES_DIR", "WEZTERM_PANE",
		"TERM", "TERM_PROGRAM",
	} {
		t.Setenv(name, "")
	}
}

func TestResolveIconMode(t *testing.T) {
	clearNerdFontEnv(t)
	require.Equal(t, config.IconUnicode, render.ResolveIconMode(config.IconAuto))

	t.Setenv("NERD_FONTS", "1")
	require.Equal(t, config.IconNerd, render.ResolveIconMode(config.IconAuto))
	require.Equal(t, config.IconUnicode, render.ResolveIconMode(config.IconUnicode))
	require.Equal(t, config.IconNerd, render.ResolveIconMode(config.IconNerd))
}

func TestResolveIconModeAuto(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want config.IconMode
	}{
		{"unset", nil, config.IconUnicode},
		{"enabled", map[string]string{"NERD_FONTS": "true"}, config.IconNerd},
		{"alias", map[string]string{"NF_FONTS": "yes"}, config.IconNerd},
		{"disabled", map[string]string{"NERD_FONTS": "0"}, config.IconUnicode},
		{"invalid", map[string]string{"NERD_FONTS": "bogus"}, config.IconUnicode},
		{"terminal", map[string]string{"TERM_PROGRAM": "ghostty"}, config.IconNerd},
		{
			"disabled beats terminal",
			map[string]string{"NERD_FONTS": "off", "TERM": "xterm-kitty"},
			config.IconUnicode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearNerdFontEnv(t)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			require.Equal(t, tt.want, render.ResolveIconMode(config.IconAuto))
		})
	}
}

func TestNerdIconsHaveSingleCellWidth(t *testing.T) {
	icons := reflect.ValueOf(render.IconsNerd)
	typeOfIcons := icons.Type()
	for i := range icons.NumField() {
		name := typeOfIcons.Field(i).Name
		glyph := icons.Field(i).String()
		require.NotEmpty(t, glyph, name)
		require.Equal(t, 1, lipgloss.Width(glyph), name)
	}
}

func TestUnicodeIcons(t *testing.T) {
	want := render.IconSet{
		Approved:          "✅",
		Rejected:          "❌",
		Dismissed:         "🥀",
		Commented:         "💬",
		Copilot:           "🤖",
		CIInProgress:      "🔄",
		CISkipped:         "⏭️",
		CITimedOut:        "⏱️",
		CIActionRequired:  "⚠️",
		CINeutral:         "➖",
		CIStale:           "💤",
		CIUnknown:         "❓",
		Check:             "✔︎",
		Cross:             "✘",
		Warning:           "⚠",
		PillLeft:          "",
		PillRight:         "",
		StackExpanded:     "▾",
		StackCollapsed:    "▸",
		SortAscending:     "▲",
		SortDescending:    "▼",
		StatusMerged:      "",
		StatusDraft:       "",
		StatusClosed:      "",
		StatusReady:       "",
		StatusCIPending:   "",
		StatusCIFailed:    "",
		StatusNeedsReview: "",
		StatusConflict:    "",
		StatusUnknown:     "",
	}
	require.Equal(t, want, render.IconsUnicode)
}

func TestUseIcons(t *testing.T) {
	original := render.ActiveIcons
	t.Cleanup(func() { render.ActiveIcons = original })

	render.UseIcons(render.IconsNerd)
	require.Equal(t, render.IconsNerd, render.ActiveIcons)
}

func TestNerdCheckIconsUseUnicodeHeavyCheck(t *testing.T) {
	require.Equal(t, "\u2714", render.IconsNerd.Approved)
	require.Equal(t, "\u2714", render.IconsNerd.Check)
}

func TestNerdCrossIconsUseUnicodeHeavyBallotX(t *testing.T) {
	require.Equal(t, "\u2718", render.IconsNerd.Rejected)
	require.Equal(t, "\u2718", render.IconsNerd.Cross)
	require.Equal(t, "\u2718", render.IconsNerd.StatusCIFailed)
}

func TestIconsFor(t *testing.T) {
	clearNerdFontEnv(t)
	require.Equal(t, render.IconsUnicode, render.IconsFor(config.IconAuto))
	require.Equal(t, render.IconsUnicode, render.IconsFor(config.IconUnicode))
	require.Equal(t, render.IconsNerd, render.IconsFor(config.IconNerd))

	t.Setenv("NERD_FONTS", "1")
	require.Equal(t, render.IconsNerd, render.IconsFor(config.IconAuto))
}
