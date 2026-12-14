package tui

import (
	"cmp"
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/gechr/primer/form"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/pill"
	"github.com/gechr/primer/prompt"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/review"
	"github.com/gechr/prl/internal/tui/textfield"
)

var reviewChevrons = pill.Chevrons{Left: "❮", Right: "❯"}

func (m *tuiModel) confirmUsesDialog() bool {
	return m.confirmAction != ""
}

func (m *tuiModel) showInfo(prompt string) {
	if m.confirmHasInput && m.screen != nil && m.screen.dialog != nil {
		if d := m.screen.dialog; d.form != nil {
			*m = m.rememberConfirmDraft(d.field.Input.Value())
		}
	}
	*m = m.clearConfirm()
	m.confirmAction, m.confirmPrompt = tuiActionInfo, prompt
}

func (m *tuiModel) syncConfirmDialog() {
	if !m.confirmUsesDialog() && m.screen == nil {
		return
	}
	s := m.ensureScreen()
	if s.dialog != nil {
		if s.dialog.action == m.confirmAction && s.dialog.prompt == m.confirmPrompt {
			return
		}
		s.focus.Pop()
		s.dialog = nil
		if s.pointer.Last.Button == tea.MouseLeft {
			// A later release belongs to the old dialog, even if another opens in its place.
			s.resetRoot(m.reviewWidthMethod())
		}
	}
	if !m.confirmUsesDialog() {
		return
	}
	d := &confirmDialog{action: m.confirmAction, prompt: m.confirmPrompt}
	s.dialog = d
	s.focus.Push(confirmPanelID)
	switch {
	case m.confirmHasInput:
		d.options = m.confirmOptions
		values := make([]string, len(d.options))
		for i := range d.options {
			values[i] = m.selectedConfirmOptionValue(i)
		}
		if m.confirmAction == tuiActionReview && len(values) > 0 {
			d.provider = config.NormalizeReviewProvider(values[0])
		}
		input := m.confirmInputValue
		if draft, ok := m.confirmDraft(); ok {
			input = draft
		}
		d.field = textfield.NewConfirm(m.confirmInputPlaceholder, input)
		d.form = new(m.newConfirmFormModel(d.options, values))
		d.syncTextFieldFocus()
	case m.confirmCmd == nil && m.confirmCmdFn == nil:
		d.info = true
		s.focus.Set(confirmOKID)
	default:
		s.focus.Set(confirmYesID)
	}
}

func (m *tuiModel) newConfirmFormModel(
	defs []filterOptionDef,
	values []string,
) form.Model {
	fields := make([]form.FieldSpec, 0, len(defs)+1)
	for i, def := range defs {
		initial := ""
		if i < len(values) {
			initial = values[i]
		}
		spec := form.FieldSpec{
			Label:   def.label,
			Initial: initial,
			Options: confirmChoiceLabels(def.choices),
		}
		if m.confirmAction == tuiActionReview {
			spec.Notify = true
			spec.RenderValue = confirmValueRenderer(def.label)
		}
		fields = append(fields, spec)
	}
	label := m.confirmInputLabel
	if label == "" {
		label = "Comment"
	}
	fields = append(fields, form.FieldSpec{
		Label:     label,
		Rows:      textfield.ConfirmRows,
		Multiline: true,
		Optional:  m.confirmAction != tuiActionUnapprove,
	})
	return form.New(form.Config{
		Title:  m.confirmPrompt + constant.Newline,
		Fields: fields,
		Width:  m.confirmInputWidth(),
		Styles: form.Styles{
			Title:         render.StyleText,
			Chevrons:      reviewChevrons,
			Label:         confirmFieldStyle(false),
			LabelFocused:  confirmFieldStyle(true),
			Border:        confirmFieldStyle(false),
			BorderFocused: confirmFieldStyle(true),
			HintKey:       m.styles.helpKey,
			HintText:      m.styles.helpText,
			Question:      render.StyleWarning,
			Error:         render.StyleDanger,
		},
	})
}

