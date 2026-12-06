package main

import (
	"reflect"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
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

func TestResolveIconMode(t *testing.T) {
	t.Setenv("NERD_FONTS", "")
	require.Equal(t, config.IconUnicode, resolveIconMode(config.IconAuto))

	t.Setenv("NERD_FONTS", "1")
	require.Equal(t, config.IconNerd, resolveIconMode(config.IconAuto))
	require.Equal(t, config.IconUnicode, resolveIconMode(config.IconUnicode))
	require.Equal(t, config.IconNerd, resolveIconMode(config.IconNerd))
}

func TestNerdIconsHaveSingleCellWidth(t *testing.T) {
	icons := reflect.ValueOf(iconsNerd)
	typeOfIcons := icons.Type()
	for i := range icons.NumField() {
		name := typeOfIcons.Field(i).Name
		glyph := icons.Field(i).String()
		require.NotEmpty(t, glyph, name)
		require.Equal(t, 1, lipgloss.Width(glyph), name)
	}
}

func TestUnicodeIcons(t *testing.T) {
	want := iconSet{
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
	require.Equal(t, want, iconsUnicode)
}

func TestUseIcons(t *testing.T) {
	original := activeIcons
	t.Cleanup(func() { activeIcons = original })

	useIcons(iconsNerd)
	require.Equal(t, iconsNerd, activeIcons)
}

func TestNerdCheckIconsUseUnicodeHeavyCheck(t *testing.T) {
	require.Equal(t, "\u2714", iconsNerd.Approved)
	require.Equal(t, "\u2714", iconsNerd.Check)
}

func TestNerdCrossIconsUseUnicodeHeavyBallotX(t *testing.T) {
	require.Equal(t, "\u2718", iconsNerd.Rejected)
	require.Equal(t, "\u2718", iconsNerd.Cross)
	require.Equal(t, "\u2718", iconsNerd.StatusCIFailed)
}

func TestIconsFor(t *testing.T) {
	t.Setenv("NERD_FONTS", "")
	require.Equal(t, iconsUnicode, iconsFor(config.IconAuto))
	require.Equal(t, iconsUnicode, iconsFor(config.IconUnicode))
	require.Equal(t, iconsNerd, iconsFor(config.IconNerd))

	t.Setenv("NERD_FONTS", "1")
	require.Equal(t, iconsNerd, iconsFor(config.IconAuto))
}
