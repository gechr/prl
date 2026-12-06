package tui

import (
	"image"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/picker"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/bar"
	"github.com/gechr/prl/internal/tui/pointer"
	xslices "github.com/gechr/x/slices"
)

// filterChoiceTrue/False are canonical string values for bool filter choices.
const (
	filterChoiceTrue  = "true"
	filterChoiceFalse = "false"
)

// Filter row indices (correspond to filterOptionDefs entries).
const (
	filterRowState filterRow = iota
	filterRowStacks
	filterRowDraft
	filterRowBots
	filterRowArchived
	filterRowCI
	filterRowReview
)

const (
	activeFilterRowID bloom.ID = "active-filter-row"
	activeChoiceID    bloom.ID = "active-filter-choice"
	optionKeyPrefix            = "option-key/"
)

// filterOptionDefs defines the filter options available in the overlay.
// Bots value represents NoBot (true=hide). Archived value represents Archived flag (true=show).
var filterOptionDefs = [...]filterOptionDef{
	{"State", []filterChoice{
		{Label: constant.ValueOpen, Value: constant.ValueOpen},
		{Label: constant.ValueClosed, Value: constant.ValueClosed},
		{Label: constant.ValueMerged, Value: constant.ValueMerged},
		{Label: constant.ValueReady, Value: constant.ValueReady},
		{Label: constant.ValueAll, Value: constant.ValueAll},
	}},
	{
		"Stacks",
		[]filterChoice{
			{Label: tuiHelpShow, Value: filterChoiceTrue},
			{Label: valueHide, Value: filterChoiceFalse},
		},
	},
	{
		"Drafts",
		[]filterChoice{
			{Label: tuiHelpShow, Value: ""},
			{Label: valueHide, Value: filterChoiceFalse},
		},
	},
	{
		"Bots",
		[]filterChoice{
			{Label: tuiHelpShow, Value: filterChoiceFalse},
			{Label: valueHide, Value: filterChoiceTrue},
		},
	},
	{
		"Archived",
		[]filterChoice{
			{Label: tuiHelpShow, Value: filterChoiceTrue},
			{Label: valueHide, Value: filterChoiceFalse},
		},
	},
	{
		"CI",
		[]filterChoice{
			{
				Label: github.CIStatusSuccess,
				Value: github.CIStatusSuccess,
			},
			{Label: github.CIStatusFailure, Value: github.CIStatusFailure},
			{Label: github.CIStatusPending, Value: github.CIStatusPending},
			{Label: github.CIFilterNotFailing, Value: github.CIFilterNotFailing},
			{Label: constant.ValueAll, Value: ""},
		},
	},
	{"Review", []filterChoice{
		{Label: constant.ReviewFilterRequired, Value: constant.ReviewFilterRequired},
		{Label: "self-required", Value: constant.ReviewFilterSelfRequired},
		{Label: constant.ReviewFilterApproved, Value: constant.ReviewFilterApproved},
		{Label: "changes", Value: constant.ReviewFilterChanges},
		{Label: constant.ReviewFilterNone, Value: constant.ReviewFilterNone},
		{Label: constant.ValueAll, Value: ""},
	}},
}

type filterPicker struct {
	picker.Model

	offset, limit int
	follow        bool
	measuredAt    image.Point
}

func (p *filterPicker) scrollTo(offset int) tea.Cmd {
	p.offset = min(p.limit, max(0, offset))
	return nil
}

// filterRow identifies a row in the filter options overlay.
type filterRow int

// filterChoice is one selectable value in a filter overlay row.
type filterChoice = config.Choice

// filterOptionDef defines a filter option row in the overlay.
type filterOptionDef struct {
	label   string
	choices []filterChoice
}

// displayFilter holds the filters applied whenever rows are shown - the CI
// filter, active preset and time range - parsed once per pass over the rows.
type displayFilter struct {
	ci        github.CIFilter
	preset    config.PresetFilter
	selfScope bool
	cutoff    time.Time
	timeField string
}