func (m *tuiModel) syncReviewDialogForm(d *confirmDialog) {
	const requiredOptions = 2 // provider and model
	if len(d.options) < requiredOptions {
		return
	}
	fm := d.form
	provider := config.NormalizeReviewProvider(fm.Value(0))
	if provider == config.ReviewProviderUnknown {
		provider = config.ConfiguredReviewProvider(m.cfg)
	}
	model := config.NormalizeReviewModel(m.cfg, provider, fm.Value(1))
	effort := ""
	if row := reviewOptionRow(d.options, review.EffortOptionLabel); row >= 0 {
		effort = config.NormalizeReviewEffort(m.cfg, provider, model, fm.Value(row))
	}
	// Yolo never persisted: carry across rebuilds only.
	yolo := review.YoloNo
	if row := reviewOptionRow(d.options, review.YoloOptionLabel); row >= 0 {
		yolo = review.NormalizeYolo(fm.Value(row))
	}
	// Remember the navigated combination immediately - the next dialog opens
	// here even if this one is cancelled. Explicit config keys still win when
	// the state is re-applied on startup.
	if m.cfg != nil {
		m.cfg.TUI.Review.Default = config.TUIReviewDefaultConfig{
			Provider: string(provider),
			Model:    model,
			Effort:   effort,
		}
		if err := config.SaveTUIState(m.cfg); err != nil {
			config.WarnStateSaveErr(err, "review defaults")
		}
	}
	next := reviewConfirmOptions(m.cfg, provider, model)
	promptValue := d.field.Input.Value()
	if m.confirmReviewPR != nil {
		oldPrompt := config.ReviewPrompt(*m.confirmReviewPR, m.cfg, d.provider)
		if promptValue == oldPrompt {
			promptValue = config.ReviewPrompt(*m.confirmReviewPR, m.cfg, provider)
		}
	}
	if d.field.Input.Value() != promptValue {
		d.field.SetValue(promptValue)
	}
	values := []string{string(provider), model}
	if reviewOptionRow(next, review.EffortOptionLabel) >= 0 {
		values = append(values, effort)
	}
	if reviewOptionRow(next, review.YoloOptionLabel) >= 0 {
		values = append(values, yolo)
	}
	if len(next) != len(d.options) {
		focused, _, _ := fm.FocusRegion()
		*fm = m.newConfirmFormModel(next, values)
		first, _, _ := fm.FocusRegion()
		// Selectors each occupy one logical row, followed by the prompt.
		row := len(next)
		if old := focused - first; old >= 0 && old < len(d.options) {
			row = reviewOptionRow(next, d.options[old].label)
			if row < 0 {
				row = min(old, len(next))
			}
		}
		fm.FocusAt(0, first+row)
		d.options = next
		d.provider = provider
		return
	}
	for i, def := range next {
		fm.SetOptions(i, confirmChoiceLabels(def.choices))
		fm.SetValue(i, values[i])
	}
	d.options = next
	d.provider = provider
}

func (m *tuiModel) stepReviewOption(label, direction string) {
	d := m.screen.dialog
	row := reviewOptionRow(d.options, label)
	if row < 0 || len(d.options[row].choices) < 2 {
		return
	}
	choices := d.options[row].choices
	current := choiceIndex(choices, confirmChoiceValue(choices, d.form.Value(row)))
	delta := 1
	if direction == key.Left {
		delta = -1
	}
	next := prompt.StepChoice(current, len(choices), delta, true)
	d.form.SetValue(row, choices[next].Label)
	m.syncReviewDialogForm(d)
}

func (m *tuiModel) confirmFormClick(click tea.MouseClickMsg) string {
	d := m.screen.dialog
	if click.Button != tea.MouseLeft || d.measuredAt != image.Pt(m.width, m.height) {
		return ""
	}
	hit := m.screen.hitID(click.X, click.Y)
	if hit == textfield.ID || hit == textfield.BarID {
		d.focusTextField()
		return ""
	}
	id, direction, _ := strings.CutLast(string(hit), "/")
	if label, ok := strings.CutPrefix(id, chevronPrefix); ok {
		m.stepReviewOption(label, direction)
		return ""
	}
	if !strings.HasPrefix(id, formHintPrefix) {
		m.screen.focusFormAt(click)
		return ""
	}
	_, hints := d.footer()
	for _, hint := range hints {
		if hint.Enabled && string(formHintID(hint)) == id {
			return hint.Key
		}
	}
	return ""
}

