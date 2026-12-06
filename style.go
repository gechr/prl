package main

import (
	"image/color"
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/clib/theme"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xpalette "github.com/gechr/x/palette"
	"github.com/gechr/x/terminal/emulator"
)

// Color palette. Each entry adapts to the terminal background and is populated
// by initPalette, which is seeded from the same background detection that
// clib's theme.Auto uses, so prl's own palette and the clib theme stay in sync.
var (
	// Primary interactive palette.
	colorAccent           color.Color // cursor, help keys, separators, borders
	colorRef              color.Color // PR refs, hyperlinks
	colorStackArrow       color.Color // stack disclosure arrows
	colorSelectionBG      color.Color // review selection and pointer highlights
	colorHighlight        color.Color // selected index, on-state, additions
	colorOK               color.Color // success, selected items, focused text
	colorDanger           color.Color // errors, confirm No
	colorOff              color.Color // off-state, closed, CI failed, deletions
	colorWarning          color.Color // pending, CI pending, needs review
	colorHeading          color.Color // headers, filter slash, syntax keys
	colorTitle            color.Color // titles, selected choices, labels
	colorLabel            color.Color // edit label, diff header, select cursor
	colorHelpText         color.Color // help text, detail section headers
	colorFilter           color.Color // filter input, syntax desc
	colorDim              color.Color // dim/unavailable text
	colorSubtle           color.Color // placeholders, blurred text
	colorText             color.Color // normal value text
	colorReplyText        color.Color // dark pink text on filled reply buttons
	colorToastHighlight   color.Color // moving highlight around a pending toast
	colorBlack            color.Color // button text on colored bg
	colorGitHubOnEmphasis color.Color // text on GitHub state-label backgrounds

	// GitHub Primer state-label backgrounds.
	colorGitHubAccent    color.Color
	colorGitHubAttention color.Color
	colorGitHubClosed    color.Color
	colorGitHubDone      color.Color
	colorGitHubDraft     color.Color
	colorGitHubOpen      color.Color

	// Basic ANSI palette (terminal-themed; identical in both modes).
	colorRed     color.Color
	colorGreen   color.Color
	colorYellow  color.Color
	colorMagenta color.Color

	// Niche colors - single/low-use but named for palette auditing.
	colorDraft         color.Color // draft dim, noResults
	colorMerged        color.Color // merged status
	colorDraftLabel    color.Color // "Draft" label
	colorDirty         color.Color // dirty indicator
	colorDismiss       color.Color // help dismiss
	colorFilterTag     color.Color // filter tag
	colorDefault       color.Color // default choice
	colorCheckDuration color.Color // check duration
	colorCursorLine    color.Color // active list or filter row
	colorHelpKeyDim    color.Color // edit help key
)

// paletteIsLight records the background initPalette was last built for, so
// renderers outside the palette (glamour, chroma, spinner) can adapt.
var paletteIsLight bool

// Raw ANSI escape backgrounds for cursor-line highlighting (background-adaptive).
var (
	cursorLineBG         string
	cursorLineSelectedBG string
	hoverBG              string // background of a hovered control or row
)

// Base styles - add .Bold(true), .Faint(true), etc. at call sites as needed.
var (
	styleAccent      lg.Style
	styleRef         lg.Style
	styleHighlight   lg.Style
	styleOK          lg.Style
	styleDanger      lg.Style
	styleClosed      lg.Style
	styleWarning     lg.Style
	styleHeading     lg.Style
	styleTitle       lg.Style
	styleLabel       lg.Style
	styleHelp        lg.Style
	styleFilter      lg.Style
	styleDim         lg.Style
	styleSubtle      lg.Style
	styleText        lg.Style
	styleStackHeader lg.Style
	styleStackArrow  lg.Style
	styleGreen       lg.Style
	styleRed         lg.Style
	styleYellow      lg.Style
	styleMagenta     lg.Style
	styleDraft       lg.Style
	styleMerged      lg.Style
	styleAdd         lg.Style
	styleDelete      lg.Style
	styleDraftLbl    lg.Style
	styleDirty       lg.Style
	styleDismiss     lg.Style
	styleFilterTag   lg.Style
	styleDefault     lg.Style
	styleCheckDur    lg.Style
	styleHelpKeyDim  lg.Style
)

