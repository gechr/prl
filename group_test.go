package main

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/search"
	xansi "github.com/gechr/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestParseGroupKey(t *testing.T) {
	tests := []struct {
		input string
		want  cli.GroupKey
		ok    bool
	}{
		{"author", cli.GroupAuthor, true},
		{"a", cli.GroupAuthor, true},
		{"Repo", cli.GroupRepo, true},
		{"repository", cli.GroupRepo, true},
		{"owner", cli.GroupOwner, true},
		{"org", cli.GroupOwner, true},
		{"STATE", cli.GroupState, true},
		{"draft", cli.GroupDraft, true},
		{"labels", cli.GroupLabel, true},
		{"  author  ", cli.GroupAuthor, true},
		{"nonsense", 0, false},
		{"", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, ok := cli.ParseGroupKey(tt.input)
			require.Equal(t, tt.ok, ok)
			if tt.ok {
				require.Equal(t, tt.want, got)
			}
		})
	}
}

func TestBuildGroupNodes_CountsAndOrder(t *testing.T) {
	nodes := buildGroupNodes(groupTestPRs(), []cli.GroupKey{cli.GroupAuthor}, false)

	require.Equal(t, []groupNode{
		{Value: "alice", Count: 2},
		{Value: "bob", Count: 1},
	}, nodes)
}

func TestBuildGroupNodes_Nested(t *testing.T) {
	nodes := buildGroupNodes(groupTestPRs(), []cli.GroupKey{cli.GroupRepo, cli.GroupAuthor}, false)

	require.Equal(t, []groupNode{
		{
			Value: "acme/api",
			Count: 2,
			Children: []groupNode{
				{Value: "alice", Count: 1},
				{Value: "bob", Count: 1},
			},
		},
		{
			Value:    "acme/web",
			Count:    1,
			Children: []groupNode{{Value: "alice", Count: 1}},
		},
	}, nodes)
}

func TestBuildGroupNodes_StripsCommonOwner(t *testing.T) {
	nodes := buildGroupNodes(groupTestPRs(), []cli.GroupKey{cli.GroupRepo}, true)

	require.Equal(t, []groupNode{
		{Value: "api", Count: 2},
		{Value: "web", Count: 1},
	}, nodes)
}

func TestBuildGroupNodes_LabelFansOut(t *testing.T) {
	nodes := buildGroupNodes(groupTestPRs(), []cli.GroupKey{cli.GroupLabel}, false)

	require.Equal(t, []groupNode{
		{Value: "bug", Count: 2},
		{Value: groupNoneValue, Count: 1},
		{Value: "urgent", Count: 1},
	}, nodes)
}

func TestBuildGroupNodes_StateTieBreaksByLifecycle(t *testing.T) {
	prs := []github.PullRequest{
		{State: constant.ValueClosed},
		{State: constant.ValueOpen},
		{State: constant.ValueMerged},
	}
	nodes := buildGroupNodes(prs, []cli.GroupKey{cli.GroupState}, false)

	require.Equal(t, []groupNode{
		{Value: constant.ValueMerged, Count: 1},
		{Value: constant.ValueOpen, Count: 1},
		{Value: constant.ValueClosed, Count: 1},
	}, nodes)
}

func TestBuildGroupNodes_DraftAndTie(t *testing.T) {
	nodes := buildGroupNodes(groupTestPRs(), []cli.GroupKey{cli.GroupDraft}, false)

	require.Equal(t, []groupNode{
		{Value: constant.ValueReady, Count: 2},
		{Value: constant.ValueDraft, Count: 1},
	}, nodes)
}

func TestCommonOwner(t *testing.T) {
	require.Equal(t, "acme", commonOwner(groupTestPRs()))
	require.Empty(t, commonOwner(nil))

	mixed := []github.PullRequest{
		{Repository: github.Repository{NameWithOwner: "acme/api"}},
		{Repository: github.Repository{NameWithOwner: "other/web"}},
	}
	require.Empty(t, commonOwner(mixed))
}

func TestShouldStripGroupRepoOwner(t *testing.T) {
	prs := groupTestPRs()
	require.True(t, shouldStripGroupRepoOwner(prs, nil))
	require.True(t, shouldStripGroupRepoOwner(prs, []string{"acme"}))
	require.False(t, shouldStripGroupRepoOwner(prs, []string{"acme", "other"}))
	require.True(t, shouldStripGroupRepoOwner(prs, []string{"acme", "!other"}))
}

