package tui //nolint:testpackage // exercises unexported internals

import (
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

func TestDiffWheelFilter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := tuiModel{view: tuiViewDiff, diffView: &reviewViewport{}}
		vertical := tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelDown}
		horizontal := tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelRight}
		pending := make(chan tea.Msg, 1)
		filter := diffWheelFilter(
			func(_ tea.Model, msg tea.Msg) tea.Msg { return msg },
			func(msg tea.Msg) { pending <- msg },
		)

		// A burst can report its horizontal tick before the first vertical tick.
		require.Nil(t, filter(model, horizontal))
		time.Sleep(diffWheelAxisWindow - time.Millisecond)
		synctest.Wait()
		require.Empty(t, pending)
		require.Equal(t, vertical, filter(model, vertical))
		require.Nil(t, filter(model, <-pending))

		// Ticks during a vertical scroll are dropped before scheduling a replay.
		require.Equal(t, vertical, filter(model, vertical))
		time.Sleep(diffWheelAxisWindow - time.Millisecond)
		require.Nil(t, filter(model, horizontal))
		time.Sleep(2 * diffWheelAxisWindow)
		synctest.Wait()
		require.Empty(t, pending)

		require.Nil(t, filter(model, horizontal))
		require.Equal(t, horizontal, filter(model, <-pending))

		require.Nil(t, filter(model, horizontal))
		model.diffView = &reviewViewport{}
		require.Nil(t, filter(model, <-pending))

		model.view = tuiViewDetail
		require.Equal(t, horizontal, filter(model, horizontal))
	})
}
