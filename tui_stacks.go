package main

import (
	"strconv"
	"strings"

	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/render"
	xslices "github.com/gechr/x/slices"
)

const (
	stackTreeWidth    = 3 // tree connector plus a space
	stackAlphabetSize = 26
)

type tuiListLine struct {
	row      int
	group    int
	suffix   string
	header   string
	tree     string
	stackKey github.PRKey
}

func (l tuiListLine) label() string {
	return strconv.Itoa(l.group) + l.suffix
}

type listRowClick struct {
	pr, stack github.PRKey
	open      bool
}

func (m tuiModel) stackHeaderLine(entry tuiListLine, index string) string {
	folded := m.collapsedStacks[entry.stackKey]
	arrow := render.StyleStackArrow
	if folded {
		arrow = render.StyleHeading
	}
	header := render.StyleStackHeader.Inherit(arrow).Italic(folded)
	prefix := tuiNonCursorPrefix
	if entry.row == m.cursor {
		prefix = m.styles.cursor.Render(tuiCursorPrefix)
	}
	return prefix + index + arrow.Render(entry.tree) + header.Render(entry.header)
}

func (m tuiModel) stacksEnabled() bool {
	return m.cfg != nil && m.cfg.TUI.Stacks.Enabled
}

func (m tuiModel) measureStackSuffix() int {
	if !m.stacksEnabled() {
		return 0
	}
	rows := make([]render.TableRow, len(m.items))
	for i, item := range m.items {
		rows[i].Item = item
	}
	width := 0
	for _, group := range render.StackGroups(rows) {
		if len(group) > 1 {
			width = max(width, len(stackLetter(len(group)-1)))
		}
	}
	return width
}

func (m tuiModel) stackExtraWidth() int {
	if suffix := m.stackSuffixWidth; suffix > 0 {
		return suffix + stackTreeWidth
	}
	return 0
}

func (m tuiModel) listIndexWidth() int {
	return tuiIndexWidth(len(m.rows)) + m.stackSuffixWidth
}

// listLines keeps headers separate from PR rows, so headers never become action
// targets or selection entries. Offsets and mouse hit-testing use screen lines.
func (m tuiModel) listLines() []tuiListLine {
	visible := m.visibleIndices()
	lines := make([]tuiListLine, 0, len(visible))
	group := 0
	indent := m.stackExtraWidth() > 0
	for pos := 0; pos < len(visible); {
		idx := visible[pos]
		item := m.rows[idx].Item
		group++
		if !m.stacksEnabled() || item.StackKey == "" {
			tree := ""
			if indent {
				tree = strings.Repeat(" ", stackTreeWidth)
			}
			lines = append(lines, tuiListLine{row: idx, group: group, tree: tree})
			pos++
			continue
		}
		end := pos + 1
		for end < len(visible) && m.rows[visible[end]].Item.StackKey == item.StackKey {
			end++
		}
		if m.collapsedStacks[item.StackKey] {
			lines = append(
				lines,
				tuiListLine{
					row:      idx,
					group:    group,
					header:   item.StackHeader,
					tree:     render.ActiveIcons.StackCollapsed + "  ",
					stackKey: item.StackKey,
				},
			)
			pos = end
			continue
		}
		lines = append(
			lines,
			tuiListLine{
				row:      -1,
				group:    group,
				header:   item.StackHeader,
				tree:     render.ActiveIcons.StackExpanded + "  ",
				stackKey: item.StackKey,
			},
		)
		for i := pos; i < end; i++ {
			tree := "├─ "
			if i == end-1 {
				tree = "╰─ "
			}
			lines = append(
				lines,
				tuiListLine{
					row:      visible[i],
					group:    group,
					suffix:   stackLetter(i - pos),
					tree:     tree,
					stackKey: item.StackKey,
				},
			)
		}
		pos = end
	}
	return lines
}

func (m tuiModel) cursorLinePosition(lines []tuiListLine) int {
	for pos, line := range lines {
		if line.row == m.cursor {
			return pos
		}
	}
	return 0
}

