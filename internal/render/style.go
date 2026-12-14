package render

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
// by InitPalette, which is seeded from the same background detection that
// clib's theme.Auto uses, so prl's own palette and the clib theme stay in sync.
var (
	// Primary interactive palette.

	ColorAccent           color.Color // cursor, help keys, separators, borders
	colorRef              color.Color // PR refs, hyperlinks
	colorStackArrow       color.Color // stack disclosure arrows
	ColorSelectionBG      color.Color // review selection and pointer highlights
	colorHighlight        color.Color // selected index, on-state, additions
	ColorOK               color.Color // success, selected items, focused text
	ColorDanger           color.Color // errors, confirm No
	colorOff              color.Color // off-state, closed, CI failed, deletions
	colorWarning          color.Color // pending, CI pending, needs review
	colorHeading          color.Color // headers, filter slash, syntax keys
	ColorTitle            color.Color // titles, selected choices, labels
	colorLabel            color.Color // edit label, diff header, select cursor
	colorHelpText         color.Color // help text, detail section headers
	ColorFilter           color.Color // filter input, syntax desc
	colorDim              color.Color // dim/unavailable text
	colorSubtle           color.Color // placeholders, blurred text
	ColorText             color.Color // normal value text
	ColorReplyText        color.Color // dark pink text on filled reply buttons
	ColorToastHighlight   color.Color // moving highlight around a pending toast
	ColorBlack            color.Color // button text on colored bg
	ColorGitHubQueued     color.Color // foreground for queued PRs
	ColorGitHubOnEmphasis color.Color // text on GitHub state-label backgrounds

	// GitHub Primer state-label backgrounds.

	ColorGitHubAccent    color.Color
	ColorGitHubAttention color.Color
	ColorGitHubClosed    color.Color
	ColorGitHubDone      color.Color
	ColorGitHubDraft     color.Color
	ColorGitHubOpen      color.Color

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
	ColorConversation  color.Color // unresolved review conversations
	colorCheckDuration color.Color // check duration
	ColorCursorLine    color.Color // active list or filter row
	colorHelpKeyDim    color.Color // edit help key
)

// PaletteIsLight records the background InitPalette was last built for, so
// renderers outside the palette (glamour, chroma, spinner) can adapt.
var PaletteIsLight bool

// Raw ANSI escape backgrounds for cursor-line highlighting (background-adaptive).
var (
	CursorLineBG         string
	CursorLineSelectedBG string
	HoverBG              string // background of a hovered control or row
)

// Base styles - add .Bold(true), .Faint(true), etc. at call sites as needed.
var (
	StyleAccent      lg.Style
	StyleRef         lg.Style
	StyleHighlight   lg.Style
	StyleOK          lg.Style
	StyleDanger      lg.Style
	StyleClosed      lg.Style
	StyleWarning     lg.Style
	StyleHeading     lg.Style
	StyleTitle       lg.Style
	StyleLabel       lg.Style
	StyleHelp        lg.Style
	StyleFilter      lg.Style
	StyleDim         lg.Style
	styleSubtle      lg.Style
	StyleText        lg.Style
	StyleStackHeader lg.Style
	StyleStackArrow  lg.Style
	StyleGreen       lg.Style
	StyleRed         lg.Style
	StyleYellow      lg.Style
	StyleMagenta     lg.Style
	StyleDraft       lg.Style
	StyleMerged      lg.Style
	StyleAdd         lg.Style
	StyleDelete      lg.Style
	StyleDraftLbl    lg.Style
	styleDirty       lg.Style
	StyleDismiss     lg.Style
	StyleFilterTag   lg.Style
	StyleDefault     lg.Style
	StyleCheckDur    lg.Style
	styleHelpKeyDim  lg.Style
)

// Pre-rendered styled strings.
var (
	StyledOn  string
	StyledOff string
)

// Renderer holds shared dependencies for the application.
type Renderer struct {
	Theme         *theme.Theme `json:"-"`
	TerminalTheme string       `json:"-"`

	// entityAssigner hands out stable, distinct colors per entity key.
	entityAssigner *xpalette.Assigner

	// Grapheme is true when the terminal measures text in grapheme clusters
	// (mode 2027) rather than per-codepoint wcwidth, which makes VS16 emoji
	// sequences two cells wide instead of one.
	Grapheme bool `json:"-"`
}

// New creates a new prl with a background-adaptive theme. theme.Auto detects
// the terminal background (falling back to dark) and selects clib's matching
// preset; InitPalette aligns prl's own palette to the same background.
func New() *Renderer { return NewWithTheme("auto") }

func NewWithTheme(mode string) *Renderer {
	detected := theme.Auto()
	th := detected
	switch mode {
	case config.ThemeLight:
		th = theme.Light()
	case config.ThemeDark:
		th = theme.Dark()
	}
	InitPalette(th.Background == theme.BackgroundLight)

	entityPalette := xpalette.TrueColorDark()
	if th.Background == theme.BackgroundLight {
		entityPalette = xpalette.TrueColorLight()
	}
	return &Renderer{
		TerminalTheme:  detected.Background.String(),
		Theme:          th.With(theme.WithEnumStyle(theme.EnumStyleHighlightBoth)),
		entityAssigner: xpalette.NewAssigner(entityPalette...),
		Grapheme:       false,
	}
}

