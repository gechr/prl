package main

import (
	"slices"
	"strings"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/primer/key"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/render"
)

const (
	presetMenuID bloom.ID = "preset-menu"
	presetRowsID bloom.ID = "preset-rows"
	filterTagsID bloom.ID = "filter-tags"
	prPresetID   bloom.ID = "pr-preset"
	timePresetID bloom.ID = "time-preset"
)

const presetControlSuffix = " ▾"

const (
	presetIndicatorPrefix = "┤ "
	presetIndicatorSuffix = " ├─"
)

const presetMenuBorders = 2

type presetMenuState struct {
	open       bool
	timeFilter bool
	cursor     int
	offset     int
}

func (p presetMenuState) rowPrefix() string {
	if p.timeFilter {
		return "time-preset-row/"
	}
	return "pr-preset-row/"
}

type presetControls struct {
	pr, time string
}

func (p presetControls) anchor(timeFilter bool) (bloom.ID, string) {
	if timeFilter {
		return timePresetID, p.time
	}
	return prPresetID, p.pr
}

func (m tuiModel) renderPresetControl(name string, style lg.Style, width int) string {
	if width <= 0 {
		return ""
	}
	method := m.reviewWidthMethod()
	labelWidth := width
	caret := ""
	if caretWidth := method.StringWidth(presetControlSuffix); width > caretWidth {
		labelWidth -= caretWidth
		caret = m.styles.separator.Render(presetControlSuffix)
	}
	if method.StringWidth(name) > labelWidth {
		name = method.Truncate(name, labelWidth, render.ValueEllipsis)
	}
	return style.Bold(true).Render(name) + caret
}

// Both separator menus share navigation, scrolling, rendering and dismissal.
func (m tuiModel) menuPresets() []config.TUIPresetConfig {
	if !m.presetMenu.timeFilter {
		return config.AvailablePresets(m.cfg, m.searchesSelf())
	}
	var presets []config.TUIPresetConfig
	for _, preset := range config.ConfiguredTimePresets(m.cfg) {
		presets = append(presets, config.TUIPresetConfig{Name: preset.Name, Color: preset.Color})
	}
	return presets
}

func (m tuiModel) menuSelection() string {
	if m.presetMenu.timeFilter {
		if preset, ok := config.TimePresetByName(m.cfg, m.cli.TimePreset); ok {
			return preset.Name
		}
		return ""
	}
	if preset, _, ok := m.activePreset(m.searchesSelf()); ok {
		return preset.Name
	}
	return ""
}

func (m tuiModel) menuAllLabel() string {
	if m.presetMenu.timeFilter {
		return config.AllTimeLabel
	}
	return config.NoPresetLabel
}

func (m tuiModel) listSeparatorY() int {
	return m.listViewport() + m.listHeaderAndFilterRows()
}

func (m tuiModel) listHeaderAndFilterRows() int {
	rows := 0
	if m.header != "" {
		rows++
	}
	if m.filterInput.Focused() || m.filterInput.Value() != "" {
		rows++
	}
	return rows
}

func (m tuiModel) presetControls() presetControls {
	if m.cli == nil {
		return presetControls{}
	}
	name, style := config.NoPresetLabel, m.styles.separator.Faint(false)
	if preset, _, ok := m.activePreset(m.searchesSelf()); ok {
		name, style = preset.Name, render.StyleFilterTag.Faint(false)
		if c, err := config.ParsePresetColor(preset.Color); err == nil && c != nil {
			style = lg.NewStyle().Foreground(c)
		}
	}
	prWidth, timeWidth := m.presetControlWidths(name)
	return presetControls{
		pr:   m.renderPresetControl(name, style, prWidth),
		time: m.renderTimeTag(timeWidth),
	}
}

// Shorten duration labels before truncating PR labels or hiding controls.
// If only one control fits, the active time range takes priority.
func (m tuiModel) presetControlWidths(prLabel string) (int, int) {
	method := m.reviewWidthMethod()
	available := max(0, m.width-method.StringWidth(presetIndicatorPrefix+presetIndicatorSuffix))
	prWidth := min(available, method.StringWidth(prLabel+presetControlSuffix))
	if available == 0 {
		return prWidth, 0
	}
	gapWidth := method.StringWidth(config.TimePresetSeparator)
	timeWidth := method.StringWidth(
		m.timeControlLabel(available-prWidth-gapWidth) + presetControlSuffix,
	)
	if prWidth+gapWidth+timeWidth <= available {
		return prWidth, timeWidth
	}
	if _, active := config.TimePresetByName(m.cfg, m.cli.TimePreset); !active {
		return prWidth, 0
	}
	room := available - timeWidth - gapWidth
	if room >= method.StringWidth(render.ValueEllipsis+presetControlSuffix) {
		return min(prWidth, room), timeWidth
	}
	return 0, min(timeWidth, available)
}

func (m tuiModel) canOpenPresetMenu(y int) bool {
	if m.view != tuiViewList || m.cli == nil || m.cfg == nil || m.help != nil || m.showOptions ||
		m.confirmAction != "" || m.detailLoading || m.diffLoading || m.width < 5 {
		return false
	}
	return y >= 3 && y < m.height
}

func (m tuiModel) canKeepPresetMenuOpen() bool {
	if !m.canOpenPresetMenu(m.listSeparatorY()) {
		return false
	}
	_, label := m.presetControls().anchor(m.presetMenu.timeFilter)
	return label != ""
}

func (m *tuiModel) openPresetMenu() {
	m.openFilterPresetMenu(false)
}

