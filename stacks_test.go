package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/canvas"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep/reel"
	"github.com/charmbracelet/x/ansi"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/table"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func stackTestPRs() []github.PullRequest {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	repo := github.Repository{Name: "repo", NameWithOwner: "owner/repo"}
	stack := &github.Stack{ID: "example-stack", BaseRefName: "main"}
	prs := make([]github.PullRequest, 4)
	for i := range prs {
		prs[i] = github.PullRequest{
			Number: i + 1, Title: "middle", State: constant.ValueOpen,
			Repository: repo, HeadRepoNWO: repo.NameWithOwner,
			HeadRefName: fmt.Sprintf("feature/layer-%d", i+1), BaseRefName: "main",
			CreatedAt: now, UpdatedAt: now, Author: github.Author{Login: "middle"},
			URL: fmt.Sprintf("https://github.com/owner/repo/pull/%d", i+1),
		}
		if i < 3 {
			prs[i].Stack = stack
			prs[i].StackPosition = i + 1
		}
	}
	// Both children have extreme sort values, straddling the representative.
	prs[0].Title, prs[0].Number, prs[0].Author.Login = "aardvark", 1, "aardvark"
	prs[0].CreatedAt, prs[0].UpdatedAt = now.Add(-time.Hour), now.Add(time.Hour)
	prs[1].Title, prs[1].Number, prs[1].Author.Login = "zulu", 99, "zulu"
	prs[1].CreatedAt, prs[1].UpdatedAt = now.Add(time.Hour), now.Add(-time.Hour)
	prs[2].Number = 2
	prs[3].Title, prs[3].Number, prs[3].Author.Login = "zulu", 10, "zulu"
	prs[3].CreatedAt, prs[3].UpdatedAt = now.Add(time.Minute), now.Add(time.Minute)
	return prs
}

func stackRows(prs []github.PullRequest) []TableRow {
	models := buildPRRowModels(prs, "", nil)
	rows := make([]TableRow, len(models))
	for i, model := range models {
		rows[i].Item = model
	}
	return rows
}

func stackRowNumbers(rows []TableRow) []int {
	result := make([]int, len(rows))
	for i, row := range rows {
		result[i] = row.Item.Number
	}
	return result
}

func newStackTestModel(t *testing.T) tuiModel {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := tuiModel{
		items: buildPRRowModels(stackTestPRs(), "", nil),
		p:     testPRL,
		cli:   testCLI(),
		cfg: &config.Config{
			TUI: config.TUIConfig{Stacks: config.TUIStacksConfig{Enabled: true}},
		},
		width:       160,
		height:      16,
		tty:         true,
		styles:      newTuiStyles(),
		filterInput: textinput.New(),
		selected:    make(github.PRKeys),
		sortColumn:  constant.ColNumber,
		sortAsc:     true,
	}
	m.cli.Columns.Values = []string{
		constant.ColTitle,
		constant.ColRef,
		constant.ColNumber,
		constant.ValueCreated,
		constant.ValueUpdated,
	}
	m.header, m.rows, m.colWidths = m.rerender()
	return m
}

func TestStackSortUsesOnlyTopPR(t *testing.T) {
	for _, column := range []string{constant.ColTitle, constant.ColNumber, constant.ColAuthor, constant.ValueCreated, constant.ValueUpdated} {
		for _, asc := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/ascending=%t", column, asc), func(t *testing.T) {
				defs := testPRL.allColumnDefs(tableLayout{})
				columns := []Column{defs[column]}
				renderer := newTestRenderer(columns, table.WithReverse(false))
				rows := renderer.Render(buildPRRowModels(stackTestPRs(), "", nil)).Rows
				grouped := groupStackRows(rows, columns, column, asc)
				want := []int{2, 99, 1, 10}
				if !asc {
					want = []int{10, 2, 99, 1}
				}
				require.Equal(t, want, stackRowNumbers(grouped))
			})
		}
	}
}