func (m tuiModel) updateConfirmDialog(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.screen == nil || m.screen.dialog == nil {
		return m, nil
	}
	d := m.screen.dialog
	if d.form == nil {
		return m.updateConfirmButtons(msg)
	}
	defer d.syncTextFieldFocus()
	if click, ok := msg.(tea.MouseClickMsg); ok {
		binding := m.confirmFormClick(click)
		if binding == "" {
			return m, nil
		}
		msg = key.Replay(binding)
	}
	// Closing deletes the branch unless the user asks to keep it.
	deleteBranch := d.action == tuiActionClose
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
		d.manualScroll = false
		if d.action == tuiActionReview && keyMsg.String() == key.CtrlX {
			d.field.SetValue("")
			d.focusTextField()
			return m, nil
		}
		keepBranch := d.action == tuiActionClose && keyMsg.String() == tuiKeybindCloseKeepBranch
		if keepBranch {
			deleteBranch = false
		}
		if keyMsg.String() == key.AltEnter || keepBranch {
			msg = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
		}
	}
	switch keyboard, ok := msg.(tea.KeyPressMsg); {
	case ok && keyboard.String() == key.CtrlS:
		d.form.SetValue(len(d.options), d.field.Input.Value())
	case d.textFieldFocused() && (!ok || (keyboard.String() != key.Esc && keyboard.String() != key.Tab && keyboard.String() != key.ShiftTab)):
		d.manualScroll = false
		d.field.Manual = false
		var cmd tea.Cmd
		d.field.Input, cmd = d.field.Input.Update(msg)
		return m, cmd
	}
	cmd, result, _ := d.form.Update(msg)
	d.form.SetValue(len(d.options), "")
	switch result {
	case form.EventNone, form.EventEditor, form.EventConfirmDiscard:
		// These forms edit inline and save drafts immediately on cancellation.
	case form.EventChanged:
		if m.confirmAction == tuiActionReview {
			m.syncReviewDialogForm(d)
		}
	case form.EventSubmit:
		if !m.confirmFits() {
			return m, cmd
		}
		submission := d.submission()
		submission.DeleteBranch = deleteBranch
		model, actionCmd := m.confirmAcceptWithSubmission(submission)
		return model, tea.Batch(cmd, actionCmd)
	case form.EventCancel:
		m = m.rememberConfirmDraft(d.field.Input.Value())
		model, dismissCmd := m.confirmDismiss()
		return model, tea.Batch(cmd, dismissCmd)
	}
	return m, cmd
}

func (d *confirmDialog) footer() (string, []form.FooterHint) {
	message, hints := d.form.Footer()
	if d.action == tuiActionReview {
		hints = append(hints, form.FooterHint{
			Key: key.CtrlX, Desc: "clear prompt", Enabled: true,
		})
	}
	if d.action == tuiActionClose {
		// Spell out what submit does, and mirror its enabled state, which the
		// form turns off while it asks a question.
		enabled := true
		for i, hint := range hints {
			if hint.Key == key.CtrlS {
				hints[i].Desc = "close (delete branch)"
				enabled = hint.Enabled
			}
		}
		hints = append(hints, form.FooterHint{
			Key: tuiKeybindCloseKeepBranch, Desc: "close (keep branch)", Enabled: enabled,
		})
	}
	return message, hints
}

