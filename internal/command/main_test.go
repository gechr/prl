package command_test

import (
	"testing"

	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/command"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/testenv"
	"github.com/stretchr/testify/require"
)

func TestShouldDeferInitialWatchEnrichment(t *testing.T) {
	require.True(t, command.ShouldDeferInitialWatchEnrichment(&cli.CLI{}, true))
	require.False(t, command.ShouldDeferInitialWatchEnrichment(&cli.CLI{}, false))
	require.False(t, command.ShouldDeferInitialWatchEnrichment(&cli.CLI{Quick: true}, true))

	output := constant.OutputJSON
	require.False(t, command.ShouldDeferInitialWatchEnrichment(&cli.CLI{Output: &output}, true))

	require.False(
		t,
		command.ShouldDeferInitialWatchEnrichment(&cli.CLI{State: constant.ValueReady}, true),
	)
	require.False(
		t,
		command.ShouldDeferInitialWatchEnrichment(&cli.CLI{CI: github.CIStatusPending}, true),
	)
	require.False(t, command.ShouldDeferInitialWatchEnrichment(&cli.CLI{
		ClosedBy: cli.CSVFlag{Values: []string{"alice"}},
	}, true))
	require.False(t, command.ShouldDeferInitialWatchEnrichment(&cli.CLI{
		MergedBy: cli.CSVFlag{Values: []string{"alice"}},
	}, true))
}

func TestExitCodeCanceled(t *testing.T) {
	require.Zero(t, command.ExitCode(app.ErrCanceled))
}

func TestMain(m *testing.M) {
	testenv.Main(m)
}