func TestStackDefaultOrderUsesTopPRPosition(t *testing.T) {
	prs := stackTestPRs()
	rows := stackRows([]github.PullRequest{prs[0], prs[3], prs[2], prs[1]})
	grouped := groupStackRows(rows, nil, "", false)
	require.Equal(t, []int{10, 2, 99, 1}, stackRowNumbers(grouped))
	require.Equal(t, "repo · feature/layer… · 3 PRs onto main", grouped[1].Item.StackHeader)
}

func TestStackNativeIdentityHandlesMissingIntermediatePR(t *testing.T) {
	prs := stackTestPRs()
	grouped := groupStackRows(stackRows([]github.PullRequest{prs[0], prs[2]}), nil, "", false)
	require.Equal(t, []int{2, 1}, stackRowNumbers(grouped))
	require.Equal(t, grouped[0].Item.StackKey, grouped[1].Item.StackKey)
	require.Equal(t, "repo · feature/layer… · 2 PRs onto main", grouped[0].Item.StackHeader)
}

func TestStackLegacyBranchChain(t *testing.T) {
	prs := stackTestPRs()[:3]
	for i := range prs {
		prs[i].Stack = nil
		if i > 0 {
			prs[i].BaseRefName = prs[i-1].HeadRefName
		}
	}
	grouped := groupStackRows(stackRows(prs), nil, "", false)
	require.Equal(t, []int{2, 99, 1}, stackRowNumbers(grouped))
	require.NotEmpty(t, grouped[0].Item.StackKey)
}

func TestStackLegacyRejectsAmbiguousOrUnrelatedBranches(t *testing.T) {
	for _, scenario := range []string{"fork", "different repo", "branching", "duplicate head", "cycle"} {
		t.Run(scenario, func(t *testing.T) {
			prs := stackTestPRs()[:3]
			for i := range prs {
				prs[i].Stack = nil
			}
			prs[1].BaseRefName = prs[0].HeadRefName
			switch scenario {
			case "fork":
				prs[0].HeadRepoNWO = "fork/repo"
			case "different repo":
				prs[1].Repository = github.Repository{Name: "other", NameWithOwner: "owner/other"}
			case "branching":
				prs[2].BaseRefName = prs[0].HeadRefName
			case "duplicate head":
				prs[2].HeadRefName = prs[0].HeadRefName
			case "cycle":
				prs[0].BaseRefName = prs[1].HeadRefName
			}
			groups := stackGroups(stackRows(prs))
			require.Len(t, groups, 3)
			for _, group := range groups {
				require.Len(t, group, 1)
			}
		})
	}
}

func listClickAt(m tuiModel, x, y int) listRowClick {
	m.screen.listClick = listRowClick{}
	m.screen.root.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.screen.root.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	return m.screen.listClick
}

func TestStackListIDsAndHitTesting(t *testing.T) {
	m := newStackTestModel(t)
	lines := m.listLines()
	require.Len(t, lines, 5)
	labels := make([]string, len(lines))
	for i, line := range lines {
		labels[i] = line.label()
	}
	require.Equal(t, []string{"1", "1a", "1b", "1c", "2"}, labels)
	require.Equal(t, "1 ", ansi.Strip(m.renderTuiIndexLabel("1", false)))
	require.Equal(t, "1a", ansi.Strip(m.renderTuiIndexLabel("1a", false)))
	m.ensureScreen()
	require.Regexp(t, `(?m)^❯ 1a ├─ `, ansi.Strip(m.viewList().Content))
	require.Empty(t, listClickAt(m, 0, 1).pr, "expanded headers are not action targets")
	require.Equal(t, m.rowKeyAt(0), listClickAt(m, 0, 2).pr)
	require.Equal(t, []int{0, 3}, m.jumpIndices())
	for y := 1; y <= 4; y++ {
		require.Equal(
			t,
			m.rows[0].Item.StackKey,
			listClickAt(m, m.listPrefixWidth()-stackTreeWidth, y).stack,
		)
	}
	require.Empty(t, listClickAt(m, m.listPrefixWidth()+5, 2).stack, "PR title clicks do not fold")
}

