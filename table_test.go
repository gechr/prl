package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/gechr/primer/table"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/x/ansi"
	"github.com/gechr/x/terminal/emulator"
	"github.com/stretchr/testify/require"
)

var testPRL = New()

func TestMain(m *testing.M) {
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
		if err := os.WriteFile(
			filepath.Join(bin, name),
			[]byte("#!/bin/sh\nexit 0\n"),
			0o700,
		); err != nil {
			panic(err)
		}
	}
	_ = os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	code := m.Run()
	_ = os.RemoveAll(bin)
	_ = os.RemoveAll(home)
	os.Exit(code)
}

func TestRender_Empty(t *testing.T) {
	r := newTestRenderer(simpleColumns())
	rt := r.Render(nil)
	require.Empty(t, rt.String())
	require.Nil(t, rt.Rows)
}

func TestRender_NoColumns(t *testing.T) {
	r := newTestRenderer(nil)
	rt := r.Render(testModels("owner"))
	require.Empty(t, rt.String())
	require.Nil(t, rt.Rows)
}

func TestRender_DefaultOrder_NewestAtTop(t *testing.T) {
	// Default (prl reverse=true -> newest at top).
	models := testModels("owner")
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	require.Len(t, rt.Rows, 3)
	require.Equal(t, "newest PR", rt.Rows[0].Item.Title)
	require.Equal(t, "oldest PR", rt.Rows[2].Item.Title)
}

func TestRender_Reverse_OldestAtTop(t *testing.T) {
	// --reverse: oldest first -> clib reverse=false.
	models := testModels("owner")
	r := newTestRenderer(simpleColumns(), table.WithReverse(false))
	rt := r.Render(models)

	require.Len(t, rt.Rows, 3)
	require.Equal(t, "oldest PR", rt.Rows[0].Item.Title)
	require.Equal(t, "newest PR", rt.Rows[2].Item.Title)
}

func TestRender_Index_DefaultOrder(t *testing.T) {
	// Default order: #1 at top (newest), highest number at bottom (oldest).
	models := testModels("owner")
	r := newTestRenderer(simpleColumns(), table.WithShowIndex(true))
	rt := r.Render(models)

	require.Len(t, rt.Rows, 3)

	indices := extractVisibleColumn(rt.String(), 0)
	require.Len(t, indices, 3)
	// Top row = newest = #1
	require.Equal(t, "1", indices[0], "top index should be 1 (newest)")
	// Bottom row = oldest = highest number
	require.Equal(t, "3", indices[2], "bottom index should be 3 (oldest)")
}

func TestRender_Index_Reverse(t *testing.T) {
	// Reverse order: #1 at bottom (newest), highest number at top (oldest).
	models := testModels("owner")
	r := newTestRenderer(simpleColumns(),
		table.WithReverse(false),
		table.WithShowIndex(true),
	)
	rt := r.Render(models)

	require.Len(t, rt.Rows, 3)

	indices := extractVisibleColumn(rt.String(), 0)
	require.Len(t, indices, 3)
	// Top row = oldest = highest number
	require.Equal(t, "3", indices[0], "top index should be 3 (oldest)")
	// Bottom row = newest = #1
	require.Equal(t, "1", indices[2], "bottom index should be 1 (newest)")
}

func TestRender_IndexLeftPadding(t *testing.T) {
	// With 10+ items, single-digit indices should be left-padded with spaces.
	now := time.Now().UTC()
	prs := make([]github.PullRequest, 12)
	for i := range prs {
		prs[i] = github.PullRequest{
			Number:     i + 1,
			Title:      "title",
			URL:        "https://github.com/owner/repo/pull/1",
			State:      "open",
			Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
			Author:     github.Author{Login: "user"},
			CreatedAt:  now.Add(-time.Duration(12-i) * time.Hour),
			UpdatedAt:  now,
		}
	}

	models := testModelsFrom(prs, "owner")
	r := newTestRenderer(simpleColumns(), table.WithShowIndex(true))
	rt := r.Render(models)
	out := rt.String()

	lines := strings.Split(out, constant.Newline)
	// First data line = newest = #1. The dim style wraps " 1", so the visible
	// text should be " 1" (left-padded to 2-digit width).
	firstDataLine := ansi.Strip(lines[1]) // skip header
	require.Equal(t, " ", firstDataLine[:1],
		"single-digit index not left-padded: %q", firstDataLine)

	// Last data line = oldest = #12, should start with "12" (no padding needed).
	lastLine := ansi.Strip(lines[len(lines)-1])
	require.Equal(t, "12", strings.TrimLeft(lastLine, " ")[:2],
		"last data line should start with 12, got: %q", lastLine)
}

func TestRender_IndexContainsDimStyle(t *testing.T) {
	// Index numbers should be wrapped in faint/dim ANSI styling.
	models := testModels("owner")[:2]
	r := newTestRenderer(simpleColumns(), table.WithShowIndex(true))
	rt := r.Render(models)

	// Default order: newest first. Row 0 = newest = index 1.
	// Display line starts with dim-styled index, followed by the column gap.
	parts := strings.SplitN(rt.Rows[0].Display, "  ", 2)
	require.Equal(t, testPRL.theme.Dim.Render("1"), parts[0])
}

func TestNormalizeTUIDisplayTextPreservesEmojiPresentation(t *testing.T) {
	require.Equal(t, "⬆️  Bump", normalizeTUIDisplayText("⬆️ Bump"))
	require.Equal(t, "ℹ️  Info", normalizeTUIDisplayText("ℹ️ Info"))
	require.Equal(t, "✅ Done", normalizeTUIDisplayText("✅ Done"))
}

