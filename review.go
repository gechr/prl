package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/github"
	xos "github.com/gechr/x/os"
	"github.com/gechr/x/shell"
	xslices "github.com/gechr/x/slices"
	"github.com/gechr/x/terminal/emulator"
)

type aiReviewLauncher string

const (
	aiReviewLauncherNone            aiReviewLauncher = ""
	aiReviewLauncherGhostty         aiReviewLauncher = emulator.Ghostty
	aiReviewLauncherHerdr           aiReviewLauncher = emulator.Herdr
	aiReviewLauncherITerm2          aiReviewLauncher = emulator.ITerm2
	aiReviewLauncherKitty           aiReviewLauncher = emulator.Kitty
	aiReviewLauncherRex             aiReviewLauncher = emulator.Rex
	aiReviewLauncherWindowsTerminal aiReviewLauncher = emulator.WindowsTerminal
)

// herdrEnvVar is set in every pane Herdr owns. Herdr runs on top of a host
// emulator, so it wins: in a Herdr session the review belongs in a Herdr tab.
const herdrEnvVar = "HERDR_ENV"

func inHerdrSession() bool { return os.Getenv(herdrEnvVar) == "1" }

func currentAIReviewLauncher() aiReviewLauncher {
	if inHerdrSession() {
		if _, err := exec.LookPath("herdr"); err == nil {
			return aiReviewLauncherHerdr
		}
	}
	detected := emulator.Detect()
	if detected == emulator.Rex {
		if _, err := exec.LookPath("rex"); err == nil {
			return aiReviewLauncherRex
		}
	}
	if xos.IsLinux() && os.Getenv("WSL_DISTRO_NAME") != "" && os.Getenv("WT_SESSION") != "" {
		return aiReviewLauncherWindowsTerminal
	}
	if !xos.IsDarwin() {
		return aiReviewLauncherNone
	}
	switch detected {
	case emulator.Kitty:
		if _, err := exec.LookPath("kitty"); err == nil {
			return aiReviewLauncherKitty
		}
	case emulator.Ghostty:
		return aiReviewLauncherGhostty
	case emulator.ITerm2:
		return aiReviewLauncherITerm2
	}
	return aiReviewLauncherNone
}

func hasAIReviewLauncher() bool { return currentAIReviewLauncher() != aiReviewLauncherNone }

const (
	reviewProviderOptionLabel = "Provider"
	reviewModelOptionLabel    = "Model"
	reviewEffortOptionLabel   = "Effort"
	reviewYoloOptionLabel     = "YOLO"

	reviewYoloNo  = "no"
	reviewYoloYes = "yes"

	claudeReviewModelSonnet = "sonnet"
	claudeReviewModelOpus   = "opus"
	claudeReviewModelFable  = "fable"
	codexReviewModel62Sol   = "gpt-6.2-sol"
	codexReviewModel62Astra = "gpt-6.2-astra"
	codexReviewModel61Terra = "gpt-6.1-terra"
	codexReviewModel61Sol   = "gpt-6.1-sol"
	codexReviewModel6Astra  = "gpt-6-astra"
	codexReviewModel6Sol    = "gpt-6-sol"
	codexReviewModel6Luna   = "gpt-6-luna"
	codexReviewModel56Sol   = "gpt-5.6-sol"
	codexReviewModel56Terra = "gpt-5.6-terra"
	codexReviewModel56Luna  = "gpt-5.6-luna"

	claudeReviewEffortLow    = "low"
	claudeReviewEffortMedium = "medium"
	claudeReviewEffortHigh   = "high"
	claudeReviewEffortXHigh  = "xhigh"
	claudeReviewEffortMax    = "max"
	claudeReviewEffortAuto   = "auto"
	codexReviewEffortLow     = "low"
	codexReviewEffortMedium  = "medium"
	codexReviewEffortHigh    = "high"
	codexReviewEffortXHigh   = "xhigh"
	codexReviewEffortMax     = "max"
	codexReviewEffortUltra   = "ultra"

	geminiReviewEffortLow    = "low"
	geminiReviewEffortMedium = "medium"
	geminiReviewEffortHigh   = "high"
	geminiReviewEffortXHigh  = "xhigh"

	geminiReviewModel31Pro     = "gemini-3.1-pro"
	geminiReviewModel36Flash   = "gemini-3.6-flash"
	geminiReviewModel37Flash   = "gemini-3.7-flash"
	geminiReviewModel38Flash   = "gemini-3.8-flash"
	geminiReviewModel4Argon    = "gemini-4-argon"
	geminiReviewModel4Neon     = "gemini-4-neon"
	geminiReviewModel4Carbon   = "gemini-4-carbon"
	geminiReviewModel4Hydrogen = "gemini-4-hydrogen"

	geminiModelPattern31Pro = "gemini-3.1-pro*"
	geminiModelPatternAll   = "*"
)

// reviewLaunch = one review's picked settings. Yolo is per-launch only.
type reviewLaunch struct {
	provider reviewProvider
	model    string
	effort   string
	isYolo   bool
}

// Yolo drops the provider's sandbox and approval prompts. Off unless picked.
var reviewYoloChoices = []filterChoice{
	{label: reviewYoloNo, value: reviewYoloNo},
	{label: reviewYoloYes, value: reviewYoloYes},
}

