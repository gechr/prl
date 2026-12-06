package desktoptest

import (
	"os"
	"path/filepath"
	"testing"

	xos "github.com/gechr/x/os"
	"github.com/stretchr/testify/require"
)

func FakeWSLCommands(t *testing.T) (string, string) {
	t.Helper()
	if !xos.IsLinux() {
		t.Skip("WSL routing requires Linux")
	}
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	t.Setenv("WSL_INTEROP", "")
	t.Setenv("WT_SESSION", "")
	return StubCommands(t)
}

func StubCommands(t *testing.T) (string, string) {
	t.Helper()
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	inputFile := filepath.Join(t.TempDir(), "input")
	script := `#!/bin/sh
printf '%s\000' "$@" >> "$PRL_TEST_ARGS"
/bin/cat >> "$PRL_TEST_INPUT"
if [ "$PRL_TEST_FAIL" = 1 ]; then
  echo 'desktop action failed' >&2
  exit 7
fi
if [ "$PRL_TEST_FAIL" = silent ]; then
  exit 7
fi
`
	for _, name := range []string{"powershell.exe", "xdg-open", "open", "pbcopy"} {
		path := filepath.Join(binDir, name)
		err := os.WriteFile(path, []byte(script), 0o700) //nolint:gosec // stubs must be executable
		require.NoError(t, err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("PRL_TEST_ARGS", argsFile)
	t.Setenv("PRL_TEST_INPUT", inputFile)
	t.Setenv("PRL_TEST_FAIL", "")
	return argsFile, inputFile
}