func TestStackIndexWidthFollowsRefresh(t *testing.T) {
	m := newStackTestModel(t)
	prs := make([]github.PullRequest, stackAlphabetSize+1)
	stack := &github.Stack{ID: "stack"}
	for i := range prs {
		prs[i] = prtest.PR(i + 1)
		prs[i].Stack, prs[i].StackPosition = stack, i+1
	}
	for _, tc := range []struct {
		count, width int
	}{{26, 3}, {27, 4}, {1, 1}, {0, 1}} {
		items := buildPRRowModels(prs[:tc.count], "", nil)
		m, _ = updateModel(t, m, refreshResultMsg{items: items})
		require.Equal(t, tc.width, m.listIndexWidth(), "after refresh with %d entries", tc.count)
	}
}

func TestStackClickFollowsDisplayedGroup(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	prs := []github.PullRequest{
		prtest.PR(1),
		prtest.PR(2),
		prtest.PR(3),
		prtest.PR(4),
	}
	for i := range prs {
		prs[i].Stack = &github.Stack{ID: fmt.Sprintf("group-%d", i/2)}
		prs[i].StackPosition = i%2 + 1
	}
	m := listTUIModel(prs...)
	m.cfg.TUI.Stacks.Enabled = true
	m.applyWindowSize(100, 20)
	m.ensureScreen()
	m.View()
	first := m.listLines()[0].stackKey
	require.NotEmpty(t, first)
	body, ok := m.screen.root.Frame().Rect(prListID)
	require.True(t, ok)
	click := tea.MouseClickMsg{
		X:      m.listPrefixWidth() - stackTreeWidth,
		Y:      body.Min.Y,
		Button: tea.MouseLeft,
	}
	items := buildPRRowModels([]github.PullRequest{prs[2], prs[3], prs[0], prs[1]}, "", nil)
	m, _ = updateModel(t, m, refreshResultMsg{items: items})
	other := m.listLines()[0].stackKey
	require.NotEqual(t, first, other)
	m, _ = updateModel(t, m, click)
	require.True(t, m.collapsedStacks[first])
	require.False(t, m.collapsedStacks[other])
}

func TestStackConnectorClickFoldsAndExpands(t *testing.T) {
	for offset := -1; offset <= 2; offset++ {
		t.Run(fmt.Sprintf("line %d", offset+2), func(t *testing.T) {
			m := newStackTestModel(t)
			m.cursor = 2
			h := newTUIHarness(t, m)
			h.Locate(reel.Contains("├─")).Offset(0, offset).LeftClick().
				Wait("❯ 1  ▸").AssertNot([]string{"1a ", "1b ", "1c "})
			h.Locate(reel.Contains("▸")).LeftClick().Wait("❯ 1a ├─").
				Assert([]string{"1b ├─", "1c ╰─"})
		})
	}
}

func TestStackFoldPersistsAndSurvivesNewTopPR(t *testing.T) {
	m := newStackTestModel(t)
	key := m.rows[0].Item.StackKey
	m.toggleStack(key)
	state, err := config.LoadTUIState()
	require.NoError(t, err)
	require.Equal(t, []string{string(key)}, state.FoldedStacks)
	fresh := &config.Config{TUI: config.TUIConfig{Stacks: config.TUIStacksConfig{Enabled: true}}}
	config.ApplyTUIState(fresh, state)
	m.cfg = fresh
	m.collapsedStacks = foldedStackKeys(fresh.TUI.FoldedStacks)
	newTop := m.items[2]
	newTop.PR.Number, newTop.Number, newTop.PR.StackPosition = 100, 100, 4
	m.items = append(m.items, newTop)
	m.header, m.rows, m.colWidths = m.rerender()
	require.Len(t, m.listLines(), 2)
	require.Equal(t, key, m.listLines()[1].stackKey)
	m.toggleStack(key)
	state, err = config.LoadTUIState()
	require.NoError(t, err)
	require.Empty(t, state.FoldedStacks)
}