func TestTitleColumnPreservesEmojiVariationSelectorInTTY(t *testing.T) {
	pr := testPRs()[0]
	pr.Title = "⬆️ Bump tar from 7.5.7 to 7.5.11"
	row := testModelsFrom([]github.PullRequest{pr}, "owner")[0]
	ctx := table.NewRenderContext(testPRL, ansi.New(ansi.WithTerminal(true)))

	cell := testPRL.allColumnDefs(tableLayout{})[constant.ColTitle].Render(row, ctx)

	require.Equal(t, pr.Title, cell.Plain)
	require.Equal(t, "⬆️  Bump tar from 7.5.7 to 7.5.11", ansi.Strip(cell.Text))
}

func TestTitleColumnKeepsSingleSpaceUnderGraphemeWidth(t *testing.T) {
	pr := testPRs()[0]
	pr.Title = "⬆️ Bump tar from 7.5.7 to 7.5.11"
	row := testModelsFrom([]github.PullRequest{pr}, "owner")[0]
	ctx := table.NewRenderContext(testPRL, ansi.New(ansi.WithTerminal(true)))
	graphemePRL := testPRL.withGraphemeWidth()

	cell := graphemePRL.allColumnDefs(tableLayout{})[constant.ColTitle].Render(row, ctx)

	require.Equal(t, pr.Title, ansi.Strip(cell.Text))
}

func TestRender_HeaderContainsBoldStyle(t *testing.T) {
	models := testModels("owner")[:1]
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	headerFields := strings.Fields(ansi.Strip(rt.Header))
	require.Equal(t, []string{"REPO", "NUMBER"}, headerFields)

	// Verify bold styling by checking the raw header contains bold-rendered values
	// Col widths: max(vw("REPO")=4, vw("alpha")=5)=5, max(vw("NUMBER")=6, vw("#1")=2)=6
	// Header: bold("REPO") + pad(1) + gap(2) + bold("NUMBER")
	expectedHeader := testPRL.theme.Bold.Render("REPO") +
		strings.Repeat(" ", 3) +
		testPRL.theme.Bold.Render("NUMBER")
	require.Equal(t, expectedHeader, rt.Header)
}

func TestRender_HeaderRendererPreservesColumnAlignment(t *testing.T) {
	models := testModels("")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	cols := []Column{defs["repo"], defs["number"], defs["state"]}
	r := newTestRenderer(cols, table.WithHeaderRenderer(
		func(name, header string, ctx *table.RenderContext) string {
			rendered := ctx.Theme.RenderBold(header)
			if name == "number" {
				return rendered + ctx.Theme.RenderDim(" ▲")
			}
			return rendered
		},
	))
	rt := r.Render(models)

	header := ansi.Strip(rt.Header)
	row := ansi.Strip(rt.Rows[0].Display)

	numberIdx := visibleIndex(header, "NUMBER")
	require.Equal(t, "NUMBER ▲", header[numberIdx:numberIdx+len("NUMBER ▲")])
	require.Equal(t, visibleIndex(row, "alpha"), visibleIndex(header, "REPO"))
	require.Equal(t, visibleIndex(row, "#1"), visibleIndex(header, "NUMBER"))
	require.Equal(t, visibleIndex(row, "open"), visibleIndex(header, "STATE"))
}

func TestRender_RefContainsStateColor(t *testing.T) {
	// Open PR ref with unknown merge status should be styled with dim.
	models := testModels("owner")[:1] // state = "open"
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["ref"]})
	rt := r.Render(models)

	expected := ansi.Force().Hyperlink("https://github.com/owner/alpha/pull/1",
		testPRL.theme.Dim.Render("alpha#1"))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RefMergedColor(t *testing.T) {
	models := testModels("owner")[1:2] // state = "merged"
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["ref"]})
	rt := r.Render(models)

	expected := ansi.Force().Hyperlink("https://github.com/owner/bravo/pull/2",
		testPRL.theme.Magenta.Render("bravo#2"))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RefClosedColor(t *testing.T) {
	models := testModels("owner")[2:3] // state = "closed"
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["ref"]})
	rt := r.Render(models)

	expected := ansi.Force().Hyperlink("https://github.com/owner/charlie/pull/3",
		testPRL.theme.Red.Render("charlie#3"))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RefContainsHyperlink(t *testing.T) {
	// With tty=true, ref column should contain OSC 8 hyperlinks.
	models := testModels("owner")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["ref"]})
	rt := r.Render(models)

	expected := ansi.Force().Hyperlink("https://github.com/owner/alpha/pull/1",
		testPRL.theme.Dim.Render("alpha#1"))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RepoContainsHyperlink(t *testing.T) {
	models := testModels("")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["repo"]})
	rt := r.Render(models)

	expected := ansi.Force().Hyperlink(
		"https://github.com/owner/alpha", "alpha")
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_NoHyperlinkWhenNoTTY(t *testing.T) {
	models := testModels("owner")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRendererWithTTY([]Column{defs["ref"]}, false)
	rt := r.Render(models)

	// tty=false: falls back to plain URL
	expected := "https://github.com/owner/alpha/pull/1"
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RefIncludesOwner_WhenNoOwnerFilter(t *testing.T) {
	models := testModels("")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["ref"]})
	rt := r.Render(models)

	// Without owner filter, ref includes owner/repo#N
	expected := ansi.Force().Hyperlink("https://github.com/owner/alpha/pull/1",
		testPRL.theme.Dim.Render("owner/alpha#1"))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RefIncludesOwner_WhenOwnerFilterAll(t *testing.T) {
	models := testModelsFrom(testPRs()[:1], constant.ValueAll)
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["ref"]})
	rt := r.Render(models)

	// With "all" owner filter, ref includes owner/repo#N (same as no filter)
	expected := ansi.Force().Hyperlink("https://github.com/owner/alpha/pull/1",
		testPRL.theme.Dim.Render("owner/alpha#1"))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RefExcludesOwner_WhenOwnerFilter(t *testing.T) {
	models := testModels("owner")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["ref"]})
	rt := r.Render(models)

	// With owner filter, ref uses just repo#N (no owner prefix)
	expected := ansi.Force().Hyperlink("https://github.com/owner/alpha/pull/1",
		testPRL.theme.Dim.Render("alpha#1"))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestRender_RowDisplayLinesSet(t *testing.T) {
	models := testModels("owner")[:2]
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	for i, row := range rt.Rows {
		require.NotEmpty(t, row.Display, "row[%d].Display should not be empty", i)
	}
}

