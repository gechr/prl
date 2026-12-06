package config_test

import (
	"testing"

	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/github"
	"github.com/stretchr/testify/require"
)

func TestParsePresetFilterRejectsInvalid(t *testing.T) {
	for input, want := range map[string]string{
		"":                  "empty filter",
		" , ":               "empty filter",
		"bogus":             `unknown term "bogus"`,
		"!":                 `unknown term ""`,
		"ci:sometimes":      `unknown CI status "sometimes"`,
		"review:maybe":      `unknown review decision "maybe"`,
		"approvable no":     `unknown term "no"`,
		"scope:team":        `unknown scope "team"`,
		"OR mine":           `missing term before "OR"`,
		"mine OR":           `missing term after "OR"`,
		"mine AND OR draft": `missing term before "OR"`,
		"mine AND":          `missing term after "AND"`,
		"(mine":             `unclosed "("`,
		"mine)":             `unexpected ")"`,
		"()":                `unexpected ")"`,
		"!(":                `missing term after "("`,
		"mine or draft":     `unknown term "or"`,
	} {
		_, err := config.ParsePresetFilter(input)
		require.EqualError(t, err, want, input)
	}
}

func TestValidatePresets(t *testing.T) {
	require.NoError(t, config.ValidatePresets(config.DefaultPresets))
	require.EqualError(
		t,
		config.ValidatePresets(
			[]config.TUIPresetConfig{{Name: config.NoPresetLabel, Filter: "ready"}},
		),
		`tui.presets.filters: reserved name "All PRs"`,
	)
	require.NoError(t, config.ValidatePresets(nil))
	require.EqualError(
		t,
		config.ValidatePresets([]config.TUIPresetConfig{{Filter: "ready"}}),
		"tui.presets.filters[0]: name is required",
	)
	require.EqualError(
		t,
		config.ValidatePresets([]config.TUIPresetConfig{
			{Name: "Ready", Filter: "ready"},
			{Name: "Ready", Filter: "approvable"},
		}),
		`tui.presets.filters: duplicate name "Ready"`,
	)
	require.EqualError(
		t,
		config.ValidatePresets([]config.TUIPresetConfig{{Name: "Odd", Filter: "sometimes"}}),
		`tui.presets.filters "Odd": unknown term "sometimes"`,
	)
	require.EqualError(
		t,
		config.ValidatePresets(
			[]config.TUIPresetConfig{{Name: "Odd", Filter: "ready", Color: "chartreuse"}},
		),
		`tui.presets.filters "Odd": unknown colour "chartreuse"`,
	)
	require.EqualError(
		t,
		config.ValidatePresets(
			[]config.TUIPresetConfig{{Name: "Odd", Filter: "ready", When: "draft"}},
		),
		`tui.presets.filters "Odd": when: "draft" is not a search term; use scope:self`,
	)
	require.NoError(
		t,
		config.ValidatePresets(
			[]config.TUIPresetConfig{{Name: "Ok", Filter: "ready", When: "!scope:self"}},
		),
	)
}

func TestParsePresetColor(t *testing.T) {
	for _, valid := range []string{"", "green", "Blue", "#1f6feb", "#abc", "0", "255"} {
		_, err := config.ParsePresetColor(valid)
		require.NoError(t, err, valid)
	}
	for _, invalid := range []string{"chartreuse", "#12", "256", "-1", "#zzzzzz"} {
		_, err := config.ParsePresetColor(invalid)
		require.Error(t, err, invalid)
	}
}

func TestParsePresetCondition(t *testing.T) {
	when, err := config.ParsePresetCondition("!scope:self")
	require.NoError(t, err)
	require.True(t, when(github.PullRequest{}, config.PresetContext{}))
	require.False(t, when(github.PullRequest{}, config.PresetContext{SelfScope: true}))

	for input, want := range map[string][2]bool{ // [other search, self search]
		"SCOPE:SELF":                    {false, true},
		"!(scope:self)":                 {true, false},
		"-(SCOPE:SELF)":                 {true, false},
		"(scope:self) OR scope:self":    {false, true},
		"scope:self, !scope:self":       {false, false},
		"!(scope:self AND !scope:self)": {true, true},
	} {
		when, err := config.ParsePresetCondition(input)
		require.NoError(t, err, input)
		require.Equal(t, want[0], when(github.PullRequest{}, config.PresetContext{}), input)
		require.Equal(
			t,
			want[1],
			when(github.PullRequest{}, config.PresetContext{SelfScope: true}),
			input,
		)
	}

	for input, want := range map[string]string{
		"draft":              `"draft" is not a search term; use scope:self`,
		"scope:self OR mine": `"mine" is not a search term; use scope:self`,
		"scope:team":         `unknown scope "team"`,
		"(scope:self":        `unclosed "("`,
		"":                   "empty filter",
	} {
		_, err := config.ParsePresetCondition(input)
		require.EqualError(t, err, want, input)
	}
}

func TestAvailablePresets(t *testing.T) {
	names := func(presets []config.TUIPresetConfig) []string {
		result := make([]string, len(presets))
		for i, preset := range presets {
			result[i] = preset.Name
		}
		return result
	}
	require.Equal(t, names(config.DefaultPresets), names(config.AvailablePresets(nil, false)))
	require.Equal(
		t,
		[]string{"Waiting for CI", "Mergeable", "Outdated", "Blocked"},
		names(config.AvailablePresets(nil, true)),
	)

	cfg := &config.Config{}
	cfg.TUI.Presets.Filters = []config.TUIPresetConfig{
		{Name: "Always", Filter: "mine"},
		{Name: "Self", Filter: "mine", When: "scope:self"},
	}
	require.Equal(t, []string{"Always"}, names(config.AvailablePresets(cfg, false)))
	require.Equal(t, []string{"Always", "Self"}, names(config.AvailablePresets(cfg, true)))
}
