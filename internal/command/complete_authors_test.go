package command_test

import (
	"os"
	"testing"

	"github.com/gechr/prl/internal/command"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/plugin/plugintest"
	"github.com/stretchr/testify/require"
)

func TestCompleteAuthorsFallsBackToConfigWhenPluginDiscoveryFails(t *testing.T) {
	dir := t.TempDir()
	plugintest.WriteExecutable(t, dir, "prl-plugin-alpha", `#!/bin/sh
exit 0
`)
	plugintest.WriteExecutable(t, dir, "prl-plugin-beta", `#!/bin/sh
exit 0
`)

	plugintest.ResetCache(t)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	results := command.CompleteAuthors(&config.Config{
		Authors: map[string]string{
			"alice": "Alice Example",
		},
	})
	require.Equal(t, []string{
		"@me\tCurrent user",
		"all\tAll authors",
		"alice\tAlice Example",
	}, results)
}

func TestCompleteAuthorsIncludesConfigAuthorsAlongsidePluginResults(t *testing.T) {
	dir := t.TempDir()
	pluginPath := plugintest.WriteExecutable(
		t,
		dir,
		"prl-plugin-example",
		`#!/bin/sh
printf '@me\tCurrent user\nall\tAll authors\n'
`,
	)

	plugintest.ResetCache(t)

	results := command.CompleteAuthors(&config.Config{
		Plugin: pluginPath,
		Authors: map[string]string{
			"alice": "Alice Example",
		},
	})
	require.Equal(t, []string{
		"@me\tCurrent user",
		"all\tAll authors",
		"alice\tAlice Example",
	}, results)
}

func TestCompleteAuthorsAppendsBotSuffixForPluginProvidedBots(t *testing.T) {
	dir := t.TempDir()
	pluginPath := plugintest.WriteExecutable(
		t,
		dir,
		"prl-plugin-example",
		`#!/bin/sh
if [ "$1" = "complete" ] && [ "$2" = "users" ]; then
	printf 'dependabot\tDependabot\nalice\tAlice Example\n'
	exit 0
fi
if [ "$1" = "resolve" ] && [ "$2" = "bots" ]; then
	printf 'dependabot\n'
	exit 0
fi
exit 1
`,
	)

	plugintest.ResetCache(t)

	results := command.CompleteAuthors(&config.Config{Plugin: pluginPath})
	require.Equal(t, []string{
		"@me\tCurrent user",
		"all\tAll authors",
		"dependabot[bot]\tDependabot",
		"alice\tAlice Example",
	}, results)
}
