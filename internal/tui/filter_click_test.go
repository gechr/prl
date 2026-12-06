package tui //nolint:testpackage // exercises unexported internals

import (
	"image"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"getsteep.dev/steep"
	"getsteep.dev/steep/reel"
	"getsteep.dev/steep/reel/vt"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func TestOptionsOverlayClickSelectsEveryChoice(t *testing.T) {
	m := filterClickTestModel()
	original := m.currentFilterValues()
	h := newTUIHarness(t, m)
	for row, def := range filterOptionDefs {
		for _, lastCell := range []bool{false, true} {
			for _, choice := range def.choices {
				at := filterChoiceButton(t, h, filterRow(row), choice.Label)
				if lastCell {
					at = at.Offset(ansi.StringWidth(choice.Label)-1, 0)
				}
				at.LeftClick()
				waitFilterRow(h, filterRow(row))
				waitFilterChoice(t, h, filterRow(row), choice.Label)
			}
		}
	}
	h.KeyEsc().WaitNot("enter apply").Key("O").Wait("enter apply")
	for row, index := range original {
		waitFilterChoice(t, h, filterRow(row), filterOptionDefs[row].choices[index].Label)
	}
}

func TestFilterChoiceHover(t *testing.T) {
	for _, light := range []bool{false, true} {
		t.Run("light="+strconv.FormatBool(light), func(t *testing.T) {
			previous := render.PaletteIsLight
			render.InitPalette(light)
			t.Cleanup(func() { render.InitPalette(previous) })
			h := newTUIHarness(t, filterClickTestModel())
			for _, target := range []struct {
				row   filterRow
				label string
			}{{filterRowState, constant.ValueOpen}, {filterRowBots, tuiHelpShow}} {
				first := filterChoiceButton(t, h, target.row, target.label)
				last := first.Offset(len(target.label)-1, 0)
				gap := last.Offset(1, 0)
				base, outside := cellStyle(h, first), cellStyle(h, gap)
				last.Hover()
				waitCellStyle(t, h, first, func(s reel.CellStyle) bool { return s.Bg != base.Bg })
				requireScreenColor(t, cellStyle(h, last).Bg, render.ColorSelectionBG)
				require.Equal(t, base.Fg, cellStyle(h, first).Fg)
				require.Equal(t, base.Attrs, cellStyle(h, first).Attrs)
				require.Equal(t, outside, cellStyle(h, gap))
				gap.Hover()
				waitCellStyle(t, h, first, func(s reel.CellStyle) bool { return s == base })
			}
		})
	}
}

func TestOptionsOverlayClickChangesCLIRows(t *testing.T) {
	m := filterClickTestModel()
	m.cli.State, m.cli.StateExplicit = constant.ValueMerged, true
	m.optionsPicker = m.newFilterPicker()
	m.optionsPicker.Cursor = int(filterRowReview)
	h := newTUIHarness(t, m)
	filterChoiceButton(t, h, filterRowState, constant.ValueClosed).LeftClick()
	waitFilterRow(h, filterRowState)
	waitFilterChoice(t, h, filterRowState, constant.ValueClosed)
}

func TestOptionsOverlayClickCustomCIAtDifferentWidths(t *testing.T) {
	for _, width := range []int{80, 120} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			m := filterClickTestModel()
			m.width = width
			m.cli.CI = "pending,!success"
			m.optionsPicker = m.newFilterPicker()
			m.optionsPicker.Values[filterRowCI] = 0
			h := newTUIHarness(t, m)
			filterChoiceButton(t, h, filterRowCI, m.cli.CI).LeftClick()
			waitFilterRow(h, filterRowCI)
			waitFilterChoice(t, h, filterRowCI, m.cli.CI)
		})
	}
}

func TestOptionsBackdropClickRequiresDisplayedDialog(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := filterClickTestModel()
	m.showOptions = false
	m.cursor = 1
	m.View()
	body, ok := m.screen.root.Frame().Rect(prListID)
	require.True(t, ok)
	row := tea.MouseClickMsg{X: body.Min.X, Y: body.Min.Y, Button: tea.MouseLeft}
	separator := tea.MouseClickMsg{Y: m.listSeparatorY(), Button: tea.MouseLeft}
	require.NotEmpty(t, hitID(m.screen.root, row.X, row.Y))
	require.Empty(t, hitID(m.screen.root, separator.X, separator.Y))
	m.openOptions()
	m, _ = updateModel(t, m, separator)
	require.True(t, m.showOptions)
	m.View()
	m, _ = updateModel(t, m, row)
	require.False(t, m.showOptions)
	require.Equal(t, 1, m.cursor)
}

func TestOptionsOverlayIgnoresOtherClicks(t *testing.T) {
	m := filterClickTestModel()
	m.cursor = 1
	m.optionsPicker.Cursor = int(filterRowReview)
	h := newTUIHarness(t, m)
	open := filterChoiceButton(t, h, filterRowState, constant.ValueOpen)
	h.RightClick(open.X, open.Y)
	open.Offset(len(constant.ValueOpen), 0).LeftClick()
	h.Locate(reel.Contains("╭")).LeftClick()
	h.KeyLeft()
	waitFilterRow(h, filterRowReview)
	waitFilterChoice(t, h, filterRowReview, constant.ReviewFilterNone)
	waitFilterChoice(t, h, filterRowState, constant.ValueOpen)
	h.KeyEsc().WaitNot("enter apply").Assert("❯ 2")
}

