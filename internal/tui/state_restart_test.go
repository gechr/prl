package tui //nolint:testpackage // exercises unexported internals

import (
	"testing"

	"github.com/gechr/prl/internal/config"
	"github.com/stretchr/testify/require"
)

func TestDiffWordWrapSurvivesRestart(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	open := func(defaultWrap bool) tuiModel {
		t.Helper()
		m := nativeDiffModel(t, 100, config.TUIDiffConfig{WordWrap: new(defaultWrap)})
		state, err := config.LoadTUIState()
		require.NoError(t, err)
		config.ApplyTUIState(m.cfg, state)
		m.syncDiffView()
		return m
	}
	other := open(true)
	m := open(false)
	require.True(t, diffOptions(m.diffConfig()).NoWrap)
	m, _ = pressKey(t, m, "w")
	require.False(t, diffOptions(m.diffConfig()).NoWrap)
	state, err := config.LoadTUIState()
	require.NoError(t, err)
	other.cfg.TUI.Sort.Key = "updated"
	config.ApplyTUIState(other.cfg, state)
	require.Equal(t, "updated", other.cfg.TUI.Sort.Key)
	other.cfg.TUI.Sort.Key = "title"
	require.NoError(t, config.SaveTUIState(other.cfg))
	require.False(t, diffOptions(open(false).diffConfig()).NoWrap)
	m, _ = pressKey(t, m, "w")
	require.True(t, diffOptions(m.diffConfig()).NoWrap)
	m = open(true)
	require.True(t, diffOptions(m.diffConfig()).NoWrap)
	require.Equal(t, "title", m.cfg.TUI.Sort.Key)
}
