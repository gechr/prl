package main

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
)

func (m tuiModel) timeTagLabel() string {
	name := config.AllTimeLabel
	if m.cli != nil {
		if preset, ok := config.TimePresetByName(m.cfg, m.cli.TimePreset); ok {
			name = preset.Name
		}
	}
	return name
}

// timeControlLabel shortens duration labels before the PR control loses space.
// Custom preset names retain their configured wording.
func (m tuiModel) timeControlLabel(width int) string {
	name := m.timeTagLabel()
	method := m.reviewWidthMethod()
	width -= method.StringWidth(presetControlSuffix)
	if method.StringWidth(name) <= width {
		return name
	}
	amount, unit, ok := strings.Cut(name, " ")
	if !ok {
		return name
	}
	if _, err := strconv.ParseUint(amount, 10, 64); err != nil {
		return name
	}
	var compact string
	switch strings.TrimSuffix(unit, "s") {
	case constant.UnitSecond:
		compact = "s"
	case constant.UnitMinute:
		compact = "m"
	case constant.UnitHour:
		compact = "h"
	case constant.UnitDay:
		compact = "d"
	case constant.UnitWeek:
		compact = "w"
	case constant.UnitMonth:
		compact = "mo"
	case constant.UnitYear:
		compact = "y"
	default:
		return name
	}
	return amount + compact
}

// timePresetStyle uses the same age thresholds as the created/updated columns.
// An explicit preset colour overrides the theme's age colour.
func (m tuiModel) timePresetStyle(preset config.TUITimePresetConfig) lg.Style {
	style := m.styles.helpText
	if age, err := config.ParseTimePresetAge(
		preset.MaxAge,
	); err == nil && m.p != nil &&
		m.p.theme != nil {
		if m.p.theme.Red != nil {
			style = *m.p.theme.Red
		}
		for _, threshold := range m.p.theme.TimeAgoThresholds {
			if age < threshold.MaxAge {
				style = threshold.Style
				break
			}
		}
	}
	if color, err := config.ParsePresetColor(preset.Color); err == nil && color != nil {
		style = style.Foreground(color)
	}
	return style
}

func (m tuiModel) renderTimeTag(width int) string {
	if width == 0 {
		return ""
	}
	style := m.styles.separator.Faint(false)
	if preset, ok := config.TimePresetByName(m.cfg, m.cli.TimePreset); ok {
		style = m.timePresetStyle(preset)
	}
	return m.renderPresetControl(
		m.timeControlLabel(width),
		style,
		width,
	)
}

func (m tuiModel) selectTimePreset(name string) (tea.Model, tea.Cmd) {
	m.presetMenu.open = false
	m.resumeTimeCutoff = nil
	m.cli.TimePreset = name
	m.cfg.TUI.Filters.Time = name
	if err := config.SaveTUIState(m.cfg); err != nil {
		config.WarnStateSaveErr(err, "time filter")
	}
	m.resyncCursorAndOffset()
	return m, nil
}

// cycleTimePreset follows configured order and includes All Time after the last range.
func (m tuiModel) cycleTimePreset(dir int) (tea.Model, tea.Cmd) {
	presets := config.ConfiguredTimePresets(m.cfg)
	idx := slices.IndexFunc(presets, func(p config.TUITimePresetConfig) bool {
		return p.Name == m.cli.TimePreset
	})
	if idx < 0 {
		idx = len(presets)
	}
	n := len(presets) + 1
	idx = (idx + dir + n) % n
	name := ""
	if idx < len(presets) {
		name = presets[idx].Name
	}
	return m.selectTimePreset(name)
}

func (m tuiModel) clearFilterPresets() (tea.Model, tea.Cmd) {
	m.presetMenu.open = false
	m.resumeTimeCutoff = nil
	m.cli.Preset, m.cli.TimePreset = "", ""
	m.cfg.TUI.Filters.Preset, m.cfg.TUI.Filters.Time = "", ""
	if err := config.SaveTUIState(m.cfg); err != nil {
		config.WarnStateSaveErr(err, "filter settings")
	}
	m.resyncCursorAndOffset()
	return m, nil
}