// Pre-rendered styled strings.
var (
	styledOn  string
	styledOff string
)

// init seeds the palette with the dark variant so package-level styles are
// always usable (e.g. in tests). New re-runs initPalette once the terminal
// background is known.
//
//nolint:gochecknoinits // palette must be populated before any rendering.
func init() { initPalette(false) }

// initPalette (re)builds the color palette, derived styles, and pre-rendered
// strings for the given background. When isLight is true, light-background
// variants are selected; otherwise the dark variants are used.
func initPalette(isLight bool) {
	paletteIsLight = isLight

	// lg.LightDark(isDark) returns a picker: ld(lightValue, darkValue).
	ld := lg.LightDark(!isLight)

	// Primary interactive palette.
	colorAccent = ld(lg.Color("162"), lg.Color("198")) // deep/hot pink
	colorSelectionBG = ld(lg.Color("#ddeaf9"), lg.Color("#18283e"))
	colorStackArrow = ld(lg.Color("#005aaa"), lg.Color("#59a5ef"))
	colorRef = ld(lg.Color("26"), lg.Color("117"))       // blue
	colorHighlight = ld(lg.Color("28"), lg.Color("118")) // green
	colorOK = ld(lg.Color("29"), lg.Color("48"))         // sea/spring green
	colorDanger = ld(lg.Color("160"), lg.Color("196"))   // red
	colorOff = ld(lg.Color("161"), lg.Color("197"))      // rose
	colorWarning = ld(lg.Color("130"), lg.Color("214"))  // amber
	colorHeading = ld(lg.Color("130"), lg.Color("208"))  // orange
	colorTitle = ld(lg.Color("168"), lg.Color("218"))    // pink
	colorLabel = ld(lg.Color("133"), lg.Color("212"))    // orchid
	colorHelpText = ld(lg.Color("96"), lg.Color("175"))  // mauve
	colorFilter = ld(lg.Color("130"), lg.Color("216"))   // peach
	colorDim = ld(lg.Color("245"), lg.Color("240"))      // dim gray
	colorSubtle = ld(lg.Color("247"), lg.Color("242"))   // gray
	colorText = ld(lg.Color("235"), lg.Color("255"))     // normal text
	colorReplyText = lg.Color("#400021")
	colorToastHighlight = ld(colorReplyText, colorTitle)
	colorBlack = lg.Color("#000000") // button text on colored bg
	colorGitHubOnEmphasis = lg.Color("#ffffff")
	colorGitHubAccent = ld(lg.Color("#0969da"), lg.Color("#1f6feb"))
	colorGitHubAttention = ld(lg.Color("#9a6700"), lg.Color("#9e6a03"))
	colorGitHubClosed = ld(lg.Color("#cf222e"), lg.Color("#da3633"))
	colorGitHubDone = ld(lg.Color("#8250df"), lg.Color("#8957e5"))
	colorGitHubDraft = ld(lg.Color("#59636e"), lg.Color("#656c76"))
	colorGitHubOpen = ld(lg.Color("#1f883d"), lg.Color("#238636"))

	// Basic ANSI palette.
	colorRed = lg.Color("1")
	colorGreen = lg.Color("2")
	colorYellow = lg.Color("3")
	colorMagenta = lg.Color("5")

	// Niche colors.
	colorDraft = ld(lg.Color("244"), lg.Color("8"))
	colorMerged = ld(lg.Color("91"), lg.Color("141"))
	colorDraftLabel = ld(lg.Color("244"), lg.Color("250"))
	colorDirty = ld(lg.Color("136"), lg.Color("226"))
	colorDismiss = ld(lg.Color("167"), lg.Color("210"))
	colorFilterTag = ld(lg.Color("30"), lg.Color("116"))
	colorDefault = ld(lg.Color("26"), lg.Color("75"))
	colorCheckDuration = ld(lg.Color("244"), lg.Color("245"))
	colorHelpKeyDim = ld(lg.Color("243"), lg.Color("248"))

	// Cursor-line highlight backgrounds: pale tints on light, dark tints on dark.
	colorCursorLine = ld(lg.Color("#ffe1ee"), lg.Color("#280a1e"))
	cursorLineBG = ansi.NewStyle().BackgroundColor(colorCursorLine).String()
	hoverBG = ansi.NewStyle().BackgroundColor(colorSelectionBG).String()
	if isLight {
		cursorLineSelectedBG = "\x1b[48;2;225;245;230m"
	} else {
		cursorLineSelectedBG = "\x1b[48;2;10;30;15m"
	}

	// Derived styles.
	styleAccent = lg.NewStyle().Foreground(colorAccent)
	styleRef = lg.NewStyle().Foreground(colorRef)
	styleHighlight = lg.NewStyle().Foreground(colorHighlight)
	styleOK = lg.NewStyle().Foreground(colorOK)
	styleDanger = lg.NewStyle().Foreground(colorDanger)
	styleClosed = lg.NewStyle().Foreground(colorOff)
	styleWarning = lg.NewStyle().Foreground(colorWarning)
	styleHeading = lg.NewStyle().Foreground(colorHeading)
	styleTitle = lg.NewStyle().Foreground(colorTitle)
	styleLabel = lg.NewStyle().Foreground(colorLabel)
	styleHelp = lg.NewStyle().Foreground(colorHelpText)
	styleFilter = lg.NewStyle().Foreground(colorFilter)
	styleDim = lg.NewStyle().Foreground(colorDim)
	styleSubtle = lg.NewStyle().Foreground(colorSubtle)
	styleText = lg.NewStyle().Foreground(colorText)
	styleStackHeader = lg.NewStyle().Faint(true)
	styleStackArrow = lg.NewStyle().Foreground(colorStackArrow)
	styleGreen = lg.NewStyle().Foreground(colorGreen)
	styleRed = lg.NewStyle().Foreground(colorRed)
	styleYellow = lg.NewStyle().Foreground(colorYellow)
	styleMagenta = lg.NewStyle().Foreground(colorMagenta)
	styleDraft = lg.NewStyle().Foreground(colorDraft)
	styleMerged = lg.NewStyle().Foreground(colorMerged)
	styleAdd = lg.NewStyle().Foreground(colorHighlight)
	styleDelete = lg.NewStyle().Foreground(colorOff)
	styleDraftLbl = lg.NewStyle().Foreground(colorDraftLabel)
	styleDirty = lg.NewStyle().Foreground(colorDirty)
	styleDismiss = lg.NewStyle().Foreground(colorDismiss)
	styleFilterTag = lg.NewStyle().Foreground(colorFilterTag)
	styleDefault = lg.NewStyle().Foreground(colorDefault)
	styleCheckDur = lg.NewStyle().Foreground(colorCheckDuration)
	styleHelpKeyDim = lg.NewStyle().Foreground(colorHelpKeyDim)

	// Pre-rendered styled strings.
	styledOn = styleHighlight.Render("on")
	styledOff = styleClosed.Render("off")
}