// RenderBold renders text in bold using the theme.
func (p *Renderer) RenderBold(s string) string { return p.Theme.Bold.Render(s) }

// RenderDim renders text in dim using the theme.
func (p *Renderer) RenderDim(s string) string { return p.Theme.Dim.Render(s) }

// EntityColors returns the entity color palette. It satisfies the
// primer/table.Theme interface consumed by the table renderer.
func (p *Renderer) EntityColors() []color.Color { return p.entityAssigner.Palette() }

// AssignEntityColor returns a stable, distinct color for the given key: distinct
// keys receive distinct colors until the palette is exhausted, and a key keeps
// its color for the session.
func (p *Renderer) AssignEntityColor(key string) color.Color {
	return p.entityAssigner.Assign(strings.ToLower(key))
}

// WithGraphemeWidth returns a copy that measures text in grapheme clusters.
// Rendering runs on background goroutines, so callers take a copy rather than
// flipping the flag under a render in flight.
func (p *Renderer) WithGraphemeWidth() *Renderer {
	clone := *p
	clone.Grapheme = true
	return &clone
}

// ForTerminal returns a prl that measures text the way the output terminal
// draws it. Outside the TUI nothing negotiates mode 2027, so what the emulator
// is known to do is the only signal available.
func (p *Renderer) ForTerminal(tty bool) *Renderer {
	if !tty || p.Grapheme || !emulator.SupportsGraphemes() {
		return p
	}
	return p.WithGraphemeWidth()
}

// AuthorStyle keeps author styling consistent between list and diff views.
func (p *Renderer) AuthorStyle(am AuthorModel) lg.Style {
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
func (p *Renderer) prMergeStyle(pr github.PullRequest) lg.Style {
	switch github.ResolveStatus(pr) {
	case github.ResolvedClosed:
		return *p.Theme.Red
	case github.ResolvedMerged:
		return *p.Theme.Magenta
	case github.ResolvedDraftCIFail:
		return StyleRed.Faint(true)
	case github.ResolvedDraft:
		return StyleDraft
	case github.ResolvedReady:
		return *p.Theme.BoldGreen
	case github.ResolvedCIPending:
		return *p.Theme.Yellow
	case github.ResolvedCIFailed:
		return p.Theme.Red.Bold(true)
	case github.ResolvedCIError:
		return p.Theme.Red.Italic(true)
	case github.ResolvedConversations:
		return lg.NewStyle().Foreground(ColorConversation)
	case github.ResolvedApprovedBlocked:
		return StyleWarning
	case github.ResolvedBlocked:
		return *p.Theme.Blue
	case github.ResolvedConflict:
		return StyleHeading
	case github.ResolvedBehind:
		return *p.Theme.Yellow
	case github.ResolvedUnknown:
		return *p.Theme.Dim
	}
	return *p.Theme.Blue
}

// renderMergeStatus returns a plain text label for the PR's CI/review status.
// Used in non-TTY output where colors are unavailable.
func (p *Renderer) renderMergeStatus(pr github.PullRequest) string {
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
	case github.MergeStatusBlocked,
		github.MergeStatusApprovedBlocked,
		github.MergeStatusConversations,
		github.MergeStatusConflict,
		github.MergeStatusBehind:
		return constant.ValueBlocked
	case github.MergeStatusUnknown:
		return constant.ValueUnknown
	}
	return ""
}

