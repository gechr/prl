package main

import (
	"testing"
	"time"

	"github.com/gechr/prl/internal/github"
	"github.com/stretchr/testify/require"
)

func TestRateLimiterRespectsCooldownOverBaseInterval(t *testing.T) {
	previous := github.SharedRateLimiter
	github.SharedRateLimiter = github.NewRateLimiter()
	t.Cleanup(func() { github.SharedRateLimiter = previous })

	github.SharedRateLimiter.NoteRetryAfter(12 * time.Second)

	require.GreaterOrEqual(t, github.RefreshCooldownDelay(5*time.Second), 11*time.Second)
	require.GreaterOrEqual(t, watchInterval(0), 11*time.Second)
	require.GreaterOrEqual(t, refreshDelay(0, 0, nil), 11*time.Second)
}

func TestRefreshDelayRespectsInteractiveOverrideFloor(t *testing.T) {
	override := 10 * time.Second
	require.Equal(t, watchInterval(100), interactiveRefreshBaseDelay(100, &override))
	require.Equal(
		t,
		github.RefreshCooldownDelay(watchInterval(100)),
		refreshDelay(100, 0, &override),
	)
}

func TestRefreshDelayRespectsInteractiveOverrideWhenAboveFloor(t *testing.T) {
	override := 90 * time.Second
	require.Equal(t, override, interactiveRefreshBaseDelay(5, &override))
	require.Equal(t, github.RefreshCooldownDelay(override), refreshDelay(5, 0, &override))
}

func TestRefreshDelayDoesNotShrinkLargeOverrideOnIdle(t *testing.T) {
	override := 4 * time.Minute
	require.Equal(
		t,
		github.RefreshCooldownDelay(override),
		refreshDelay(5, watchIdleDecay, &override),
	)
}

func TestWatchRefreshBaseDelayRespectsOverrideFloor(t *testing.T) {
	override := 10 * time.Second
	require.Equal(t, watchInterval(100), watchRefreshBaseDelay(100, &override))
}

func TestWatchRefreshBaseDelayUsesLargerOverride(t *testing.T) {
	override := 90 * time.Second
	require.Equal(t, github.RefreshCooldownDelay(override), watchRefreshBaseDelay(5, &override))
}