func TestGroupValues_MissingAuthorAndOwner(t *testing.T) {
	pr := github.PullRequest{}
	require.Equal(t, []string{groupNoneValue}, groupValues(pr, cli.GroupAuthor, false))
	require.Equal(t, []string{groupNoneValue}, groupValues(pr, cli.GroupOwner, false))

	owned := github.PullRequest{
		Repository: github.Repository{Name: "api", NameWithOwner: "acme/api"},
	}
	require.Equal(t, []string{"acme"}, groupValues(owned, cli.GroupOwner, false))
	require.Equal(t, []string{"api"}, groupValues(owned, cli.GroupRepo, true))
}

func TestGroupSearchQualifier(t *testing.T) {
	repoPR := github.PullRequest{
		Repository: github.Repository{Name: "api", NameWithOwner: "acme/api"},
	}
	tests := []struct {
		name  string
		key   cli.GroupKey
		value string
		prs   []github.PullRequest
		want  string
	}{
		{"author", cli.GroupAuthor, "alice", nil, "author:alice"},
		{"missing author", cli.GroupAuthor, groupNoneValue, nil, ""},
		{"short repo", cli.GroupRepo, "api", []github.PullRequest{repoPR}, "repo:acme/api"},
		{"owner", cli.GroupOwner, "acme", nil, "user:acme"},
		{"merged", cli.GroupState, constant.ValueMerged, nil, "is:merged"},
		{"open", cli.GroupState, constant.ValueOpen, nil, "state:open"},
		{"closed", cli.GroupState, constant.ValueClosed, nil, "state:closed is:unmerged"},
		{"draft", cli.GroupDraft, constant.ValueDraft, nil, "draft:true"},
		{"ready", cli.GroupDraft, constant.ValueReady, nil, "draft:false"},
		{"label", cli.GroupLabel, "help wanted", nil, `label:"help wanted"`},
		{"missing label", cli.GroupLabel, groupNoneValue, nil, "no:label"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, groupSearchQualifier(tt.key, tt.value, tt.prs))
		})
	}
}

func TestGroupSearchQuery_ReplacesBroadAuthorScope(t *testing.T) {
	params := groupTestSearchParams(
		search.QueryTerm{Query: "is:pr"},
		search.QueryTerm{Query: "archived:false"},
		search.QueryTerm{Query: "user:acme", Key: cli.GroupOwner, Grouped: true},
		search.QueryTerm{Query: "created:>=2026-01-01"},
		search.QueryTerm{
			Query:   "(author:alice OR author:bob OR author:carol)",
			Key:     cli.GroupAuthor,
			Grouped: true,
		},
	)

	repoPath := []search.GroupFilter{{
		Key:   cli.GroupRepo,
		Query: "repo:acme/api",
	}}
	require.Equal(
		t,
		"is:pr archived:false user:acme created:>=2026-01-01 "+
			"repo:acme/api (author:alice OR author:bob OR author:carol)",
		params.GroupQuery(repoPath),
	)

	authorPath := slices.Clone(repoPath)
	authorPath = append(authorPath, search.GroupFilter{
		Key:   cli.GroupAuthor,
		Query: "author:alice",
	})
	require.Equal(
		t,
		"is:pr archived:false user:acme created:>=2026-01-01 "+
			"repo:acme/api author:alice",
		params.GroupQuery(authorPath),
	)
}