func (m tuiModel) newFilterPicker() *filterPicker {
	rows := make([]picker.Row, len(filterOptionDefs))
	for i, def := range filterOptionDefs {
		rows[i] = picker.Row{Label: def.label, Choices: choiceLabels(m.filterChoices(filterRow(i)))}
	}

	defaults := make([]int, len(filterOptionDefs))
	for i := range filterOptionDefs {
		defaults[i] = m.defaultFilterChoice(filterRow(i))
	}

	p := picker.New(
		rows,
		m.currentFilterValues(),
		defaults,
		make([]bool, len(filterOptionDefs)),
		make([]bool, len(filterOptionDefs)),
		picker.Styles{
			Box:       m.styles.overlayBox.Padding(tuiOptionsPadY, tuiOptionsPadX),
			Cursor:    m.styles.cursor.Render("❯ "),
			CursorPad: "  ",
			Default:   m.styles.defaultChoice,
			HelpKey:   m.styles.helpKey,
			HelpText:  m.styles.helpText,
			Inactive:  lg.NewStyle().Faint(true),
			Label:     m.styles.helpKey,
			Selected:  render.StyleTitle.Bold(true),
		},
	)
	return &filterPicker{Model: p, follow: true}
}

// currentFilterValues maps the current CLI filter state to choice indices
// for the filter overlay.
func (m tuiModel) currentFilterValues() []int {
	vals := make([]int, len(filterOptionDefs))

	// State - use canonical string from the parsed enum.
	vals[filterRowState] = filterChoiceIndex(filterRowState, m.cli.PRState().String())

	// Draft
	switch {
	case m.cli.Draft == nil:
		vals[filterRowDraft] = filterChoiceIndex(filterRowDraft, "")
	case *m.cli.Draft:
		vals[filterRowDraft] = filterChoiceIndex(filterRowDraft, "")
	default:
		vals[filterRowDraft] = filterChoiceIndex(filterRowDraft, filterChoiceFalse)
	}

	// Bots (NoBot: true=hide=index 1, false=show=index 0)
	if m.cli.NoBot {
		vals[filterRowBots] = filterChoiceIndex(filterRowBots, filterChoiceTrue)
	} else {
		vals[filterRowBots] = filterChoiceIndex(filterRowBots, filterChoiceFalse)
	}

	// Archived (true=show=index 0, false=hide=index 1)
	if m.cli.Archived {
		vals[filterRowArchived] = filterChoiceIndex(filterRowArchived, filterChoiceTrue)
	} else {
		vals[filterRowArchived] = filterChoiceIndex(filterRowArchived, filterChoiceFalse)
	}

	// CI - normalize to the canonical filter expression
	vals[filterRowCI] = choiceIndex(m.filterChoices(filterRowCI), m.cli.CIFilter().String())

	// Review
	vals[filterRowReview] = filterChoiceIndex(filterRowReview, m.cli.Review)
	value := filterChoiceFalse
	if m.stacksEnabled() {
		value = filterChoiceTrue
	}
	vals[filterRowStacks] = filterChoiceIndex(filterRowStacks, value)

	return vals
}

// selectedFilterValue returns the canonical value string for the given filter row.
func (m tuiModel) selectedFilterValue(row filterRow) string {
	return m.filterChoices(row)[m.optionsPicker.Values[row]].Value
}

// filterChoices returns the overlay choices for a row. The CI row gains an
// extra choice for a current expression the fixed choices can't represent
// (e.g. "success,!pending"), so opening and applying the overlay keeps it.
func (m tuiModel) filterChoices(row filterRow) []filterChoice {
	choices := filterOptionDefs[row].choices
	if row != filterRowCI || m.cli == nil {
		return choices
	}
	current := m.cli.CIFilter().String()
	if current == "" || slices.ContainsFunc(choices, func(c filterChoice) bool {
		return c.Value == current
	}) {
		return choices
	}
	return append(slices.Clone(choices), filterChoice{Label: current, Value: current})
}

func (m tuiModel) defaultStateValue() string {
	if m.cfg != nil {
		if parsed, ok := github.ParseState(m.cfg.Default.State); ok {
			return parsed.String()
		}
	}
	return constant.ValueOpen
}

func (m tuiModel) defaultNoBotValue() bool {
	return m.cfg != nil && !m.cfg.Default.Bots
}

