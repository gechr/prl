package main

import (
	"crypto/sha256"
	"fmt"
	"image/color"
	"strings"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/canvas"
	lg "charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v3/styles"
	"github.com/gechr/prl/internal/diff"
)

const (
	themeDark  = "dark"
	themeLight = "light"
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
	case "", valueAuto, "split", "unified":
	default:
		return fmt.Errorf("invalid tui.diff.layout %q (expected auto, split or unified)", c.Layout)
	}
	switch c.Theme {
	case "", valueAuto, themeDark, themeLight:
	default:
		return fmt.Errorf("invalid tui.diff.theme %q (expected auto, dark or light)", c.Theme)
	}
	if c.SplitMinWidth < 0 {
		return fmt.Errorf("tui.diff.split_min_width must not be negative")
	}
	for _, p := range []struct {
		name    string
		palette TUIDiffPalette
	}{{themeDark, c.Dark}, {themeLight, c.Light}} {
		if s := p.palette.SyntaxTheme; s != "" {
			if _, ok := styles.Lookup(s); !ok {
				return fmt.Errorf("unknown tui.diff.%s.syntax_theme %q", p.name, s)
			}
		}
		for _, entry := range []struct{ key, value string }{{"added_bg", p.palette.AddedBG}, {"removed_bg", p.palette.RemovedBG}} {
			if _, err := parsePresetColor(entry.value); err != nil {
				return fmt.Errorf("tui.diff.%s.%s: %w", p.name, entry.key, err)
			}
		}
	}
	return nil
}

func (m tuiModel) diffConfig() TUIDiffConfig {
	var cfg TUIDiffConfig
	if m.cfg != nil {
		cfg = m.cfg.TUI.Diff
	}
	if m.diffWordWrap != nil {
		cfg.WordWrap = m.diffWordWrap
	}
	switch {
	case cfg.Theme == "" && m.cli != nil:
		cfg.Theme = m.cli.Theme
	case cfg.Theme == valueAuto && m.p != nil:
		cfg.Theme = m.p.terminalTheme
	}
	return cfg
}

func (c TUIDiffConfig) palette() (TUIDiffPalette, bool) {
	light := c.Theme == themeLight || (c.Theme != themeDark && paletteIsLight)
	p := c.Dark
	defaults := TUIDiffPalette{SyntaxTheme: "github-dark", AddedBG: "#173322", RemovedBG: "#3c1e21"}
	if light {
		p = c.Light
		defaults = TUIDiffPalette{SyntaxTheme: "github", AddedBG: "#e4f0e7", RemovedBG: "#f9e4e6"}
	}
	if p.SyntaxTheme == "" {
		p.SyntaxTheme = defaults.SyntaxTheme
	}
	if p.AddedBG == "" {
		p.AddedBG = defaults.AddedBG
	}
	if p.RemovedBG == "" {
		p.RemovedBG = defaults.RemovedBG
	}
	return p, light
}

func (c TUIDiffConfig) reviewCommentsEnabled() bool {
	return c.ReviewComments == nil || *c.ReviewComments
}

func (c TUIDiffConfig) wrapMode() bloom.WrapMode {
	if c.WordWrap != nil && !*c.WordWrap {
		return bloom.WrapNone
	}
	return bloom.WrapChars
}