func (m *tuiModel) openFilterPresetMenu(timeFilter bool) {
	m.presetMenu = presetMenuState{open: true, timeFilter: timeFilter}
	active := m.menuSelection()
	idx := slices.IndexFunc(
		m.menuPresets(),
		func(p config.TUIPresetConfig) bool { return p.Name == active },
	)
	m.presetMenu.cursor = idx + 1
	m.movePresetMenu(0)
}

func (m tuiModel) presetMenuRows(count int) int {
	return min(count, max(0, m.listSeparatorY()-presetMenuBorders))
}

func (m *tuiModel) movePresetMenu(delta int) {
	count := len(m.menuPresets()) + 1
	rows := max(1, m.presetMenuRows(count))
	m.presetMenu.cursor = max(0, min(m.presetMenu.cursor+delta, count-1))
	m.presetMenu.offset = max(0,
		m.presetMenu.cursor-rows+1,
		min(m.presetMenu.offset, m.presetMenu.cursor, count-rows),
	)
}

func (m tuiModel) presetMenuIndex(id bloom.ID) (int, bool) {
	name, ok := strings.CutPrefix(string(id), m.presetMenu.rowPrefix())
	if !ok || name == "" {
		return 0, ok
	}
	// A condition can hide a preset between drawing the menu and handling input.
	idx := slices.IndexFunc(
		m.menuPresets(),
		func(p config.TUIPresetConfig) bool { return p.Name == name },
	)
	return idx + 1, idx >= 0
}

func (m tuiModel) choosePresetMenuItem(idx int) (tea.Model, tea.Cmd) {
	presets := m.menuPresets()
	name := ""
	if idx > 0 && idx <= len(presets) {
		name = presets[idx-1].Name
	}
	if m.presetMenu.timeFilter {
		return m.selectTimePreset(name)
	}
	return m.selectPreset(name)
}

func (m tuiModel) updatePresetMenuClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}
	id := m.screen.hitID(msg.X, msg.Y)
	if idx, ok := m.presetMenuIndex(id); ok {
		return m.choosePresetMenuItem(idx)
	}
	if id == "" { // Bloom masks the backdrop of a modal.
		m.presetMenu.open = false
	}
	return m, nil
}

func (m tuiModel) updatePresetMenuKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case key.Esc, tuiKeybindQuit:
		m.presetMenu.open = false
	case key.Down, tuiKeybindVimDown:
		m.movePresetMenu(1)
	case key.Up, tuiKeybindVimUp:
		m.movePresetMenu(-1)
	case key.Home:
		m.movePresetMenu(-m.presetMenu.cursor)
	case key.End:
		m.movePresetMenu(len(m.menuPresets()))
	case key.Enter, key.Space:
		return m.choosePresetMenuItem(m.presetMenu.cursor)
	case tuiKeybindCycleTimePreset:
		return m.cycleTimePreset(1)
	case tuiKeybindCycleTimePresetBack:
		return m.cycleTimePreset(-1)
	case tuiKeybindClearPresets:
		return m.clearFilterPresets()
	case tuiKeybindCyclePreset:
		return m.cyclePreset(1)
	case tuiKeybindCyclePresetBack:
		return m.cyclePreset(-1)
	}
	return m, nil
}

func (m tuiModel) presetMenuLayer(controls presetControls) bloom.LayerNode {
	presets := m.menuPresets()
	activeName := m.menuSelection()
	method := m.reviewWidthMethod()
	labelWidth := method.StringWidth(m.menuAllLabel())
	for _, preset := range presets {
		labelWidth = max(labelWidth, method.StringWidth(preset.Name))
	}
	const frameWidth = 4 // borders and padding
	const markerWidth = 2
	width := min(m.width, labelWidth+frameWidth+markerWidth)
	rowPrefix := m.presetMenu.rowPrefix()
	rows := bloom.List(len(presets)+1, func(idx int) bloom.Child {
		id := bloom.ID(rowPrefix)
		name := m.menuAllLabel()
		style := m.styles.separator.Faint(false)
		active := activeName == ""
		if idx > 0 {
			preset := presets[idx-1]
			name = preset.Name
			id += bloom.ID(name)
			active = preset.Name == activeName
			style = m.styles.helpText
			if m.presetMenu.timeFilter {
				if timePreset, ok := config.TimePresetByName(m.cfg, preset.Name); ok {
					style = m.timePresetStyle(timePreset)
				}
			} else if c, err := config.ParsePresetColor(preset.Color); err == nil && c != nil {
				style = lg.NewStyle().Foreground(c)
			}
		}
		prefix := "  "
		if active {
			prefix = "✓ "
		}
		// Style at natural width so Bloom alone truncates using the terminal's width method.
		var label bloom.Child = bloom.Text(style.Bold(active).Render(prefix + name)).Truncate()
		if idx == m.presetMenu.cursor {
			label = bloom.Box(lg.NewStyle().Background(render.ColorSelectionBG), label)
		}
		return bloom.Box(lg.NewStyle().Padding(0, 1), label).ID(id)
	}).Offset(m.presetMenu.offset).ID(presetRowsID)
	box := bloom.Box(m.styles.overlayBox.Padding(0), rows)
	anchor, label := controls.anchor(m.presetMenu.timeFilter)
	dx := (method.StringWidth(label) - width) / 2 //nolint:mnd // center the menu on its control
	return m.screen.panelLayer(box).Modal().ID(presetMenuID).AnchorTo(anchor, bloom.Top).
		Offset(dx, 0).Size(width, m.presetMenuRows(len(presets)+1)+presetMenuBorders)
}