func (m tuiModel) defaultFilterChoice(row filterRow) int {
	switch row {
	case filterRowState:
		return filterChoiceIndex(row, m.defaultStateValue())
	case filterRowDraft:
		return filterChoiceIndex(row, "")
	case filterRowBots:
		if m.defaultNoBotValue() {
			return filterChoiceIndex(row, filterChoiceTrue)
		}
		return filterChoiceIndex(row, filterChoiceFalse)
	case filterRowArchived:
		return filterChoiceIndex(row, filterChoiceFalse)
	case filterRowStacks:
		return filterChoiceIndex(row, filterChoiceTrue)
	case filterRowCI, filterRowReview:
		return filterChoiceIndex(row, "")
	}
	return 0
}

func (m *tuiModel) applyFilterRow(row filterRow) {
	switch row {
	case filterRowStacks:
		m.cfg.TUI.Stacks.Enabled = m.selectedFilterValue(row) == filterChoiceTrue
	case filterRowState:
		if m.optionsPicker.IsReset[row] {
			m.cli.State = m.defaultStateValue()
			return
		}
		m.cli.State = m.selectedFilterValue(row)
	case filterRowDraft:
		switch m.selectedFilterValue(row) {
		case "":
			m.cli.Draft = nil
		case filterChoiceFalse:
			m.cli.Draft = new(false)
		}
	case filterRowBots:
		if m.optionsPicker.IsReset[row] {
			m.cli.NoBot = m.defaultNoBotValue()
			return
		}
		m.cli.NoBot = m.selectedFilterValue(row) == filterChoiceTrue
	case filterRowArchived:
		if m.optionsPicker.IsReset[row] {
			m.cli.Archived = false
			return
		}
		m.cli.Archived = m.selectedFilterValue(row) == filterChoiceTrue
	case filterRowCI:
		if m.optionsPicker.IsReset[row] {
			m.cli.CI = ""
			return
		}
		m.cli.CI = m.selectedFilterValue(row)
	case filterRowReview:
		if m.optionsPicker.IsReset[row] {
			m.cli.Review = ""
			return
		}
		m.cli.Review = m.selectedFilterValue(row)
	}
}

func (m tuiModel) persistedFilterValue(row filterRow) any {
	switch row {
	case filterRowStacks:
		return m.cfg.TUI.Stacks.Enabled
	case filterRowState:
		if m.optionsPicker.IsReset[row] {
			return ""
		}
		return m.cli.State
	case filterRowDraft:
		return m.cli.Draft
	case filterRowBots:
		if m.optionsPicker.IsReset[row] {
			return (*bool)(nil)
		}
		return new(m.cli.NoBot)
	case filterRowArchived:
		if m.optionsPicker.IsReset[row] {
			return (*bool)(nil)
		}
		return new(m.cli.Archived)
	case filterRowCI:
		if m.optionsPicker.IsReset[row] {
			return ""
		}
		return m.cli.CI
	case filterRowReview:
		if m.optionsPicker.IsReset[row] {
			return ""
		}
		return m.cli.Review
	default:
		return nil
	}
}

// releaseCLIFilter hands a row set on the command line over to the TUI, so
// persistFilterState saves it from then on.
func (m tuiModel) releaseCLIFilter(row filterRow) {
	switch row {
	case filterRowState:
		m.cli.StateExplicit = false
	case filterRowDraft:
		m.cli.DraftExplicit = false
	case filterRowBots:
		m.cli.NoBotExplicit = false
	case filterRowArchived:
		m.cli.ArchivedExplicit = false
	case filterRowCI:
		m.cli.CIExplicit = false
	case filterRowReview:
		m.cli.ReviewExplicit = false
	case filterRowStacks:
	}
}

