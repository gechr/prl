package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/stretchr/testify/require"
)

func TestSaveConfigKeyClearsPersistedSortWithoutPanic(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(config.DefaultYAML), 0o600))

	require.NoError(t, config.SaveConfigKey(config.KeyTUISortKey, "repo"))
	require.NoError(t, config.SaveConfigKey(config.KeyTUISortOrder, "asc"))
	require.NoError(t, config.SaveConfigKey(config.KeyTUISortKey, ""))
	require.NoError(t, config.SaveConfigKey(config.KeyTUISortOrder, ""))

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Empty(t, cfg.TUI.Sort.Key)
	require.Empty(t, cfg.TUI.Sort.Order)

	data, err := os.ReadFile(cp)
	require.NoError(t, err)
	content := string(data)
	require.Equal(t, 1, strings.Count(content, "icons: auto"+constant.Newline))

	sortIdx := strings.Index(content, "  sort:"+constant.Newline)
	require.NotEqual(t, -1, sortIdx)
	sortBlock := "  sort:" + constant.Newline + `    key: ""` + constant.Newline + `    order: ""` + constant.Newline
	require.Equal(t, sortBlock, content[sortIdx:sortIdx+len(sortBlock)])

	tail := "team_aliases: {}" + constant.Newline
	require.Equal(t, tail, content[len(content)-len(tail):])
}

func TestLoadConfigRejectsInvalidIcons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte("icons: bogus"+constant.Newline), 0o600))

	_, err = config.Load()
	require.EqualError(
		t,
		err,
		`invalid icons "bogus" (expected "auto", "unicode", or "nerd")`,
	)
}

func TestLoadConfigRejectsInvalidAIReviewPromptPlaceholder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	_, err = config.Load()
	require.EqualError(
		t,
		err,
		"invalid tui.review.providers.claude.prompt: unknown placeholder(s): unknownPlaceholder (available: prNumber, repo, owner, ownerWithRepo, prURL, prRef, title)",
	)
}

func TestLoadConfigRejectsInvalidReviewDefaultModelForProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	_, err = config.Load()
	require.EqualError(t, err, `invalid tui.review.default.model "banana" for provider "codex"`)
}

func TestDeprecatedCodexReviewModels(t *testing.T) {
	for old, replacement := range map[string]string{
		"gpt-5.6-sol":   "gpt-6.2-sol",
		"gpt-5.6-terra": "gpt-6.1-terra",
	} {
		t.Run(old, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			cp, err := config.Path()
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
			data := `tui:
  review:
    default:
      provider: codex
      model: ` + old + `
      effort: ultra
`
			require.NoError(t, os.WriteFile(cp, []byte(data), 0o600))

			cfg, err := config.Load()
			require.NoError(t, err)
			require.Equal(t, replacement, cfg.TUI.Review.Default.Model)
			require.Equal(t, "ultra", cfg.TUI.Review.Default.Effort)
			require.Equal(
				t,
				replacement,
				config.NormalizeReviewModel(cfg, config.ReviewProviderCodex, old),
			)

			cfg.TUI.Review.Providers.Codex.Models = []string{replacement, old}
			require.Equal(t, old, config.NormalizeReviewModel(cfg, config.ReviewProviderCodex, old))
		})
	}
}

func TestLoadConfigRejectsInvalidReviewDefaultEffortForProviderAndModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	_, err = config.Load()
	require.EqualError(
		t,
		err,
		`invalid tui.review.default.effort "ultra" for provider "codex" model "gpt-6-luna"`,
	)
}

func TestLoadConfigUsesConfiguredReviewModelAndEffortChoices(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, "gpt-5.5", cfg.TUI.Review.Default.Model)
	require.Equal(t, "minimal", cfg.TUI.Review.Default.Effort)
}

func TestLoadConfigUsesConfiguredReviewProviders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, []string{"codex", "claude"}, cfg.TUI.Review.Enabled)
	require.Equal(t, "codex", cfg.TUI.Review.Default.Provider)
}

func TestLoadConfigNormalizesDefaultColumns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, []string{constant.ColTitle, constant.ColRef}, cfg.Default.Columns)
}

func TestLoadConfigRejectsInvalidDefaultColumns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	_, err = config.Load()
	require.EqualError(t, err, `invalid default.columns entry "bogus"`)
}

func TestLoadConfigMigratesLegacySlackDefaultOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cp, err := config.Path()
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

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, constant.ValueTable, cfg.Default.Output)
}

func TestLoadConfigReadsPresetFilters(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := config.Path()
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

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, []config.TUIPresetConfig{
		{Name: "Mine", Filter: "mine"},
		{Name: "Not mine", Filter: "!mine"},
	}, config.ConfiguredPresets(cfg))
}

func TestLoadConfigRejectsInvalidPresetFilter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(`tui:
  presets:
    filters:
      - name: Odd
        filter: sometimes
`), 0o600))

	_, err = config.Load()
	require.EqualError(t, err, `tui.presets.filters "Odd": unknown term "sometimes"`)
}

func TestLoadConfigDefaultsPresets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, config.DefaultPresets, config.ConfiguredPresets(cfg))
}

func TestLoadConfigAcceptsNumericPresetColor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(`tui:
  presets:
    filters:
      - name: Orange
        filter: mine
        color: 208
`), 0o600))

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, "208", config.ConfiguredPresets(cfg)[0].Color)
}

func TestLoadConfigReadsPresetWhen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cp, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cp), 0o755))
	require.NoError(t, os.WriteFile(cp, []byte(`tui:
  presets:
    filters:
      - name: Others
        filter: "!mine"
        when: "!scope:self"
`), 0o600))

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, "!scope:self", config.ConfiguredPresets(cfg)[0].When)
}