func TestStackTogglePersistsWithoutFetching(t *testing.T) {
	m := newStackTestModel(t)
	m.cursor = 1
	wantKey := m.rowKeyAt(m.cursor)
	m.optionsPicker = m.newFilterPicker()
	m.optionsPicker.Values[filterRowStacks] = filterChoiceIndex(filterRowStacks, filterChoiceFalse)
	model, cmd := m.applyFilterOptions()
	require.Nil(t, cmd)
	flat, ok := model.(tuiModel)
	require.True(t, ok)
	require.False(t, flat.cfg.TUI.Stacks.Enabled)
	require.Equal(t, wantKey, flat.rowKeyAt(flat.cursor))
	require.Len(t, flat.listLines(), 4)
	state, err := config.LoadTUIState()
	require.NoError(t, err)
	require.False(t, state.Stacks.Enabled)
	flat.optionsPicker = flat.newFilterPicker()
	flat.optionsPicker.Values[filterRowStacks] = filterChoiceIndex(
		filterRowStacks,
		filterChoiceTrue,
	)
	model, cmd = flat.applyFilterOptions()
	require.Nil(t, cmd)
	stacked, ok := model.(tuiModel)
	require.True(t, ok)
	require.Len(t, stacked.listLines(), 5)
	require.Equal(t, wantKey, stacked.rowKeyAt(stacked.cursor))
}

func TestStackFooterUsesDisplayedGroupNumbers(t *testing.T) {
	m := newStackTestModel(t) // displayed labels: 1, 1a, 1b, 1c, 2
	m.height -= m.listViewport() - 2
	for _, tc := range []struct {
		offset int
		want   string
	}{
		{0, "1-1/2 (50%)"},
		{2, "1-1/2 (50%)"},
		{3, "1-2/2 (100%)"},
	} {
		m.offset = tc.offset
		require.Equal(t, tc.want, ansi.Strip(m.listScrollPosition(m.listLines(), m.listViewport())))
	}
	m.toggleStack(m.rows[0].Item.StackKey)
	require.Empty(t, m.listScrollPosition(m.listLines(), m.listViewport()))
	m.height--
	require.Equal(
		t,
		"1-1/2 (50%)",
		ansi.Strip(m.listScrollPosition(m.listLines(), m.listViewport())),
	)
}

func TestStackViewportAccountsForHeader(t *testing.T) {
	m := newStackTestModel(t)
	m.height = 6
	m.cursor = 3
	m.offset = m.scrolledOffset()
	viewport := m.listViewport()
	require.Positive(t, m.offset)
	require.Less(t, m.cursorLinePosition(m.listLines()), m.offset+viewport)
	m.ensureScreen()
	m.View()
	y := m.cursorLinePosition(m.listLines()) - m.offset + 1
	require.Equal(t, m.rowKeyAt(m.cursor), listClickAt(m, 0, y).pr)
}

