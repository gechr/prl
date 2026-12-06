package render

import (
	"fmt"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/config"
	xansi "github.com/gechr/x/ansi"
)

// ansiSpinnerClear erases the spinner line and restores the cursor. Composed
// from xansi primitives so the shared package owns the literals.
const ansiSpinnerClear = xansi.ClearLine + xansi.ShowCursor

var spinnerStyles = map[string]spinnerStyle{
	config.SpinnerDots: {
		glyphs:   []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
		interval: 80 * time.Millisecond, //nolint:mnd // spinner tick rate
	},
	config.SpinnerStars: {
		glyphs:   []string{"·", "✢", "✳", "✶", "✻", "✽"},
		interval: 150 * time.Millisecond, //nolint:mnd // spinner tick rate
	},
}

type Spinner struct {
	Frames   []string      `json:"-"`
	Interval time.Duration `json:"-"`
}

func NewSpinner(cfg config.SpinnerConfig) Spinner {
	style, ok := spinnerStyles[cfg.Style]
	if !ok {
		clog.Warn().
			Msgf("Invalid spinner '%s' defined in config - falling back to '%s'", cfg.Style, config.DefaultSpinner)
		style = spinnerStyles[config.DefaultSpinner]
	}

	colors := cfg.Colors
	if len(colors) == 0 {
		colors = defaultSpinnerColors()
	}

	frames := make([]string, len(style.glyphs))
	for i, glyph := range style.glyphs {
		c := colors[i%len(colors)]
		frames[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Render(glyph)
	}

	return Spinner{Frames: frames, Interval: style.interval}
}

// spinnerStyle defines the raw glyphs and tick rate for a spinner style.
type spinnerStyle struct {
	glyphs   []string
	interval time.Duration
}

// WithSpinner runs fn in a goroutine while displaying an inline spinner on a TTY.
// Returns fn's result. On non-TTY it just runs fn directly.
func WithSpinner[T any](tty bool, s Spinner, fn func(stop func()) T) T {
	if !tty {
		return fn(func() {})
	}

	stopReq := make(chan struct{})
	stopAck := make(chan struct{})
	done := make(chan T, 1)

	// Clear the spinner line before any clog write so output doesn't interleave.
	clog.AddHook(clog.HookBeforeWrite, func() { fmt.Print(ansiSpinnerClear) })
	defer clog.ClearHooks(clog.HookBeforeWrite)

	go func() {
		var once sync.Once
		stop := func() {
			once.Do(func() {
				stopReq <- struct{}{}
				<-stopAck
			})
		}
		done <- fn(stop)
	}()

	fmt.Print(xansi.HideCursor)
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()

	i := 0
	for {
		select {
		case result := <-done:
			fmt.Print(ansiSpinnerClear)
			return result
		case <-stopReq:
			fmt.Print(ansiSpinnerClear)
			stopAck <- struct{}{}
			return <-done
		case <-ticker.C:
			fmt.Print("\r" + s.Frames[i%len(s.Frames)])
			i++
		}
	}
}

// defaultSpinnerColors returns the default spinner colors for the active
// background.
func defaultSpinnerColors() []string {
	if PaletteIsLight {
		return config.DefaultSpinnerColorsLight
	}
	return config.DefaultSpinnerColorsDark
}
