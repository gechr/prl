package main

import (
	"crypto/sha256"
	"fmt"
	"image/color"
	"strings"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/canvas"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/render"
)

func (m tuiModel) diffConfig() config.TUIDiffConfig {
	var cfg config.TUIDiffConfig
	if m.cfg != nil {
		cfg = m.cfg.TUI.Diff
	}
	if m.diffWordWrap != nil {
		cfg.WordWrap = m.diffWordWrap
	}
	switch {
	case cfg.Theme == "" && m.cli != nil:
		cfg.Theme = m.cli.Theme
	case cfg.Theme == constant.ValueAuto && m.p != nil:
		cfg.Theme = m.p.TerminalTheme
	}
	return cfg
}

func diffPalette(c config.TUIDiffConfig) (config.TUIDiffPalette, bool) {
	light := c.Theme == config.ThemeLight || (c.Theme != config.ThemeDark && render.PaletteIsLight)
	p := c.Dark
	defaults := config.TUIDiffPalette{
		SyntaxTheme: "github-dark",
		AddedBG:     "#173322",
		RemovedBG:   "#3c1e21",
	}
	if light {
		p = c.Light
		defaults = config.TUIDiffPalette{
			SyntaxTheme: "github",
			AddedBG:     "#e4f0e7",
			RemovedBG:   "#f9e4e6",
		}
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

func diffOptions(c config.TUIDiffConfig) diff.Options {
	p, light := diffPalette(c)
	added, _ := config.ParsePresetColor(p.AddedBG)
	removed, _ := config.ParsePresetColor(p.RemovedBG)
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
		ReplyButton:   formPill(render.ColorReplyText, threadAccent),
		ReplyHover:    formPill(render.ColorReplyText, render.ColorAccent),
		EditButton:    formPill(editText, pick(lg.Color("#b8d7f5"), lg.Color("#395f8a"))),
		EditHover:     formPill(editText, pick(lg.Color("#9ec8f0"), lg.Color("#426fa2"))),
		DeleteButton:  formPill(deleteText, pick(lg.Color("#f0bfc3"), lg.Color("#81424b"))),
		DeleteHover:   formPill(deleteText, pick(lg.Color("#edaab0"), lg.Color("#984c55"))),
		Layout:        c.Layout,
		SplitMinWidth: c.SplitMinWidth,
		LineNumbers:   c.LineNumbers == nil || *c.LineNumbers,
		NoWrap:        c.WrapMode() == bloom.WrapNone,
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

func parseDiff(c config.TUIDiffConfig, raw, prURL string) *diff.Document {
	p, _ := diffPalette(c)
	return parsePaletteDiff(p, raw, prURL)
}

func parsePaletteDiff(p config.TUIDiffPalette, raw, prURL string) *diff.Document {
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