func TestStackFooterTracksAvailableActions(t *testing.T) {
	assertEnter := func(t *testing.T, m tuiModel, want string) {
		t.Helper()
		lines, top := footerLines(m)
		rect, ok := m.screen.root.Frame().Rect(footerKeyPrefix + key.Enter)
		require.True(t, ok)
		require.Equal(t, want, ansi.Cut(lines[rect.Min.Y-top], rect.Min.X, rect.Max.X))
	}

	m := newStackTestModel(t)
	m.ensureScreen()
	m.View()
	diff, ok := m.screen.root.Frame().Rect(footerKeyPrefix + tuiKeybindDiff)
	require.True(t, ok)

	m, _ = pressKey(t, m, key.Left)
	_, ok = m.footerKeyAt(diff.Min.X, diff.Min.Y)
	require.False(t, ok, "the previous frame still has the diff shortcut")

	for _, tc := range []struct {
		name        string
		selectedRow int
		batch       bool
	}{
		{name: "no selection", selectedRow: -1},
		{name: "folded selection", selectedRow: 1},
		{name: "visible selection", selectedRow: 3, batch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := m
			m.selected = make(github.PRKeys)
			if tc.selectedRow >= 0 {
				m.selected[m.rowKeyAt(tc.selectedRow)] = true
			}
			assertEnter(t, m, "enter expand")
			frame := m.screen.root.Frame()
			for _, binding := range []string{
				tuiKeybindFilter, tuiKeybindToggleRefresh, tuiKeybindOptions,
				tuiKeybindHelp, tuiKeybindQuit,
			} {
				_, ok := frame.Rect(bloom.ID(footerKeyPrefix + binding))
				require.True(t, ok, binding)
			}
			for _, binding := range []string{key.Space, tuiKeybindComment, tuiKeybindReview} {
				_, ok := frame.Rect(bloom.ID(footerKeyPrefix + binding))
				require.False(t, ok, binding)
			}
			for _, binding := range []string{
				tuiKeybindApprove, tuiKeybindDiff, tuiKeybindMerge, tuiKeybindClose,
				tuiKeybindOpen, tuiKeybindCopyURL,
			} {
				_, ok := frame.Rect(bloom.ID(footerKeyPrefix + binding))
				require.Equal(t, tc.batch, ok, binding)
			}
		})
	}

	m, _ = pressKey(t, m, key.Enter)
	assertEnter(t, m, "enter show")
	for _, binding := range []string{key.Space, tuiKeybindDiff, tuiKeybindComment} {
		_, ok := m.screen.root.Frame().Rect(bloom.ID(footerKeyPrefix + binding))
		require.True(t, ok, binding)
	}
}

func TestStackMetadataGraphQLShapeAndCache(t *testing.T) {
	var node graphQLSearchPRNode
	require.NoError(t, json.Unmarshal([]byte(`{
		"id":"example-pr","number":3,"headRefName":"feature/top","baseRefName":"feature/base",
		"repository":{"name":"repo","nameWithOwner":"owner/repo"},
		"headRepository":{"name":"repo","nameWithOwner":"owner/repo"},
		"stack":{"id":"example-stack","baseRefName":"main"},"stackEntry":{"position":3}
	}`), &node))
	pr := toPullRequestGraphQL(node)
	require.Equal(t, "example-stack", pr.Stack.ID)
	require.Equal(t, 3, pr.StackPosition)
	require.Equal(t, "owner/repo", pr.HeadRepoNWO)
	pr.Labels = nil // the cache normalizes empty labels to nil
	require.Equal(t, pr, cachedPR(pr).pullRequest())
}

func TestHydrateStackMetadataRESTFallback(t *testing.T) {
	requests := 0
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		var payload struct {
			Variables struct {
				IDs []string `json:"ids"`
			} `json:"variables"`
		}
		require.NoError(t, json.Unmarshal(body, &payload))
		require.Equal(t, []string{"example-pr"}, payload.Variables.IDs)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body: io.NopCloser(strings.NewReader(`{
			"data":{"nodes":[{"id":"example-pr","headRefName":"feature/top","baseRefName":"feature/base",
			"headRepository":{"nameWithOwner":"owner/repo"},"stack":{"id":"example-stack","baseRefName":"main"},
			"stackEntry":{"position":3}}]}}`)),
		}, nil
	})
	gql, err := api.NewGraphQLClient(
		api.ClientOptions{AuthToken: "test", Host: "github.com", Transport: transport},
	)
	require.NoError(t, err)
	prs := []github.PullRequest{{NodeID: "example-pr"}}
	require.NoError(t, hydrateStackMetadata(gql, prs))
	require.Equal(t, "feature/top", prs[0].HeadRefName)
	require.Equal(t, "main", prs[0].Stack.BaseRefName)
	require.Equal(t, 3, prs[0].StackPosition)
	require.NoError(t, hydrateStackMetadata(gql, prs))
	require.Equal(t, 1, requests, "GraphQL search metadata needs no extra hydration")
}

func TestStackKeyboardControlsAndNumericJumps(t *testing.T) {
	h := newTUIHarness(t, newStackTestModel(t))
	h.KeyLeft().Wait("❯ 1  ▸").Key("2").Wait("❯ 2 ").AssertNot("1a ")
	h.Key("1").Wait("❯ 1  ▸").KeyRight().Wait("❯ 1a ├─").Assert("1c ╰─")
}