func TestRender_HeaderPresent(t *testing.T) {
	models := testModels("owner")[:1]
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	out := rt.String()
	lines := strings.Split(out, constant.Newline)
	require.Len(t, lines, 2, "expected header + 1 data line")

	// Col widths: max(vw("REPO")=4, vw("alpha")=5)=5, max(vw("NUMBER")=6, vw("#1")=2)=6
	// Header: bold("REPO") + pad(1) + gap(2) + bold("NUMBER")
	expectedHeader := testPRL.theme.Bold.Render("REPO") +
		strings.Repeat(" ", 3) +
		testPRL.theme.Bold.Render("NUMBER")
	require.Equal(t, expectedHeader, rt.Header)
}

func TestRender_SingleRow(t *testing.T) {
	models := testModels("owner")[:1]
	r := newTestRenderer(simpleColumns(), table.WithShowIndex(true))
	rt := r.Render(models)
	out := rt.String()

	// Single row should still show index.
	lines := strings.Split(out, constant.Newline)
	require.Len(t, lines, 2, "expected header + 1 data line")

	// Data line should have 3 visible fields (index, repo, number)
	dataFields := strings.Fields(ansi.Strip(lines[1]))
	require.Len(t, dataFields, 3)
	require.Equal(t, "1", dataFields[0])
	require.Equal(t, "alpha", dataFields[1])
	require.Equal(t, "#1", dataFields[2])
}

func TestRender_AuthorColumn(t *testing.T) {
	models := testModels("")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["author"]})
	rt := r.Render(models)

	require.Equal(t, "alice", rt.Rows[0].Cells[0].Plain)
}

func TestRender_AuthorColumnPreservesColorAcrossRenderers(t *testing.T) {
	p := New()
	cli := &cli.CLI{Columns: cli.CSVFlag{Values: []string{"author"}}}

	firstModels := testModelsFrom([]github.PullRequest{{
		Number:     1,
		Title:      "first",
		URL:        "https://github.com/owner/repo/pull/1",
		State:      "open",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:     github.Author{Login: "alice"},
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}}, "")
	first := p.newTableRenderer(cli, true, 0, table.WithReverse(false)).Render(firstModels)

	secondModels := testModelsFrom([]github.PullRequest{{
		Number:     2,
		Title:      "second",
		URL:        "https://github.com/owner/repo/pull/2",
		State:      "open",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:     github.Author{Login: "bob"},
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}, {
		Number:     3,
		Title:      "third",
		URL:        "https://github.com/owner/repo/pull/3",
		State:      "open",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:     github.Author{Login: "alice"},
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}}, "")
	second := p.newTableRenderer(cli, true, 0, table.WithReverse(false)).Render(secondModels)

	require.Equal(t, first.Rows[0].Cells[0].Text, second.Rows[1].Cells[0].Text)
	require.NotEqual(t, second.Rows[0].Cells[0].Text, second.Rows[1].Cells[0].Text)
	require.Equal(t, "alice", second.Rows[1].Cells[0].Plain)
	require.Equal(t, "bob", second.Rows[0].Cells[0].Plain)
}

func TestRender_LabelsColumn(t *testing.T) {
	prs := []github.PullRequest{{
		Number:     1,
		Title:      "test",
		URL:        "https://github.com/owner/repo/pull/1",
		State:      "open",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:     github.Author{Login: "user"},
		Labels:     []github.Label{{Name: "bug"}, {Name: "urgent"}},
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}}
	models := testModelsFrom(prs, "")
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["labels"]})
	rt := r.Render(models)

	require.Equal(t, "bug, urgent", rt.Rows[0].Cells[0].Text)
}

func TestRender_StateColumn(t *testing.T) {
	models := testModels("")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["state"]})
	rt := r.Render(models)

	require.Equal(t, "open", rt.Rows[0].Cells[0].Text)
}

func TestRender_ReviewColumn(t *testing.T) {
	prs := []github.PullRequest{{
		Number:               1,
		Title:                "test",
		URL:                  "https://github.com/owner/repo/pull/1",
		State:                "open",
		Repository:           github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:               github.Author{Login: "user"},
		CreatedAt:            time.Now().UTC(),
		UpdatedAt:            time.Now().UTC(),
		ReviewDecision:       constant.ReviewChanges,
		ReviewDecisionLoaded: true,
	}}
	models := testModelsFrom(prs, "")
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs[constant.ColReview]})
	rt := r.Render(models)

	require.Equal(t, constant.ReviewFilterChanges, rt.Rows[0].Cells[0].Text)
}

