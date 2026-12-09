package config

import (
	"fmt"
	"image/color"
	"regexp"
	"strconv"
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xslices "github.com/gechr/x/slices"
)

// Preset filter terms.
const (
	presetTermApproved   = "approved"
	presetTermApprovable = "approvable"
	presetTermBlocked    = "blocked"
	presetTermBroken     = "broken"
	presetTermConflict   = "conflict"
	presetTermDraft      = "draft"
	presetTermMergeable  = "mergeable"
	presetTermMine       = "mine"
	presetTermOutdated   = "outdated"
	presetTermReady      = "ready"
	presetPrefixCI       = "ci:"
	presetPrefixReview   = "review:"
	presetPrefixScope    = "scope:"
	presetScopeSelf      = "self"
	PresetNotSelf        = "!" + presetPrefixScope + presetScopeSelf
	presetAnd            = "AND"
	presetOr             = "OR"
)

const (
	NoPresetLabel = "All PRs"
)

// defaultPresets apply when the config sets no tui.presets.filters.
var defaultPresets = []TUIPresetConfig{
	// Nobody can approve their own PRs, so these two can never match when the
	// search lists only yours.
	{Name: "Needs your review", Filter: presetTermApprovable, Color: "blue", When: PresetNotSelf},
	{
		Name:   "Waiting for CI",
		Filter: "scope:self !draft ci:pending OR !mine !draft !approved !review:approved ci:pending",
		Color:  "208",
	},
	{Name: "Approved by you", Filter: "approved !mine", Color: "green", When: PresetNotSelf},
	{Name: "Mergeable", Filter: presetTermMergeable, Color: "magenta"},
	{Name: "Outdated", Filter: presetTermOutdated, Color: "yellow"},
	{Name: "Blocked", Filter: presetTermBlocked, Color: "red"},
}

// presetColorNames maps colour names to the terminal's ANSI palette, so they
// follow the user's theme.
var presetColorNames = map[string]string{
	"black":   "0",
	"red":     "1",
	"green":   "2",
	"yellow":  "3",
	"blue":    "4",
	"magenta": "5",
	"cyan":    "6",
	"white":   "7",
	"gray":    "8",
	"grey":    "8",
}

var hexColorPattern = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// TUIPresetsConfig holds the TUI's presets.
type TUIPresetsConfig struct {
	// Filters are the named filters the f key cycles through.
	Filters []TUIPresetConfig    `koanf:"filters" yaml:"filters"`
	Time    TUITimePresetsConfig `koanf:"time"    yaml:"time"`
}

// TUIPresetConfig is a named filter that the TUI's f key cycles through.
type TUIPresetConfig struct {
	Name   string `koanf:"name"   yaml:"name"`
	Filter string `koanf:"filter" yaml:"filter"`
	// Color tints the name in the TUI: a name (green, blue, ...), a hex
	// value (#1f6feb) or an ANSI number (0-255).
	Color string `koanf:"color" yaml:"color,omitempty"`
	// When limits the preset to searches matching a condition built from
	// search terms such as scope:self; the f key skips it otherwise.
	When string `koanf:"when" yaml:"when,omitempty"`
}

// PresetFilter is a parsed preset filter.
type PresetFilter func(pr github.PullRequest, c PresetContext) bool

// Matches reports whether pr satisfies the filter.
func (f PresetFilter) Matches(pr github.PullRequest, c PresetContext) bool {
	return f(pr, c)
}

type presetParser struct {
	tokens []string
	pos    int
	term   func(name string) (PresetFilter, error)
}

func (p *presetParser) peek() string {
	if p.pos < len(p.tokens) {
		return p.tokens[p.pos]
	}
	return ""
}

// or parses AND expressions separated by OR.
func (p *presetParser) or() (PresetFilter, error) {
	left, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.peek() == presetOr {
		p.pos++
		right, err := p.and()
		if err != nil {
			return nil, err
		}
		l := left
		left = func(pr github.PullRequest, c PresetContext) bool { return l(pr, c) || right(pr, c) }
	}
	return left, nil
}

