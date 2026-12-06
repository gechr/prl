package tui //nolint:testpackage // exercises unexported internals

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestTUIAnimationsConfig(t *testing.T) {
	for _, tc := range []struct {
		name     string
		config   string
		animated bool
	}{
		{"default", "tui: {}", true},
		{"opt out", "tui:\n  animations:\n    enabled: false", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cp, err := config.Path()
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
			require.NoError(t, os.WriteFile(cp, []byte(tc.config), 0o600))
			cfg, err := config.Load()
			require.NoError(t, err)

			first, second := prtest.PR(1), prtest.PR(2)
			m := diffTestModel(first, second)
			m.cfg = cfg
			m.syncDiffView()
			dest := github.MakePRKey(second)
			m.cacheDiffForTest(dest, "")
			m, _ = pressKey(t, m, tuiKeybindNext)
			require.Equal(t, dest, m.diffKey)
			require.Equal(t, tc.animated, m.slide.Progress.Animating())
		})
	}
}

func TestLoadDiffConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cp, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	const settings = "tui:\n  diff:\n"
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(
				settings+"    layout: unified\n    theme: light\n    split_min_width: 120\n    line_numbers: false\n    word_wrap: false\n    review_comments: false\n    light:\n      added_bg: '#e0eedd'\n      syntax_theme: github\n",
			),
			0o600,
		),
	)
	cfg, err := config.Load()
	require.NoError(t, err)
	d := cfg.TUI.Diff
	require.Equal(t, "unified", d.Layout)
	require.Equal(t, "light", d.Theme)
	require.Equal(t, 120, d.SplitMinWidth)
	require.False(t, diffOptions(d).LineNumbers)
	require.True(t, diffOptions(d).NoWrap)
	require.False(t, d.ReviewCommentsEnabled())
	p, _ := diffPalette(d)
	require.Equal(
		t,
		config.TUIDiffPalette{AddedBG: "#e0eedd", RemovedBG: "#f9e4e6", SyntaxTheme: "github"},
		p,
	)
	for _, tc := range []struct{ field, message string }{
		{"theme: dusk", `invalid tui.diff.theme "dusk" (expected auto, dark or light)`},
		{"layout: left", `invalid tui.diff.layout "left" (expected auto, split or unified)`},
		{"split_min_width: -1", "tui.diff.split_min_width must not be negative"},
		{"dark: {syntax_theme: missing-style}", `unknown tui.diff.dark.syntax_theme "missing-style"`},
		{"light: {removed_bg: unknown}", `tui.diff.light.removed_bg: unknown colour "unknown"`},
	} {
		require.NoError(t, os.WriteFile(cp, []byte(settings+"    "+tc.field+"\n"), 0o600))
		_, err = config.Load()
		require.EqualError(t, err, tc.message)
	}
}