func (m tuiModel) updateOptionsOverlay(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.optionsPicker.follow = true
	switch msg.String() {
	case key.Esc: // the only way to discard staged choices
		m.showOptions = false
		return m, nil
	case key.Enter, tuiKeybindOptions, tuiKeybindQuit:
		return m.applyFilterOptions()
	case tuiKeybindVimDown, key.Down:
		m.optionsPicker.Down()
	case tuiKeybindVimUp, key.Up:
		m.optionsPicker.Up()
	case tuiKeybindVimRight, key.Right:
		m.optionsPicker.Right()
	case key.Space:
		m.optionsPicker.Cycle()
	case tuiKeybindVimLeft, key.Left:
		m.optionsPicker.Left()
	case key.Backspace, key.Delete:
		m.optionsPicker.Reset()
	}
	return m, nil
}

// openOptions opens the filter dialog (Shift+O, or a click on the filter tags).
func (m *tuiModel) openOptions() {
	m.ensureScreen()
	m.showOptions = true
	m.optionsPicker = m.newFilterPicker()
}

func (m tuiModel) clickFilterOptions(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if m.screen == nil || msg.Button != tea.MouseLeft {
		return m, nil
	}
	frame := m.screen.inputFrame(m.screen.root)
	if _, painted := frame.Rect(optionsModalID); !painted {
		return m, nil
	}
	id := pointer.Hit(frame, msg.X, msg.Y)
	if id == "" {
		return m.applyFilterOptions()
	}
	if binding, found := strings.CutPrefix(string(id), optionKeyPrefix); found {
		return m.updateOptionsOverlay(key.Replay(binding))
	}
	return m, nil
}

func (m tuiModel) applyFilterOptions() (tea.Model, tea.Cmd) {
	m.showOptions = false
	oldFilters := m.currentFilterValues()
	oldStacks := m.stacksEnabled()

	// Map overlay values back to CLI fields. A row changed here overrides its
	// command-line flag and is saved like any other TUI choice.
	for _, row := range []filterRow{
		filterRowState, filterRowDraft, filterRowBots, filterRowArchived,
		filterRowCI, filterRowReview, filterRowStacks,
	} {
		m.applyFilterRow(row)
	}
	newFilters := m.currentFilterValues()
	for row := range newFilters {
		if newFilters[row] != oldFilters[row] {
			m.releaseCLIFilter(filterRow(row))
		}
	}

	if oldStacks != m.stacksEnabled() {
		header, rows, widths := m.rerender()
		m = m.reindexRows(m.rows, rows)
		m.header, m.rows, m.colWidths = header, rows, widths
	}
	oldFilters[filterRowStacks], newFilters[filterRowStacks] = 0, 0
	// CI is filtered locally; only the other rows change what is fetched.
	oldFilters[filterRowCI], newFilters[filterRowCI] = 0, 0
	if slices.Equal(oldFilters, newFilters) {
		m.persistFilterState()
		m.resyncCursorAndOffset()
		return m, nil
	}

	m.persistFilterState()
	return m.applyFilterChange()
}

// applyFilterChange rebuilds the search for the current filters, hides rows
// that clearly no longer match, and starts an authoritative refresh.
func (m tuiModel) applyFilterChange() (tea.Model, tea.Cmd) {
	params, err := search.BuildQuery(m.cli, m.cfg)
	if err != nil {
		return m, flashResult(&m, err.Error(), "", "", true)
	}
	m.params = params

	// Hide rows that clearly no longer match so the list updates immediately;
	// the background refresh replaces this with authoritative results.
	m.filterHidden = m.locallyFilteredKeys()

	// Recompute cursor/offset since viewport may change (filter indicator line).
	m.resyncCursorAndOffset()

	m.invalidateRefresh()
	return m, m.startRefresh(true)
}

// cyclePreset steps forwards (dir 1) or backwards (dir -1) through the
// presets available to the search, with "no preset" after the last one. An
// unknown or unavailable active preset counts as "no preset".
func (m tuiModel) cyclePreset(dir int) (tea.Model, tea.Cmd) {
	presets := config.AvailablePresets(m.cfg, m.searchesSelf())
	n := len(presets) + 1 // the extra slot is "no preset"
	idx := slices.IndexFunc(presets, func(p config.TUIPresetConfig) bool {
		return p.Name == m.cli.Preset
	})
	if idx < 0 {
		idx = len(presets)
	}
	idx = (idx + dir + n) % n
	name := ""
	if idx < len(presets) {
		name = presets[idx].Name
	}
	return m.selectPreset(name)
}