// and parses operands joined by AND or by juxtaposition.
func (p *presetParser) and() (PresetFilter, error) {
	left, err := p.operand()
	if err != nil {
		return nil, err
	}
	for {
		switch p.peek() {
		case "", presetOr, ")":
			return left, nil
		case presetAnd:
			p.pos++
		}
		right, err := p.operand()
		if err != nil {
			return nil, err
		}
		l := left
		left = func(pr github.PullRequest, c PresetContext) bool { return l(pr, c) && right(pr, c) }
	}
}

// group parses the rest of a parenthesised expression, after its "(".
func (p *presetParser) group() (PresetFilter, error) {
	filter, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.peek() != ")" {
		return nil, fmt.Errorf("unclosed %q", "(")
	}
	p.pos++
	return filter, nil
}

// operand parses a term or a parenthesised expression, either one optionally
// negated.
func (p *presetParser) operand() (PresetFilter, error) {
	token := p.peek()
	switch token {
	case "":
		return nil, fmt.Errorf("missing term after %q", p.tokens[p.pos-1])
	case presetAnd, presetOr:
		return nil, fmt.Errorf("missing term before %q", token)
	case ")":
		return nil, fmt.Errorf("unexpected %q", token)
	}
	p.pos++
	name := strings.TrimLeft(token, "!-")
	negate := name != token
	var filter PresetFilter
	var err error
	if token == "(" || name == "" && negate && p.peek() == "(" {
		if token != "(" {
			p.pos++
		}
		filter, err = p.group()
	} else {
		filter, err = p.term(strings.ToLower(name))
	}
	if err != nil {
		return nil, err
	}
	if negate {
		inner := filter
		filter = func(pr github.PullRequest, c PresetContext) bool { return !inner(pr, c) }
	}
	return filter, nil
}

// PresetContext describes a PR's relationship to the viewer and the search.
type PresetContext struct {
	Own       bool `json:"-"` // the viewer authored the PR
	SelfScope bool `json:"-"` // the search lists only the viewer's PRs
}

// ParsePresetFilter parses a boolean expression of terms, as in GitHub search.
// Terms separated by spaces, commas or AND must all match; OR binds more
// loosely than AND; parentheses group; a leading "!" or "-" negates a term or
// group. Terms:
//
//	mine, draft, approved (by you), approvable, mergeable, ready, conflict,
//	broken (failing CI or merge conflicts), blocked (open, not a draft, and
//	broken, changes requested or still blocked after approval), outdated (not a
//	draft, and behind a base branch that requires it to be up to date),
//	scope:self (the search lists only your PRs), ci:<success|failure|pending>,
//	review:<required|approved|changes_requested|none>
func ParsePresetFilter(s string) (PresetFilter, error) {
	return parsePresetExpr(s, presetTermMatcher)
}

// PresetFilterByName returns the parsed filter for a named preset.
func PresetFilterByName(cfg *Config, name string) (PresetFilter, bool) {
	preset, ok := PresetByName(cfg, name)
	if !ok {
		return nil, false
	}
	filter, err := ParsePresetFilter(preset.Filter)
	return filter, err == nil
}

func PresetByName(cfg *Config, name string) (TUIPresetConfig, bool) {
	if name == "" {
		return TUIPresetConfig{}, false
	}
	for _, preset := range configuredPresets(cfg) {
		if preset.Name == name {
			return preset, true
		}
	}
	return TUIPresetConfig{}, false
}

// ParsePresetColor parses a preset colour; an empty value means none.
func ParsePresetColor(s string) (color.Color, error) {
	value := strings.ToLower(strings.TrimSpace(s))
	if value == "" {
		return nil, nil //nolint:nilnil // nil colour is the documented "no colour"
	}
	if ansi, ok := presetColorNames[value]; ok {
		return lg.Color(ansi), nil
	}
	if hexColorPattern.MatchString(value) {
		return lg.Color(value), nil
	}
	if n, err := strconv.Atoi(value); err == nil && n >= 0 && n <= 255 {
		return lg.Color(value), nil
	}
	return nil, fmt.Errorf("unknown colour %q", s)
}

