package command_test

import (
	"strings"
	"testing"

	clib "github.com/gechr/clib/cli/kong"
	"github.com/gechr/clib/complete"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/stretchr/testify/require"
)

func TestFishCompletionKeepsPluginOrderForAuthorFlag(t *testing.T) {
	var cli cli.CLI
	flags, err := clib.Reflect(&cli)
	require.NoError(t, err)

	gen := complete.NewGenerator("prl").FromFlags(flags)

	var buf strings.Builder
	err = gen.Print(&buf, "fish")
	require.NoError(t, err)

	lines := strings.Split(buf.String(), constant.Newline)
	require.Contains(
		t,
		lines,
		`complete -c prl -s a -l author -x -kra "(__prl_complete_author)" -d "Author"`,
	)
}
