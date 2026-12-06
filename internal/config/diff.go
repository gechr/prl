package config

import (
	"fmt"

	"bloomfx.dev/bloom"
	"github.com/alecthomas/chroma/v3/styles"
	"github.com/gechr/prl/internal/constant"
)

const (
	ThemeDark  = "dark"
	ThemeLight = "light"
)

type TUIDiffConfig struct {
	Layout         string         `koanf:"layout"`
	Theme          string         `koanf:"theme"`
	SplitMinWidth  int            `koanf:"split_min_width"`
	LineNumbers    *bool          `koanf:"line_numbers"`
	ReviewComments *bool          `koanf:"review_comments"`
	WordWrap       *bool          `koanf:"word_wrap"`
	Dark           TUIDiffPalette `koanf:"dark"`
	Light          TUIDiffPalette `koanf:"light"`
}

type TUIDiffPalette struct {
	SyntaxTheme string `koanf:"syntax_theme"`
	AddedBG     string `koanf:"added_bg"`
	RemovedBG   string `koanf:"removed_bg"`
}

func (c TUIDiffConfig) validate() error {
	switch c.Layout {
	case "", constant.ValueAuto, "split", "unified":
	default:
		return fmt.Errorf("invalid tui.diff.layout %q (expected auto, split or unified)", c.Layout)
	}
	switch c.Theme {
	case "", constant.ValueAuto, ThemeDark, ThemeLight:
	default:
		return fmt.Errorf("invalid tui.diff.theme %q (expected auto, dark or light)", c.Theme)
	}
	if c.SplitMinWidth < 0 {
		return fmt.Errorf("tui.diff.split_min_width must not be negative")
	}
	for _, p := range []struct {
		name    string
		palette TUIDiffPalette
	}{{ThemeDark, c.Dark}, {ThemeLight, c.Light}} {
		if s := p.palette.SyntaxTheme; s != "" {
			if _, ok := styles.Lookup(s); !ok {
				return fmt.Errorf("unknown tui.diff.%s.syntax_theme %q", p.name, s)
			}
		}
		for _, entry := range []struct{ key, value string }{{"added_bg", p.palette.AddedBG}, {"removed_bg", p.palette.RemovedBG}} {
			if _, err := ParsePresetColor(entry.value); err != nil {
				return fmt.Errorf("tui.diff.%s.%s: %w", p.name, entry.key, err)
			}
		}
	}
	return nil
}

func (c TUIDiffConfig) ReviewCommentsEnabled() bool {
	return c.ReviewComments == nil || *c.ReviewComments
}

func (c TUIDiffConfig) WrapMode() bloom.WrapMode {
	if c.WordWrap != nil && !*c.WordWrap {
		return bloom.WrapNone
	}
	return bloom.WrapChars
}
