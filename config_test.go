package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gechr/prl/internal/github"
	"github.com/stretchr/testify/require"
)

func TestSaveConfigKeyClearsPersistedSortWithoutPanic(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(defaultConfigYAML), 0o600))

	require.NoError(t, saveConfigKey(keyTUISortKey, "repo"))
	require.NoError(t, saveConfigKey(keyTUISortOrder, "asc"))
	require.NoError(t, saveConfigKey(keyTUISortKey, ""))
	require.NoError(t, saveConfigKey(keyTUISortOrder, ""))

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Empty(t, cfg.TUI.Sort.Key)
	require.Empty(t, cfg.TUI.Sort.Order)

	data, err := os.ReadFile(cp)
	require.NoError(t, err)
	content := string(data)
	require.Equal(t, 1, strings.Count(content, "icons: auto"+nl))

	sortIdx := strings.Index(content, "  sort:"+nl)
	require.NotEqual(t, -1, sortIdx)
	sortBlock := "  sort:" + nl + `    key: ""` + nl + `    order: ""` + nl
	require.Equal(t, sortBlock, content[sortIdx:sortIdx+len(sortBlock)])

	tail := "team_aliases: {}" + nl
	require.Equal(t, tail, content[len(content)-len(tail):])
}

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
			cp, err := configPath()
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
			require.NoError(t, os.WriteFile(cp, []byte(tc.config), 0o600))
			cfg, err := loadConfig()
			require.NoError(t, err)

			first, second := approvalTestPR(1), approvalTestPR(2)
			m := diffTestModel(first, second)
			m.cfg = cfg
			m.syncDiffView()
			dest := github.MakePRKey(second)
			m.cacheDiffForTest(dest, "")
			m, _ = pressKey(t, m, tuiKeybindNext)
			require.Equal(t, dest, m.diffKey)
			require.Equal(t, tc.animated, m.slide.progress.Animating())
		})
	}
}

func TestLoadConfigRejectsInvalidIcons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte("icons: bogus"+nl), 0o600))

	_, err = loadConfig()
	require.EqualError(
		t,
		err,
		`invalid icons "bogus" (expected "auto", "unicode", or "nerd")`,
	)
}

func TestLoadConfigRejectsInvalidAIReviewPromptPlaceholder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`tui:
  review:
    providers:
      claude:
        prompt: "Review {unknownPlaceholder}"
`),
			0o600,
		),
	)

	_, err = loadConfig()
	require.EqualError(
		t,
		err,
		"invalid tui.review.providers.claude.prompt: unknown placeholder(s): unknownPlaceholder (available: prNumber, repo, owner, ownerWithRepo, prURL, prRef, title)",
	)
}

func TestLoadConfigRejectsInvalidReviewDefaultModelForProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`tui:
  review:
    default:
      provider: codex
      model: banana
`),
			0o600,
		),
	)

	_, err = loadConfig()
	require.EqualError(t, err, `invalid tui.review.default.model "banana" for provider "codex"`)
}

func TestLoadConfigRejectsInvalidReviewDefaultEffortForProviderAndModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`tui:
  review:
    default:
      provider: codex
      model: gpt-6-luna
      effort: ultra
`),
			0o600,
		),
	)

	_, err = loadConfig()
	require.EqualError(
		t,
		err,
		`invalid tui.review.default.effort "ultra" for provider "codex" model "gpt-6-luna"`,
	)
}

func TestLoadConfigUsesConfiguredReviewModelAndEffortChoices(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`tui:
  review:
    default:
      provider: codex
    providers:
      codex:
        models: [gpt-5.5, gpt-5.5-mini]
        efforts: [minimal, deep]
`),
			0o600,
		),
	)

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "gpt-5.5", cfg.TUI.Review.Default.Model)
	require.Equal(t, "minimal", cfg.TUI.Review.Default.Effort)
}

func TestLoadConfigUsesConfiguredReviewProviders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`tui:
  review:
    enabled: [codex, claude]
`),
			0o600,
		),
	)

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, []string{"codex", "claude"}, cfg.TUI.Review.Enabled)
	require.Equal(t, "codex", cfg.TUI.Review.Default.Provider)
}

func TestLoadConfigNormalizesDefaultColumns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`default:
  columns: [" Title ", REF, ""]
`),
			0o600,
		),
	)

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, []string{colTitle, colRef}, cfg.Default.Columns)
}

func TestLoadConfigRejectsInvalidDefaultColumns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`default:
  columns: [title, bogus]
`),
			0o600,
		),
	)

	_, err = loadConfig()
	require.EqualError(t, err, `invalid default.columns entry "bogus"`)
}

func TestLoadConfigMigratesLegacySlackDefaultOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(
		t,
		os.WriteFile(
			cp,
			[]byte(`default:
  output: slack
`),
			0o600,
		),
	)

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, valueTable, cfg.Default.Output)
}

func TestLoadConfigReadsPresetFilters(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(`tui:
  presets:
    filters:
      - name: Mine
        filter: mine
      - name: Not mine
        filter: "!mine"
`), 0o600))

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, []TUIPresetConfig{
		{Name: "Mine", Filter: "mine"},
		{Name: "Not mine", Filter: "!mine"},
	}, configuredPresets(cfg))
}

func TestLoadConfigRejectsInvalidPresetFilter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(`tui:
  presets:
    filters:
      - name: Odd
        filter: sometimes
`), 0o600))

	_, err = loadConfig()
	require.EqualError(t, err, `tui.presets.filters "Odd": unknown term "sometimes"`)
}

func TestLoadConfigDefaultsPresets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, defaultPresets, configuredPresets(cfg))
}

func TestLoadConfigAcceptsNumericPresetColor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(`tui:
  presets:
    filters:
      - name: Orange
        filter: mine
        color: 208
`), 0o600))

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "208", configuredPresets(cfg)[0].Color)
}

func TestLoadConfigReadsPresetWhen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(`tui:
  presets:
    filters:
      - name: Others
        filter: "!mine"
        when: "!scope:self"
`), 0o600))

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "!scope:self", configuredPresets(cfg)[0].When)
}

func TestLoadDiffConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cp, err := configPath()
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
	cfg, err := loadConfig()
	require.NoError(t, err)
	d := cfg.TUI.Diff
	require.Equal(t, "unified", d.Layout)
	require.Equal(t, "light", d.Theme)
	require.Equal(t, 120, d.SplitMinWidth)
	require.False(t, d.options().LineNumbers)
	require.True(t, d.options().NoWrap)
	require.False(t, d.reviewCommentsEnabled())
	p, _ := d.palette()
	require.Equal(
		t,
		TUIDiffPalette{AddedBG: "#e0eedd", RemovedBG: "#f9e4e6", SyntaxTheme: "github"},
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
		_, err = loadConfig()
		require.EqualError(t, err, tc.message)
	}
}