func (m tuiModel) selectPreset(name string) (tea.Model, tea.Cmd) {
	m.presetMenu.open = false
	m.cli.Preset = name
	m.cfg.TUI.Filters.Preset = m.cli.Preset
	if err := config.SaveTUIState(m.cfg); err != nil {
		config.WarnStateSaveErr(err, "filter settings")
	}
	// Presets apply when rows are shown, so no refetch is needed.
	m.resyncCursorAndOffset()
	return m, nil
}

func (m tuiModel) displayFilter() displayFilter {
	if m.cli == nil {
		return displayFilter{}
	}
	selfScope := m.searchesSelf()
	_, filter, _ := m.activePreset(selfScope)
	df := displayFilter{ci: m.cli.CIFilter(), preset: filter, selfScope: selfScope}
	if preset, ok := config.TimePresetByName(m.cfg, m.cli.TimePreset); ok {
		if age, err := config.ParseTimePresetAge(preset.MaxAge); err == nil {
			df.cutoff = time.Now().Add(-age)
			if m.resumeTimeCutoff != nil {
				df.cutoff = *m.resumeTimeCutoff
			}
			df.timeField = config.ConfiguredTimeField(m.cfg)
		}
	}
	return df
}

// activePreset returns the active preset and its parsed filter when the search
// makes it available. An unavailable one stays saved, and applies again in a
// search that suits it.
func (m tuiModel) activePreset(selfScope bool) (config.TUIPresetConfig, config.PresetFilter, bool) {
	preset, ok := config.PresetByName(m.cfg, m.cli.Preset)
	if !ok || !config.PresetAvailable(preset, selfScope) {
		return config.TUIPresetConfig{}, nil, false
	}
	filter, err := config.ParsePresetFilter(preset.Filter)
	if err != nil {
		return config.TUIPresetConfig{}, nil, false
	}
	return preset, filter, true
}

// searchesSelf reports whether the search lists only the viewer's PRs. It
// resolves authors as search.BuildQuery does: negated values only narrow the
// search, "all" adds nothing, and opposing values cancel. Any team rules it
// out: team members join the author lists, where a negated team can cancel
// the viewer's own author restriction.
func (m tuiModel) searchesSelf() bool {
	if positive, negative := cli.SplitNegated(m.cli.Team.Values); len(positive)+len(negative) > 0 {
		return false
	}
	if m.cli.Author == nil {
		return false
	}
	authors, _ := cli.SplitNegated(xslices.UniqueFold(search.FilterAllValue(m.cli.Author.Values)))
	if len(authors) == 0 {
		return false
	}
	for _, author := range authors {
		if !strings.EqualFold(author, constant.ValueAtMe) &&
			(m.login == "" || !strings.EqualFold(author, m.login)) {
			return false
		}
	}
	return true
}

// shows reports whether a row passes the display filters.
func (m tuiModel) shows(df displayFilter, item render.PRRowModel) bool {
	pr := item.PR
	if m.cli != nil && !m.matchesLocalFilters(item) {
		return false
	}
	if !df.cutoff.IsZero() {
		stamp := pr.UpdatedAt
		if df.timeField == constant.ValueCreated {
			stamp = pr.CreatedAt
		}
		if stamp.Before(df.cutoff) {
			return false
		}
	}
	if df.ci.Active() && !df.ci.Matches(pr) {
		return false
	}
	return df.preset == nil || df.preset.Matches(pr, config.PresetContext{
		Own:       m.isCurrentUserPR(pr) || pr.ViewerIsAuthor,
		SelfScope: df.selfScope,
	})
}

