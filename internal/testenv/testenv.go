package testenv

import (
	"os"
	"path/filepath"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/gechr/x/terminal/emulator"
)

// Main isolates a package's tests from the machine running them, then runs
// them and exits. Call it from each package's TestMain.
func Main(m *testing.M) {
	lipgloss.Writer.Profile = colorprofile.ANSI256
	// Tests isolate their files under a temporary HOME, but XDG directories
	// take precedence over it, and CI runners set them.
	for _, name := range []string{
		"XDG_CACHE_HOME",
		"XDG_CONFIG_HOME",
		"XDG_DATA_HOME",
		"XDG_STATE_HOME",
	} {
		_ = os.Unsetenv(name)
	}
	// Launcher detection reads the terminal running the tests, so start every
	// test with no terminal at all. Tests that need one set it themselves.
	for _, name := range emulator.EnvVars() {
		_ = os.Unsetenv(name)
	}
	// Default every test to a throwaway HOME, so one that forgets to isolate
	// itself (by applying filters, say) can never write the user's real state
	// or config. Tests that need their own HOME still set it.
	home, err := os.MkdirTemp("", "prl-test-home-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("HOME", home)
	// A test that presses o or alt+c (or clicks their help hints) must never
	// reach the real browser or clipboard, so shadow the launchers on PATH.
	bin, err := os.MkdirTemp("", "prl-test-bin-")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{
		"open", "xdg-open", "powershell.exe", "pbcopy", "pbpaste", "xclip", "xsel", "wl-copy",
	} {
		stub := filepath.Join(bin, name)
		//nolint:gosec // launcher stubs must be executable
		if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			panic(err)
		}
	}
	_ = os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	code := m.Run()
	_ = os.RemoveAll(bin)
	_ = os.RemoveAll(home)
	os.Exit(code)
}