// AvailablePresets returns the presets whose when condition holds for the
// search, in cycle order.
func AvailablePresets(cfg *Config, selfScope bool) []TUIPresetConfig {
	return xslices.Filter(configuredPresets(cfg), func(p TUIPresetConfig) bool {
		return PresetAvailable(p, selfScope)
	})
}

func PresetAvailable(preset TUIPresetConfig, selfScope bool) bool {
	if preset.When == "" {
		return true
	}
	when, err := parsePresetCondition(preset.When)
	return err == nil && when(github.PullRequest{}, PresetContext{SelfScope: selfScope})
}

// parsePresetCondition parses a preset's when condition: the same syntax as a
// filter, limited to terms about the search rather than a PR (scope:self).
func parsePresetCondition(s string) (PresetFilter, error) {
	return parsePresetExpr(s, func(name string) (PresetFilter, error) {
		value, ok := strings.CutPrefix(name, presetPrefixScope)
		if !ok {
			return nil, fmt.Errorf(
				"%q is not a search term; use %s",
				name,
				presetPrefixScope+presetScopeSelf,
			)
		}
		return presetScopeMatcher(value)
	})
}

func parsePresetExpr(s string, term func(name string) (PresetFilter, error)) (PresetFilter, error) {
	p := presetParser{tokens: tokenizePresetFilter(s), term: term}
	if len(p.tokens) == 0 {
		return nil, fmt.Errorf("empty filter")
	}
	filter, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.tokens) {
		return nil, fmt.Errorf("unexpected %q", p.tokens[p.pos])
	}
	return filter, nil
}

// tokenizePresetFilter splits on spaces and commas, and makes each parenthesis
// its own token.
func tokenizePresetFilter(s string) []string {
	var tokens []string
	var token strings.Builder
	flush := func() {
		if token.Len() > 0 {
			tokens = append(tokens, token.String())
			token.Reset()
		}
	}
	for _, r := range s {
		switch r {
		case ' ', ',', '\t', '\n':
			flush()
		case '(', ')':
			flush()
			tokens = append(tokens, string(r))
		default:
			token.WriteRune(r)
		}
	}
	flush()
	return tokens
}