// persistFilterState mirrors the current non-explicit filter values into config
// and writes a state snapshot to disk. Rows still set by a command-line flag
// are session-only, so they're left untouched, preserving the user's persisted
// choice until the overlay changes them. The stack display setting is always
// persisted.
func (m tuiModel) persistFilterState() {
	f := &m.cfg.TUI.Filters
	if !m.cli.StateExplicit {
		f.State, _ = m.persistedFilterValue(filterRowState).(string)
	}
	if !m.cli.CIExplicit {
		f.CI, _ = m.persistedFilterValue(filterRowCI).(string)
	}
	if !m.cli.ReviewExplicit {
		f.Review, _ = m.persistedFilterValue(filterRowReview).(string)
	}
	if !m.cli.DraftExplicit {
		f.Draft, _ = m.persistedFilterValue(filterRowDraft).(*bool)
	}
	if !m.cli.NoBotExplicit {
		f.Bots, _ = m.persistedFilterValue(filterRowBots).(*bool)
	}
	if !m.cli.ArchivedExplicit {
		f.Archived, _ = m.persistedFilterValue(filterRowArchived).(*bool)
	}
	if err := config.SaveTUIState(m.cfg); err != nil {
		config.WarnStateSaveErr(err, "filter settings")
	}
}

// locallyFilteredKeys returns the keys of loaded rows that no longer match the
// active filters, judged from data already in memory. It is deliberately
// one-directional and conservative: it only ever hides rows, and skips any
// criterion it can't evaluate offline (archived repos, unhydrated review
// decisions), leaving those rows visible until the refresh settles it.
func (m tuiModel) locallyFilteredKeys() github.PRKeys {
	if m.cli == nil {
		return nil
	}
	hidden := make(github.PRKeys)
	for i := range m.rows {
		if !m.matchesLocalFilters(m.rows[i].Item) {
			hidden[m.rowKeyAt(i)] = true
		}
	}
	if len(hidden) == 0 {
		return nil
	}
	return hidden
}

// matchesLocalFilters reports whether a loaded row still satisfies the filters
// that can be evaluated without hitting the API.
func (m tuiModel) matchesLocalFilters(item render.PRRowModel) bool {
	pr := item.PR
	switch m.cli.PRState() {
	case github.StateOpen:
		if !strings.EqualFold(pr.State, constant.ValueOpen) {
			return false
		}
	case github.StateClosed:
		if !strings.EqualFold(pr.State, constant.ValueClosed) {
			return false
		}
	case github.StateMerged:
		if !strings.EqualFold(pr.State, constant.ValueMerged) {
			return false
		}
	case github.StateReady:
		if !strings.EqualFold(pr.State, constant.ValueOpen) || pr.IsDraft ||
			pr.MergeStatus != github.MergeStatusReady {
			return false
		}
	case github.StateAll:
	}
	if m.cli.Draft != nil && pr.IsDraft != *m.cli.Draft {
		return false
	}
	if m.cli.NoBot && item.Author.IsBot {
		return false
	}

	return m.matchesLocalReviewFilter(pr)
}

// matchesLocalReviewFilter maps the review filter onto the PR's cached review
// decision. PRs without a hydrated decision are kept, since we can't tell.
func (m tuiModel) matchesLocalReviewFilter(pr github.PullRequest) bool {
	// Self-required drops PRs the viewer authored or has already approved,
	// which is known even without a hydrated review decision.
	if m.cli.Review == constant.ReviewFilterSelfRequired &&
		(m.isCurrentUserPR(pr) || pr.ViewerIsAuthor || github.IsViewerApproved(pr)) {
		return false
	}
	return github.MatchesReviewDecision(pr, m.cli.Review)
}

