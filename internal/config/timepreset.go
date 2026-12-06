package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/x/human"
)

const AllTimeLabel = "All Time"

const TimePresetSeparator = " │ "

var DefaultTimePresets = []TUITimePresetConfig{
	{Name: "10 minutes", MaxAge: "10m"},
	{Name: "1 hour", MaxAge: "1h"},
	{Name: "1 day", MaxAge: "1d"},
	{Name: "1 week", MaxAge: "1w"},
	{Name: "1 month", MaxAge: "30d"},
	{Name: "1 year", MaxAge: "1y"},
}

// TUITimePresetsConfig controls the independent time filter beside the PR preset.
type TUITimePresetsConfig struct {
	Field   string                `koanf:"field"   yaml:"field"`
	Filters []TUITimePresetConfig `koanf:"filters" yaml:"filters"`
}

type TUITimePresetConfig struct {
	Name   string `koanf:"name"    yaml:"name"`
	MaxAge string `koanf:"max_age" yaml:"max_age"`
	Color  string `koanf:"color"   yaml:"color,omitempty"`
}

func ConfiguredTimeField(cfg *Config) string {
	if cfg != nil && cfg.TUI.Presets.Time.Field != "" {
		return cfg.TUI.Presets.Time.Field
	}
	return constant.ValueUpdated
}

func ConfiguredTimePresets(cfg *Config) []TUITimePresetConfig {
	if cfg != nil && len(cfg.TUI.Presets.Time.Filters) > 0 {
		return cfg.TUI.Presets.Time.Filters
	}
	return DefaultTimePresets
}

func TimePresetByName(cfg *Config, name string) (TUITimePresetConfig, bool) {
	for _, preset := range ConfiguredTimePresets(cfg) {
		if preset.Name == name {
			return preset, true
		}
	}
	return TUITimePresetConfig{}, false
}

func ParseTimePresetAge(value string) (time.Duration, error) {
	age, err := human.ParseDuration(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid max_age: %w", err)
	}
	if age <= 0 {
		return 0, fmt.Errorf("max_age must be positive")
	}
	return age, nil
}

func validateTimePresets(cfg TUITimePresetsConfig) error {
	if cfg.Field != "" && cfg.Field != constant.ValueUpdated && cfg.Field != constant.ValueCreated {
		return fmt.Errorf(
			"invalid tui.presets.time.field %q (expected updated or created)",
			cfg.Field,
		)
	}
	seen := map[string]bool{AllTimeLabel: true}
	for i, preset := range cfg.Filters {
		if strings.TrimSpace(preset.Name) == "" {
			return fmt.Errorf("tui.presets.time.filters[%d]: name is required", i)
		}
		if seen[preset.Name] {
			return fmt.Errorf(
				"tui.presets.time.filters: duplicate or reserved name %q",
				preset.Name,
			)
		}
		seen[preset.Name] = true
		if _, err := ParseTimePresetAge(preset.MaxAge); err != nil {
			return fmt.Errorf("tui.presets.time.filters %q: %w", preset.Name, err)
		}
		if _, err := ParsePresetColor(preset.Color); err != nil {
			return fmt.Errorf("tui.presets.time.filters %q: %w", preset.Name, err)
		}
	}
	return nil
}