func (c TUIDiffConfig) options() diff.Options {
	p, light := c.palette()
	added, _ := parsePresetColor(p.AddedBG)
	removed, _ := parsePresetColor(p.RemovedBG)
	pick := lg.LightDark(!light)
	base := lg.NewStyle().
		Foreground(pick(lg.Color("#24292f"), lg.Color("#e6edf3"))).
		Background(pick(lg.Color("#ffffff"), lg.Color("#0d1117")))
	panel := base.Background(pick(lg.Color("#f6f6f6"), lg.Color("#1e2329")))
	makeChange := func(background, foreground color.Color) diff.ChangeStyle {
		var mixer canvas.Mixer
		const darkTint, lightTint = 0.12, 0.07
		wordTint := darkTint
		if light {
			wordTint = lightTint
		}
		line := base.Background(background)
		return diff.ChangeStyle{
			Line:   line,
			Gutter: line.Foreground(foreground),
			Word:   lg.NewStyle().Background(mixer.Mix(background, foreground, wordTint)),
		}
	}
	header := base.Background(pick(lg.Color("#ededee"), lg.Color("#272b31"))).
		Foreground(pick(lg.Color("#5a5a5a"), lg.Color("#adaeb1")))
	threadPanel := base.Background(pick(lg.Color("#e1e9f1"), lg.Color("#303944")))
	threadAccent := pick(lg.Color("#9e798c"), lg.Color("#efdce6"))
	editText := pick(lg.Color("#324e70"), lg.Color("#d5e4f6"))
	deleteText := pick(lg.Color("#6b3439"), lg.Color("#f2d8da"))
	return diff.Options{
		DraftMark: lg.NewStyle().
			Bold(true).
			Foreground(lg.Color("#ffffff")).
			Background(pick(lg.Color("162"), lg.Color("125"))),
		Comment: lg.NewStyle().
			Bold(true).
			Foreground(lg.Color("#ffffff")).
			Background(pick(lg.Color("#0969da"), lg.Color("#1f6feb"))),
		Selected:      base.Background(pick(lg.Color("#ddeaf9"), lg.Color("#21354f"))),
		Light:         light,
		Base:          base,
		Panel:         panel,
		ThreadPanel:   threadPanel,
		FileTitle:     lg.NewStyle().Foreground(pick(lg.Color("#486683"), lg.Color("#9fb9d4"))),
		ThreadTitle:   threadPanel.Bold(true).Foreground(threadAccent),
		ThreadRail:    lg.NewStyle().Foreground(threadAccent),
		ReplyButton:   formPill(colorReplyText, threadAccent),
		ReplyHover:    formPill(colorReplyText, colorAccent),
		EditButton:    formPill(editText, pick(lg.Color("#b8d7f5"), lg.Color("#395f8a"))),
		EditHover:     formPill(editText, pick(lg.Color("#9ec8f0"), lg.Color("#426fa2"))),
		DeleteButton:  formPill(deleteText, pick(lg.Color("#f0bfc3"), lg.Color("#81424b"))),
		DeleteHover:   formPill(deleteText, pick(lg.Color("#edaab0"), lg.Color("#984c55"))),
		Layout:        c.Layout,
		SplitMinWidth: c.SplitMinWidth,
		LineNumbers:   c.LineNumbers == nil || *c.LineNumbers,
		NoWrap:        c.wrapMode() == bloom.WrapNone,
		Added:         makeChange(added, pick(lg.Color("#1a7f37"), lg.Color("#3fb950"))),
		Removed:       makeChange(removed, pick(lg.Color("#cf222e"), lg.Color("#f85149"))),
		Header:        header,
		Gap:           header.Background(pick(lg.Color("#e9eff4"), lg.Color("#222c36"))),
		Number:        base.Foreground(pick(lg.Color("#616161"), lg.Color("#878c92"))),

		ThreadLine:     pick(lg.Color("#406481"), lg.Color("#9cb8ce")),
		ThreadOutdated: pick(lg.Color("#795c28"), lg.Color("#cbb184")),
		ThreadResolved: pick(lg.Color("#48694e"), lg.Color("#a1bba2")),
	}
}

func (c TUIDiffConfig) parse(raw, prURL string) *diff.Document {
	p, _ := c.palette()
	return p.parse(raw, prURL)
}

func (p TUIDiffPalette) parse(raw, prURL string) *diff.Document {
	return diff.Parse(raw, p.SyntaxTheme, func(name string) string {
		if prURL == "" {
			return ""
		}
		return fmt.Sprintf(
			"%s/files#diff-%x",
			strings.TrimSuffix(prURL, "/"),
			sha256.Sum256([]byte(name)),
		)
	})
}