func (m tuiModel) filterRows(width int) bloom.Child {
	p := m.optionsPicker
	s := p.Styles
	method := m.reviewWidthMethod()
	labelWidth := 0
	for _, row := range p.Rows {
		labelWidth = max(labelWidth, method.StringWidth(row.Label))
	}

	var rows []bloom.Child
	for i, row := range p.Rows {
		cursor := s.CursorPad
		if i == p.Cursor {
			cursor = s.Cursor
		}
		label := strings.Repeat(" ", labelWidth-method.StringWidth(row.Label)) + row.Label
		prefix := bloom.Text(method.Hardwrap(cursor+s.Label.Render(label), width, true))
		cells := []bloom.Child{prefix}
		for j, choice := range row.Choices {
			style := s.Inactive
			switch j {
			case p.Values[i]:
				style = s.Selected
			case p.Defaults[i]:
				style = s.Default
			}
			cell := bloom.Text(method.Hardwrap(choice, width, true)).Style(style).
				HoverStyle(style.Background(render.ColorSelectionBG)).
				On(on.Mouse(func(e on.Event) tea.Cmd {
					if click, ok := e.Msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft {
						p.Cursor, p.Values[i], p.IsReset[i] = i, j, false
					}
					return nil
				}))
			if i == p.Cursor && j == p.Values[i] {
				cell = cell.ID(activeChoiceID)
			}
			cells = append(cells, cell)
		}
		const choiceGap = 2
		var line bloom.Child = bloom.Wrap(cells...).Gap(choiceGap, 0)
		if i == p.Cursor {
			line = bloom.Box(lg.NewStyle().Background(render.ColorCursorLine), line).
				ID(activeFilterRowID)
		}
		rows = append(rows, line)
	}
	return bloom.Column(rows...)
}

func (m tuiModel) filterLayer() bloom.LayerNode {
	p := m.optionsPicker
	box := p.Styles.Box
	if m.width <= box.GetHorizontalFrameSize()+bar.Width ||
		m.height < box.GetVerticalFrameSize()+len(p.Rows) {
		box = box.Padding(0)
	}
	if m.width <= box.GetHorizontalFrameSize()+bar.Width ||
		m.height <= box.GetVerticalFrameSize()+1 {
		box = lg.NewStyle()
	}
	availableWidth := max(1, m.width-box.GetHorizontalFrameSize())
	height := max(1, m.height-box.GetVerticalFrameSize())
	label := func(k, desc string) string {
		return p.Styles.HelpKey.Render(k) + p.Styles.HelpText.Render(" "+desc)
	}
	button := func(binding, desc string) bloom.Child {
		k := binding
		if k == key.Backspace {
			k = "⌫"
		}
		return footerButton(label(k, desc), bloom.ID(optionKeyPrefix+binding), true)
	}
	const hintGap = 2
	footer := bloom.Wrap(
		bloom.Text(label(key.ArrowsLeftRight, "select")),
		button(key.Space, "cycle"), button(key.Backspace, "reset"),
		button(key.Enter, "apply"), button(key.Esc, "cancel"),
	).Gap(hintGap, 0)
	body := m.filterRows(availableWidth)
	naturalWidth := bloom.Measure(0, 0, body).W
	footerWidth := bloom.Measure(0, 0, footer).W
	width := min(availableWidth, max(naturalWidth, footerWidth))
	footH := min(height-1, bloom.Measure(width, 0, footer).H)
	gap := min(1, height-1-footH)
	visible := height - footH - gap
	total := bloom.Measure(width, 0, body).H
	bodyWidth := width
	sb := total > visible && width > bar.Width
	if sb {
		width = min(availableWidth, max(naturalWidth+bar.Width, footerWidth))
		bodyWidth = width - bar.Width
		body = m.filterRows(bodyWidth)
		total = bloom.Measure(bodyWidth, 0, body).H
	}
	visible = min(total, visible)
	p.limit = total - visible
	size := image.Pt(m.width, m.height)
	if p.limit > 0 && (p.follow || p.measuredAt != size) {
		frame := bloom.Solve(bodyWidth, total, body)
		rect, _ := frame.Rect(activeFilterRowID)
		if rect.Dy() > visible {
			rect, _ = frame.Rect(activeChoiceID)
		}
		p.offset = max(rect.Max.Y-visible, min(rect.Min.Y, p.offset))
	}
	p.scrollTo(p.offset)
	p.measuredAt, p.follow = size, false
	var viewport bloom.Child = bloom.Scroll(body, p.offset)
	if sb {
		track := bloom.Scrollbar(total, visible, p.offset).
			OnScroll(p.scrollTo)
		viewport = bloom.Row(
			bloom.Fill(viewport),
			bloom.Fixed(bar.Width, bar.Vertical(track)),
		)
	}
	panel := bloom.Column(
		bloom.Fixed(visible, viewport),
		bloom.Fixed(gap, bloom.Space()),
		bloom.Fixed(footH, footer),
	)
	return m.screen.modalLayer(bloom.Box(box, panel).ID(optionsModalID)).Size(
		width+box.GetHorizontalFrameSize(), visible+gap+footH+box.GetVerticalFrameSize())
}