var builtInReviewProviderChoices = []filterChoice{
	{label: string(reviewProviderClaude), value: string(reviewProviderClaude)},
	{label: string(reviewProviderCodex), value: string(reviewProviderCodex)},
	{label: string(reviewProviderGemini), value: string(reviewProviderGemini)},
}

type reviewProviderConfig struct {
	models       []filterChoice
	defaultModel string
}

var claudeReviewConfig = reviewProviderConfig{
	models: []filterChoice{
		{label: claudeReviewModelSonnet, value: claudeReviewModelSonnet},
		{label: claudeReviewModelOpus, value: claudeReviewModelOpus},
		{label: claudeReviewModelFable, value: claudeReviewModelFable},
	},
	defaultModel: claudeReviewModelOpus,
}

var codexReviewConfig = reviewProviderConfig{
	models: []filterChoice{
		{label: codexReviewModel62Sol, value: codexReviewModel62Sol},
		{label: codexReviewModel62Astra, value: codexReviewModel62Astra},
		{label: codexReviewModel61Terra, value: codexReviewModel61Terra},
		{label: codexReviewModel61Sol, value: codexReviewModel61Sol},
		{label: codexReviewModel6Astra, value: codexReviewModel6Astra},
		{label: codexReviewModel6Sol, value: codexReviewModel6Sol},
		{label: codexReviewModel6Luna, value: codexReviewModel6Luna},
		{label: codexReviewModel56Sol, value: codexReviewModel56Sol},
		{label: codexReviewModel56Terra, value: codexReviewModel56Terra},
		{label: codexReviewModel56Luna, value: codexReviewModel56Luna},
	},
	defaultModel: codexReviewModel62Astra,
}

var geminiReviewConfig = reviewProviderConfig{
	models: reviewChoices([]string{
		geminiReviewModel4Neon, geminiReviewModel4Carbon, geminiReviewModel4Hydrogen,
		geminiReviewModel37Flash, geminiReviewModel36Flash, geminiReviewModel31Pro,
	}),
	defaultModel: geminiReviewModel4Neon,
}

func reviewConfig(cfg *Config, provider reviewProvider) reviewProviderConfig {
	base := builtInReviewConfig(provider)
	if cfg == nil {
		return base
	}

	override := cfg.TUI.Review.providerConfig(provider)
	if len(override.Models) > 0 {
		base.models = reviewChoices(override.Models)
	}

	if !isChoiceValue(base.models, base.defaultModel) && len(base.models) > 0 {
		base.defaultModel = base.models[0].value
	}

	return base
}

func builtInReviewConfig(provider reviewProvider) reviewProviderConfig {
	switch provider {
	case reviewProviderCodex:
		return codexReviewConfig
	case reviewProviderGemini:
		return geminiReviewConfig
	case reviewProviderClaude, reviewProviderUnknown:
		return claudeReviewConfig
	}
	return claudeReviewConfig
}

func reviewChoices(values []string) []filterChoice {
	return xslices.Map(values, func(value string) filterChoice {
		return filterChoice{label: value, value: value}
	})
}

func isChoiceValue(choices []filterChoice, value string) bool {
	for _, choice := range choices {
		if choice.value == value {
			return true
		}
	}
	return false
}

func reviewProviderChoices(cfg *Config) []filterChoice {
	if cfg == nil || len(cfg.TUI.Review.Enabled) == 0 {
		return builtInReviewProviderChoices
	}
	return reviewChoices(cfg.TUI.Review.Enabled)
}

func reviewModelChoices(cfg *Config, provider reviewProvider) []filterChoice {
	return reviewConfig(cfg, provider).models
}

func defaultReviewModel(cfg *Config, provider reviewProvider) string {
	return reviewConfig(cfg, provider).defaultModel
}

func reviewEffortChoices(cfg *Config, provider reviewProvider, model string) []filterChoice {
	if model == "" {
		model = defaultReviewModel(cfg, provider)
	}
	return reviewEffortChoicesForModel(cfg, provider, model)
}

func defaultReviewEffort(cfg *Config, provider reviewProvider, model string) string {
	if model == "" {
		model = defaultReviewModel(cfg, provider)
	}
	return defaultReviewEffortForModel(cfg, provider, model)
}

func reviewEffortChoicesForModel(
	cfg *Config,
	provider reviewProvider,
	model string,
) []filterChoice {
	if cfg != nil {
		override := cfg.TUI.Review.providerConfig(provider)
		if len(override.Efforts) > 0 {
			return reviewChoices(override.Efforts)
		}
	}
	switch provider {
	case reviewProviderCodex:
		return matchingReviewEffortRule(codexEffortRules, model).choices
	case reviewProviderGemini:
		return matchingReviewEffortRule(geminiEffortRules, model).choices
	case reviewProviderClaude, reviewProviderUnknown:
		return matchingReviewEffortRule(claudeEffortRules, model).choices
	}
	return nil
}

func defaultReviewEffortForModel(cfg *Config, provider reviewProvider, model string) string {
	if cfg != nil {
		override := cfg.TUI.Review.providerConfig(provider)
		if len(override.Efforts) > 0 {
			return override.Efforts[0]
		}
	}
	switch provider {
	case reviewProviderCodex:
		return matchingReviewEffortRule(codexEffortRules, model).def
	case reviewProviderGemini:
		return matchingReviewEffortRule(geminiEffortRules, model).def
	case reviewProviderClaude, reviewProviderUnknown:
		return matchingReviewEffortRule(claudeEffortRules, model).def
	}
	return ""
}

