package command_test

import (
	"testing"
	"time"

	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/command"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/tui"
	"github.com/stretchr/testify/require"
)

func TestRateLimiterRespectsCooldownOverBaseInterval(t *testing.T) {
	previous := github.SharedRateLimiter
	github.SharedRateLimiter = github.NewRateLimiter()
	t.Cleanup(func() { github.SharedRateLimiter = previous })

	github.SharedRateLimiter.NoteRetryAfter(12 * time.Second)

	require.GreaterOrEqual(t, github.RefreshCooldownDelay(5*time.Second), 11*time.Second)
	require.GreaterOrEqual(t, cli.WatchInterval(0), 11*time.Second)
	require.GreaterOrEqual(t, tui.RefreshDelay(0, 0, nil), 11*time.Second)
}

func TestRefreshDelayRespectsInteractiveOverrideFloor(t *testing.T) {
	override := 10 * time.Second
	require.Equal(t, cli.WatchInterval(100), tui.InteractiveRefreshBaseDelay(100, &override))
	require.Equal(
		t,
		github.RefreshCooldownDelay(cli.WatchInterval(100)),
		tui.RefreshDelay(100, 0, &override),
	)
}

func TestRefreshDelayRespectsInteractiveOverrideWhenAboveFloor(t *testing.T) {
	override := 90 * time.Second
	require.Equal(t, override, tui.InteractiveRefreshBaseDelay(5, &override))
	require.Equal(t, github.RefreshCooldownDelay(override), tui.RefreshDelay(5, 0, &override))
}

func TestRefreshDelayDoesNotShrinkLargeOverrideOnIdle(t *testing.T) {
	override := 4 * time.Minute
	require.Equal(
		t,
		github.RefreshCooldownDelay(override),
		tui.RefreshDelay(5, cli.WatchIdleDecay, &override),
	)
}

func TestWatchRefreshBaseDelayRespectsOverrideFloor(t *testing.T) {
	override := 10 * time.Second
	require.Equal(t, cli.WatchInterval(100), command.WatchRefreshBaseDelay(100, &override))
}

func TestWatchRefreshBaseDelayUsesLargerOverride(t *testing.T) {
	override := 90 * time.Second
	require.Equal(
		t,
		github.RefreshCooldownDelay(override),
		command.WatchRefreshBaseDelay(5, &override),
	)
}