func TestDeriveReviewStatus(t *testing.T) {
	tests := []struct {
		name     string
		pr       github.PullRequest
		expected string
	}{
		{
			name: "approved",
			pr: github.PullRequest{
				State:                constant.ValueOpen,
				ReviewDecision:       constant.ReviewApproved,
				ReviewDecisionLoaded: true,
			},
			expected: constant.ReviewFilterApproved,
		},
		{
			name: "changes requested",
			pr: github.PullRequest{
				State:                constant.ValueOpen,
				ReviewDecision:       constant.ReviewChanges,
				ReviewDecisionLoaded: true,
			},
			expected: constant.ReviewFilterChanges,
		},
		{
			name: "review required",
			pr: github.PullRequest{
				State:                constant.ValueOpen,
				ReviewDecision:       constant.ReviewRequired,
				ReviewDecisionLoaded: true,
			},
			expected: constant.ReviewFilterRequired,
		},
		{
			name: "dismissed",
			pr: github.PullRequest{
				State:                constant.ValueOpen,
				ReviewDecision:       constant.ReviewDismissed,
				ReviewDecisionLoaded: true,
			},
			expected: "dismissed",
		},
		{
			name:     "no reviewers requested",
			pr:       github.PullRequest{State: constant.ValueOpen, ReviewDecisionLoaded: true},
			expected: constant.ReviewFilterNone,
		},
		{
			name:     "not hydrated",
			pr:       github.PullRequest{State: constant.ValueOpen},
			expected: constant.ValueUnknown,
		},
		{
			name:     "merged PR has no review decision",
			pr:       github.PullRequest{State: constant.ValueMerged, ReviewDecisionLoaded: true},
			expected: "",
		},
		{
			name:     "closed PR has no review decision",
			pr:       github.PullRequest{State: constant.ValueClosed},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, github.ReviewStatus(tt.pr))
		})
	}
}

func TestDeriveMergeReason_ChangesRequested(t *testing.T) {
	blocked := github.PullRequest{
		State:                constant.ValueOpen,
		MergeStatus:          github.MergeStatusBlocked,
		ReviewDecision:       constant.ReviewChanges,
		ReviewDecisionLoaded: true,
	}
	require.Equal(t, constant.ReviewFilterChanges, github.MergeReason(blocked))

	awaiting := github.PullRequest{
		State:                constant.ValueOpen,
		MergeStatus:          github.MergeStatusBlocked,
		ReviewDecision:       constant.ReviewRequired,
		ReviewDecisionLoaded: true,
	}
	require.Equal(t, constant.ValueNeedsReview, github.MergeReason(awaiting))
}

func TestRenderMergeStatus_Draft(t *testing.T) {
	for _, ms := range []github.MergeStatus{github.MergeStatusReady, github.MergeStatusBlocked} {
		draft := github.PullRequest{State: constant.ValueOpen, MergeStatus: ms, IsDraft: true}
		require.Equal(t, constant.ValueDraft, testPRL.renderMergeStatus(draft))
	}

	ready := github.PullRequest{
		State:       constant.ValueOpen,
		MergeStatus: github.MergeStatusReady,
		IsDraft:     true,
	}
	require.Equal(t, constant.ValueReadyToMerge, github.MergeReason(ready))

	nonDraft := github.PullRequest{State: constant.ValueOpen, MergeStatus: github.MergeStatusReady}
	require.Equal(t, constant.ValueReady, testPRL.renderMergeStatus(nonDraft))
}

func TestRender_URLColumn(t *testing.T) {
	models := testModels("")[:1]
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["url"]})
	rt := r.Render(models)

	require.Equal(t, "https://github.com/owner/alpha/pull/1", rt.Rows[0].Cells[0].Text)
}

func TestRender_TitleTruncation(t *testing.T) {
	longTitle := strings.Repeat("x", maxTitleLen+20)
	prs := []github.PullRequest{{
		Number:     1,
		Title:      longTitle,
		URL:        "https://github.com/owner/repo/pull/1",
		State:      "open",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:     github.Author{Login: "user"},
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}}
	models := testModelsFrom(prs, "")
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["title"]})
	rt := r.Render(models)

	// The cell plain value should be truncated to maxTitleLen runes (with ellipsis).
	visible := rt.Rows[0].Cells[0].Plain
	require.Len(t, []rune(visible), maxTitleLen)
	require.Equal(t, "…", visible[len(visible)-len("…"):])
}

func TestRender_ColumnAlignment(t *testing.T) {
	// Verify that columns are aligned: all data lines should have same visible width
	// for each column position as the header.
	models := testModels("")
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["state"], defs["author"]})
	rt := r.Render(models)
	out := rt.String()

	lines := strings.Split(out, constant.Newline)
	require.GreaterOrEqual(t, len(lines), 2, "expected header + data lines")

	// All lines should have consistent column alignment (same number of visual columns).
	headerCols := len(strings.Fields(ansi.Strip(lines[0])))
	for i := 1; i < len(lines); i++ {
		dataCols := len(strings.Fields(ansi.Strip(lines[i])))
		require.Equal(t, headerCols, dataCols,
			"line %d has %d visible columns, header has %d", i, dataCols, headerCols)
	}
}

func TestRender_IndexHeaderPadding(t *testing.T) {
	// When showIndex is on, the header's index column should be spaces (not a label).
	models := testModels("owner")
	r := newTestRenderer(simpleColumns(), table.WithShowIndex(true))
	rt := r.Render(models)
	out := rt.String()

	lines := strings.Split(out, constant.Newline)
	header := ansi.Strip(lines[0])
	// Header should start with space(s) then the first real column header.
	fields := strings.Fields(header)
	require.NotEmpty(t, fields)
	require.Equal(t, "REPO", fields[0],
		"index header should be blank (spaces), first visible field should be REPO")
}

func TestRender_NumberColumnStateColor(t *testing.T) {
	// Number column should also use state-based colors.
	models := testModels("")[:1] // open
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["number"]})
	rt := r.Render(models)

	expected := ansi.Force().Hyperlink("https://github.com/owner/alpha/pull/1",
		testPRL.theme.Dim.Render(fmt.Sprintf("#%d", testPRs()[0].Number)))
	require.Equal(t, expected, rt.Rows[0].Cells[0].Text)
}

func TestNormalizeColumns(t *testing.T) {
	tests := []struct {
		input []string
		want  []string
	}{
		{nil, nil},
		{[]string{"ref", "title"}, []string{"ref", "title"}},
		{[]string{" Ref ", " Title ", " Author "}, []string{"ref", "title", "author"}},
		{[]string{"index", "ref"}, []string{"index", "ref"}},
	}
	for _, tt := range tests {
		got := config.NormalizeColumns(tt.input)
		require.Equal(t, tt.want, got, "normalizeColumns(%v)", tt.input)
	}
}