func TestStackRefreshRetainsFoldAndVisibleCursor(t *testing.T) {
	m := newStackTestModel(t)
	m.toggleStack(m.rows[0].Item.StackKey)
	prs := stackTestPRs()
	newTop := prs[2]
	newTop.Number, newTop.StackPosition = 100, 4
	prs = append(prs, newTop)
	items := buildPRRowModels(prs, "", nil)
	model, _ := m.Update(refreshResultMsg{items: items})
	fresh, ok := model.(tuiModel)
	require.True(t, ok)
	lines := fresh.listLines()
	require.Len(t, lines, 2)
	require.Contains(t, fresh.visibleIndices(), fresh.cursor)
	require.Nil(t, fresh.currentPR())
	require.Equal(t, "▸  ", lines[fresh.cursorLinePosition(lines)].tree)
}

func TestStackFilteringKeepsHeadersOutOfActions(t *testing.T) {
	m := newStackTestModel(t)
	m.filterInput.SetValue("aardvark")
	m.resyncCursorAndOffset()
	lines := m.listLines()
	require.Len(t, lines, 2)
	require.Equal(t, "1a", lines[1].label())
	require.Equal(t, "╰─ ", lines[1].tree)
	require.Equal(t, 1, m.currentPR().Number)
	m.toggleStack(lines[0].stackKey)
	require.Len(t, m.listLines(), 1)
	require.Nil(t, m.currentPR())
	require.False(t, m.toggleCurrentSelection())
	require.Empty(t, m.targetPRs())
}

func TestStackHeaderStyleUsesTerminalColours(t *testing.T) {
	t.Cleanup(func() { initPalette(false) })
	for _, light := range []bool{false, true} {
		initPalette(light)
		require.True(t, styleStackHeader.GetFaint())
		require.False(t, styleStackHeader.GetItalic())
		require.False(t, styleStackHeader.GetBold())
		require.Equal(t, lg.NoColor{}, styleStackHeader.GetForeground())
	}
}

func TestStackLetterBeyond26Entries(t *testing.T) {
	require.Equal(t, "a", stackLetter(0))
	require.Equal(t, "z", stackLetter(25))
	require.Equal(t, "aa", stackLetter(26))
	require.Equal(t, "az", stackLetter(51))
	require.Equal(t, "ba", stackLetter(52))
}

func TestStackGlyphsAdaptToThemeAndIconMode(t *testing.T) {
	original := activeIcons
	t.Cleanup(func() {
		activeIcons = original
		initPalette(false)
	})
	for _, tc := range []struct {
		icons     iconSet
		expanded  string
		collapsed string
		sortUp    string
		sortDown  string
	}{
		{iconsUnicode, "▾  ", "▸  ", "▲", "▼"},
		{iconsNerd, "\uf47c  ", "\uf460  ", "\ueab7", "\ueab4"},
	} {
		useIcons(tc.icons)
		for _, light := range []bool{false, true} {
			initPalette(light)
			m := newStackTestModel(t)
			m.cursor = 3 // keep stack lines free of the cursor's background escapes
			lines := m.listLines()
			require.Equal(
				t,
				[]string{"├─ ", "├─ ", "╰─ "},
				[]string{lines[1].tree, lines[2].tree, lines[3].tree},
			)
			for _, asc := range []bool{true, false} {
				sorted := m
				sorted.sortAsc = asc
				header, _, _ := sorted.rerender()
				glyph := tc.sortDown
				if asc {
					glyph = tc.sortUp
				}
				expected := m.p.RenderDim(" " + glyph)
				if tc.icons == iconsNerd {
					expected = styleStackArrow.Render(" " + glyph)
				}
				require.Regexp(t, regexp.QuoteMeta(expected), header)
			}
			method := m.reviewWidthMethod()
			screen := canvas.Parse(m.viewList().Content, method)
			assertSpan := func(x, y int, styled string) {
				t.Helper()
				want := canvas.Parse(styled, method)
				for dx := range want.Width() {
					require.Equal(t, want.CellAt(dx, 0), screen.CellAt(x+dx, y))
				}
			}
			treeX := m.listPrefixWidth() - stackTreeWidth
			assertSpan(treeX, 1, styleStackArrow.Render(tc.expanded))
			assertSpan(treeX+stackTreeWidth, 1, styleStackArrow.Faint(true).Render(lines[0].header))
			for i, glyph := range []string{"├─ ", "├─ ", "╰─ "} {
				assertSpan(treeX, i+2, m.p.theme.MarkdownText.Render(glyph))
			}
			m.toggleStack(m.rows[0].Item.StackKey)
			screen = canvas.Parse(m.viewList().Content, method)
			assertSpan(treeX, 1, styleHeading.Render(tc.collapsed))
			assertSpan(
				treeX+stackTreeWidth,
				1,
				styleHeading.Faint(true).Italic(true).Render(lines[0].header),
			)
		}
	}
}