func (m tuiModel) updateConfirmButtons(msg tea.Msg) (tea.Model, tea.Cmd) {
	s := m.screen
	d := s.dialog
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case key.Y, "Y":
			if d.info {
				return m.confirmDismiss()
			}
			d.pressed = confirmYesID
		case tuiKeybindConfirmNo, "N", tuiKeybindQuit, key.Esc:
			return m.confirmDismiss()
		case key.Space:
			if d.info {
				return m.confirmDismiss()
			}
		case key.Enter:
			d.pressed = cmp.Or(d.hovered, s.focus.Current())
		case key.Left, "h", key.ShiftTab, key.Right, "l", key.Tab:
			// Advance from the visible choice, then give control back to the keyboard.
			if d.hovered != "" {
				s.focus.Set(d.hovered)
				d.hovered = ""
			}
			if s.focus.Next(s.root.Frame()) {
				break
			}
			switch s.focus.Current() {
			case confirmYesID:
				s.focus.Set(confirmNoID)
			case confirmNoID:
				s.focus.Set(confirmYesID)
			}
		}
	}
	switch d.pressed {
	case confirmYesID:
		d.pressed = ""
		if !m.confirmFits() {
			return m, nil
		}
		return m.confirmAccept()
	case confirmNoID, confirmOKID:
		return m.confirmDismiss()
	default:
		return m, nil
	}
}

func (m tuiModel) confirmDraft() (string, bool) {
	key, ok := m.confirmDraftKey()
	if !ok {
		return "", false
	}
	draft, ok := m.confirmDrafts[key]
	return draft, ok
}

func (m tuiModel) rememberConfirmDraft(input string) tuiModel {
	key, ok := m.confirmDraftKey()
	if !ok {
		return m
	}
	if m.confirmDrafts == nil {
		m.confirmDrafts = make(map[confirmDraftKey]string)
	}
	if input == "" {
		delete(m.confirmDrafts, key)
	} else {
		m.confirmDrafts[key] = input
	}
	return m
}

func (m tuiModel) forgetConfirmDraft() tuiModel {
	key, ok := m.confirmDraftKey()
	if ok {
		delete(m.confirmDrafts, key)
	}
	return m
}

func (m tuiModel) confirmDraftKey() (confirmDraftKey, bool) {
	if !m.confirmHasInput || m.confirmAction == "" || m.confirmURL == "" {
		return confirmDraftKey{}, false
	}
	return confirmDraftKey{action: m.confirmAction, url: m.confirmURL}, true
}

func (d *confirmDialog) submission() confirmSubmission {
	submission := confirmSubmission{Input: strings.TrimSpace(d.field.Input.Value())}
	if len(d.options) > 0 {
		submission.Options = make(map[string]string, len(d.options))
		for i, opt := range d.options {
			submission.Options[opt.label] = confirmChoiceValue(opt.choices, d.form.Value(i))
		}
	}
	return submission
}

func confirmFieldStyle(focused bool) lg.Style {
	return render.StyleAccent.Bold(true).Faint(!focused)
}

// Review cycle values render in meaningful colors: providers in their brand
// colors, models and efforts on the statusline's capability scale. Built per
// call so hex colors track the active background; ANSI indexes 1-4 are
// terminal-themed and identical in both modes.
func reviewProviderValueStyles() map[string]lg.Style {
	ld := lg.LightDark(!render.PaletteIsLight)
	return map[string]lg.Style{
		string(config.ReviewProviderClaude): lg.NewStyle().
			Foreground(ld(lg.Color("#c15f3c"), lg.Color("#da7756"))),
		string(config.ReviewProviderCodex): lg.NewStyle().
			Foreground(ld(lg.Color("#7a55c8"), lg.Color("#9b77dc"))),
		string(config.ReviewProviderGemini): lg.NewStyle().
			Foreground(ld(lg.Color("#1a73e8"), lg.Color("#4796e3"))),
	}
}

func reviewEffortValueStyles() map[string]lg.Style {
	ld := lg.LightDark(!render.PaletteIsLight)
	return map[string]lg.Style{
		config.ClaudeReviewEffortLow:    lg.NewStyle().Foreground(lg.Color("2")),
		config.ClaudeReviewEffortMedium: lg.NewStyle().Foreground(lg.Color("3")),
		config.ClaudeReviewEffortHigh: lg.NewStyle().
			Foreground(ld(lg.Color("#cc7000"), lg.Color("#ff8c00"))),
		config.ClaudeReviewEffortXHigh: lg.NewStyle().Foreground(lg.Color("1")),
		config.ClaudeReviewEffortMax: lg.NewStyle().
			Foreground(ld(lg.Color("#d70000"), lg.Color("#ff0000"))),
		config.CodexReviewEffortPersistent: lg.NewStyle().Bold(true).
			Foreground(ld(lg.Color("#d70000"), lg.Color("#ff0000"))),
		config.CodexReviewEffortUltra: lg.NewStyle().Bold(true).
			Foreground(ld(lg.Color("#d70000"), lg.Color("#ff0000"))),
	}
}

