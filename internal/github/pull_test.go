package github_test

import (
	"testing"

	"github.com/gechr/prl/internal/github"
	"github.com/stretchr/testify/require"
)

func TestParseSortField(t *testing.T) {
	tests := []struct {
		input string
		want  github.SortField
		ok    bool
	}{
		{"name", github.SortName, true},
		{"n", github.SortName, true},
		{"created", github.SortCreated, true},
		{"c", github.SortCreated, true},
		{"updated", github.SortUpdated, true},
		{"u", github.SortUpdated, true},
		{"invalid", 0, false},
	}
	for _, tt := range tests {
		got, ok := github.ParseSortField(tt.input)
		require.Equal(t, tt.ok, ok, "parseSortField(%q) ok", tt.input)
		if ok {
			require.Equal(t, tt.want, got, "parseSortField(%q)", tt.input)
		}
	}
}

func TestParsePRState(t *testing.T) {
	tests := []struct {
		input string
		want  github.State
		ok    bool
	}{
		{"open", github.StateOpen, true},
		{"o", github.StateOpen, true},
		{"closed", github.StateClosed, true},
		{"c", github.StateClosed, true},
		{"ready", github.StateReady, true},
		{"r", github.StateReady, true},
		{"merged", github.StateMerged, true},
		{"m", github.StateMerged, true},
		{"all", github.StateAll, true},
		{"a", github.StateAll, true},
		{"invalid", 0, false},
	}
	for _, tt := range tests {
		got, ok := github.ParseState(tt.input)
		require.Equal(t, tt.ok, ok, "parsePRState(%q) ok", tt.input)
		if ok {
			require.Equal(t, tt.want, got, "parsePRState(%q)", tt.input)
		}
	}
}

func TestRef(t *testing.T) {
	pr := github.PullRequest{
		Number: 42,
		Repository: github.Repository{
			Name:          "dockerfiles",
			NameWithOwner: "acme-corp/dockerfiles",
		},
	}

	// Default: includes owner
	github.RefSingleOwner = ""
	require.Equal(t, "acme-corp/dockerfiles#42", pr.Ref())

	// Single owner: omits owner
	github.RefSingleOwner = "acme-corp"
	require.Equal(t, "dockerfiles#42", pr.Ref())

	// Reset for other tests
	github.RefSingleOwner = ""
}

func TestParseCIStatus(t *testing.T) {
	tests := []struct {
		input string
		want  github.CIStatus
		ok    bool
	}{
		{"success", github.CISuccess, true},
		{"s", github.CISuccess, true},
		{"pass", github.CISuccess, true},
		{"passed", github.CISuccess, true},
		{"failure", github.CIFailure, true},
		{"f", github.CIFailure, true},
		{"fail", github.CIFailure, true},
		{"failed", github.CIFailure, true},
		{"pending", github.CIPending, true},
		{"p", github.CIPending, true},
		{"invalid", 0, false},
	}
	for _, tt := range tests {
		got, ok := github.ParseCIStatus(tt.input)
		require.Equal(t, tt.ok, ok, "parseCIStatus(%q) ok", tt.input)
		if ok {
			require.Equal(t, tt.want, got, "parseCIStatus(%q)", tt.input)
		}
	}
}

func TestParseCIFilter(t *testing.T) {
	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{"", "", true},
		{"success", "success", true},
		{"s", "success", true},
		{"!failure", "!failure", true},
		{"-fail", "!failure", true},
		{"!!f", "!failure", true},
		{"pending,success", "success,pending", true},
		{" success , !pending ", "success,!pending", true},
		{"!pending,!success", "!success,!pending", true},
		{"pass,!success", "", true},
		{"success,!success,!failure", "!failure", true},
		{"bogus", "", false},
		{"bogus,!bogus", "", false},
		{"success,", "", false},
		{",", "", false},
		{"!", "", false},
		{"success,-", "", false},
	}
	for _, tt := range tests {
		got, ok := github.ParseCIFilter(tt.input)
		require.Equal(t, tt.ok, ok, "parseCIFilter(%q) ok", tt.input)
		if ok {
			require.Equal(t, tt.want, got.String(), "parseCIFilter(%q)", tt.input)
			require.Equal(t, tt.want != "", got.Active(), "parseCIFilter(%q) active", tt.input)
		}
	}
}

func TestCIFilterMatches(t *testing.T) {
	statuses := []github.MergeStatus{
		github.MergeStatusUnknown,
		github.MergeStatusReady,
		github.MergeStatusBlocked,
		github.MergeStatusCIPending,
		github.MergeStatusCIFailed,
		github.MergeStatusConflict,
		github.MergeStatusCIError,
	}
	tests := []struct {
		filter string
		want   []github.MergeStatus
	}{
		{"success", []github.MergeStatus{github.MergeStatusReady, github.MergeStatusBlocked}},
		{"failure", []github.MergeStatus{github.MergeStatusCIFailed, github.MergeStatusCIError}},
		{"pending", []github.MergeStatus{github.MergeStatusCIPending}},
		{
			"!failure",
			[]github.MergeStatus{
				github.MergeStatusUnknown,
				github.MergeStatusReady,
				github.MergeStatusBlocked,
				github.MergeStatusCIPending,
				github.MergeStatusConflict,
			},
		},
		{
			"!pending,!success",
			[]github.MergeStatus{
				github.MergeStatusUnknown,
				github.MergeStatusCIFailed,
				github.MergeStatusConflict,
				github.MergeStatusCIError,
			},
		},
		{
			"success,pending",
			[]github.MergeStatus{
				github.MergeStatusReady,
				github.MergeStatusBlocked,
				github.MergeStatusCIPending,
			},
		},
		{"success,!success", statuses},
	}
	for _, tt := range tests {
		f, ok := github.ParseCIFilter(tt.filter)
		require.True(t, ok, tt.filter)
		var got []github.MergeStatus
		for _, status := range statuses {
			if f.Matches(github.PullRequest{MergeStatus: status}) {
				got = append(got, status)
			}
		}
		require.Equal(t, tt.want, got, tt.filter)
	}
}