type reviewEffortRule struct {
	pattern string
	choices []filterChoice
	def     string
}

var claudeEffortRules = []reviewEffortRule{
	{
		pattern: claudeReviewModelOpus,
		choices: []filterChoice{
			{label: claudeReviewEffortLow, value: claudeReviewEffortLow},
			{label: claudeReviewEffortMedium, value: claudeReviewEffortMedium},
			{label: claudeReviewEffortHigh, value: claudeReviewEffortHigh},
			{label: claudeReviewEffortXHigh, value: claudeReviewEffortXHigh},
			{label: claudeReviewEffortMax, value: claudeReviewEffortMax},
			{label: claudeReviewEffortAuto, value: claudeReviewEffortAuto},
		},
		def: claudeReviewEffortHigh,
	},
	{
		pattern: claudeReviewModelSonnet,
		choices: []filterChoice{
			{label: claudeReviewEffortLow, value: claudeReviewEffortLow},
			{label: claudeReviewEffortMedium, value: claudeReviewEffortMedium},
			{label: claudeReviewEffortHigh, value: claudeReviewEffortHigh},
			{label: claudeReviewEffortXHigh, value: claudeReviewEffortXHigh},
			{label: claudeReviewEffortMax, value: claudeReviewEffortMax},
			{label: claudeReviewEffortAuto, value: claudeReviewEffortAuto},
		},
		def: claudeReviewEffortMedium,
	},
	{
		pattern: claudeReviewModelFable,
		choices: []filterChoice{
			{label: claudeReviewEffortLow, value: claudeReviewEffortLow},
			{label: claudeReviewEffortMedium, value: claudeReviewEffortMedium},
			{label: claudeReviewEffortHigh, value: claudeReviewEffortHigh},
			{label: claudeReviewEffortXHigh, value: claudeReviewEffortXHigh},
			{label: claudeReviewEffortMax, value: claudeReviewEffortMax},
			{label: claudeReviewEffortAuto, value: claudeReviewEffortAuto},
		},
		def: claudeReviewEffortMedium,
	},
	{
		pattern: "*",
		choices: []filterChoice{
			{label: claudeReviewEffortLow, value: claudeReviewEffortLow},
			{label: claudeReviewEffortMedium, value: claudeReviewEffortMedium},
			{label: claudeReviewEffortHigh, value: claudeReviewEffortHigh},
			{label: claudeReviewEffortXHigh, value: claudeReviewEffortXHigh},
			{label: claudeReviewEffortMax, value: claudeReviewEffortMax},
			{label: claudeReviewEffortAuto, value: claudeReviewEffortAuto},
		},
		def: claudeReviewEffortHigh,
	},
}

var codexUltraEffortChoices = []filterChoice{
	{label: codexReviewEffortLow, value: codexReviewEffortLow},
	{label: codexReviewEffortMedium, value: codexReviewEffortMedium},
	{label: codexReviewEffortHigh, value: codexReviewEffortHigh},
	{label: codexReviewEffortXHigh, value: codexReviewEffortXHigh},
	{label: codexReviewEffortMax, value: codexReviewEffortMax},
	{label: codexReviewEffortUltra, value: codexReviewEffortUltra},
}

var codexLunaEffortChoices = []filterChoice{
	{label: codexReviewEffortLow, value: codexReviewEffortLow},
	{label: codexReviewEffortMedium, value: codexReviewEffortMedium},
	{label: codexReviewEffortHigh, value: codexReviewEffortHigh},
	{label: codexReviewEffortXHigh, value: codexReviewEffortXHigh},
	{label: codexReviewEffortMax, value: codexReviewEffortMax},
}

var codexEffortRules = []reviewEffortRule{
	{
		pattern: codexReviewModel62Sol,
		choices: codexUltraEffortChoices,
		def:     codexReviewEffortMedium,
	},
	{
		pattern: codexReviewModel62Astra,
		choices: codexUltraEffortChoices,
		def:     codexReviewEffortHigh,
	},
	{pattern: codexReviewModel61Terra, choices: codexUltraEffortChoices, def: codexReviewEffortLow},
	{
		pattern: codexReviewModel61Sol,
		choices: codexUltraEffortChoices,
		def:     codexReviewEffortMedium,
	},
	{pattern: codexReviewModel6Sol, choices: codexUltraEffortChoices, def: codexReviewEffortMedium},
	{pattern: codexReviewModel6Luna, choices: codexLunaEffortChoices, def: codexReviewEffortMedium},
	{pattern: codexReviewModel6Astra, choices: codexUltraEffortChoices, def: codexReviewEffortHigh},
	{pattern: codexReviewModel56Sol, choices: codexUltraEffortChoices, def: codexReviewEffortHigh},
	{
		pattern: codexReviewModel56Terra,
		choices: codexUltraEffortChoices,
		def:     codexReviewEffortHigh,
	},
	{
		pattern: "gpt-5.6*",
		choices: []filterChoice{
			{label: codexReviewEffortLow, value: codexReviewEffortLow},
			{label: codexReviewEffortMedium, value: codexReviewEffortMedium},
			{label: codexReviewEffortHigh, value: codexReviewEffortHigh},
			{label: codexReviewEffortXHigh, value: codexReviewEffortXHigh},
			{label: codexReviewEffortMax, value: codexReviewEffortMax},
		},
		def: codexReviewEffortHigh,
	},
	{
		pattern: "*",
		choices: []filterChoice{
			{label: codexReviewEffortLow, value: codexReviewEffortLow},
			{label: codexReviewEffortMedium, value: codexReviewEffortMedium},
			{label: codexReviewEffortHigh, value: codexReviewEffortHigh},
			{label: codexReviewEffortXHigh, value: codexReviewEffortXHigh},
		},
		def: codexReviewEffortXHigh,
	},
}

