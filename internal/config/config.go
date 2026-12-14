package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xos "github.com/gechr/x/os"
	"github.com/gechr/x/shell"
	xslices "github.com/gechr/x/slices"
	xstrings "github.com/gechr/x/strings"
	goyaml "github.com/goccy/go-yaml"
	goyamlast "github.com/goccy/go-yaml/ast"
	goyamlparser "github.com/goccy/go-yaml/parser"
	koanfyaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

const envPrefix = "PRL_"

// Configuration key constants.
const (
	keyAuthors               = "authors"
	keyDefaultAuthors        = "default.authors"
	keyDefaultBots           = "default.bots"
	keyDefaultColumns        = "default.columns"
	keyDefaultLimit          = "default.limit"
	keyDefaultMatch          = "default.match"
	keyDefaultMergeMethod    = "default.merge_method"
	keyDefaultOwners         = "default.owners"
	keyDefaultOutput         = "default.output"
	keyDefaultReverse        = "default.reverse"
	keyDefaultSort           = "default.sort"
	keyDefaultState          = "default.state"
	keyEventStreams          = "features.event_streams"
	keyIcons                 = "icons"
	keyPlugin                = "plugin"
	keyIgnoredOwners         = "ignored_owners"
	keyTeamAliases           = "team_aliases"
	keyTeams                 = "teams"
	keySpinnerStyle          = "spinner.style"
	keySpinnerColors         = "spinner.colors"
	keyTUIAnimationsEnabled  = "tui.animations.enabled"
	keyTUIAutoRefresh        = "tui.refresh.enabled"
	keyTUIReviewDefaultEff   = "tui.review.default.effort"
	keyTUIReviewDefaultModel = "tui.review.default.model"
	keyTUIReviewDefaultProv  = "tui.review.default.provider"
	keyTUIReviewClaudePrompt = "tui.review.providers.claude.prompt"
	keyTUIReviewCodexPrompt  = "tui.review.providers.codex.prompt"
	keyTUIReviewGeminiPrompt = "tui.review.providers.gemini.prompt"
	keyTUIFilterArchived     = "tui.filters.archived"
	keyTUIFilterBots         = "tui.filters.bots"
	keyTUIFilterCI           = "tui.filters.ci"
	keyTUIFilterDraft        = "tui.filters.draft"
	keyTUIFilterReview       = "tui.filters.review"
	keyTUIFilterState        = "tui.filters.state"
	keyTUIScreenRepair       = "tui.screen_repair"
	keyTUIStacksEnabled      = "tui.stacks.enabled"
	keyTUISortKey            = "tui.sort.key"
	keyTUISortOrder          = "tui.sort.order"
	keyVCS                   = "vcs"
)

