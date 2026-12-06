package main

import (
	"testing"

	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/testenv"
	"github.com/stretchr/testify/require"
)

func TestShouldDeferInitialWatchEnrichment(t *testing.T) {
	require.True(t, shouldDeferInitialWatchEnrichment(&cli.CLI{}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&cli.CLI{}, false))
	require.False(t, shouldDeferInitialWatchEnrichment(&cli.CLI{Quick: true}, true))

	output := constant.OutputJSON
	require.False(t, shouldDeferInitialWatchEnrichment(&cli.CLI{Output: &output}, true))

	require.False(t, shouldDeferInitialWatchEnrichment(&cli.CLI{State: constant.ValueReady}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&cli.CLI{CI: github.CIStatusPending}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&cli.CLI{
		ClosedBy: cli.CSVFlag{Values: []string{"alice"}},
	}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&cli.CLI{
		MergedBy: cli.CSVFlag{Values: []string{"alice"}},
	}, true))
}

func TestExitCodeCanceled(t *testing.T) {
	require.Zero(t, exitCode(app.ErrCanceled))
}

func TestMain(m *testing.M) {
	testenv.Main(m)
}