var geminiExtendedEfforts = reviewChoices([]string{
	geminiReviewEffortLow,
	geminiReviewEffortMedium,
	geminiReviewEffortHigh,
	geminiReviewEffortXHigh,
})

var geminiEffortRules = []reviewEffortRule{
	{pattern: geminiReviewModel4Neon, choices: geminiExtendedEfforts, def: geminiReviewEffortHigh},
	{
		pattern: geminiReviewModel4Hydrogen,
		choices: geminiExtendedEfforts,
		def:     geminiReviewEffortHigh,
	},
	{
		pattern: geminiModelPattern31Pro,
		choices: []filterChoice{
			{label: geminiReviewEffortLow, value: geminiReviewEffortLow},
			{label: geminiReviewEffortHigh, value: geminiReviewEffortHigh},
		},
		def: geminiReviewEffortHigh,
	},
	{
		pattern: geminiModelPatternAll,
		choices: []filterChoice{
			{label: geminiReviewEffortLow, value: geminiReviewEffortLow},
			{label: geminiReviewEffortMedium, value: geminiReviewEffortMedium},
			{label: geminiReviewEffortHigh, value: geminiReviewEffortHigh},
		},
		def: geminiReviewEffortHigh,
	},
}

func matchingReviewEffortRule(rules []reviewEffortRule, model string) reviewEffortRule {
	for _, rule := range rules {
		if matchesPattern(rule.pattern, model) {
			return rule
		}
	}
	return reviewEffortRule{}
}

func matchesPattern(pattern, value string) bool {
	if !strings.ContainsAny(pattern, "*?[") {
		return pattern == value
	}
	match, err := path.Match(pattern, value)
	return err == nil && match
}

func isValidReviewModel(cfg *Config, provider reviewProvider, model string) bool {
	for _, choice := range reviewModelChoices(cfg, provider) {
		if choice.value == model {
			return true
		}
	}
	return false
}

func isValidReviewEffort(cfg *Config, provider reviewProvider, model, effort string) bool {
	for _, choice := range reviewEffortChoicesForModel(cfg, provider, model) {
		if choice.value == effort {
			return true
		}
	}
	return false
}

func normalizeReviewModel(cfg *Config, provider reviewProvider, model string) string {
	if isValidReviewModel(cfg, provider, model) {
		return model
	}
	return defaultReviewModel(cfg, provider)
}

func normalizeReviewEffort(cfg *Config, provider reviewProvider, model, effort string) string {
	if isValidReviewEffort(cfg, provider, model, effort) {
		return effort
	}
	return defaultReviewEffort(cfg, provider, model)
}

func configuredReviewProvider(cfg *Config) reviewProvider {
	if cfg == nil {
		return defaultReviewProvider
	}
	if provider := normalizeReviewProvider(
		cfg.TUI.Review.Default.Provider,
	); provider != reviewProviderUnknown &&
		isChoiceValue(reviewProviderChoices(cfg), string(provider)) {
		return provider
	}
	if isChoiceValue(reviewProviderChoices(cfg), string(defaultReviewProvider)) {
		return defaultReviewProvider
	}
	if choices := reviewProviderChoices(cfg); len(choices) > 0 {
		return normalizeReviewProvider(choices[0].value)
	}
	return defaultReviewProvider
}

func configuredReviewModel(cfg *Config, provider reviewProvider) string {
	if cfg == nil {
		return defaultReviewModel(nil, provider)
	}
	return normalizeReviewModel(cfg, provider, cfg.TUI.Review.Default.Model)
}

func configuredReviewEffort(cfg *Config, provider reviewProvider, model string) string {
	if cfg == nil {
		return defaultReviewEffort(nil, provider, model)
	}
	return normalizeReviewEffort(cfg, provider, model, cfg.TUI.Review.Default.Effort)
}

func reviewProviderHasEffort(cfg *Config, provider reviewProvider, model string) bool {
	model = normalizeReviewModel(cfg, provider, model)
	if model == "" {
		model = defaultReviewModel(cfg, provider)
	}
	return len(reviewEffortChoicesForModel(cfg, provider, model)) > 0
}

// reviewOptionRow finds row by label, -1 when absent. Rows conditional, so
// positions shift per provider.
func reviewOptionRow(defs []filterOptionDef, label string) int {
	return xslices.LastIndexFunc(defs, func(def filterOptionDef) bool {
		return def.label == label
	})
}

func normalizeReviewYolo(yolo string) string {
	if isChoiceValue(reviewYoloChoices, yolo) {
		return yolo
	}
	return reviewYoloNo
}

func reviewConfirmOptions(cfg *Config, provider reviewProvider, model string) []filterOptionDef {
	model = normalizeReviewModel(cfg, provider, model)
	opts := []filterOptionDef{
		{
			label:   reviewProviderOptionLabel,
			choices: reviewProviderChoices(cfg),
		},
		{
			label:   reviewModelOptionLabel,
			choices: reviewModelChoices(cfg, provider),
		},
	}
	if reviewProviderHasEffort(cfg, provider, model) {
		opts = append(opts, filterOptionDef{
			label:   reviewEffortOptionLabel,
			choices: reviewEffortChoicesForModel(cfg, provider, model),
		})
	}
	opts = append(opts, filterOptionDef{
		label:   reviewYoloOptionLabel,
		choices: reviewYoloChoices,
	})
	return opts
}