var DefaultYAML = func() string {
	const promptBlockIndent = 10

	return fmt.Sprintf(`# prl configuration
# See: prl --help

# Default query parameters applied when the corresponding flag is not set.
default:
  # Default authors to search for.
  # Use "%[1]s" for the authenticated user, or specify GitHub usernames.
  # Examples:
  #   authors: ["%[1]s"]
  #   authors: ["octocat", "hubot"]
  authors:
    - "%[1]s"

  # Whether to include PRs from bot accounts (e.g. dependabot, renovate).
  bots: true

  # Table columns to show, in order. Leave empty for the built-in set
  # (index, title, ref, created, updated), which also adds author when the
  # results span multiple authors.
  # Options: index, ref, repo, owner, number, title, labels, author, state,
  #          review, created, updated, url
  # Example:
  #   columns: [index, title, ref, author, updated]
  columns: []

  # Maximum number of results to return.
  limit: %[2]d

  # Restrict text search to a specific field.
  # Options: title, body, comments
  match: title

  # Merge method used for auto-merge.
  # Options: squash, merge, rebase
  merge_method: squash

  # Limit searches to specific GitHub owners (organizations or users).
  # Examples:
  #   owners: ["my-org"]
  #   owners: ["org-a", "org-b"]
  owners: []

  # Output format for results.
  # Options: table, url, bullet, json, repo
  output: %[3]s

  # Show oldest results first (at the top).
  reverse: false

  # Sort order for results.
  # Options: name, created, updated
  sort: %[4]s

  # Filter by PR state.
  # Options: open, closed, merged, all
  state: %[5]s

features:
  # Refresh watched PRs on GitHub Event Streams notifications (requires Event Streams preview access).
  event_streams: false

# TUI (interactive browse) settings.
#
# Note: these are starting defaults that you manage. Interactive changes made
# in the TUI (toggling auto-refresh, sorting columns, applying filters) are not
# written back here - they're persisted to the state file under
# $XDG_STATE_HOME/prl/state.yaml (default ~/.local/state/prl/state.yaml), which
# mirrors this tui: subtree and takes precedence over it. This keeps your
# version-controlled config stable while remembering your last session.
tui:
  diff:
    # Auto uses split when the diff pane has enough columns, unified otherwise.
    layout: auto
    split_min_width: 160
    word_wrap: true # Set false to clip long lines at the edge of each pane.
    line_numbers: true
    review_comments: true # Read and write inline review conversations in the diff.
    # Inherits --theme when omitted. Set auto to follow the terminal background.
    # theme: auto
    dark:
      syntax_theme: github-dark
      added_bg: "#173322"
      removed_bg: "#3c1e21"
    light:
      syntax_theme: github
      added_bg: "#e4f0e7"
      removed_bg: "#f9e4e6"

  animations:
    # Animate toasts, PR navigation, and jumps to file headers and review threads.
    enabled: true

  refresh:
    # Periodically refresh the PR list. Event streams are configured separately.
    enabled: true

  review:
    # Optional: limit or reorder the available review providers.
    # enabled: [claude, codex, gemini]
    default:
      # Default AI review provider and model.
      # Providers: claude, codex, gemini
      provider: claude
      model: opus
      effort: high

    providers:
      claude:
        # Optional overrides for the available model/effort choices.
        # If omitted, prl uses the built-in Claude review options.
        # models: [sonnet, opus, fable]
        # efforts: [low, medium, high, xhigh, max, auto]
        # Default prompt for Claude AI review.
        # Available placeholders:
        #   %[10]s
        prompt: |
%[9]s

      codex:
        # Optional overrides for the available model/effort choices.
        # If omitted, prl uses the built-in Codex review options.
        # models: [gpt-6.3-astra, gpt-6.2-sol, gpt-6.2-astra, gpt-6.1-terra, gpt-6.1-sol, gpt-6-astra, gpt-6-sol, gpt-6-luna, gpt-5.6-luna]
        # efforts: [low, medium, high, xhigh, max, ultra]
        # Built-in efforts include ultra except on gpt-6-luna and gpt-5.6-luna.
        # Only gpt-6.3-astra also supports persistent.
        # Default prompt for Codex AI review.
        # Available placeholders:
        #   %[10]s
        prompt: |
%[11]s

      gemini:
        # Optional overrides for the available model/effort choices.
        # If omitted, prl uses the built-in Gemini review options.
        # models: [gemini-4-neon, gemini-4-carbon, gemini-4-hydrogen, gemini-3.7-flash, gemini-3.6-flash, gemini-3.1-pro]
        # efforts: [low, high] # Applies to all configured models.
        # The built-in choices also include medium for Flash, Carbon, Neon, and Hydrogen,
        # and xhigh for Neon and Hydrogen.
        # Default prompt for Gemini AI review.
        # Available placeholders:
        #   %[10]s
        prompt: |
%[12]s

  # Default filter overrides for TUI mode. The filter menu (Shift+O) writes the
  # active filters to the state file; values here seed the first session.
  # filters:
  #   state: merged
  #   draft: false
  #   bots: false

  # Named filters that f cycles through in the TUI (F steps back). The name is
  # what the TUI shows, in the optional color (a name such as blue, a hex
  # value or an ANSI number). Filters combine terms as in GitHub search: terms
  # separated by spaces, commas or AND must all match, OR matches either side
  # and binds more loosely than AND, and parentheses group, as in
  # (mine AND draft) OR approved. Prefix a term or group with ! or - to negate
  # it (quote a filter that starts with !). The optional when condition uses
  # the same syntax with search terms only (scope:self); f skips the preset
  # while it is false.
  # Terms: mine, draft, approved (by you), approvable, mergeable, ready,
  #        conflict, broken (failing CI or merge conflicts),
  #        blocked (not a draft, and broken, changes requested or still blocked after approval),
  #        outdated (not a draft, and behind the base),
  #        scope:self (the search lists only your PRs, as with the default
  #        authors: ["@me"]; never with other authors or any --team),
  #        ci:<success|failure|pending>,
  #        review:<required|approved|changes_requested|none>
  # If omitted, prl uses these presets:
  # presets:
  #   filters:
  #     - name: Needs your review
  #       filter: approvable
  #       when: "!scope:self"
  #       color: blue
  #     - name: Waiting for CI
  #       filter: >-
  #         scope:self !draft ci:pending OR
  #         !mine !draft !approved !review:approved ci:pending
  #       color: "208"
  #     - name: Approved by you
  #       filter: approved !mine
  #       when: "!scope:self"
  #       color: green
  #     - name: Mergeable
  #       filter: mergeable
  #       color: magenta
  #     - name: Outdated
  #       filter: outdated
  #       color: yellow
  #     - name: Blocked
  #       filter: blocked
  #       color: red

  # Time filter immediately right of the PR preset (t/T cycles ranges). It starts
  # at All Time and combines with the status preset. Override the timestamp field
  # (updated or created) and replace the default ranges below. All Time is
  # always available. max_age uses gechr/x/human.ParseDuration (1w, 1w2d, etc.).
  # A month is 30 days, a year is 365 days. The selection is saved in state.
  # presets:
  #   time:
  #     field: updated
  #     filters:
  #       - name: 10 minutes
  #         max_age: 10m
  #       - name: 1 hour
  #         max_age: 1h
  #       - name: 1 day
  #         max_age: 1d
  #       - name: 1 week
  #         max_age: 1w
  #       - name: 1 month
  #         max_age: 30d
  #       - name: 1 year
  #         max_age: 1y
  # Use tui.filters.time to seed a selection by name before state is saved.

  # Group stacked PRs into hierarchies. Shift+O changes this for later sessions.
  stacks:
    enabled: true

  sort:
    # Default sort column and direction. Clicking column headers in the TUI
    # writes the active sort to the state file; values here seed the first
    # session.
    # key: title
    # order: asc

# Icon style used throughout output.
# Options: auto, unicode, nerd
# auto uses nerd icons in kitty, Ghostty and WezTerm; otherwise it uses unicode.
# Set NERD_FONTS to true or false to override auto.
icons: %[13]s

# VCS used for --clone.
# Options: git, jj
vcs: %[6]s

# Spinner displayed while fetching data.
spinner:
  # Animation style.
  # Options: dots, stars
  style: %[7]s

  # Colors for spinner frames (256-color palette).
  # Each frame cycles through these colors in order.
  colors: [%[8]s]

# Plugin binary for completions and resolution.
# If set, prl invokes this binary for --author/--team/-R/--topic completions
# and for resolving --team to GitHub usernames.
# If omitted, prl auto-discovers any prl-plugin-* binary on PATH.
# Example: plugin: acme
plugin: ""

# Owners to exclude from results.
# Example: ignored_owners: ["archived-org", "old-org"]
ignored_owners: []

# Map GitHub usernames to display names for prettier output.
# Example:
#   authors:
#     octocat: Mona Lisa
#     hubot: Hubot Bot
authors: {}

# Map team names to lists of GitHub usernames for --team resolution.
# Example:
#   teams:
#     ops: [alice, bob, charlie]
#     frontend: [dave, eve]
teams: {}

# Short aliases for team slugs, usable with --team.
# Example:
#   team_aliases:
#     fe: my-org/frontend
#     be: my-org/backend
team_aliases: {}
`,
		constant.ValueAtMe,
		constant.DefaultLimit,
		constant.ValueTable,
		constant.ValueName,
		constant.ValueOpen,
		constant.VCSGit,
		DefaultSpinner,
		`"`+strings.Join(DefaultSpinnerColorsDark, `", "`)+`"`,
		indentBlock(defaultReviewPromptTemplate(ReviewProviderClaude), promptBlockIndent),
		"`{prNumber}`, `{repo}`, `{owner}`, `{ownerWithRepo}`, `{prURL}`, `{prRef}`, `{title}`",
		indentBlock(defaultReviewPromptTemplate(ReviewProviderCodex), promptBlockIndent),
		indentBlock(defaultReviewPromptTemplate(ReviewProviderGemini), promptBlockIndent),
		constant.ValueAuto,
	)
}()