// Numeric jumps use the displayed group number and target its top PR.
func (m tuiModel) jumpIndices() []int {
	var indices []int
	last := 0
	for _, line := range m.listLines() {
		if line.row >= 0 && line.group != last {
			indices = append(indices, line.row)
			last = line.group
		}
	}
	return indices
}

func (m tuiModel) visibleStackIndices(indices []int) []int {
	if !m.stacksEnabled() || len(m.collapsedStacks) == 0 {
		return indices
	}
	seen := make(github.PRKeys)
	result := make([]int, 0, len(indices))
	for _, idx := range indices {
		key := m.rows[idx].Item.StackKey
		if key != "" && m.collapsedStacks[key] {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		result = append(result, idx)
	}
	return result
}

func (m tuiModel) cursorStackKey() github.PRKey {
	if !m.stacksEnabled() || m.cursor < 0 || m.cursor >= len(m.rows) {
		return ""
	}
	return m.rows[m.cursor].Item.StackKey
}

func (m tuiModel) isCollapsedRow(idx int) bool {
	return m.stacksEnabled() && idx >= 0 && idx < len(m.rows) &&
		m.collapsedStacks[m.rows[idx].Item.StackKey]
}

func (m *tuiModel) toggleStack(key github.PRKey) {
	if m.collapsedStacks == nil {
		m.collapsedStacks = make(github.PRKeys)
	}
	if m.collapsedStacks[key] {
		delete(m.collapsedStacks, key)
	} else {
		m.collapsedStacks[key] = true
	}
	if m.cursorStackKey() == key {
		for _, idx := range m.visibleIndices() {
			if m.rows[idx].Item.StackKey == key {
				m.cursor = idx
				break
			}
		}
	}
	m.resyncCursorAndOffset()
	m.persistStackFolds()
}

func (s *tuiScreen) openRow(pr github.PRKey) on.Handler {
	return on.DoubleClick(func() tea.Cmd {
		s.listClick.open = s.listClick.pr == pr
		return nil
	})
}

// The handler belongs to the painted row. A refresh can reorder the model
// before the terminal displays its next frame.
func (s *tuiScreen) clickRow(pr, stack github.PRKey, header bool, treeX int) on.Handler {
	return on.Mouse(func(e on.Event) tea.Cmd {
		if click, ok := e.Msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft {
			s.listClick = listRowClick{pr: pr}
			if stack != "" && e.X >= treeX && (header || e.X < treeX+stackTreeWidth) {
				s.listClick = listRowClick{stack: stack}
			}
		}
		return nil
	})
}

func (m tuiModel) persistStackFolds() {
	if m.cfg == nil {
		return
	}
	keys := make([]string, 0, len(m.collapsedStacks))
	for key, folded := range m.collapsedStacks {
		if folded {
			keys = append(keys, string(key))
		}
	}
	xslices.SortNatural(keys)
	m.cfg.TUI.FoldedStacks = keys
	if err := config.SaveTUIState(m.cfg); err != nil {
		config.WarnStateSaveErr(err, "folded stacks")
	}
}

// A refreshed stack can acquire a new top PR while its old top still exists.
// Keep the cursor on the folded header instead of a now-hidden child row.
func (m *tuiModel) restoreFoldedCursor() {
	if !m.isCollapsedRow(m.cursor) {
		return
	}
	key := m.cursorStackKey()
	for _, idx := range m.visibleIndices() {
		if m.rows[idx].Item.StackKey == key {
			m.cursor = idx
			return
		}
	}
}

// stackLetter supports stacks beyond 26 entries: a..z, aa..az, ba...
func stackLetter(index int) string {
	label := ""
	for index++; index > 0; index = (index - 1) / stackAlphabetSize {
		label = string(rune('a'+(index-1)%stackAlphabetSize)) + label
	}
	return label
}

func foldedStackKeys(keys []string) github.PRKeys {
	folded := make(github.PRKeys, len(keys))
	for _, key := range keys {
		folded[github.PRKey(key)] = true
	}
	return folded
}