// InitPalette (re)builds the color palette, derived styles, and pre-rendered
// strings for the given background. When isLight is true, light-background
// variants are selected; otherwise the dark variants are used.
func InitPalette(isLight bool) {
	PaletteIsLight = isLight

	// lg.LightDark(isDark) returns a picker: ld(lightValue, darkValue).
	ld := lg.LightDark(!isLight)

	// Primary interactive palette.
	ColorAccent = ld(lg.Color("162"), lg.Color("198")) // deep/hot pink
	ColorSelectionBG = ld(lg.Color("#ddeaf9"), lg.Color("#18283e"))
	colorStackArrow = ld(lg.Color("#005aaa"), lg.Color("#59a5ef"))
	colorRef = ld(lg.Color("26"), lg.Color("117"))       // blue
	colorHighlight = ld(lg.Color("28"), lg.Color("118")) // green
	ColorOK = ld(lg.Color("29"), lg.Color("48"))         // sea/spring green
	ColorDanger = ld(lg.Color("160"), lg.Color("196"))   // red
	colorOff = ld(lg.Color("161"), lg.Color("197"))      // rose
	colorWarning = ld(lg.Color("130"), lg.Color("214"))  // amber
	colorHeading = ld(lg.Color("130"), lg.Color("208"))  // orange
	ColorTitle = ld(lg.Color("168"), lg.Color("218"))    // pink
	colorLabel = ld(lg.Color("133"), lg.Color("212"))    // orchid
	colorHelpText = ld(lg.Color("96"), lg.Color("175"))  // mauve
	ColorFilter = ld(lg.Color("130"), lg.Color("216"))   // peach
	colorDim = ld(lg.Color("245"), lg.Color("240"))      // dim gray
	colorSubtle = ld(lg.Color("247"), lg.Color("242"))   // gray
	ColorText = ld(lg.Color("235"), lg.Color("255"))     // normal text
	ColorReplyText = lg.Color("#400021")
	ColorToastHighlight = ld(ColorReplyText, ColorTitle)
	ColorBlack = lg.Color("#000000") // button text on colored bg
	ColorGitHubQueued = ld(lg.Color("#9a6700"), lg.Color("#d29922"))
	ColorGitHubOnEmphasis = lg.Color("#ffffff")
	ColorGitHubAccent = ld(lg.Color("#0969da"), lg.Color("#1f6feb"))
	ColorGitHubAttention = ld(lg.Color("#9a6700"), lg.Color("#9e6a03"))
	ColorGitHubClosed = ld(lg.Color("#cf222e"), lg.Color("#da3633"))
	ColorGitHubDone = ld(lg.Color("#8250df"), lg.Color("#8957e5"))
	ColorGitHubDraft = ld(lg.Color("#59636e"), lg.Color("#656c76"))
	ColorGitHubOpen = ld(lg.Color("#1f883d"), lg.Color("#238636"))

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
	ColorConversation = ld(lg.Color("#B44932"), lg.Color("#FF9178"))
	colorCheckDuration = ld(lg.Color("244"), lg.Color("245"))
	colorHelpKeyDim = ld(lg.Color("243"), lg.Color("248"))

	// Cursor-line highlight backgrounds: pale tints on light, dark tints on dark.
	ColorCursorLine = ld(lg.Color("#ffe1ee"), lg.Color("#280a1e"))
	CursorLineBG = ansi.NewStyle().BackgroundColor(ColorCursorLine).String()
	HoverBG = ansi.NewStyle().BackgroundColor(ColorSelectionBG).String()
	if isLight {
		CursorLineSelectedBG = "\x1b[48;2;225;245;230m"
	} else {
		CursorLineSelectedBG = "\x1b[48;2;10;30;15m"
	}

	// Derived styles.
	StyleAccent = lg.NewStyle().Foreground(ColorAccent)
	StyleRef = lg.NewStyle().Foreground(colorRef)
	StyleHighlight = lg.NewStyle().Foreground(colorHighlight)
	StyleOK = lg.NewStyle().Foreground(ColorOK)
	StyleDanger = lg.NewStyle().Foreground(ColorDanger)
	StyleClosed = lg.NewStyle().Foreground(colorOff)
	StyleWarning = lg.NewStyle().Foreground(colorWarning)
	StyleHeading = lg.NewStyle().Foreground(colorHeading)
	StyleTitle = lg.NewStyle().Foreground(ColorTitle)
	StyleLabel = lg.NewStyle().Foreground(colorLabel)
	StyleHelp = lg.NewStyle().Foreground(colorHelpText)
	StyleFilter = lg.NewStyle().Foreground(ColorFilter)
	StyleDim = lg.NewStyle().Foreground(colorDim)
	styleSubtle = lg.NewStyle().Foreground(colorSubtle)
	StyleText = lg.NewStyle().Foreground(ColorText)
	StyleStackHeader = lg.NewStyle().Faint(true)
	StyleStackArrow = lg.NewStyle().Foreground(colorStackArrow)
	StyleGreen = lg.NewStyle().Foreground(colorGreen)
	StyleRed = lg.NewStyle().Foreground(colorRed)
	StyleYellow = lg.NewStyle().Foreground(colorYellow)
	StyleMagenta = lg.NewStyle().Foreground(colorMagenta)
	StyleDraft = lg.NewStyle().Foreground(colorDraft)
	StyleMerged = lg.NewStyle().Foreground(colorMerged)
	StyleAdd = lg.NewStyle().Foreground(colorHighlight)
	StyleDelete = lg.NewStyle().Foreground(colorOff)
	StyleDraftLbl = lg.NewStyle().Foreground(colorDraftLabel)
	styleDirty = lg.NewStyle().Foreground(colorDirty)
	StyleDismiss = lg.NewStyle().Foreground(colorDismiss)
	StyleFilterTag = lg.NewStyle().Foreground(colorFilterTag)
	StyleDefault = lg.NewStyle().Foreground(colorDefault)
	StyleCheckDur = lg.NewStyle().Foreground(colorCheckDuration)
	styleHelpKeyDim = lg.NewStyle().Foreground(colorHelpKeyDim)

	// Pre-rendered styled strings.
	StyledOn = StyleHighlight.Render("on")
	StyledOff = StyleClosed.Render("off")
}

// init seeds the palette with the dark variant so package-level styles are
// always usable (e.g. in tests). New re-runs InitPalette once the terminal
// background is known.
//
//nolint:gochecknoinits // palette must be populated before any rendering.
func init() { InitPalette(false) }
