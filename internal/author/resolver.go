package author

import (
	"maps"
	"strings"

	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/plugin"
)

var defaultAuthorAliases = map[string]string{
	strings.ToLower(constant.CopilotReviewer): "Copilot",
}

// Resolver resolves GitHub usernames to display names.
type Resolver struct {
	Names       map[string]string `json:"-"` // lowercased username -> display name
	activeNames map[string]bool   // tracks which names came from helper (active users)
}

// NewResolver creates an Resolver from config authors and optional plugin.
func NewResolver(cfg *config.Config) *Resolver {
	if cfg == nil {
		cfg = &config.Config{}
	}

	r := &Resolver{
		Names:       make(map[string]string),
		activeNames: make(map[string]bool),
	}

	maps.Copy(r.Names, defaultAuthorAliases)

	// Load config authors (lower priority)
	for username, displayName := range cfg.Authors {
		r.Names[strings.ToLower(username)] = displayName
	}

	// Load plugin names (higher priority, marks as active)
	r.loadPluginNames(cfg)

	return r
}

// Resolve returns the display name for a GitHub username.
func (r *Resolver) Resolve(username string) string {
	if name, ok := r.Names[strings.ToLower(username)]; ok && name != "" {
		return name
	}
	return username
}

// IsActive returns true if the name came from the helper (active user).
// When no helper is available, all known authors are considered active.
func (r *Resolver) IsActive(username string) bool {
	if len(r.activeNames) == 0 {
		// No helper - can't distinguish active from departed
		return true
	}
	return r.activeNames[strings.ToLower(username)]
}

// IsKnown returns true if the username has a display name mapping.
func (r *Resolver) IsKnown(username string) bool {
	_, ok := r.Names[strings.ToLower(username)]
	return ok
}

// loadPluginNames loads author names from the plugin binary.
func (r *Resolver) loadPluginNames(cfg *config.Config) {
	plug, err := plugin.Discover(cfg)
	if err != nil {
		clog.Debug().Err(err).Msg("Skipping plugin author names")
		return
	}
	results, err := plug.Resolve("authors", "")
	if err != nil {
		clog.Debug().Err(err).Msg("Skipping plugin author names")
		return
	}
	if results == nil {
		return
	}

	for _, line := range results {
		val, name, hasSep := strings.Cut(line, "\t")
		if val == "" {
			continue
		}
		lower := strings.ToLower(val)
		if hasSep && name != "" {
			r.Names[lower] = name
		}
		r.activeNames[lower] = true
	}
}

// IsBot returns true if the username is a known bot reviewer.
func IsBot(username string) bool {
	return strings.EqualFold(username, constant.CopilotReviewer)
}