func TestNewTableRenderer_Columns(t *testing.T) {
	cli := &cli.CLI{Columns: cli.CSVFlag{Values: []string{"ref", "title", "author"}}}
	r := testPRL.newTableRenderer(cli, true, 0)

	// Verify by rendering and checking the header columns.
	models := testModels("")[:1]
	rt := r.Render(models)
	headerFields := strings.Fields(ansi.Strip(rt.Header))
	require.Equal(t, []string{"PR", "TITLE", "AUTHOR"}, headerFields)
}

func TestNewTableRenderer_IndexColumn(t *testing.T) {
	cli := &cli.CLI{Columns: cli.CSVFlag{Values: []string{"index", "ref"}}}
	r := testPRL.newTableRenderer(cli, true, 0)

	// Index should show for >1 result.
	models := testModels("")
	rt := r.Render(models)
	header := ansi.Strip(rt.Header)
	fields := strings.Fields(header)
	// Index header is blank spaces, first visible field should be "PR"
	require.Equal(t, "PR", fields[0])
}

func TestNewTableRenderer_IndexDisabledInInteractive(t *testing.T) {
	cli := &cli.CLI{Columns: cli.CSVFlag{Values: []string{"index", "ref"}}, Approve: true}
	r := testPRL.newTableRenderer(cli, true, 0)

	// In interactive mode, index should not be shown.
	models := testModels("")
	rt := r.Render(models)
	headerFields := strings.Fields(ansi.Strip(rt.Header))
	// Should only have "PR" (no index padding).
	require.Equal(t, []string{"PR"}, headerFields)
}

func TestNewTableRenderer_OwnerFilter(t *testing.T) {
	cli := &cli.CLI{
		Owner:   cli.CSVFlag{Values: []string{"myorg"}},
		Columns: cli.CSVFlag{Values: []string{"ref"}},
	}
	r := testPRL.newTableRenderer(cli, true, 0)

	// With single owner, ref should exclude owner prefix. But owner is "myorg" and PR has "owner/alpha".
	// singleOwner returns "myorg", ownerFilter = "myorg" (not empty, not "all").
	// So ref should use repo#N (without owner prefix).
	models := testModelsFrom(testPRs()[:1], "myorg")
	rt := r.Render(models)
	visible := ansi.Strip(rt.Rows[0].Cells[0].Text)
	require.Equal(t, "alpha#1", visible)
}

func TestNewTableRenderer_OwnerFilter_Multiple(t *testing.T) {
	cli := &cli.CLI{
		Owner:   cli.CSVFlag{Values: []string{"owner1", "owner2"}},
		Columns: cli.CSVFlag{Values: []string{"ref"}},
	}
	r := testPRL.newTableRenderer(cli, true, 0)

	// Multiple owners -> no owner filter -> ref includes full owner/repo
	models := testModelsFrom(testPRs()[:1], "")
	rt := r.Render(models)
	visible := ansi.Strip(rt.Rows[0].Cells[0].Text)
	require.Equal(t, "owner/alpha#1", visible)
}

func TestNewTableRenderer_Reverse(t *testing.T) {
	cli := &cli.CLI{Reverse: true, Columns: cli.CSVFlag{Values: []string{"ref"}}}
	r := testPRL.newTableRenderer(cli, true, 0)

	// --reverse -> oldest at top (clib reverse=false).
	models := testModels("")
	rt := r.Render(models)
	require.Equal(t, "oldest PR", rt.Rows[0].Item.Title)
	require.Equal(t, "newest PR", rt.Rows[2].Item.Title)
}

// --- Layout computation tests ---

func TestComputeLayout_ZeroWidth(t *testing.T) {
	// Zero width (non-TTY / unknown) -> no compact, no hiding.
	layout := computeLayout(0, defaultColumns())
	require.False(t, layout.compact)
	require.Empty(t, layout.hidden)
}

func TestComputeLayout_WideTerminal(t *testing.T) {
	// Wide terminal: no compact, no hiding.
	layout := computeLayout(200, defaultColumns())
	require.False(t, layout.compact)
	require.Empty(t, layout.hidden)
}

func TestComputeLayout_NarrowTerminal_CompactTime(t *testing.T) {
	// Narrow terminal with time columns: should trigger compact time.
	layout := computeLayout(80, defaultColumns())
	require.True(t, layout.compact)
}

func TestComputeLayout_MediumTerminal(t *testing.T) {
	// At or above compact threshold: no compact.
	layout := computeLayout(compactTimeThreshold, defaultColumns())
	require.False(t, layout.compact)
}

func TestSingleOwner_IgnoresNegatedOwners(t *testing.T) {
	require.Empty(t, singleOwner([]string{"!excluded"}))
	require.Equal(t, "included", singleOwner([]string{"included", "!excluded"}))
}

func TestComputeLayout_CustomColumns_NoTime(t *testing.T) {
	// Without time columns, compact is not needed.
	cols := []string{"index", constant.ColTitle, "ref"}
	layout := computeLayout(80, cols)
	require.False(t, layout.compact)
}

func TestColumnNames_MatchDefs(t *testing.T) {
	defs := testPRL.allColumnDefs(tableLayout{})
	names := make([]string, 0, len(defs))
	for name := range defs {
		names = append(names, name)
	}
	require.ElementsMatch(t, config.ColumnNames, names)
}

func TestResolveColumns_ConfigDefaultBeatsAuthorInjection(t *testing.T) {
	// --team would otherwise add the author column; a configured list wins.
	opts := &cli.CLI{Team: cli.CSVFlag{Values: []string{"ops"}}}
	opts.Normalize(
		&config.Config{
			Default: config.Defaults{Columns: []string{constant.ColTitle, constant.ColRef}},
		},
	)
	require.Equal(t, []string{constant.ColTitle, constant.ColRef}, resolveColumns(opts))

	flagged := &cli.CLI{
		Team:    cli.CSVFlag{Values: []string{"ops"}},
		Columns: cli.CSVFlag{Values: []string{constant.ColNumber}},
	}
	flagged.Normalize(
		&config.Config{
			Default: config.Defaults{Columns: []string{constant.ColTitle, constant.ColRef}},
		},
	)
	require.Equal(t, []string{constant.ColNumber}, resolveColumns(flagged))
}

