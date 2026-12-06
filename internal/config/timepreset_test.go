package config_test

import (
	"testing"

	"github.com/gechr/prl/internal/config"
	"github.com/stretchr/testify/require"
)

func TestValidateTimePresets(t *testing.T) {
	require.NoError(t, config.ValidateTimePresets(config.TUITimePresetsConfig{}))
	require.NoError(
		t,
		config.ValidateTimePresets(config.TUITimePresetsConfig{Filters: config.DefaultTimePresets}),
	)
	for _, cfg := range []config.TUITimePresetsConfig{
		{Field: "merged"},
		{Filters: []config.TUITimePresetConfig{{Name: "", MaxAge: "1w"}}},
		{Filters: []config.TUITimePresetConfig{{Name: config.AllTimeLabel, MaxAge: "1w"}}},
		{Filters: []config.TUITimePresetConfig{{Name: "Same", MaxAge: "1w"}, {Name: "Same", MaxAge: "1d"}}},
		{Filters: []config.TUITimePresetConfig{{Name: "Bad", MaxAge: "0"}}},
		{Filters: []config.TUITimePresetConfig{{Name: "Bad", MaxAge: "-1w"}}},
		{Filters: []config.TUITimePresetConfig{{Name: "Bad", MaxAge: "invalid"}}},
		{Filters: []config.TUITimePresetConfig{{Name: "Bad", MaxAge: "1w", Color: "invalid"}}},
	} {
		require.Error(t, config.ValidateTimePresets(cfg))
	}
}