func reviewConfirmOptValues(
	cfg *Config,
	provider reviewProvider,
	model, effort, yolo string,
) []int {
	model = normalizeReviewModel(cfg, provider, model)
	effort = normalizeReviewEffort(cfg, provider, model, effort)
	vals := []int{
		choiceIndex(reviewProviderChoices(cfg), string(provider)),
		choiceIndex(reviewModelChoices(cfg, provider), model),
	}
	if reviewProviderHasEffort(cfg, provider, model) {
		vals = append(vals, choiceIndex(reviewEffortChoicesForModel(cfg, provider, model), effort))
	}
	vals = append(vals, choiceIndex(reviewYoloChoices, normalizeReviewYolo(yolo)))
	return vals
}

func (m tuiModel) prepareAIReviewConfirm(pr github.PullRequest, idx int) tuiModel {
	prCopy := pr
	provider := configuredReviewProvider(m.cfg)
	model := configuredReviewModel(m.cfg, provider)
	effort := configuredReviewEffort(m.cfg, provider, model)
	m.confirmAction = tuiActionReview
	m.confirmHasInput = true
	m.confirmInputLabel = "Prompt"
	m.confirmOptions = reviewConfirmOptions(m.cfg, provider, model)
	m.confirmOptionValues = reviewConfirmOptValues(m.cfg, provider, model, effort, reviewYoloNo)
	m.confirmReviewPR = &prCopy
	m.confirmSubject = prCopy.Ref()
	m.confirmURL = prCopy.URL
	m.confirmInputPlaceholder = "Leave blank to use the default prompt"
	m.confirmInputValue = reviewPrompt(pr, m.cfg, provider)
	m.confirmPrompt = "Launch AI review for " + styledRef(&prCopy) + "?"
	m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
		prompt := submission.Input
		provider := normalizeReviewProvider(submission.Option(reviewProviderOptionLabel))
		if provider == reviewProviderUnknown {
			provider = configuredReviewProvider(m.cfg)
		}
		model := normalizeReviewModel(m.cfg, provider, submission.Option(reviewModelOptionLabel))
		effort := ""
		if reviewProviderHasEffort(m.cfg, provider, model) {
			effort = normalizeReviewEffort(
				m.cfg,
				provider,
				model,
				submission.Option(reviewEffortOptionLabel),
			)
		}
		launch := reviewLaunch{
			provider: provider,
			model:    model,
			effort:   effort,
			isYolo: normalizeReviewYolo(
				submission.Option(reviewYoloOptionLabel),
			) == reviewYoloYes,
		}
		return func() tea.Msg {
			err := launchAIReview(prCopy, prompt, m.cfg, launch)
			return aiReviewMsg{index: idx, key: github.MakePRKey(prCopy), err: err}
		}
	}
	return m
}

// launchAIReview opens a new terminal tab, clones the PR there, and
// launches an AI review session in that tab. Cloning happens in the new tab
// so SSH prompts and progress are visible to the user.
func launchAIReview(pr github.PullRequest, prompt string, cfg *Config, launch reviewLaunch) error {
	ctx := context.Background()
	launcher := currentAIReviewLauncher()
	if launcher == aiReviewLauncherNone {
		return fmt.Errorf("unsupported terminal %q", os.Getenv("TERM_PROGRAM"))
	}

	promptFile, err := writeReviewPromptFile(prompt)
	if err != nil {
		return err
	}
	dispatched := false
	launchFile := ""
	defer func() {
		if !dispatched {
			_ = os.Remove(promptFile)
			if launchFile != "" {
				_ = os.Remove(launchFile)
			}
		}
	}()

	shellCmd := buildAIReviewCommand(pr, promptFile, cfg, launch)
	if launcher == aiReviewLauncherWindowsTerminal {
		shellCmd = buildWSLReviewCommand(shellCmd)
	}
	launchFile, err = writeReviewLaunchFile(shellCmd, promptFile)
	if err != nil {
		return err
	}
	launchCmd := "/bin/sh " + shell.Quote(launchFile)

	tabTitle := fmt.Sprintf("%s#%d", pr.Repository.Name, pr.Number)
	switch launcher {
	case aiReviewLauncherWindowsTerminal:
		if launchErr := launchAIReviewWindowsTerminal(ctx, launchFile, tabTitle); launchErr != nil {
			return launchErr
		}
		dispatched = true
		return nil
	case aiReviewLauncherKitty:
		if kittyErr := launchAIReviewKitty(ctx, launchCmd, tabTitle); kittyErr != nil {
			return kittyErr
		}
		dispatched = true
		return nil
	case aiReviewLauncherHerdr:
		if herdrErr := launchAIReviewHerdr(ctx, launchCmd, tabTitle); herdrErr != nil {
			return herdrErr
		}
		dispatched = true
		return nil
	case aiReviewLauncherRex:
		// Rex reads the title as a positional argument, where a leading hyphen
		// parses as a flag. GitHub owner names cannot start with one.
		if strings.HasPrefix(tabTitle, "-") {
			tabTitle = fmt.Sprintf("%s#%d", pr.Repository.NameWithOwner, pr.Number)
		}
		if rexErr := launchAIReviewRex(ctx, launchFile, tabTitle); rexErr != nil {
			return rexErr
		}
		dispatched = true
		return nil
	case aiReviewLauncherNone, aiReviewLauncherGhostty, aiReviewLauncherITerm2:
	}

	script, err := buildAIReviewAppleScript(launcher)
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "osascript", "-e", script, "--", launchCmd)
	if output, asErr := cmd.CombinedOutput(); asErr != nil {
		return fmt.Errorf("osascript: %w: %s", asErr, strings.TrimSpace(string(output)))
	}
	dispatched = true
	return nil
}