func TestCompactTimestampsKeepBothDatesAtExactFit(t *testing.T) {
	cols := []string{constant.ValueUpdated, constant.ColRef, constant.ValueCreated}
	const width = 7 + columnGap + 20 + columnGap + 7 // two compact dates around the PR ref
	require.Empty(t, computeLayout(width, cols).hidden)
	require.Equal(
		t,
		map[string]bool{constant.ValueCreated: true},
		computeLayout(width-1, cols).hidden,
	)
}

func TestRender_NarrowTerminal_CompactTime(t *testing.T) {
	// Render with a narrow terminal width: time columns should use compact format.
	models := testModels("owner")[:1]
	r := testPRL.newTableRenderer(testCLI(), true, 80)
	rt := r.Render(models)

	// Narrow terminal -> created/updated cells use the compact time format.
	item := rt.Rows[0].Item
	var cellTexts []string
	for _, c := range rt.Rows[0].Cells {
		cellTexts = append(cellTexts, c.Text)
	}
	require.Contains(t, cellTexts, testPRL.theme.RenderTimeAgoCompact(item.CreatedAt, true))
	require.Contains(t, cellTexts, testPRL.theme.RenderTimeAgoCompact(item.UpdatedAt, true))
}

func TestRender_WideTerminal_LongTime(t *testing.T) {
	// Render with a wide terminal: time columns should use long format.
	models := testModels("owner")[:1]
	r := testPRL.newTableRenderer(testCLI(), true, 200)
	rt := r.Render(models)

	// Wide terminal -> created/updated cells use the long time format.
	item := rt.Rows[0].Item
	var cellTexts []string
	for _, c := range rt.Rows[0].Cells {
		cellTexts = append(cellTexts, c.Text)
	}
	require.Contains(t, cellTexts, testPRL.theme.RenderTimeAgo(item.CreatedAt, true))
	require.Contains(t, cellTexts, testPRL.theme.RenderTimeAgo(item.UpdatedAt, true))
}

func TestRender_FlexTruncation(t *testing.T) {
	// The flex column (title) should be truncated to fit within terminal width.
	longTitle := strings.Repeat("x", maxTitleLen)
	prs := []github.PullRequest{{
		Number:     1,
		Title:      longTitle,
		URL:        "https://github.com/owner/repo/pull/1",
		State:      "open",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:     github.Author{Login: "user"},
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}}

	models := testModelsFrom(prs, "owner")
	r := testPRL.newTableRenderer(testCLI(), true, 80)
	rt := r.Render(models)

	// Every line should fit within 80 columns.
	for i, line := range strings.Split(rt.String(), constant.Newline) {
		w := lipgloss.Width(line)
		require.LessOrEqual(t, w, 80,
			"line %d has visible width %d, exceeds terminal width 80", i, w)
	}
}

func TestRender_FlexNoTruncationWhenWide(t *testing.T) {
	// On a wide terminal, title should not be truncated beyond maxTitleLen.
	longTitle := strings.Repeat("x", maxTitleLen+20)
	prs := []github.PullRequest{{
		Number:     1,
		Title:      longTitle,
		URL:        "https://github.com/owner/repo/pull/1",
		State:      "open",
		Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
		Author:     github.Author{Login: "user"},
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}}

	models := testModelsFrom(prs, "owner")
	r := testPRL.newTableRenderer(testCLI(), true, 300)
	rt := r.Render(models)

	// Title cell should be truncated to maxTitleLen (the pre-render cap), not beyond.
	visible := rt.Rows[0].Cells[0].Plain
	require.Len(t, []rune(visible), maxTitleLen)
	require.Equal(t, "…", visible[len(visible)-len("…"):])
}

// --- Column hiding tests ---

func TestComputeLayout_NeverHidesIndex(t *testing.T) {
	// Index should never be hidden, even at very narrow widths.
	layout := computeLayout(30, defaultColumns())
	require.False(t, layout.hidden["index"], "index should never be hidden")
	require.False(t, layout.hidden["idx"], "idx should never be hidden")
	require.False(t, layout.hidden["i"], "i should never be hidden")
}

func TestComputeLayout_HidesCreatedBeforeUpdated(t *testing.T) {
	// Progressively narrowing: created should be hidden before updated.
	// Find a width where created is hidden but updated is not.
	cols := defaultColumns()
	var foundWidth int
	for w := 80; w > 30; w-- {
		layout := computeLayout(w, cols)
		if layout.hidden[constant.ValueCreated] && !layout.hidden[constant.ValueUpdated] {
			foundWidth = w
			break
		}
	}
	require.NotZero(t, foundWidth,
		"should find a width where created is hidden but updated is not")
}

func TestComputeLayout_HidesUpdatedBeforeTitle(t *testing.T) {
	// Find a width where updated is hidden but title is not.
	cols := defaultColumns()
	var foundWidth int
	for w := 80; w > 20; w-- {
		layout := computeLayout(w, cols)
		if layout.hidden[constant.ValueUpdated] && !layout.hidden[constant.ColTitle] {
			foundWidth = w
			break
		}
	}
	require.NotZero(t, foundWidth,
		"should find a width where updated is hidden but title is not")
}

func TestComputeLayout_NeverHidesRef(t *testing.T) {
	// Even at extremely narrow widths, ref should never be hidden.
	layout := computeLayout(10, defaultColumns())
	require.False(t, layout.hidden["ref"], "ref should never be hidden")
}

