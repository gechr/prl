package main

import (
	"testing"

	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/stretchr/testify/require"
)

func TestShouldDeferInitialWatchEnrichment(t *testing.T) {
	require.True(t, shouldDeferInitialWatchEnrichment(&CLI{}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&CLI{}, false))
	require.False(t, shouldDeferInitialWatchEnrichment(&CLI{Quick: true}, true))

	output := constant.OutputJSON
	require.False(t, shouldDeferInitialWatchEnrichment(&CLI{Output: &output}, true))

	require.False(t, shouldDeferInitialWatchEnrichment(&CLI{State: constant.ValueReady}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&CLI{CI: github.CIStatusPending}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&CLI{
		ClosedBy: CSVFlag{Values: []string{"alice"}},
	}, true))
	require.False(t, shouldDeferInitialWatchEnrichment(&CLI{
		MergedBy: CSVFlag{Values: []string{"alice"}},
	}, true))
}

func TestExitCodeCanceled(t *testing.T) {
	require.Zero(t, exitCode(app.ErrCanceled))
}