// Config holds all prl configuration.
type Config struct {
	// Defaults
	Default Defaults `koanf:"default"`

	Features FeaturesConfig `koanf:"features"`

	// Icon settings
	Icons string `koanf:"icons"`

	// Clone settings
	VCS string `koanf:"vcs"`

	// Spinner style
	Spinner SpinnerConfig `koanf:"spinner"`

	// TUI settings
	TUI TUIConfig `koanf:"tui"`

	// Plugin binary for completions and resolution (name or path).
	// If empty, prl auto-discovers prl-plugin-* on PATH.
	Plugin string `koanf:"plugin"`

	// Owner exclusion
	IgnoredOwners []string `koanf:"ignored_owners"`

	// Team aliases
	TeamAliases map[string]string `koanf:"team_aliases"`

	// Teams maps team names to lists of GitHub usernames.
	Teams map[string][]string `koanf:"teams"`

	// Author display names (github_username -> Display Name)
	Authors map[string]string `koanf:"authors"`

	// reviewExplicit marks the review defaults pinned by the user rather than
	// filled in from the hardcoded defaults; koanf never touches it.
	reviewExplicit reviewDefaultsExplicit
}

// ResolveTeamAlias resolves a team alias to its full name.
func (c *Config) ResolveTeamAlias(team string) string {
	lower := strings.ToLower(team)
	if full, ok := c.TeamAliases[lower]; ok {
		return full
	}
	return team
}