func TestComputeLayout_HideOrder(t *testing.T) {
	// Verify the progressive hiding order: created -> updated -> title.
	cols := defaultColumns()
	var (
		createdHiddenAt int
		updatedHiddenAt int
		titleHiddenAt   int
	)

	for w := 200; w > 10; w-- {
		layout := computeLayout(w, cols)
		if layout.hidden[constant.ValueCreated] && createdHiddenAt == 0 {
			createdHiddenAt = w
		}
		if layout.hidden[constant.ValueUpdated] && updatedHiddenAt == 0 {
			updatedHiddenAt = w
		}
		if layout.hidden[constant.ColTitle] && titleHiddenAt == 0 {
			titleHiddenAt = w
		}
		// Index should never be hidden.
		require.False(t, layout.hidden["index"],
			"index should never be hidden (width=%d)", w)
	}

	if createdHiddenAt > 0 && updatedHiddenAt > 0 {
		require.GreaterOrEqual(t, createdHiddenAt, updatedHiddenAt,
			"created should be hidden before updated")
	}
	if updatedHiddenAt > 0 && titleHiddenAt > 0 {
		require.GreaterOrEqual(t, updatedHiddenAt, titleHiddenAt,
			"updated should be hidden before title")
	}
}

func TestComputeLayout_WideDoesNotHide(t *testing.T) {
	// At a wide terminal, nothing should be hidden.
	layout := computeLayout(200, defaultColumns())
	require.Empty(t, layout.hidden, "nothing should be hidden on a wide terminal")
}

func TestRender_VeryNarrow_HidesColumns(t *testing.T) {
	// At a very narrow width, the rendered table should have fewer header columns.
	models := testModels("owner")[:1]
	cli := &cli.CLI{}
	cli.Normalize(&config.Config{
		Default: config.Defaults{
			Limit:  constant.DefaultLimit,
			State:  constant.ValueOpen,
			Output: constant.ValueTable,
			Sort:   constant.ValueName,
			Match:  "title",
		},
	})

	// Wide: should have TITLE, PR, CREATED, UPDATED in header.
	rWide := testPRL.newTableRenderer(cli, true, 200)
	rtWide := rWide.Render(models)
	wideHeader := strings.Fields(ansi.Strip(rtWide.Header))

	// Very narrow: should have fewer columns.
	rNarrow := testPRL.newTableRenderer(cli, true, 40)
	rtNarrow := rNarrow.Render(models)
	narrowHeader := strings.Fields(ansi.Strip(rtNarrow.Header))

	require.Less(t, len(narrowHeader), len(wideHeader),
		"narrow terminal should show fewer columns than wide")
	// PR column should always be present.
	require.Contains(t, narrowHeader, "PR", "PR column should always be visible")
}

// --- Render does not mutate input ---

func TestRender_DoesNotMutateInput(t *testing.T) {
	models := testModels("owner")
	// Copy the first item's title for comparison.
	firstTitle := models[0].Title
	lastTitle := models[len(models)-1].Title

	r := newTestRenderer(simpleColumns())
	_ = r.Render(models)

	// Input slice order should be unchanged.
	require.Equal(t, firstTitle, models[0].Title)
	require.Equal(t, lastTitle, models[len(models)-1].Title)
}

// --- SortRows tests ---

func TestSortRows_ByString(t *testing.T) {
	models := testModels("owner")
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	sorted := table.SortRows(rt.Rows, r.Columns(), "repo", true)
	require.Len(t, sorted, 3)
	require.Equal(t, "alpha", sorted[0].Item.Repo)
	require.Equal(t, "bravo", sorted[1].Item.Repo)
	require.Equal(t, "charlie", sorted[2].Item.Repo)
}

func TestSortRows_ByStringDescending(t *testing.T) {
	models := testModels("owner")
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	sorted := table.SortRows(rt.Rows, r.Columns(), "repo", false)
	require.Len(t, sorted, 3)
	require.Equal(t, "charlie", sorted[0].Item.Repo)
	require.Equal(t, "bravo", sorted[1].Item.Repo)
	require.Equal(t, "alpha", sorted[2].Item.Repo)
}

func TestSortRows_ByInt(t *testing.T) {
	models := testModels("owner")
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["number"]})
	rt := r.Render(models)

	sorted := table.SortRows(rt.Rows, r.Columns(), "number", true)
	require.Len(t, sorted, 3)
	require.Equal(t, 1, sorted[0].Item.Number)
	require.Equal(t, 2, sorted[1].Item.Number)
	require.Equal(t, 3, sorted[2].Item.Number)
}

func TestSortRows_ByTime(t *testing.T) {
	models := testModels("owner")
	defs := testPRL.allColumnDefs(tableLayout{})
	r := newTestRenderer([]Column{defs["created"]})
	rt := r.Render(models)

	sorted := table.SortRows(rt.Rows, r.Columns(), "created", true)
	require.Len(t, sorted, 3)
	// Ascending: oldest first
	require.Equal(t, "oldest PR", sorted[0].Item.Title)
	require.Equal(t, "newest PR", sorted[2].Item.Title)
}

func TestSortRows_UnknownColumn(t *testing.T) {
	models := testModels("owner")
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	// Unknown column returns input unchanged.
	sorted := table.SortRows(rt.Rows, r.Columns(), "nonexistent", true)
	require.Equal(t, rt.Rows, sorted)
}

