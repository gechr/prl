package config_test

import (
	"testing"

	"github.com/gechr/prl/internal/config"
	"github.com/stretchr/testify/require"
)

func TestParseOutputFormat(t *testing.T) {
	tests := []struct {
		input string
		want  config.OutputFormat
		ok    bool
	}{
		{"table", config.OutputTable, true},
		{"t", config.OutputTable, true},
		{"url", config.OutputURL, true},
		{"u", config.OutputURL, true},
		{"bullet", config.OutputBullet, true},
		{"b", config.OutputBullet, true},
		{"json", config.OutputJSON, true},
		{"j", config.OutputJSON, true},
		{"repo", config.OutputRepo, true},
		{"r", config.OutputRepo, true},
		{"invalid", 0, false},
	}
	for _, tt := range tests {
		got, ok := config.ParseOutputFormat(tt.input)
		require.Equal(t, tt.ok, ok, "parseOutputFormat(%q) ok", tt.input)
		if ok {
			require.Equal(t, tt.want, got, "parseOutputFormat(%q)", tt.input)
		}
	}
}