// Defaults holds default values that can be overridden by CLI flags.
type Defaults struct {
	Authors     []string `koanf:"authors"`
	Bots        bool     `koanf:"bots"`
	Columns     []string `koanf:"columns"`
	Limit       int      `koanf:"limit"`
	Match       string   `koanf:"match"`
	MergeMethod string   `koanf:"merge_method"`
	Owners      []string `koanf:"owners"`
	Output      string   `koanf:"output"`
	Reverse     bool     `koanf:"reverse"`
	Sort        string   `koanf:"sort"`
	State       string   `koanf:"state"`
}

type FeaturesConfig struct {
	EventStreams bool `koanf:"event_streams"`
}

// SpinnerConfig holds spinner style configuration.
type SpinnerConfig struct {
	Style  string   `koanf:"style"`
	Colors []string `koanf:"colors"`
}

// TUIAutoRefreshConfig holds auto-refresh settings.
type TUIAutoRefreshConfig struct {
	Enabled bool `koanf:"enabled" yaml:"enabled"`
}

// TUISortConfig holds sort settings persisted between TUI runs.
type TUISortConfig struct {
	Key   string `json:"key"   koanf:"key"   yaml:"key"`
	Order string `json:"order" koanf:"order" yaml:"order"`
}

// TUIFiltersConfig holds persisted filter overrides for TUI mode. The yaml tags
// allow the same type to be marshalled into the state file as a mirror of the
// config's tui.filters subtree (booleans as bools, "no filter" as null).
type TUIFiltersConfig struct {
	State    string `json:"state"    koanf:"state"    yaml:"state"`
	Draft    *bool  `json:"draft"    koanf:"draft"    yaml:"draft"`
	Bots     *bool  `json:"bots"     koanf:"bots"     yaml:"bots"`
	Archived *bool  `json:"archived" koanf:"archived" yaml:"archived"`
	CI       string `json:"ci"       koanf:"ci"       yaml:"ci"`
	Review   string `json:"review"   koanf:"review"   yaml:"review"`
	// Preset is the name of the active preset from tui.presets.filters.
	Preset string `json:"preset" koanf:"preset" yaml:"preset,omitempty"`
	Time   string `json:"time"   koanf:"time"   yaml:"time,omitempty"`
}

type TUIReviewProviderConfig struct {
	Prompt  string   `koanf:"prompt"`
	Models  []string `koanf:"models"`
	Efforts []string `koanf:"efforts"`
}

type TUIReviewProvidersConfig struct {
	Claude TUIReviewProviderConfig `koanf:"claude"`
	Codex  TUIReviewProviderConfig `koanf:"codex"`
	Gemini TUIReviewProviderConfig `koanf:"gemini"`
}

type TUIReviewDefaultConfig struct {
	Provider string `koanf:"provider" yaml:"provider"`
	Model    string `koanf:"model"    yaml:"model"`
	Effort   string `koanf:"effort"   yaml:"effort"`
}

// reviewDefaultsExplicit records which tui.review.default keys the user set in
// the config file or environment, so persisted TUI state never overrides an
// explicit choice.
type reviewDefaultsExplicit struct {
	provider bool
	model    bool
	effort   bool
}

type TUIReviewConfig struct {
	Default   TUIReviewDefaultConfig   `koanf:"default"`
	Enabled   []string                 `koanf:"enabled"`
	Providers TUIReviewProvidersConfig `koanf:"providers"`
}

func (c TUIReviewConfig) providerConfig(provider ReviewProvider) TUIReviewProviderConfig {
	switch provider {
	case ReviewProviderCodex:
		return c.Providers.Codex
	case ReviewProviderGemini:
		return c.Providers.Gemini
	case ReviewProviderClaude, ReviewProviderUnknown:
		return c.Providers.Claude
	}
	return c.Providers.Claude
}

// TUIStacksConfig holds stacked PR display settings.
type TUIStacksConfig struct {
	Enabled bool `koanf:"enabled" yaml:"enabled"`
}

// TUIAnimationsConfig controls navigation and toast animations.
type TUIAnimationsConfig struct {
	Enabled bool `koanf:"enabled"`
}

// TUIConfig holds TUI-specific configuration.
type TUIConfig struct {
	Diff         TUIDiffConfig        `koanf:"diff"`
	Animations   TUIAnimationsConfig  `koanf:"animations"`
	AutoRefresh  TUIAutoRefreshConfig `koanf:"refresh"`
	Review       TUIReviewConfig      `koanf:"review"`
	Filters      TUIFiltersConfig     `koanf:"filters"`
	Presets      TUIPresetsConfig     `koanf:"presets"`
	Sort         TUISortConfig        `koanf:"sort"`
	ScreenRepair bool                 `koanf:"screen_repair"`
	Stacks       TUIStacksConfig      `koanf:"stacks"`
	FoldedStacks []string             `koanf:"folded_stacks"`
}