func TestBuildGroupNodesWithLinks_AccumulatesAncestorFilters(t *testing.T) {
	params := groupTestSearchParams(
		search.QueryTerm{Query: "is:pr"},
		search.QueryTerm{Query: "archived:false"},
	)
	baseQuery := params.Query
	prs := groupTestPRs()
	nodes := buildGroupNodesWithLinks(
		prs, []cli.GroupKey{cli.GroupRepo, cli.GroupAuthor, cli.GroupState}, true, params,
	)

	api := nodes[0]
	require.Equal(t, "api", api.Value)
	require.Equal(t, search.RepoPullsURL("acme/api", baseQuery), api.url)

	alice := api.Children[0]
	require.Equal(t, "alice", alice.Value)
	require.Equal(
		t,
		search.RepoPullsURL("acme/api", baseQuery+" author:alice"),
		alice.url,
	)
	require.Equal(
		t,
		search.RepoPullsURL(
			"acme/api",
			baseQuery+" author:alice state:open",
		),
		alice.Children[0].url,
	)

	bob := api.Children[1]
	require.Equal(t, "bob", bob.Value)
	require.Equal(
		t,
		search.RepoPullsURL(
			"acme/api",
			baseQuery+" author:bob is:merged",
		),
		bob.Children[0].url,
	)

	nodes = buildGroupNodesWithLinks(
		prs, []cli.GroupKey{cli.GroupRepo, cli.GroupState, cli.GroupAuthor}, true, params,
	)
	api = nodes[0]
	merged := api.Children[0]
	require.Equal(t, constant.ValueMerged, merged.Value)
	require.Equal(
		t,
		search.RepoPullsURL("acme/api", baseQuery+" is:merged"),
		merged.url,
	)
	require.Equal(t, "bob", merged.Children[0].Value)
	require.Equal(
		t,
		search.RepoPullsURL(
			"acme/api",
			baseQuery+" is:merged author:bob",
		),
		merged.Children[0].url,
	)
}

func TestGroupNodeLabel_HyperlinksNestedSearch(t *testing.T) {
	params := groupTestSearchParams(
		search.QueryTerm{Query: "is:pr"},
		search.QueryTerm{Query: "archived:false"},
	)
	nodes := buildGroupNodesWithLinks(
		groupTestPRs(),
		[]cli.GroupKey{cli.GroupRepo, cli.GroupAuthor, cli.GroupState},
		true,
		params,
	)
	merged := nodes[0].Children[1].Children[0]
	wantURL := search.RepoPullsURL(
		"acme/api",
		params.Query+" author:bob is:merged",
	)
	require.Equal(t, wantURL, merged.url)

	want := xansi.Force().Hyperlink(
		wantURL,
		styleGroupName(constant.ValueMerged, colorMerged),
	) + " " + styleDim.Render("(1)")
	require.Equal(
		t,
		want,
		groupNodeLabel(
			merged,
			2,
			[]cli.GroupKey{cli.GroupRepo, cli.GroupAuthor, cli.GroupState},
			true,
			nil,
		),
	)
	require.Equal(
		t,
		"merged (1)",
		groupNodeLabel(
			merged,
			2,
			[]cli.GroupKey{cli.GroupRepo, cli.GroupAuthor, cli.GroupState},
			false,
			nil,
		),
	)
}

func TestGroupNodeLabel_TopLevelHeaderDoesNotConsumeEntityColor(t *testing.T) {
	header := groupNode{
		Value: "api",
		Count: 1,
		Children: []groupNode{{
			Value: "alice",
			Count: 1,
		}},
	}
	var assigned []string
	assign := func(key string) color.Color {
		assigned = append(assigned, key)
		return colorRed
	}

	groupNodeLabel(header, 0, []cli.GroupKey{cli.GroupRepo, cli.GroupAuthor}, true, assign)
	require.Empty(t, assigned)

	groupNodeLabel(
		header.Children[0],
		1,
		[]cli.GroupKey{cli.GroupRepo, cli.GroupAuthor},
		true,
		assign,
	)
	require.Equal(t, []string{"alice"}, assigned)
}