func presetTermMatcher(name string) (PresetFilter, error) {
	switch name {
	case presetTermMine:
		return func(_ github.PullRequest, c PresetContext) bool { return c.Own }, nil
	case presetTermDraft:
		return func(pr github.PullRequest, _ PresetContext) bool { return pr.IsDraft }, nil
	case presetTermApproved:
		return func(pr github.PullRequest, _ PresetContext) bool { return github.IsViewerApproved(pr) }, nil
	case presetTermApprovable:
		// Awaiting review from someone else, not already approved by you,
		// and CI passing.
		return func(pr github.PullRequest, c PresetContext) bool {
			return !c.Own && !github.IsViewerApproved(pr) && github.NeedsReview(pr) &&
				github.MatchesCI(pr, github.CISuccess)
		}, nil
	case presetTermMergeable:
		// Open, not a draft, approved, CI passing and no conflicts.
		return func(pr github.PullRequest, _ PresetContext) bool {
			return !pr.IsDraft && strings.EqualFold(pr.State, constant.ValueOpen) &&
				pr.MergeStatus == github.MergeStatusReady
		}, nil
	case presetTermConflict:
		return func(pr github.PullRequest, _ PresetContext) bool { return pr.MergeStatus == github.MergeStatusConflict }, nil
	case presetTermBroken:
		// Something the author must fix: failing CI or merge conflicts.
		return func(pr github.PullRequest, _ PresetContext) bool {
			return github.MatchesCI(pr, github.CIFailure) ||
				pr.MergeStatus == github.MergeStatusConflict
		}, nil
	case presetTermBlocked:
		// Open, not a draft, and unmergeable until someone acts, as opposed to
		// waiting on review or running CI.
		return func(pr github.PullRequest, _ PresetContext) bool {
			return !pr.IsDraft && strings.EqualFold(pr.State, constant.ValueOpen) &&
				(github.MatchesCI(pr, github.CIFailure) ||
					pr.MergeStatus == github.MergeStatusConflict ||
					pr.MergeStatus == github.MergeStatusApprovedBlocked ||
					pr.MergeStatus == github.MergeStatusConversations ||
					github.ReviewStatus(pr) == constant.ReviewFilterChanges)
		}, nil
	case presetTermOutdated:
		return func(pr github.PullRequest, _ PresetContext) bool {
			return !pr.IsDraft && strings.EqualFold(pr.State, constant.ValueOpen) && pr.Behind
		}, nil
	case presetTermReady:
		return func(pr github.PullRequest, _ PresetContext) bool { return pr.MergeStatus == github.MergeStatusReady }, nil
	}
	if value, ok := strings.CutPrefix(name, presetPrefixScope); ok {
		return presetScopeMatcher(value)
	}
	if value, ok := strings.CutPrefix(name, presetPrefixCI); ok {
		ci, valid := github.ParseCIStatus(value)
		if !valid {
			return nil, fmt.Errorf("unknown CI status %q", value)
		}
		return func(pr github.PullRequest, _ PresetContext) bool { return github.MatchesCI(pr, ci) }, nil
	}
	if value, ok := strings.CutPrefix(name, presetPrefixReview); ok {
		review := NormalizeReviewFilterValue(value)
		switch review {
		case constant.ReviewFilterRequired, constant.ReviewFilterApproved,
			constant.ReviewFilterChanges, constant.ReviewFilterNone:
		default:
			return nil, fmt.Errorf("unknown review decision %q", value)
		}
		return func(pr github.PullRequest, _ PresetContext) bool { return github.ReviewStatus(pr) == review }, nil
	}
	return nil, fmt.Errorf("unknown term %q", name)
}

// configuredPresets returns the presets in cycle order.
func configuredPresets(cfg *Config) []TUIPresetConfig {
	if cfg == nil || len(cfg.TUI.Presets.Filters) == 0 {
		return defaultPresets
	}
	return cfg.TUI.Presets.Filters
}

// validatePresets checks configured presets for names and parseable filters.
func validatePresets(presets []TUIPresetConfig) error {
	seen := make(map[string]bool, len(presets))
	for i, preset := range presets {
		if strings.TrimSpace(preset.Name) == "" {
			return fmt.Errorf("tui.presets.filters[%d]: name is required", i)
		}
		if preset.Name == NoPresetLabel {
			return fmt.Errorf("tui.presets.filters: reserved name %q", preset.Name)
		}
		if seen[preset.Name] {
			return fmt.Errorf("tui.presets.filters: duplicate name %q", preset.Name)
		}
		seen[preset.Name] = true
		if _, err := ParsePresetFilter(preset.Filter); err != nil {
			return fmt.Errorf("tui.presets.filters %q: %w", preset.Name, err)
		}
		if preset.When != "" {
			if _, err := parsePresetCondition(preset.When); err != nil {
				return fmt.Errorf("tui.presets.filters %q: when: %w", preset.Name, err)
			}
		}
		if _, err := ParsePresetColor(preset.Color); err != nil {
			return fmt.Errorf("tui.presets.filters %q: %w", preset.Name, err)
		}
	}
	return nil
}

func presetScopeMatcher(value string) (PresetFilter, error) {
	if value != presetScopeSelf {
		return nil, fmt.Errorf("unknown scope %q", value)
	}
	return func(_ github.PullRequest, c PresetContext) bool { return c.SelfScope }, nil
}
