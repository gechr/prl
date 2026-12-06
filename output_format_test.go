package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseOutputFormat(t *testing.T) {
	tests := []struct {
		input string
		want  OutputFormat
		ok    bool
	}{
		{"table", OutputTable, true},
		{"t", OutputTable, true},
		{"url", OutputURL, true},
		{"u", OutputURL, true},
		{"bullet", OutputBullet, true},
		{"b", OutputBullet, true},
		{"json", OutputJSON, true},
		{"j", OutputJSON, true},
		{"repo", OutputRepo, true},
		{"r", OutputRepo, true},
		{"invalid", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseOutputFormat(tt.input)
		require.Equal(t, tt.ok, ok, "parseOutputFormat(%q) ok", tt.input)
		if ok {
			require.Equal(t, tt.want, got, "parseOutputFormat(%q)", tt.input)
		}
	}
}