func Path() (string, error) {
	dir, err := shell.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "prl", "config.yaml"), nil
}

// Load loads configuration with the following priority:
// 1. Hardcoded defaults
// 2. YAML file at ~/.config/prl/config.yaml (optional)
// 3. PRL_* env vars
func Load() (*Config, error) {
	k := koanf.New(".")

	// userK holds only the file and env layers, so a key's presence there
	// means the user pinned it rather than inherited the hardcoded default.
	userK := koanf.New(".")

	// 1. Hardcoded defaults
	if err := k.Load(confmap.Provider(defaultConfig(), "."), nil); err != nil {
		return nil, fmt.Errorf("loading defaults: %w", err)
	}

	// 2. YAML config file (optional)
	if cp, cpErr := Path(); cpErr != nil {
		clog.Debug().Err(cpErr).Msg("Failed to determine config path")
	} else if ok, _ := xos.Exists(cp); ok {
		if err := k.Load(file.Provider(cp), koanfyaml.Parser()); err != nil {
			return nil, fmt.Errorf("loading config file %s: %w", cp, err)
		}
		if err := userK.Load(file.Provider(cp), koanfyaml.Parser()); err != nil {
			return nil, fmt.Errorf("loading config file %s: %w", cp, err)
		}
	}

	// 3. PRL_* env vars
	envProvider := env.Provider(envPrefix, ".", func(s string) string {
		return strings.ToLower(strings.TrimPrefix(s, envPrefix))
	})
	if err := k.Load(envProvider, nil); err != nil {
		return nil, fmt.Errorf("loading environment variables: %w", err)
	}
	if err := userK.Load(envProvider, nil); err != nil {
		return nil, fmt.Errorf("loading environment variables: %w", err)
	}
	if strings.EqualFold(k.String(keyDefaultOutput), "slack") {
		clog.Warn().Msg(
			"default.output=slack has been removed; using \"table\" (use `--send` to post via plugin)",
		)
		if err := k.Set(keyDefaultOutput, constant.ValueTable); err != nil {
			return nil, fmt.Errorf("migrating default.output: %w", err)
		}
	}

	var cfg Config
	if err := k.Unmarshal("", &cfg); err != nil {
		return nil, fmt.Errorf("unmarshalling config: %w", err)
	}
	cfg.reviewExplicit = reviewDefaultsExplicit{
		provider: userK.Exists(keyTUIReviewDefaultProv),
		model:    userK.Exists(keyTUIReviewDefaultModel),
		effort:   userK.Exists(keyTUIReviewDefaultEff),
	}

	// Validate defaults
	if cfg.Default.Limit <= 0 {
		return nil, fmt.Errorf("default.limit must be > 0, got %d", cfg.Default.Limit)
	}
	if _, ok := ParseOutputFormat(cfg.Default.Output); !ok {
		return nil, fmt.Errorf("invalid default.output %q", cfg.Default.Output)
	}
	if _, ok := github.ParseSortField(cfg.Default.Sort); !ok {
		return nil, fmt.Errorf("invalid default.sort %q", cfg.Default.Sort)
	}
	if _, ok := github.ParseState(cfg.Default.State); !ok {
		return nil, fmt.Errorf("invalid default.state %q", cfg.Default.State)
	}
	cfg.Default.Columns = NormalizeColumns(cfg.Default.Columns)
	for _, col := range cfg.Default.Columns {
		if !knownColumn(col) {
			return nil, fmt.Errorf("invalid default.columns entry %q", col)
		}
	}
	if cfg.Default.Match != "" {
		switch cfg.Default.Match {
		case constant.ColTitle, constant.KeyBody, "comments":
		default:
			return nil, fmt.Errorf(
				"invalid default.match %q (expected title, body, or comments)",
				cfg.Default.Match,
			)
		}
	}

	if err := cfg.TUI.Diff.validate(); err != nil {
		return nil, err
	}

	// Validate tui.filters.*
	if cfg.TUI.Filters.State != "" {
		if _, ok := github.ParseState(cfg.TUI.Filters.State); !ok {
			return nil, fmt.Errorf("invalid tui.filters.state %q", cfg.TUI.Filters.State)
		}
	}
	if err := validatePresets(cfg.TUI.Presets.Filters); err != nil {
		return nil, err
	}
	if err := validateTimePresets(cfg.TUI.Presets.Time); err != nil {
		return nil, err
	}
	if cfg.TUI.Filters.CI != "" {
		if _, ok := github.ParseCIFilter(cfg.TUI.Filters.CI); !ok {
			return nil, fmt.Errorf("invalid tui.filters.ci %q", cfg.TUI.Filters.CI)
		}
	}
	if cfg.TUI.Filters.Review != "" {
		cfg.TUI.Filters.Review = NormalizeReviewFilterValue(cfg.TUI.Filters.Review)
		switch cfg.TUI.Filters.Review {
		case constant.ReviewFilterNone,
			constant.ReviewFilterRequired,
			constant.ReviewFilterSelfRequired,
			constant.ReviewFilterApproved,
			constant.ReviewFilterChanges:
		default:
			return nil, fmt.Errorf("invalid tui.filters.review %q", cfg.TUI.Filters.Review)
		}
	}
	if len(cfg.TUI.Review.Enabled) > 0 {
		normalized := make([]string, 0, len(cfg.TUI.Review.Enabled))
		for _, raw := range cfg.TUI.Review.Enabled {
			provider := NormalizeReviewProvider(raw)
			if provider == ReviewProviderUnknown {
				return nil, fmt.Errorf("invalid tui.review.enabled provider %q", raw)
			}
			normalized = append(normalized, string(provider))
		}
		cfg.TUI.Review.Enabled = xslices.Unique(normalized)
	}
	provider := NormalizeReviewProvider(cfg.TUI.Review.Default.Provider)
	if provider == ReviewProviderUnknown {
		return nil, fmt.Errorf(
			"invalid tui.review.default.provider %q",
			cfg.TUI.Review.Default.Provider,
		)
	}
	if !IsChoiceValue(ReviewProviderChoices(&cfg), string(provider)) &&
		cfg.TUI.Review.Default.Provider == string(DefaultReviewProvider) {
		provider = ConfiguredReviewProvider(&cfg)
	}
	if !IsChoiceValue(ReviewProviderChoices(&cfg), string(provider)) {
		return nil, fmt.Errorf(
			"invalid tui.review.default.provider %q",
			cfg.TUI.Review.Default.Provider,
		)
	}
	cfg.TUI.Review.Default.Provider = string(provider)

	for _, provider := range []ReviewProvider{
		ReviewProviderClaude,
		ReviewProviderCodex,
		ReviewProviderGemini,
	} {
		pc := cfg.TUI.Review.providerConfig(provider)
		if len(pc.Models) == 1 && pc.Models[0] == "" {
			pc.Models = nil
		}
		if len(pc.Efforts) == 1 && pc.Efforts[0] == "" {
			pc.Efforts = nil
		}
		switch provider {
		case ReviewProviderClaude:
			cfg.TUI.Review.Providers.Claude.Models = pc.Models
			cfg.TUI.Review.Providers.Claude.Efforts = pc.Efforts
		case ReviewProviderCodex:
			cfg.TUI.Review.Providers.Codex.Models = pc.Models
			cfg.TUI.Review.Providers.Codex.Efforts = pc.Efforts
		case ReviewProviderGemini:
			cfg.TUI.Review.Providers.Gemini.Models = pc.Models
			cfg.TUI.Review.Providers.Gemini.Efforts = pc.Efforts
		case ReviewProviderUnknown:
			// The provider list above excludes unknown values.
		}
	}

	model := upgradeReviewModel(&cfg, provider, cfg.TUI.Review.Default.Model)
	if model == "" {
		model = DefaultReviewModel(&cfg, provider)
	}
	if !IsValidReviewModel(&cfg, provider, model) &&
		model == DefaultReviewModel(nil, DefaultReviewProvider) {
		model = DefaultReviewModel(&cfg, provider)
	}
	if !IsValidReviewModel(&cfg, provider, model) {
		return nil, fmt.Errorf(
			"invalid tui.review.default.model %q for provider %q",
			cfg.TUI.Review.Default.Model,
			provider,
		)
	}
	cfg.TUI.Review.Default.Model = model

	effort := cfg.TUI.Review.Default.Effort
	if effort == "" {
		effort = DefaultReviewEffort(&cfg, provider, model)
	}
	if effort != "" && !IsValidReviewEffort(&cfg, provider, model, effort) &&
		effort == DefaultReviewEffort(
			nil,
			DefaultReviewProvider,
			DefaultReviewModel(nil, DefaultReviewProvider),
		) {
		effort = DefaultReviewEffort(&cfg, provider, model)
	}
	if effort != "" && !IsValidReviewEffort(&cfg, provider, model, effort) {
		return nil, fmt.Errorf(
			"invalid tui.review.default.effort %q for provider %q model %q",
			cfg.TUI.Review.Default.Effort,
			provider,
			model,
		)
	}
	cfg.TUI.Review.Default.Effort = effort

	if err := validateReviewPromptTemplate(cfg.TUI.Review.Providers.Claude.Prompt); err != nil {
		return nil, fmt.Errorf("invalid tui.review.providers.claude.prompt: %w", err)
	}
	if err := validateReviewPromptTemplate(cfg.TUI.Review.Providers.Codex.Prompt); err != nil {
		return nil, fmt.Errorf("invalid tui.review.providers.codex.prompt: %w", err)
	}
	if err := validateReviewPromptTemplate(cfg.TUI.Review.Providers.Gemini.Prompt); err != nil {
		return nil, fmt.Errorf("invalid tui.review.providers.gemini.prompt: %w", err)
	}

	// Validate icons and VCS
	iconMode, ok := ParseIconMode(cfg.Icons)
	if !ok {
		return nil, fmt.Errorf(
			"invalid icons %q (expected %q, %q, or %q)",
			cfg.Icons,
			constant.ValueAuto,
			valueUnicode,
			valueNerd,
		)
	}
	cfg.Icons = iconMode.String()

	switch strings.ToLower(cfg.VCS) {
	case constant.VCSGit, constant.VCSJJ:
		cfg.VCS = strings.ToLower(cfg.VCS)
	default:
		return nil, fmt.Errorf(
			"invalid vcs %q (expected %q or %q)",
			cfg.VCS,
			constant.VCSGit,
			constant.VCSJJ,
		)
	}

	return &cfg, nil
}