func TestOptionsOverlayClickedChoiceAppliesOrCancels(t *testing.T) {
	h := newTUIHarness(t, filterClickTestModel())
	filterChoiceButton(t, h, filterRowCI, github.CIStatusFailure).LeftClick()
	h.Locate(reel.Contains("enter apply")).LeftClick().WaitNot("enter apply").Assert("ci:fail")
	st, err := config.LoadTUIState()
	require.NoError(t, err)
	require.Equal(t, github.CIStatusFailure, st.Filters.CI)

	h.Key("O").Wait("enter apply")
	filterChoiceButton(t, h, filterRowState, constant.ValueClosed).LeftClick()
	h.Locate(reel.Contains("esc cancel")).LeftClick().WaitNot("enter apply")
	h.Key("O").Wait("enter apply")
	waitFilterChoice(t, h, filterRowState, constant.ValueOpen)
}

func TestOptionsFooterCyclesAndResetsAfterWrapping(t *testing.T) {
	m := filterClickTestModel()
	h := newTUIHarness(t, m)
	filterChoiceButton(t, h, filterRowBots, valueHide).LeftClick()
	waitFilterRow(h, filterRowBots)
	h.Resize(42, 32).Wait("⌫ reset")
	cycle := h.Locate(reel.Contains("space cycle"))
	base := cellStyle(h, cycle)
	cycle.Hover()
	waitCellStyle(t, h, cycle, func(s reel.CellStyle) bool { return s.Bg != base.Bg })
	h.RightClick(cycle.X, cycle.Y)
	waitFilterChoice(t, h, filterRowBots, valueHide)
	cycle.LeftClick()
	waitFilterChoice(t, h, filterRowBots, tuiHelpShow)
	h.Locate(reel.Contains("⌫ reset")).LeftClick()
	waitFilterChoice(t, h, filterRowBots, valueHide)
}

func TestOptionTagsUseDotDividers(t *testing.T) {
	m := filterClickTestModel()
	m.cli.NoBot = false
	m.cli.CI, m.cli.Review = github.CIStatusFailure, constant.ReviewFilterRequired
	text := "┤ ci:fail · review:required │ All Time ▾ │ All PRs ▾ ├─"
	expected := strings.Repeat("─", m.width-ansi.StringWidth(text)) + text
	require.Equal(t, expected, testListSeparator(&m))
}

func TestOptionsOverlayOnlyEscDiscardsStagedChoices(t *testing.T) {
	for _, exit := range []string{"q", "O", "tags", "outside", "esc"} {
		t.Run(exit, func(t *testing.T) {
			h := newTUIHarness(t, filterClickTestModel())
			filterChoiceButton(t, h, filterRowCI, github.CIStatusFailure).LeftClick()
			switch exit {
			case "tags":
				h.Locate(reel.Contains("bots:hide")).LeftClick()
			case "outside":
				h.LeftClick(0, 0)
			default:
				h.Key(exit)
			}
			h.WaitNot("enter apply")
			if exit == "esc" {
				h.AssertNot("ci:fail")
			} else {
				h.Assert("ci:fail")
			}
		})
	}
}

func TestOptionsOverlayCoversTagsUnderneath(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	covered := 0
	for height := 12; height <= 22; height++ {
		m := filterClickTestModel()
		m.width, m.height, m.header = 80, height, "PR"
		m.cli.State, m.cli.StateExplicit = constant.ValueClosed, true
		m.optionsPicker = m.newFilterPicker()
		m.View()
		rect, ok := m.screen.root.Frame().Rect(optionsModalID)
		require.True(t, ok)
		start, end := testControlBounds(m, filterTagsID)
		y := m.listSeparatorY()
		for x := start; x < end; x++ {
			if !image.Pt(x, y).In(rect) {
				continue
			}
			covered++
			m.View()
			after, _ := updateModel(t, m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			require.Same(
				t,
				m.optionsPicker,
				after.optionsPicker,
				"underlying tags would reopen the picker",
			)
		}
	}
	require.Positive(t, covered, "some heights put the dialog over the tags")
}

func filterClickTestModel() tuiModel {
	m := approvalTestModel("", prtest.PR(1), prtest.PR(2), prtest.PR(3))
	m.cfg = &config.Config{}
	m.width, m.height = 120, 30
	m.openOptions()
	return m
}

// Locate the exact displayed word in its labelled row, including repeated
// choices such as show/hide and the custom CI expression.
func filterChoiceButton(
	t *testing.T,
	h *steep.Harness,
	row filterRow,
	choice string,
) steep.Location {
	t.Helper()
	label := reel.Contains(filterOptionDefs[row].label + " ")
	at := h.Locate(reel.After(label, reel.Contains(" "+choice+" "))).Offset(1, 0)
	require.Equal(t, h.Locate(label).Y, at.Y)
	return at
}

func waitFilterChoice(t *testing.T, h *steep.Harness, row filterRow, choice string) {
	t.Helper()
	at := filterChoiceButton(t, h, row, choice)
	waitCellStyle(t, h, at, func(style reel.CellStyle) bool { return style.Attrs&vt.AttrBold != 0 })
}

func waitFilterRow(h *steep.Harness, row filterRow) {
	h.WaitFor(reel.Matches(regexp.MustCompile("❯ +" + filterOptionDefs[row].label + "  ")))
}