// buildWSLReviewCommand loads the user's interactive login environment, then
// executes the generated POSIX command in sh even when the login shell is fish.
func buildWSLReviewCommand(shellCmd string) string {
	loginShell := os.Getenv(shell.EnvShell)
	if loginShell == "" {
		loginShell = "/bin/sh"
	}
	posixCommand := "/bin/sh -c " + shell.Quote(shellCmd)
	return shell.Quote(loginShell) + " -ilc " + shell.Quote(posixCommand)
}

// launchAIReviewWindowsTerminal tries wt.exe directly, then uses cmd.exe if
// the Windows app execution alias cannot be started from WSL.
// Only the script path crosses Windows; the review command stays inside WSL.
func launchAIReviewWindowsTerminal(ctx context.Context, launchFile, tabTitle string) error {
	currentUser, err := user.Current()
	if err != nil {
		return fmt.Errorf("windows terminal: current WSL user: %w", err)
	}
	args := []string{
		"--window", "0", "new-tab", "--title", tabTitle,
		"wsl.exe", "--distribution", os.Getenv("WSL_DISTRO_NAME"),
		"--user", currentUser.Username, "--exec", "/bin/sh", launchFile,
	}
	// wt.exe treats semicolons as separators between terminal commands.
	// Reject control characters here too, before either launch path starts.
	const terminalSeparators = ";\r\n\x00"
	for _, arg := range args {
		if strings.ContainsAny(arg, terminalSeparators) {
			return fmt.Errorf("windows terminal: unsupported command character in argument %q", arg)
		}
	}
	//nolint:gosec // Direct execution passes argv without a shell; wt.exe separators are rejected above.
	direct := exec.CommandContext(ctx, "wt.exe", args...)
	output, directErr := direct.CombinedOutput()
	if directErr == nil {
		return nil
	}
	// Once wt.exe starts, retrying could open a duplicate tab. Only fall back
	// when the executable itself could not be started, not on a nonzero exit.
	if direct.Process != nil || ctx.Err() != nil {
		return fmt.Errorf("windows terminal: %w: %s", directErr, strings.TrimSpace(string(output)))
	}
	// Only the fallback crosses cmd.exe: quotes, variable expansion, command
	// operators, redirection, escaping and grouping must not reach that shell.
	const cmdMetacharacters = "\"%&|<>^()"
	for _, arg := range args {
		if strings.ContainsAny(arg, cmdMetacharacters) {
			return fmt.Errorf("windows terminal: unsupported command character in argument %q", arg)
		}
	}
	interpreter, err := findWSLCommandInterpreter(exec.LookPath)
	if err != nil {
		return fmt.Errorf(
			"windows terminal: cannot start wt.exe (%w); cmd.exe fallback unavailable: %w",
			directErr, err,
		)
	}
	args = append([]string{"/d", "/v:off", "/c", "wt.exe"}, args...)
	//nolint:gosec // Interpreter is resolved from known candidates; arguments are validated above.
	cmd := exec.CommandContext(ctx, interpreter, args...)
	if output, launchErr := cmd.CombinedOutput(); launchErr != nil {
		return fmt.Errorf("windows terminal: %w: %s", launchErr, strings.TrimSpace(string(output)))
	}
	return nil
}

// findWSLCommandInterpreter also checks the default Windows mount so users
// do not have to add Windows System32 to their Linux PATH.
func findWSLCommandInterpreter(lookPath func(string) (string, error)) (string, error) {
	if interpreter, err := lookPath("cmd.exe"); err == nil {
		return interpreter, nil
	}
	return lookPath("/mnt/c/Windows/System32/cmd.exe")
}

// writeReviewPromptFile writes the prompt to a temp file so the
// AppleScript-typed shell command can reference it by path. Inlining the
// prompt as a quoted argv fails when the prompt contains newlines:
// terminal "initial input" / "write text" automation interprets each \n
// as Enter, executing prompt lines as separate shell commands before the
// AI tool ever runs.
func writeReviewPromptFile(prompt string) (string, error) {
	f, err := os.CreateTemp("", "prl-review-*.txt")
	if err != nil {
		return "", fmt.Errorf("write prompt file: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(prompt); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("write prompt file: %w", err)
	}
	return f.Name(), nil
}

func writeReviewLaunchFile(shellCmd, promptFile string) (string, error) {
	f, err := os.CreateTemp("", "prl-review-*.sh")
	if err != nil {
		return "", fmt.Errorf("write launch file: %w", err)
	}
	cleanup := "/bin/rm -f " + shell.Quote(promptFile) + " " + shell.Quote(f.Name())
	contents := "#!/bin/sh\ntrap " + shell.Quote(cleanup) + " EXIT HUP INT TERM\n" + shellCmd + "\n"
	if _, err := f.WriteString(contents); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write launch file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write launch file: %w", err)
	}
	return f.Name(), nil
}