func TestStackScrollingBackUpRestoresFirstHeader(t *testing.T) {
	m := newStackTestModel(t)
	m.height = 6
	lines := m.listLines()
	m.cursor = lines[len(lines)-1].row
	m.offset = m.scrolledOffset()
	require.Positive(t, m.offset)
	m.cursor = lines[1].row
	m.offset = m.scrolledOffset()
	require.Zero(t, m.offset)
	// One-line viewports prioritize the PR itself, since both lines cannot fit.
	m.height = 4
	m.offset = m.scrolledOffset()
	require.Equal(t, 1, m.offset)
}

func TestStackJumpToTopShowsHeader(t *testing.T) {
	m := newStackTestModel(t)
	m.height = 6
	h := newTUIHarness(t, m)
	h.Key("G").Wait("❯ 2 ").AssertNot("1a ├─")
	h.Key("g").Wait("❯ 1a ├─").Assert("  1  ▾")
}

func TestStackShiftMoveSkipsFoldedHeaderSelection(t *testing.T) {
	h := newTUIHarness(t, newStackTestModel(t))
	h.KeyLeft().Wait("❯ 1  ▸").Key("shift+down").Wait("❯ 2 ")
	waitListSelection(t, h, "1", false)
	waitListSelection(t, h, "2", true)
	h.Key("shift+up").Wait("❯ 1  ▸")
	waitListSelection(t, h, "1", false)
	waitListSelection(t, h, "2", true)
}

func TestStackLabelPreservesUnicode(t *testing.T) {
	rows := []TableRow{
		{Item: PRRowModel{PR: github.PullRequest{HeadRefName: "feature/éclair"}}},
		{Item: PRRowModel{PR: github.PullRequest{HeadRefName: "feature/être"}}},
	}
	require.Equal(t, "feature/être", stackLabel(rows))
}

func TestStackLabelMarksShortenedPrefixes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		branches []string
		want     string
	}{
		{"partial word", []string{"topic/refactor-cache", "topic/remove-cache"}, "topic/re…"},
		{"layer suffix", []string{"feature/layer-3", "feature/layer-1"}, "feature/layer…"},
		{"single-character suffix", []string{"topic/cacheA", "topic/cacheB"}, "topic/cache…"},
		{"unicode prefix", []string{"topic/éclair", "topic/école"}, "topic/éc…"},
		{"no prefix", []string{"add-metrics", "enable-cache"}, "enable-cache"},
		{"namespace only", []string{"dev/add-cache", "dev/remove-cache"}, "dev/remove-cache"},
		{"complete branch", []string{"feature/cache", "feature/cache"}, "feature/cache"},
		{"one branch extends the other", []string{"feature/cache-more", "feature/cache"}, "feature/cache…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := make([]TableRow, len(tc.branches))
			for i, branch := range tc.branches {
				rows[i].Item.PR.HeadRefName = branch
			}
			require.Equal(t, tc.want, stackLabel(rows))
		})
	}
}