// Yolo reads as danger when on, dim when off.
func reviewYoloValueStyles() map[string]lg.Style {
	ld := lg.LightDark(!render.PaletteIsLight)
	return map[string]lg.Style{
		review.YoloNo: lg.NewStyle().Faint(true),
		review.YoloYes: lg.NewStyle().Bold(true).
			Foreground(ld(lg.Color("#d70000"), lg.Color("#ff0000"))),
	}
}

func reviewModelValueStyles() map[string]lg.Style {
	ld := lg.LightDark(!render.PaletteIsLight)
	return map[string]lg.Style{
		config.ClaudeReviewModelSonnet: lg.NewStyle().Foreground(lg.Color("2")),
		config.ClaudeReviewModelOpus:   lg.NewStyle().Foreground(lg.Color("3")),
		config.ClaudeReviewModelFable:  lg.NewStyle().Foreground(lg.Color("1")),
		config.CodexReviewModel63Astra: lg.NewStyle().Bold(true).Foreground(lg.Color("1")),
		config.CodexReviewModel62Sol:   lg.NewStyle().Foreground(lg.Color("1")),
		config.CodexReviewModel62Astra: lg.NewStyle().Bold(true).Foreground(lg.Color("1")),
		config.CodexReviewModel61Terra: lg.NewStyle().
			Foreground(ld(lg.Color("130"), lg.Color("208"))),
		config.CodexReviewModel56Luna:     lg.NewStyle().Foreground(lg.Color("3")),
		config.CodexReviewModel6Sol:       lg.NewStyle().Foreground(lg.Color("1")),
		config.CodexReviewModel6Luna:      lg.NewStyle().Foreground(lg.Color("3")),
		config.CodexReviewModel61Sol:      lg.NewStyle().Foreground(lg.Color("1")),
		config.CodexReviewModel6Astra:     lg.NewStyle().Bold(true).Foreground(lg.Color("1")),
		config.GeminiReviewModel36Flash:   lg.NewStyle().Foreground(lg.Color("2")),
		config.GeminiReviewModel37Flash:   lg.NewStyle().Foreground(lg.Color("2")),
		config.GeminiReviewModel4Hydrogen: lg.NewStyle().Foreground(lg.Color("2")),
		config.GeminiReviewModel4Carbon:   lg.NewStyle().Foreground(lg.Color("1")),
		config.GeminiReviewModel4Neon:     lg.NewStyle().Bold(true).Foreground(lg.Color("1")),
		config.GeminiReviewModel31Pro:     lg.NewStyle().Foreground(lg.Color("1")),
	}
}

// confirmValueRenderer returns the display styler for a review cycle field,
// or nil for fields whose values carry no color.
func confirmValueRenderer(label string) func(string) string {
	var styles map[string]lg.Style
	switch label {
	case review.ProviderOptionLabel:
		styles = reviewProviderValueStyles()
	case review.ModelOptionLabel:
		styles = reviewModelValueStyles()
	case review.EffortOptionLabel:
		styles = reviewEffortValueStyles()
	case review.YoloOptionLabel:
		styles = reviewYoloValueStyles()
	default:
		return nil
	}
	return func(v string) string {
		if s, ok := styles[v]; ok {
			return s.Render(v)
		}
		return v
	}
}

func confirmChoiceLabels(choices []filterChoice) []string {
	labels := make([]string, len(choices))
	for i, choice := range choices {
		labels[i] = choice.Label
	}
	return labels
}

func confirmChoiceValue(choices []filterChoice, label string) string {
	for _, choice := range choices {
		if choice.Label == label {
			return choice.Value
		}
	}
	return label
}