func Init() error {
	cp, err := Path()
	if err != nil {
		return fmt.Errorf("determining config path: %w", err)
	}

	if ok, _ := xos.Exists(cp); ok {
		clog.Warn().Path("path", cp).Msg("Config already exists")
		return app.ErrOK
	}

	if err := os.MkdirAll(
		filepath.Dir(cp),
		0o755,
	); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}

	if err := os.WriteFile(cp, []byte(DefaultYAML), 0o600); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}

	clog.Success().Path("path", cp).Msg("Initialized default config")
	return nil
}

func defaultConfig() map[string]any {
	return map[string]any{
		keyAuthors:            map[string]string{},
		keyIcons:              constant.ValueAuto,
		keyVCS:                constant.VCSGit,
		keyDefaultAuthors:     []string{constant.ValueAtMe},
		keyDefaultBots:        true,
		keyDefaultColumns:     []string{},
		keyDefaultLimit:       constant.DefaultLimit,
		keyDefaultMatch:       constant.ColTitle,
		keyDefaultMergeMethod: "squash",
		keyDefaultOwners:      []string{},
		keyDefaultOutput:      constant.ValueTable,
		keyDefaultReverse:     false,
		keyDefaultSort:        constant.ValueName,
		keyDefaultState:       constant.ValueOpen,
		keyEventStreams:       false,
		keyPlugin:             "",
		keyIgnoredOwners:      []string{},
		keyTeamAliases:        map[string]string{},
		keyTeams:              map[string][]string{},
		keySpinnerStyle:       DefaultSpinner,
		keyTUIAutoRefresh:     true,
		keyTUIReviewDefaultEff: DefaultReviewEffort(
			nil,
			DefaultReviewProvider,
			DefaultReviewModel(nil, DefaultReviewProvider),
		),
		keyTUIReviewDefaultProv:  string(DefaultReviewProvider),
		keyTUIReviewDefaultModel: DefaultReviewModel(nil, DefaultReviewProvider),
		keyTUIReviewClaudePrompt: defaultReviewPromptTemplate(ReviewProviderClaude),
		keyTUIReviewCodexPrompt:  defaultReviewPromptTemplate(ReviewProviderCodex),
		keyTUIReviewGeminiPrompt: defaultReviewPromptTemplate(ReviewProviderGemini),
		keyTUIAnimationsEnabled:  true,
		keyTUIScreenRepair:       false,
		keyTUIFilterArchived:     nil,
		keyTUIFilterBots:         nil,
		keyTUIFilterCI:           "",
		keyTUIFilterDraft:        nil,
		keyTUIFilterReview:       "",
		keyTUIFilterState:        "",
		keyTUIStacksEnabled:      true,
		keyTUISortKey:            "",
		keyTUISortOrder:          "",
		// Empty so buildSpinner can pick the background-adaptive default.
		keySpinnerColors: []string{},
	}
}

