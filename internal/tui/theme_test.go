package tui //nolint:testpackage // exercises unexported internals

import (
	"testing"

	"github.com/alecthomas/kong"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func TestThemeFlag(t *testing.T) {
	for _, tc := range []struct {
		args            []string
		diffTheme, want string
	}{
		{nil, "", "auto"},
		{[]string{"--theme", config.ThemeLight}, "", config.ThemeLight},
		{[]string{"--theme", config.ThemeDark}, config.ThemeLight, config.ThemeLight},
		{[]string{"--theme", "auto"}, config.ThemeDark, config.ThemeDark},
		{[]string{"--theme", config.ThemeDark}, "auto", config.ThemeLight},
	} {
		var c cli.CLI
		parser, err := kong.New(&c)
		require.NoError(t, err)
		_, err = parser.Parse(tc.args)
		require.NoError(t, err)
		m := tuiModel{
			cli: &c,
			p:   &render.Renderer{TerminalTheme: config.ThemeLight},
			cfg: &config.Config{
				TUI: config.TUIConfig{Diff: config.TUIDiffConfig{Theme: tc.diffTheme}},
			},
		}
		require.Equal(t, tc.want, m.diffConfig().Theme)
	}
}
