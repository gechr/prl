package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/gechr/clog"
	xos "github.com/gechr/x/os"
	"github.com/gechr/x/shell"
	goyaml "github.com/goccy/go-yaml"
	"github.com/gofrs/flock"
)

const tuiStateFileMode = 0o644

// TUI state is mutable runtime state that prl rewrites as the user interacts
// with the interactive browser (toggling auto-refresh, sorting columns, and
// applying filters). Unlike config, which the user authors and version
// controls, this state churns constantly, so it lives in the XDG state
// directory rather than ~/.config/prl/config.yaml.
//
// The state file mirrors the equivalent config keys exactly - same nesting,
// same key names, same value shapes - so the two are copy-paste compatible.
// State takes precedence over config: config provides first-run defaults,
// state records the settings the user last chose in the TUI.

// TUIState is the persisted subset of TUIConfig, reusing the config types so
// the state file is a structural mirror of the config's `tui:` subtree.
type TUIState struct {
	Diff         tuiDiffState          `yaml:"diff,omitempty"`
	Filters      *TUIFiltersConfig     `yaml:"filters,omitempty"`
	Refresh      *TUIAutoRefreshConfig `yaml:"refresh,omitempty"`
	Review       *tuiReviewState       `yaml:"review,omitempty"`
	Sort         *TUISortConfig        `yaml:"sort,omitempty"`
	Stacks       *TUIStacksConfig      `yaml:"stacks,omitempty"`
	FoldedStacks []string              `yaml:"folded_stacks,omitempty"`
}

type tuiDiffState struct {
	WordWrap *bool `yaml:"word_wrap,omitempty"`
}

// tuiReviewState nests the remembered review defaults under `review.default`,
// mirroring the config's `tui.review.default` subtree.
type tuiReviewState struct {
	Default TUIReviewDefaultConfig `yaml:"default"`
}

// stateDocument is the on-disk shape of the state file: the persisted TUI
// settings nested under a top-level `tui:` key, identical to config.
type stateDocument struct {
	TUI TUIState `yaml:"tui"`
}

// LoadTUIState reads persisted TUI state. A missing file is not an error and
// returns a nil state, meaning "use config defaults".
func LoadTUIState() (*TUIState, error) {
	sp, err := statePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(sp)
	if err != nil {
		if os.IsNotExist(err) {
			// No state file yet: not an error, just "use config defaults".
			return nil, nil //nolint:nilnil // nil state is the documented "absent" signal
		}
		return nil, fmt.Errorf("reading state %s: %w", sp, err)
	}
	var doc stateDocument
	if err := goyaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing state %s: %w", sp, err)
	}
	return &doc.TUI, nil
}

// SaveTUIState saves the config-backed TUI settings, including cleared filters.
func SaveTUIState(cfg *Config) error {
	return UpdateTUIState(func(st *TUIState) {
		st.Filters = &cfg.TUI.Filters
		st.Refresh = &cfg.TUI.AutoRefresh
		st.Review = &tuiReviewState{Default: cfg.TUI.Review.Default}
		st.Sort = &cfg.TUI.Sort
		st.Stacks = &cfg.TUI.Stacks
		st.FoldedStacks = cfg.TUI.FoldedStacks
	})
}

// UpdateTUIState applies update to the latest saved state while holding the
// file lock.
func UpdateTUIState(update func(*TUIState)) error {
	sp, err := statePath()
	if err != nil {
		return err
	}
	if mkErr := os.MkdirAll(filepath.Dir(sp), 0o755); mkErr != nil {
		return fmt.Errorf("creating state directory: %w", mkErr)
	}
	lock := flock.New(sp + ".lock")
	if lockErr := lock.Lock(); lockErr != nil {
		return lockErr
	}
	defer lock.Close()

	var doc stateDocument
	previous, err := LoadTUIState()
	if err != nil {
		if _, ok := errors.AsType[*os.PathError](err); ok {
			return err
		}
		clog.Warn().Msg("Rebuilding invalid TUI state")
	}
	if previous != nil {
		doc.TUI = *previous
	}
	update(&doc.TUI)
	data, err := goyaml.Marshal(doc)
	if err != nil {
		return fmt.Errorf("marshalling state: %w", err)
	}
	return xos.AtomicWrite(sp, data, tuiStateFileMode)
}

// ApplyTUIState overlays persisted state onto cfg.TUI. The whole persisted
// subtree is authoritative when present, so the user's last interactive choices
// take precedence over config defaults - except the review defaults, where an
// explicit tui.review.default key in the config always wins.
func ApplyTUIState(cfg *Config, st *TUIState) {
	if st == nil {
		return
	}
	if st.Diff.WordWrap != nil {
		cfg.TUI.Diff.WordWrap = st.Diff.WordWrap
	}
	if st.Filters != nil {
		cfg.TUI.Filters = *st.Filters
	}
	if st.Refresh != nil {
		cfg.TUI.AutoRefresh = *st.Refresh
	}
	if st.Sort != nil {
		cfg.TUI.Sort = *st.Sort
	}
	if st.Stacks != nil {
		cfg.TUI.Stacks = *st.Stacks
		cfg.TUI.FoldedStacks = slices.Clone(st.FoldedStacks)
	}
	if st.Review != nil {
		applyReviewState(cfg, st.Review.Default)
	}
}

// WarnStateSaveErr logs a non-fatal state persistence failure.
func WarnStateSaveErr(err error, what string) {
	clog.Warn().Err(err).Msgf("Failed to persist %s", what)
}

// statePath returns the path to the TUI state file, honouring XDG_STATE_HOME.
func statePath() (string, error) {
	dir, err := shell.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "prl", "state.yaml"), nil
}

// applyReviewState restores the last-chosen review provider/model/effort for
// the keys the config doesn't pin. The remembered model and effort belong to
// the remembered provider, so they only apply when that provider is the one
// the dialog will open with; stale or invalid values fall back to defaults
// through the configuredReview* normalizers at use time.
func applyReviewState(cfg *Config, saved TUIReviewDefaultConfig) {
	if !cfg.reviewExplicit.provider && saved.Provider != "" {
		if p := NormalizeReviewProvider(saved.Provider); p != ReviewProviderUnknown &&
			IsChoiceValue(ReviewProviderChoices(cfg), string(p)) {
			cfg.TUI.Review.Default.Provider = string(p)
		}
	}
	if saved.Provider != string(ConfiguredReviewProvider(cfg)) {
		return
	}
	if !cfg.reviewExplicit.model && saved.Model != "" {
		cfg.TUI.Review.Default.Model = saved.Model
	}
	if !cfg.reviewExplicit.effort && saved.Effort != "" {
		cfg.TUI.Review.Default.Effort = saved.Effort
	}
}