func TestRenderGroup_Text(t *testing.T) {
	out, err := renderGroup(
		groupTestPRs(),
		[]cli.GroupKey{cli.GroupAuthor},
		false,
		false,
		nil,
		0,
		0,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := "alice (2)\n" +
		"bob (1)"
	require.Equal(t, want, out)
}

func TestRenderGroup_ResolvesAuthorNames(t *testing.T) {
	resolver := &author.Resolver{
		Names: map[string]string{
			"alice": "Alice Example",
			"bob":   "Bob Person",
		},
	}
	out, err := renderGroup(
		groupTestPRs(),
		[]cli.GroupKey{cli.GroupRepo, cli.GroupAuthor},
		false,
		false,
		nil,
		0,
		0,
		resolver,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := "api (2)\n" +
		"├─ Alice Example (1)\n" +
		"└─ Bob Person (1)\n" +
		"\n" +
		"web (1)\n" +
		"└─ Alice Example (1)"
	require.Equal(t, want, out)
}

func TestRenderGroup_JSONResolvesAuthorNames(t *testing.T) {
	resolver := &author.Resolver{
		Names: map[string]string{"alice": "Alice Example"},
	}
	out, err := renderGroup(
		groupTestPRs(),
		[]cli.GroupKey{cli.GroupAuthor},
		true,
		false,
		nil,
		0,
		0,
		resolver,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := `[
  {
    "value": "Alice Example",
    "count": 2
  },
  {
    "value": "bob",
    "count": 1
  }
]`
	require.Equal(t, want, out)
}

func TestGroupJoin_PadsWithWidthMethod(t *testing.T) {
	// A VS16 emoji measures one cell under wcwidth and two under grapheme
	// clustering, so the padding that aligns the next column differs.
	cols := [][]string{{"⬆️ a", "bbbbb"}, {"x", "y"}}

	for _, tc := range []struct {
		name   string
		method xansi.Method
	}{
		{"wcwidth", xansi.WcWidth},
		{"grapheme", xansi.GraphemeWidth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := groupJoin(cols, tc.method)

			emojiRow, _, _ := strings.Cut(lines[0], "x")
			plainRow, _, _ := strings.Cut(lines[1], "y")
			require.Equal(t,
				tc.method.StringWidth(plainRow),
				tc.method.StringWidth(emojiRow),
			)
		})
	}
}

func TestGroupGrid_ColumnMajor(t *testing.T) {
	blocks := [][]string{
		{"alice (5)"}, {"bob (4)"}, {"carol (3)"}, {"dave (2)"}, {"erin (1)"},
	}
	// One row per block won't fit 30 columns, so the grid settles on
	// two-tall columns, read top-to-bottom then across.
	lines := groupGrid(blocks, false, 30, 0, xansi.WcWidth)

	require.Equal(t, []string{
		"alice (5)  carol (3)  erin (1)",
		"bob (4)    dave (2)",
	}, lines)
}

func TestGroupGrid_BalancesColumns(t *testing.T) {
	mk := func(prefix string, n int) []string {
		lines := make([]string, 0, n)
		for i := range n {
			lines = append(lines, fmt.Sprintf("%s%d", prefix, i))
		}
		return lines
	}
	blocks := [][]string{mk("a", 10), mk("b", 8), mk("c", 9), mk("d", 4), mk("e", 3)}
	// Greedy filling to the 13-line height limit would tuck block d under c
	// and give e its own column; balancing re-cuts at the smallest height
	// that still yields four columns, pairing d+e in the last one instead.
	lines := groupGrid(blocks, false, 80, 13, xansi.WcWidth)

	require.Len(t, lines, 10)
	require.Equal(t, "a0  b0  c0  d0", lines[0])
	require.Equal(t, "a4  b4  c4  e0", lines[4])
	require.Equal(t, "a9", lines[9])
}

func TestGroupGrid_FlowsLeftToRightWhenShorter(t *testing.T) {
	mk := func(prefix string, n int) []string {
		lines := make([]string, 0, n)
		for i := range n {
			lines = append(lines, fmt.Sprintf("%s-%d", prefix, i))
		}
		return lines
	}
	blocks := [][]string{
		mk("item-a", 10),
		mk("item-b", 8),
		mk("item-c", 7),
		mk("item-d", 3),
		mk("item-e", 2),
	}

	lines := groupGrid(blocks, true, 28, 10, xansi.WcWidth)

	require.Len(t, lines, 11)
	require.Equal(t, "item-a-0  item-b-0  item-c-0", lines[0])
	require.Equal(t, "item-a-7  item-b-7", lines[7])
	require.Equal(t, "item-a-8            item-d-0", lines[8])
	require.Equal(t, "item-a-9  item-e-0  item-d-1", lines[9])
	require.Equal(t, "          item-e-1  item-d-2", lines[10])
}

func TestRenderGroup_GridFillsWidth(t *testing.T) {
	// All four buckets fit side by side in an 80-column terminal, so the
	// breakdown collapses to a single row.
	prs := make([]github.PullRequest, 0, 10)
	for _, a := range []struct {
		login string
		n     int
	}{{"alice", 4}, {"bob", 3}, {"carol", 2}, {"dave", 1}} {
		for range a.n {
			prs = append(prs, github.PullRequest{Author: github.Author{Login: a.login}})
		}
	}
	out, err := renderGroup(
		prs,
		[]cli.GroupKey{cli.GroupAuthor},
		false,
		false,
		nil,
		80,
		0,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := "alice (4)  bob (3)  carol (2)  dave (1)"
	require.Equal(t, want, out)
}

func TestRenderGroup_FitsHeightStacks(t *testing.T) {
	// With plenty of terminal height, the breakdown stays a single stacked
	// column even though the buckets would fit side by side.
	prs := make([]github.PullRequest, 0, 10)
	for _, a := range []struct {
		login string
		n     int
	}{{"alice", 4}, {"bob", 3}, {"carol", 2}, {"dave", 1}} {
		for range a.n {
			prs = append(prs, github.PullRequest{Author: github.Author{Login: a.login}})
		}
	}
	out, err := renderGroup(
		prs,
		[]cli.GroupKey{cli.GroupAuthor},
		false,
		false,
		nil,
		80,
		40,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := "alice (4)\n" +
		"bob (3)\n" +
		"carol (2)\n" +
		"dave (1)"
	require.Equal(t, want, out)
}

func TestRenderGroup_NoWidthStacks(t *testing.T) {
	// The same data with no known terminal width stays a single stacked column.
	prs := make([]github.PullRequest, 0, 10)
	for _, a := range []struct {
		login string
		n     int
	}{{"alice", 4}, {"bob", 3}, {"carol", 2}, {"dave", 1}} {
		for range a.n {
			prs = append(prs, github.PullRequest{Author: github.Author{Login: a.login}})
		}
	}
	out, err := renderGroup(
		prs,
		[]cli.GroupKey{cli.GroupAuthor},
		false,
		false,
		nil,
		0,
		0,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := "alice (4)\n" +
		"bob (3)\n" +
		"carol (2)\n" +
		"dave (1)"
	require.Equal(t, want, out)
}

func TestRenderGroup_TextNested(t *testing.T) {
	out, err := renderGroup(
		groupTestPRs(),
		[]cli.GroupKey{cli.GroupRepo, cli.GroupAuthor},
		false,
		false,
		nil,
		0,
		0,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := "api (2)\n" +
		"├─ alice (1)\n" +
		"└─ bob (1)\n" +
		"\n" +
		"web (1)\n" +
		"└─ alice (1)"
	require.Equal(t, want, out)
}

func TestRenderGroup_NestedGrid(t *testing.T) {
	// With a known width, nested group blocks flow into side-by-side columns
	// instead of one long stack.
	out, err := renderGroup(
		groupTestPRs(),
		[]cli.GroupKey{cli.GroupRepo, cli.GroupAuthor},
		false,
		false,
		nil,
		30,
		0,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := "api (2)       web (1)\n" +
		"├─ alice (1)  └─ alice (1)\n" +
		"└─ bob (1)"
	require.Equal(t, want, out)
}

func TestRenderGroup_JSON(t *testing.T) {
	out, err := renderGroup(
		groupTestPRs(),
		[]cli.GroupKey{cli.GroupState},
		true,
		false,
		nil,
		0,
		0,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	want := `[
  {
    "value": "merged",
    "count": 2
  },
  {
    "value": "open",
    "count": 1
  }
]`
	require.Equal(t, want, out)
}

func TestRenderGroup_Empty(t *testing.T) {
	out, err := renderGroup(
		nil,
		[]cli.GroupKey{cli.GroupAuthor},
		false,
		false,
		nil,
		0,
		0,
		nil,
		nil,
		true,
		xansi.WcWidth,
	)
	require.NoError(t, err)

	require.Empty(t, out)
}

func groupTestSearchParams(terms ...search.QueryTerm) *search.Params {
	queries := make([]string, len(terms))
	for i, term := range terms {
		queries[i] = term.Query
	}
	return &search.Params{
		Query:      strings.Join(queries, " "),
		QueryTerms: terms,
	}
}

func groupTestPRs() []github.PullRequest {
	return []github.PullRequest{
		{
			Author:     github.Author{Login: "alice"},
			Repository: github.Repository{Name: "api", NameWithOwner: "acme/api"},
			State:      constant.ValueOpen,
			IsDraft:    true,
			Labels:     []github.Label{{Name: "bug"}, {Name: "urgent"}},
		},
		{
			Author:     github.Author{Login: "alice"},
			Repository: github.Repository{Name: "web", NameWithOwner: "acme/web"},
			State:      constant.ValueMerged,
			Labels:     []github.Label{{Name: "bug"}},
		},
		{
			Author:     github.Author{Login: "bob"},
			Repository: github.Repository{Name: "api", NameWithOwner: "acme/api"},
			State:      constant.ValueMerged,
		},
	}
}