// saveConfigKey reads the config file, sets a dotted key (e.g. "tui.refresh.enabled")
// to the given value, and writes it back preserving comments and formatting.
func saveConfigKey(key string, value any) error {
	cp, err := Path()
	if err != nil {
		return err
	}

	// Resolve symlinks so we write to the actual file.
	if resolved, evalErr := filepath.EvalSymlinks(cp); evalErr == nil {
		cp = resolved
	}

	// Read existing file, or start empty.
	data, err := os.ReadFile(cp)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reading config: %w", err)
	}

	// Parse into an AST to preserve comments/formatting.
	f, err := goyamlparser.ParseBytes(data, goyamlparser.ParseComments)
	if err != nil {
		return fmt.Errorf("parsing config: %w", err)
	}

	// Build the path from the dotted key.
	path, pathErr := goyaml.PathString("$." + key)
	if pathErr != nil {
		return fmt.Errorf("building path: %w", pathErr)
	}
	// Try to read the existing value - if it fails, the key doesn't exist yet.
	_, readErr := path.ReadNode(f)
	if readErr == nil {
		// Key exists - replace in-place.
		replacement, marshalErr := marshalYAMLValue(value)
		if marshalErr != nil {
			return fmt.Errorf("marshalling key %s: %w", key, marshalErr)
		}
		if replaceErr := path.ReplaceWithReader(
			f,
			strings.NewReader(replacement),
		); replaceErr != nil {
			return fmt.Errorf("replacing key %s: %w", key, replaceErr)
		}

		//nolint:gosec // config file, not sensitive
		return os.WriteFile(cp, []byte(xstrings.EnsureTrailingNewline(f.String())), 0o644)
	}

	if merged := mergeIntoAncestor(f, key, value); merged {
		//nolint:gosec // config file, not sensitive
		return os.WriteFile(cp, []byte(xstrings.EnsureTrailingNewline(f.String())), 0o644)
	}

	// No ancestor found - append as a new top-level section.
	parts := strings.Split(key, ".")
	nested := make(map[string]any)
	cur := nested
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p] = value
		} else {
			next := make(map[string]any)
			cur[p] = next
			cur = next
		}
	}
	section, mErr := goyaml.Marshal(nested)
	if mErr != nil {
		return fmt.Errorf("marshalling new key: %w", mErr)
	}
	base := strings.TrimRight(f.String(), constant.Newline)
	sectionBody := strings.TrimRight(string(section), constant.Newline)
	out := sectionBody
	if base != "" {
		out = base + constant.Newline + constant.Newline + sectionBody
	}

	//nolint:gosec // config file, not sensitive
	return os.WriteFile(cp, []byte(xstrings.EnsureTrailingNewline(out)), 0o644)
}