// prl holds shared dependencies for the application.
type prl struct {
	theme         *theme.Theme
	terminalTheme string

	// entityAssigner hands out stable, distinct colors per entity key.
	entityAssigner *xpalette.Assigner

	// grapheme is true when the terminal measures text in grapheme clusters
	// (mode 2027) rather than per-codepoint wcwidth, which makes VS16 emoji
	// sequences two cells wide instead of one.
	grapheme bool
}

// New creates a new prl with a background-adaptive theme. theme.Auto detects
// the terminal background (falling back to dark) and selects clib's matching
// preset; initPalette aligns prl's own palette to the same background.
func New() *prl { return newPRL("auto") }

func newPRL(mode string) *prl {
	detected := theme.Auto()
	th := detected
	switch mode {
	case config.ThemeLight:
		th = theme.Light()
	case config.ThemeDark:
		th = theme.Dark()
	}
	initPalette(th.Background == theme.BackgroundLight)

	entityPalette := xpalette.TrueColorDark()
	if th.Background == theme.BackgroundLight {
		entityPalette = xpalette.TrueColorLight()
	}
	return &prl{
		terminalTheme:  detected.Background.String(),
		theme:          th.With(theme.WithEnumStyle(theme.EnumStyleHighlightBoth)),
		entityAssigner: xpalette.NewAssigner(entityPalette...),
		grapheme:       false,
	}
}

