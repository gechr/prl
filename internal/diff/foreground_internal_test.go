package diff

import (
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v3"
	"github.com/stretchr/testify/require"
)

func TestForegroundTransitions(t *testing.T) {
	entries := make(chroma.StyleEntries)
	entries[chroma.Name] = "#ff0000"
	entries[chroma.Operator] = "#ff0000"
	entries[chroma.LiteralNumber] = "#0000ff"
	style := chroma.MustNewStyle("test", entries)
	tokens := []chroma.Token{
		{Type: chroma.Name, Value: "x"},
		{Type: chroma.Operator, Value: "="},
		{Type: chroma.LiteralNumber, Value: "1"},
		{Type: chroma.Text, Value: " "},
		{Type: chroma.Name, Value: "y\n\ny"},
	}
	var out strings.Builder
	require.NoError(t, writeForeground(&out, style, slices.Values(tokens)))
	const red, blue, reset = "\x1b[38;2;255;0;0m", "\x1b[38;2;0;0;255m", "\x1b[39m"
	require.Equal(
		t,
		red+"x="+blue+"1"+reset+" "+red+"y"+reset+"\n\n"+red+"y"+reset+"\n",
		out.String(),
	)
}