func TestSortRows_Stable(t *testing.T) {
	// Create PRs with same repo name to test stability.
	now := time.Now().UTC()
	prs := []github.PullRequest{
		{
			Number:     1,
			Title:      "first",
			URL:        "u",
			State:      "open",
			Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
			Author:     github.Author{Login: "a"},
			CreatedAt:  now.Add(-3 * time.Hour),
			UpdatedAt:  now,
		},
		{
			Number:     2,
			Title:      "second",
			URL:        "u",
			State:      "open",
			Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
			Author:     github.Author{Login: "b"},
			CreatedAt:  now.Add(-2 * time.Hour),
			UpdatedAt:  now,
		},
		{
			Number:     3,
			Title:      "third",
			URL:        "u",
			State:      "open",
			Repository: github.Repository{Name: "repo", NameWithOwner: "owner/repo"},
			Author:     github.Author{Login: "c"},
			CreatedAt:  now.Add(-1 * time.Hour),
			UpdatedAt:  now,
		},
	}
	models := testModelsFrom(prs, "owner")
	r := newTestRenderer(simpleColumns(), table.WithReverse(false))
	rt := r.Render(models)

	// Sort by repo (all same) - order should be preserved (stable).
	sorted := table.SortRows(rt.Rows, r.Columns(), "repo", true)
	require.Equal(t, "first", sorted[0].Item.Title)
	require.Equal(t, "second", sorted[1].Item.Title)
	require.Equal(t, "third", sorted[2].Item.Title)
}

// --- RenderedTable.String() tests ---

func TestRenderedTable_String(t *testing.T) {
	models := testModels("owner")[:2]
	r := newTestRenderer(simpleColumns())
	rt := r.Render(models)

	s := rt.String()
	lines := strings.Split(s, constant.Newline)
	// Header + 2 data lines
	require.Len(t, lines, 3)
	// First line is header
	require.Equal(t, rt.Header, lines[0])
	// Remaining lines are row displays
	require.Equal(t, rt.Rows[0].Display, lines[1])
	require.Equal(t, rt.Rows[1].Display, lines[2])
}

func TestRenderedTable_String_Empty(t *testing.T) {
	rt := table.RenderedTable[PRRowModel]{}
	require.Empty(t, rt.String())
}

// testPRs returns 3 PRs ordered oldest to newest by CreatedAt.
func testPRs() []github.PullRequest {
	now := time.Now().UTC()
	return []github.PullRequest{
		{
			Number:     1,
			Title:      "oldest PR",
			URL:        "https://github.com/owner/alpha/pull/1",
			State:      "open",
			Repository: github.Repository{Name: "alpha", NameWithOwner: "owner/alpha"},
			Author:     github.Author{Login: "alice"},
			CreatedAt:  now.Add(-3 * time.Hour),
			UpdatedAt:  now.Add(-1 * time.Hour),
		},
		{
			Number:     2,
			Title:      "middle PR",
			URL:        "https://github.com/owner/bravo/pull/2",
			State:      "merged",
			Repository: github.Repository{Name: "bravo", NameWithOwner: "owner/bravo"},
			Author:     github.Author{Login: "bob"},
			CreatedAt:  now.Add(-2 * time.Hour),
			UpdatedAt:  now.Add(-2 * time.Hour),
		},
		{
			Number:     3,
			Title:      "newest PR",
			URL:        "https://github.com/owner/charlie/pull/3",
			State:      "closed",
			Repository: github.Repository{Name: "charlie", NameWithOwner: "owner/charlie"},
			Author:     github.Author{Login: "carol"},
			CreatedAt:  now.Add(-1 * time.Hour),
			UpdatedAt:  now.Add(-3 * time.Hour),
		},
	}
}

// testModels builds PRRowModels from testPRs with the given ownerFilter.
func testModels(ownerFilter string) []PRRowModel {
	return buildPRRowModels(testPRs(), ownerFilter, nil)
}

// testModelsFrom builds PRRowModels from the given PRs with the given ownerFilter.
func testModelsFrom(prs []github.PullRequest, ownerFilter string) []PRRowModel {
	return buildPRRowModels(prs, ownerFilter, nil)
}

// newTestRenderer creates a table.Renderer with tty=true and prl's default reverse
// (newest at top). Extra options override the defaults.
func newTestRenderer(columns []Column, opts ...table.Option) *table.Renderer[PRRowModel] {
	return newTestRendererWithTTY(columns, true, opts...)
}

func newTestRendererWithTTY(
	columns []Column, tty bool, opts ...table.Option,
) *table.Renderer[PRRowModel] {
	ansiOpts := []ansi.Option{ansi.WithTerminal(tty)}
	if !tty {
		ansiOpts = append(ansiOpts, ansi.WithHyperlinkFallback(ansi.HyperlinkFallbackURL))
	}
	ctx := table.NewRenderContext(testPRL, ansi.New(ansiOpts...))
	// prl default: newest at top -> clib WithReverse(true).
	allOpts := []table.Option{table.WithReverse(true)}
	allOpts = append(allOpts, opts...)
	return table.NewRenderer[PRRowModel](columns, ctx, allOpts...)
}

// simpleColumns returns minimal columns (repo, number) for testing ordering/indexing.
func simpleColumns() []Column {
	defs := testPRL.allColumnDefs(tableLayout{})
	return []Column{defs["repo"], defs["number"]}
}

// extractVisibleColumn extracts the visible text of a given column index from aligned output.
// Strips ANSI for field splitting only. Skips header (line 0). Returns values in display order.
func extractVisibleColumn(output string, col int) []string {
	lines := strings.Split(output, constant.Newline)
	var vals []string
	for i, line := range lines {
		if i == 0 { // skip header
			continue
		}
		fields := strings.Fields(ansi.Strip(line))
		if col < len(fields) {
			vals = append(vals, fields[col])
		}
	}
	return vals
}

func visibleIndex(s, substr string) int {
	before, _, ok := strings.Cut(s, substr)
	if !ok {
		return -1
	}
	return lipgloss.Width(before)
}

func testCLI() *cli.CLI {
	cli := &cli.CLI{}
	cli.Normalize(&config.Config{
		Default: config.Defaults{
			Limit:  constant.DefaultLimit,
			State:  constant.ValueOpen,
			Output: constant.ValueTable,
			Sort:   constant.ValueName,
			Match:  "title",
		},
	})
	return cli
}