// withGraphemeWidth returns a copy that measures text in grapheme clusters.
// Rendering runs on background goroutines, so callers take a copy rather than
// flipping the flag under a render in flight.
func (p *prl) withGraphemeWidth() *prl {
	clone := *p
	clone.grapheme = true
	return &clone
}

// forTerminal returns a prl that measures text the way the output terminal
// draws it. Outside the TUI nothing negotiates mode 2027, so what the emulator
// is known to do is the only signal available.
func (p *prl) forTerminal(tty bool) *prl {
	if !tty || p.grapheme || !emulator.SupportsGraphemes() {
		return p
	}
	return p.withGraphemeWidth()
}

// RenderBold renders text in bold using the theme.
func (p *prl) RenderBold(s string) string { return p.theme.Bold.Render(s) }

// RenderDim renders text in dim using the theme.
func (p *prl) RenderDim(s string) string { return p.theme.Dim.Render(s) }

// EntityColors returns the entity color palette. It satisfies the
// primer/table.Theme interface consumed by the table renderer.
func (p *prl) EntityColors() []color.Color { return p.entityAssigner.Palette() }

// AssignEntityColor returns a stable, distinct color for the given key: distinct
// keys receive distinct colors until the palette is exhausted, and a key keeps
// its color for the session.
func (p *prl) AssignEntityColor(key string) color.Color {
	return p.entityAssigner.Assign(strings.ToLower(key))
}

// authorStyle keeps author styling consistent between list and diff views.
func (p *prl) authorStyle(am AuthorModel) lg.Style {
	style := lg.NewStyle().Foreground(p.AssignEntityColor(am.Login))
	if am.IsBot {
		return style.Faint(true)
	}
	if am.IsDeparted {
		return style.Strikethrough(true)
	}
	return style
}

// prMergeStyle returns the lipgloss style for an open PR based on its merge readiness.
func (p *prl) prMergeStyle(pr github.PullRequest) lg.Style {
	switch github.ResolveStatus(pr) {
	case github.ResolvedClosed:
		return *p.theme.Red
	case github.ResolvedMerged:
		return *p.theme.Magenta
	case github.ResolvedDraftCIFail:
		return styleRed.Faint(true)
	case github.ResolvedDraft:
		return styleDraft
	case github.ResolvedReady:
		return *p.theme.BoldGreen
	case github.ResolvedCIPending:
		return *p.theme.Yellow
	case github.ResolvedCIFailed:
		return p.theme.Red.Bold(true)
	case github.ResolvedCIError:
		return p.theme.Red.Italic(true)
	case github.ResolvedBlocked:
		return *p.theme.Blue
	case github.ResolvedConflict:
		return styleHeading
	case github.ResolvedBehind:
		return *p.theme.Yellow
	case github.ResolvedUnknown:
		return *p.theme.Dim
	}
	return *p.theme.Blue
}

// renderMergeStatus returns a plain text label for the PR's CI/review status.
// Used in non-TTY output where colors are unavailable.
func (p *prl) renderMergeStatus(pr github.PullRequest) string {
	state := strings.ToLower(pr.State)
	if state == constant.ValueClosed {
		return constant.ValueClosed
	}
	if state == constant.ValueMerged {
		return constant.ValueClosed
	}
	if state != constant.ValueOpen {
		return constant.ValueUnknown
	}
	if pr.IsDraft {
		return constant.ValueDraft
	}
	switch pr.MergeStatus {
	case github.MergeStatusReady:
		return constant.ValueReady
	case github.MergeStatusCIPending:
		return constant.ValueBlocked
	case github.MergeStatusCIFailed, github.MergeStatusCIError:
		return constant.ValueBlocked
	case github.MergeStatusBlocked, github.MergeStatusConflict, github.MergeStatusBehind:
		return constant.ValueBlocked
	case github.MergeStatusUnknown:
		return constant.ValueUnknown
	}
	return ""
}