// promptArg returns a shell expression that expands to the prompt
// contents at runtime, plus a cleanup snippet for the temp file. The
// expression must not be further shell-quoted.
func promptArg(promptFile string) (string, string) {
	q := shell.Quote(promptFile)
	return fmt.Sprintf(`"$(/bin/cat %s)"`, q), fmt.Sprintf("; rm -f %s", q)
}

// launchAIReviewKitty opens a new Kitty tab using Kitty's remote control
// protocol. Requires `allow_remote_control yes` in kitty.conf.
func launchAIReviewKitty(ctx context.Context, shellCmd, tabTitle string) error {
	// Open a new tab without specifying a command so Kitty starts the user's
	// configured shell, giving the full login environment (API keys, direnv, etc.).
	// The window ID printed to stdout lets us target send-text precisely.
	launchCmd := exec.CommandContext( //nolint:gosec // tabTitle is built from PR metadata
		ctx, "kitty", "@", "launch", "--type=tab", "--tab-title="+tabTitle,
	)
	out, err := launchCmd.Output()
	if err != nil {
		return fmt.Errorf("kitty remote control: %w", err)
	}
	windowID := strings.TrimSpace(string(out))

	// Send the command into that specific window.
	cmd := exec.CommandContext( //nolint:gosec // shellCmd is built internally
		ctx,
		"kitty",
		"@",
		"send-text",
		"--match",
		"id:"+windowID,
		shellCmd+"\n",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("kitty send-text: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// herdrTabCreateResponse is the subset of `herdr tab create` output we need:
// the new tab's pane, which `herdr pane run` targets.
type herdrTabCreateResponse struct {
	Result struct {
		RootPane struct {
			PaneID string `json:"pane_id"`
		} `json:"root_pane"`
	} `json:"result"`
}

// launchAIReviewHerdr runs the review in a new Herdr tab. No command is passed
// to the tab, so Herdr starts the login shell and the review inherits its
// environment (API keys, direnv, etc.).
func launchAIReviewHerdr(ctx context.Context, shellCmd, tabTitle string) error {
	createCmd := exec.CommandContext(ctx, "herdr", "tab", "create", "--label", tabTitle, "--focus")
	out, err := createCmd.Output()
	if err != nil {
		return fmt.Errorf("herdr tab create: %w", err)
	}
	var resp herdrTabCreateResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		return fmt.Errorf("herdr tab create: %w", err)
	}
	paneID := resp.Result.RootPane.PaneID
	if paneID == "" {
		return fmt.Errorf("herdr tab create: no pane in response")
	}

	// `pane run` writes the command text and presses Enter.
	runCmd := exec.CommandContext(ctx, "herdr", "pane", "run", paneID, shellCmd)
	if output, err := runCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("herdr pane run: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// rexReviewShellScript runs the launch file, then replaces itself with the
// login shell so the tab stays usable and any clone error stays visible.
const rexReviewShellScript = `/bin/sh "$1"; exec "${SHELL:-/bin/sh}" -l`

// launchAIReviewRex runs the review in a new Rex tab in the session that holds
// this terminal. The command is passed to the tab rather than typed into its
// shell, because Rex drops input sent before the shell is ready. --interactive
// gives the review the shell's full startup environment (API keys, etc.).
func launchAIReviewRex(ctx context.Context, launchFile, tabTitle string) error {
	cmd := exec.CommandContext(
		ctx, "rex", "window", "new", tabTitle, "--interactive", "--",
		"/bin/sh", "-c", rexReviewShellScript, "sh", launchFile,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("rex window new: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func buildAIReviewCommand(
	pr github.PullRequest,
	promptFile string,
	cfg *Config,
	launch reviewLaunch,
) string {
	nwo := pr.Repository.NameWithOwner

	// Clone repo and checkout the PR ref in the new tab so the user sees
	// progress and any SSH/auth prompts. Fetches refs/pull/N/head which
	// works for open, closed, and fork PRs alike.
	remote := "git@github.com:" + nwo
	reviewDir := aiReviewDir(pr, promptFile)
	headGuard := ""
	if pr.HeadSHA != "" && safeReviewPathComponent(pr.HeadSHA, "") == pr.HeadSHA {
		headGuard = fmt.Sprintf(
			`test "$(git rev-parse HEAD)" = %s && `,
			shell.Quote(pr.HeadSHA),
		)
	}
	baseCmd := fmt.Sprintf(
		"/usr/bin/trash %s 2>/dev/null; /bin/mkdir -p %s && cd %s && git clone --quiet --depth 1 %s . && git fetch origin refs/pull/%d/head:pr-%d --no-tags && git checkout pr-%d && %s",
		shell.Quote(reviewDir),
		shell.Quote(reviewDir),
		shell.Quote(reviewDir),
		shell.Quote(remote),
		pr.Number,
		pr.Number,
		pr.Number,
		headGuard,
	)
	cmdModel := normalizeReviewModel(cfg, launch.provider, launch.model)
	cmdEffort := normalizeReviewEffort(cfg, launch.provider, cmdModel, launch.effort)
	prompt, cleanup := promptArg(promptFile)
	switch launch.provider {
	case reviewProviderCodex:
		return baseCmd + fmt.Sprintf(
			"codex %s -m %s -c model_reasoning_effort=%s %s%s",
			codexSandboxArg(launch.isYolo),
			shell.Quote(cmdModel),
			shell.Quote(cmdEffort),
			prompt,
			cleanup,
		)
	case reviewProviderGemini:
		return baseCmd +
			buildGeminiReviewCommand(cmdModel, cmdEffort, prompt, launch.isYolo) +
			cleanup
	case reviewProviderUnknown, reviewProviderClaude:
		return baseCmd + buildClaudeReviewCommand(cmdModel, cmdEffort, prompt, launch.isYolo) +
			cleanup
	}
	return baseCmd + buildClaudeReviewCommand(cmdModel, cmdEffort, prompt, launch.isYolo) + cleanup
}

func aiReviewDir(pr github.PullRequest, promptFile string) string {
	cacheHome, err := shell.CacheDir()
	if err != nil {
		cacheHome = filepath.Join(os.TempDir(), ".cache")
	}
	owner, repo, ok := strings.Cut(pr.Repository.NameWithOwner, "/")
	if !ok {
		owner, repo = "unknown", pr.Repository.Name
	}
	owner = safeReviewPathComponent(owner, "unknown")
	repo = safeReviewPathComponent(repo, safeReviewPathComponent(pr.Repository.Name, "repository"))
	revisionFallback := strings.TrimSuffix(filepath.Base(promptFile), filepath.Ext(promptFile))
	revision := safeReviewPathComponent(pr.HeadSHA, revisionFallback)
	return filepath.Join(
		cacheHome, "prl", "reviews", owner, repo, strconv.Itoa(pr.Number), revision,
	)
}

func safeReviewPathComponent(value, fallback string) string {
	if value == "" || value == "." || value == ".." {
		return fallback
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
		default:
			return fallback
		}
	}
	return value
}

// Yolo drops sandbox + approval gates: review can run any command in clone.
func codexSandboxArg(yolo bool) string {
	if yolo {
		return "--dangerously-bypass-approvals-and-sandbox"
	}
	return "--sandbox read-only"
}

func claudePermissionArg(yolo bool) string {
	if yolo {
		return "--dangerously-skip-permissions"
	}
	return "--permission-mode plan"
}

// Antigravity reviews use sandboxed plan mode unless yolo is enabled.
func geminiSandboxArgs(yolo bool) string {
	if yolo {
		return "--dangerously-skip-permissions"
	}
	return "--sandbox --mode plan"
}

func claudeEffortArg(effort string) string {
	if effort == claudeReviewEffortAuto {
		return ""
	}
	return fmt.Sprintf("--effort=%s ", shell.Quote(effort))
}

// promptExpr already shell-safe; do not quote again.
func buildClaudeReviewCommand(model, effort, promptExpr string, yolo bool) string {
	return fmt.Sprintf(
		"claude %s --model=%s %s--system-prompt %s %s",
		claudePermissionArg(yolo),
		shell.Quote(model),
		claudeEffortArg(effort),
		shell.Quote("You are an expert code reviewer. Be thorough, precise, and actionable."),
		promptExpr,
	)
}

// buildGeminiReviewCommand expects promptExpr to be an already shell-safe
// expression (e.g. "$(/bin/cat /path)"); it must not be further quoted.
func buildGeminiReviewCommand(model, effort, promptExpr string, yolo bool) string {
	// Explicitly configured older models still use their effort-qualified slugs.
	if isChoiceValue(geminiReviewConfig.models, model) ||
		model == geminiReviewModel4Argon || model == geminiReviewModel38Flash {
		model += "-" + effort
	}
	return fmt.Sprintf(
		"agy %s --model %s --effort %s --prompt-interactive %s",
		geminiSandboxArgs(yolo),
		shell.Quote(model),
		shell.Quote(effort),
		promptExpr,
	)
}

func buildAIReviewAppleScript(launcher aiReviewLauncher) (string, error) {
	switch launcher {
	case aiReviewLauncherNone:
		return "", fmt.Errorf("unsupported terminal %q", launcher)
	case aiReviewLauncherGhostty:
		return `on run argv
	set shellCmd to item 1 of argv
	tell application "Ghostty"
	tell application "System Events" to tell process "Ghostty" to set frontmost to true
	set cfg to new surface configuration
	set initial input of cfg to shellCmd
	new tab in front window with configuration cfg
	end tell
end run`, nil
	case aiReviewLauncherITerm2:
		return `on run argv
	set shellCmd to item 1 of argv
	tell application "iTerm2"
	activate
	tell current window
		set newTab to (create tab with default profile)
		tell current session of newTab
			write text " " & shellCmd
		end tell
	end tell
	end tell
end run`, nil
	case aiReviewLauncherKitty:
		// unreachable: Kitty is dispatched before AppleScript in launchAIReview.
		return "", fmt.Errorf("kitty does not use AppleScript")
	case aiReviewLauncherHerdr:
		// unreachable: Herdr is dispatched before AppleScript in launchAIReview.
		return "", fmt.Errorf("herdr does not use AppleScript")
	case aiReviewLauncherRex:
		// unreachable: Rex is dispatched before AppleScript in launchAIReview.
		return "", fmt.Errorf("rex does not use AppleScript")
	case aiReviewLauncherWindowsTerminal:
		return "", fmt.Errorf("windows terminal does not use AppleScript")
	}
	return "", fmt.Errorf("unsupported terminal %q", launcher)
}