func marshalYAMLValue(value any) (string, error) {
	encoded, err := goyaml.Marshal(value)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(encoded), constant.Newline), nil
}

func indentBlock(content string, indent int) string {
	return xstrings.Indent(content, strings.Repeat(" ", indent))
}

// mergeIntoAncestor finds the top-level ancestor of a dotted key in the YAML
// AST, unmarshals it, deep-sets the missing suffix, re-marshals only that
// top-level subtree, and splices it back into the AST. Other sections retain
// their comments and formatting.
func mergeIntoAncestor(f *goyamlast.File, key string, value any) bool {
	parts := strings.Split(key, ".")
	if len(parts) < 2 { //nolint:mnd // need at least key + one ancestor
		return false
	}

	ancestorPath, pErr := goyaml.PathString("$." + parts[0])
	if pErr != nil {
		return false
	}
	original, aErr := ancestorPath.FilterFile(f)
	if aErr != nil {
		return false
	}

	// Top-level ancestor exists. Unmarshal the full document, set the target
	// key, extract the top-level ancestor's subtree, and replace only that node.
	var docMap map[string]any
	if uErr := goyaml.Unmarshal([]byte(f.String()), &docMap); uErr != nil {
		return false
	}
	if docMap == nil {
		docMap = make(map[string]any)
	}

	// Deep-set the full dotted path into the decoded document.
	cur := docMap
	for i, seg := range parts {
		if i == len(parts)-1 {
			cur[seg] = value
		} else {
			if next, ok := cur[seg].(map[string]any); ok {
				cur = next
			} else {
				next := make(map[string]any)
				cur[seg] = next
				cur = next
			}
		}
	}

	ancestorMap, ok := docMap[parts[0]].(map[string]any)
	if !ok {
		return false
	}

	updated, mErr := goyaml.Marshal(map[string]any{parts[0]: ancestorMap})
	if mErr != nil {
		return false
	}
	// Parse the complete section so its children already have the correct indentation.
	// ReplaceWithReader shifts columns using the first child's colon, which can move
	// shorter keys before column one when the first child's name changes.
	section, err := goyamlparser.ParseBytes(updated, 0)
	if err != nil {
		return false
	}
	replacement, err := ancestorPath.FilterFile(section)
	if err != nil {
		return false
	}
	for _, n := range goyamlast.FilterFile(goyamlast.MappingValueType, f) {
		if entry, ok := n.(*goyamlast.MappingValueNode); ok && entry.Value == original {
			entry.Value = replacement
			return true
		}
	}
	return false
}
