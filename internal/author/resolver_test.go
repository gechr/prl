package author_test

import (
	"os"
	"testing"

	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/plugin/plugintest"
	"github.com/stretchr/testify/require"
)

func TestAuthorResolverUsesBuiltInAliases(t *testing.T) {
	resolver := author.NewResolver(&config.Config{})
	require.Equal(t, "Copilot", resolver.Resolve(constant.CopilotReviewer))
}

func TestAuthorResolverConfigOverridesBuiltInAliases(t *testing.T) {
	resolver := author.NewResolver(&config.Config{
		Authors: map[string]string{
			constant.CopilotReviewer: "Custom Copilot",
		},
	})
	require.Equal(t, "Custom Copilot", resolver.Resolve(constant.CopilotReviewer))
}

func TestAuthorResolverFallsBackToConfigWhenPluginDiscoveryFails(t *testing.T) {
	dir := t.TempDir()
	plugintest.WriteExecutable(t, dir, "prl-plugin-alpha", `#!/bin/sh
exit 0
`)
	plugintest.WriteExecutable(t, dir, "prl-plugin-beta", `#!/bin/sh
exit 0
`)

	plugintest.ResetCache(t)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	resolver := author.NewResolver(&config.Config{
		Authors: map[string]string{
			"alice": "Alice Example",
		},
	})
	require.Equal(t, "Alice Example", resolver.Resolve("alice"))
}
