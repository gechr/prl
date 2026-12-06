package plugintest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gechr/prl/internal/plugin"
	"github.com/stretchr/testify/require"
)

func ResetCache(t *testing.T) {
	t.Helper()

	plugin.ResetCache()
	t.Cleanup(plugin.ResetCache)
}

func WriteExecutable(t *testing.T, dir, name, contents string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	err := os.WriteFile(path, []byte(contents), 0o755) //nolint:gosec // plugins must be executable
	require.NoError(t, err)
	return path
}