// activeFilterTags returns the option tags shown beside the preset controls for filters that differ
// from the most permissive baseline (state:open, draft:any, bots:show,
// archived:hide, ci:any, review:any).
func (m tuiModel) activeFilterTags() []string {
	if m.cli == nil {
		return nil
	}
	var tags []string
	if s := m.cli.PRState(); s != github.StateOpen {
		tags = append(tags, "state:"+s.String())
	}
	if m.cli.Draft != nil {
		if *m.cli.Draft {
			tags = append(tags, "drafts:show")
		} else {
			tags = append(tags, "drafts:hide")
		}
	}
	if m.cli.NoBot {
		tags = append(tags, "bots:hide")
	}
	if m.cli.Archived {
		tags = append(tags, "archived")
	}
	if ci := m.cli.CIFilter(); ci.Active() {
		tags = append(tags, "ci:"+ci.Join(ciTagName))
	}
	if m.cli.Review != "" {
		tags = append(tags, "review:"+strings.ReplaceAll(m.cli.Review, "_", "-"))
	}
	return tags
}

func choiceLabels(choices []filterChoice) []string {
	labels := make([]string, len(choices))
	for i, c := range choices {
		labels[i] = c.Label
	}
	return labels
}

func filterChoiceIndex(row filterRow, value string) int {
	for i, c := range filterOptionDefs[row].choices {
		if c.Value == value {
			return i
		}
	}
	return 0
}

func initialTUISearchQuery(cli *cli.CLI, cfg *config.Config) (*search.Params, error) {
	applyTUIFilterDefaults(cli, cfg)
	params, err := search.BuildQuery(cli, cfg)
	if err != nil || len(params.PRRefs) == 0 {
		return params, err
	}

	// Named PRs start with every row visible. Treat these filter values as
	// session overrides so opening the options dialog preserves saved defaults.
	cli.State, cli.StateExplicit = constant.ValueAll, true
	cli.Draft, cli.DraftExplicit = nil, true
	cli.NoBot, cli.NoBotExplicit = false, true
	cli.Archived, cli.ArchivedExplicit = true, true
	cli.CI, cli.CIExplicit = "", true
	cli.Review, cli.ReviewExplicit = "", true
	cli.Preset, cli.TimePreset = "", ""
	clearNamedPRPostFilters(cli)
	return params, nil
}

func clearNamedPRPostFilters(opts *cli.CLI) {
	opts.Drift = ""
	opts.ClosedBy, opts.MergedBy = cli.CSVFlag{}, cli.CSVFlag{}
}

func applyTUIFilterDefaults(cli *cli.CLI, cfg *config.Config) bool {
	f := cfg.TUI.Filters
	changed := false
	if !cli.StateExplicit && f.State != "" {
		cli.State = f.State
		changed = true
	}
	if !cli.DraftExplicit && f.Draft != nil {
		if !*f.Draft {
			cli.Draft = f.Draft
			changed = true
		}
	}
	if !cli.NoBotExplicit && f.Bots != nil {
		cli.NoBot = *f.Bots
		changed = true
	}
	if !cli.ArchivedExplicit && f.Archived != nil {
		cli.Archived = *f.Archived
		changed = true
	}
	if !cli.CIExplicit && f.CI != "" {
		cli.CI = f.CI
		changed = true
	}
	if !cli.ReviewExplicit && f.Review != "" {
		cli.Review = f.Review
		changed = true
	}
	// Presets filter locally, so restoring one needs no new search.
	if _, ok := config.PresetFilterByName(cfg, f.Preset); ok {
		cli.Preset = f.Preset
	}
	if _, ok := config.TimePresetByName(cfg, f.Time); ok {
		cli.TimePreset = f.Time
	}
	return changed
}

// ciTagName abbreviates "failure" to "fail" in the filter tag.
func ciTagName(ci github.CIStatus) string {
	if ci == github.CIFailure {
		return "fail"
	}
	return ci.String()
}
