package config

import (
	"path"
	"slices"
	"strings"

	xslices "github.com/gechr/x/slices"
)

const (
	ClaudeReviewModelSonnet  = "sonnet"
	ClaudeReviewModelOpus    = "opus"
	ClaudeReviewModelFable   = "fable"
	CodexReviewModel63Astra  = "gpt-6.3-astra"
	CodexReviewModel62Sol    = "gpt-6.2-sol"
	CodexReviewModel62Astra  = "gpt-6.2-astra"
	CodexReviewModel61Terra  = "gpt-6.1-terra"
	CodexReviewModel61Sol    = "gpt-6.1-sol"
	CodexReviewModel6Astra   = "gpt-6-astra"
	CodexReviewModel6Sol     = "gpt-6-sol"
	CodexReviewModel6Luna    = "gpt-6-luna"
	CodexReviewModel56Sol    = "gpt-5.6-sol"
	CodexReviewModel56Terra  = "gpt-5.6-terra"
	CodexReviewModel56Luna   = "gpt-5.6-luna"
	ClaudeReviewEffortLow    = "low"
	ClaudeReviewEffortMedium = "medium"
	ClaudeReviewEffortHigh   = "high"
	ClaudeReviewEffortXHigh  = "xhigh"
	ClaudeReviewEffortMax    = "max"
	ClaudeReviewEffortAuto   = "auto"

	CodexReviewEffortLow        = "low"
	CodexReviewEffortMedium     = "medium"
	CodexReviewEffortHigh       = "high"
	CodexReviewEffortXHigh      = "xhigh"
	CodexReviewEffortMax        = "max"
	CodexReviewEffortUltra      = "ultra"
	CodexReviewEffortPersistent = "persistent"

	GeminiReviewEffortLow      = "low"
	GeminiReviewEffortMedium   = "medium"
	GeminiReviewEffortHigh     = "high"
	geminiReviewEffortXHigh    = "xhigh"
	GeminiReviewModel31Pro     = "gemini-3.1-pro"
	GeminiReviewModel36Flash   = "gemini-3.6-flash"
	GeminiReviewModel37Flash   = "gemini-3.7-flash"
	GeminiReviewModel38Flash   = "gemini-3.8-flash"
	GeminiReviewModel4Argon    = "gemini-4-argon"
	GeminiReviewModel4Neon     = "gemini-4-neon"
	GeminiReviewModel4Carbon   = "gemini-4-carbon"
	GeminiReviewModel4Hydrogen = "gemini-4-hydrogen"
	geminiModelPattern31Pro    = "gemini-3.1-pro*"
	geminiModelPatternAll      = "*"
)

var GeminiReviewConfig = reviewProviderConfig{
	Models: ReviewChoices([]string{
		GeminiReviewModel4Neon, GeminiReviewModel4Carbon, GeminiReviewModel4Hydrogen,
		GeminiReviewModel37Flash, GeminiReviewModel36Flash, GeminiReviewModel31Pro,
	}),
	defaultModel: GeminiReviewModel4Neon,
}

var builtInReviewProviderChoices = []Choice{
	{Label: string(ReviewProviderClaude), Value: string(ReviewProviderClaude)},
	{Label: string(ReviewProviderCodex), Value: string(ReviewProviderCodex)},
	{Label: string(ReviewProviderGemini), Value: string(ReviewProviderGemini)},
}

var claudeReviewConfig = reviewProviderConfig{
	Models: []Choice{
		{Label: ClaudeReviewModelSonnet, Value: ClaudeReviewModelSonnet},
		{Label: ClaudeReviewModelOpus, Value: ClaudeReviewModelOpus},
		{Label: ClaudeReviewModelFable, Value: ClaudeReviewModelFable},
	},
	defaultModel: ClaudeReviewModelOpus,
}

var codexReviewConfig = reviewProviderConfig{
	Models: []Choice{
		{Label: CodexReviewModel63Astra, Value: CodexReviewModel63Astra},
		{Label: CodexReviewModel62Sol, Value: CodexReviewModel62Sol},
		{Label: CodexReviewModel62Astra, Value: CodexReviewModel62Astra},
		{Label: CodexReviewModel61Terra, Value: CodexReviewModel61Terra},
		{Label: CodexReviewModel61Sol, Value: CodexReviewModel61Sol},
		{Label: CodexReviewModel6Astra, Value: CodexReviewModel6Astra},
		{Label: CodexReviewModel6Sol, Value: CodexReviewModel6Sol},
		{Label: CodexReviewModel6Luna, Value: CodexReviewModel6Luna},
		{Label: CodexReviewModel56Luna, Value: CodexReviewModel56Luna},
	},
	defaultModel: CodexReviewModel63Astra,
}

var claudeEffortRules = []reviewEffortRule{
	{
		pattern: ClaudeReviewModelOpus,
		choices: []Choice{
			{Label: ClaudeReviewEffortLow, Value: ClaudeReviewEffortLow},
			{Label: ClaudeReviewEffortMedium, Value: ClaudeReviewEffortMedium},
			{Label: ClaudeReviewEffortHigh, Value: ClaudeReviewEffortHigh},
			{Label: ClaudeReviewEffortXHigh, Value: ClaudeReviewEffortXHigh},
			{Label: ClaudeReviewEffortMax, Value: ClaudeReviewEffortMax},
			{Label: ClaudeReviewEffortAuto, Value: ClaudeReviewEffortAuto},
		},
		def: ClaudeReviewEffortHigh,
	},
	{
		pattern: ClaudeReviewModelSonnet,
		choices: []Choice{
			{Label: ClaudeReviewEffortLow, Value: ClaudeReviewEffortLow},
			{Label: ClaudeReviewEffortMedium, Value: ClaudeReviewEffortMedium},
			{Label: ClaudeReviewEffortHigh, Value: ClaudeReviewEffortHigh},
			{Label: ClaudeReviewEffortXHigh, Value: ClaudeReviewEffortXHigh},
			{Label: ClaudeReviewEffortMax, Value: ClaudeReviewEffortMax},
			{Label: ClaudeReviewEffortAuto, Value: ClaudeReviewEffortAuto},
		},
		def: ClaudeReviewEffortMedium,
	},
	{
		pattern: ClaudeReviewModelFable,
		choices: []Choice{
			{Label: ClaudeReviewEffortLow, Value: ClaudeReviewEffortLow},
			{Label: ClaudeReviewEffortMedium, Value: ClaudeReviewEffortMedium},
			{Label: ClaudeReviewEffortHigh, Value: ClaudeReviewEffortHigh},
			{Label: ClaudeReviewEffortXHigh, Value: ClaudeReviewEffortXHigh},
			{Label: ClaudeReviewEffortMax, Value: ClaudeReviewEffortMax},
			{Label: ClaudeReviewEffortAuto, Value: ClaudeReviewEffortAuto},
		},
		def: ClaudeReviewEffortMedium,
	},
	{
		pattern: "*",
		choices: []Choice{
			{Label: ClaudeReviewEffortLow, Value: ClaudeReviewEffortLow},
			{Label: ClaudeReviewEffortMedium, Value: ClaudeReviewEffortMedium},
			{Label: ClaudeReviewEffortHigh, Value: ClaudeReviewEffortHigh},
			{Label: ClaudeReviewEffortXHigh, Value: ClaudeReviewEffortXHigh},
			{Label: ClaudeReviewEffortMax, Value: ClaudeReviewEffortMax},
			{Label: ClaudeReviewEffortAuto, Value: ClaudeReviewEffortAuto},
		},
		def: ClaudeReviewEffortHigh,
	},
}

var codexUltraEffortChoices = []Choice{
	{Label: CodexReviewEffortLow, Value: CodexReviewEffortLow},
	{Label: CodexReviewEffortMedium, Value: CodexReviewEffortMedium},
	{Label: CodexReviewEffortHigh, Value: CodexReviewEffortHigh},
	{Label: CodexReviewEffortXHigh, Value: CodexReviewEffortXHigh},
	{Label: CodexReviewEffortMax, Value: CodexReviewEffortMax},
	{Label: CodexReviewEffortUltra, Value: CodexReviewEffortUltra},
}

var codexLunaEffortChoices = []Choice{
	{Label: CodexReviewEffortLow, Value: CodexReviewEffortLow},
	{Label: CodexReviewEffortMedium, Value: CodexReviewEffortMedium},
	{Label: CodexReviewEffortHigh, Value: CodexReviewEffortHigh},
	{Label: CodexReviewEffortXHigh, Value: CodexReviewEffortXHigh},
	{Label: CodexReviewEffortMax, Value: CodexReviewEffortMax},
}

var codexEffortRules = []reviewEffortRule{
	{
		pattern: CodexReviewModel63Astra,
		choices: append(codexUltraEffortChoices, Choice{
			Label: CodexReviewEffortPersistent, Value: CodexReviewEffortPersistent,
		}),
		def: CodexReviewEffortHigh,
	},
	{
		pattern: CodexReviewModel62Sol,
		choices: codexUltraEffortChoices,
		def:     CodexReviewEffortMedium,
	},
	{
		pattern: CodexReviewModel62Astra,
		choices: codexUltraEffortChoices,
		def:     CodexReviewEffortHigh,
	},
	{pattern: CodexReviewModel61Terra, choices: codexUltraEffortChoices, def: CodexReviewEffortLow},
	{
		pattern: CodexReviewModel61Sol,
		choices: codexUltraEffortChoices,
		def:     CodexReviewEffortMedium,
	},
	{pattern: CodexReviewModel6Sol, choices: codexUltraEffortChoices, def: CodexReviewEffortMedium},
	{pattern: CodexReviewModel6Luna, choices: codexLunaEffortChoices, def: CodexReviewEffortMedium},
	{pattern: CodexReviewModel6Astra, choices: codexUltraEffortChoices, def: CodexReviewEffortHigh},
	{pattern: CodexReviewModel56Sol, choices: codexUltraEffortChoices, def: CodexReviewEffortHigh},
	{
		pattern: CodexReviewModel56Terra,
		choices: codexUltraEffortChoices,
		def:     CodexReviewEffortHigh,
	},
	{
		pattern: "gpt-5.6*",
		choices: []Choice{
			{Label: CodexReviewEffortLow, Value: CodexReviewEffortLow},
			{Label: CodexReviewEffortMedium, Value: CodexReviewEffortMedium},
			{Label: CodexReviewEffortHigh, Value: CodexReviewEffortHigh},
			{Label: CodexReviewEffortXHigh, Value: CodexReviewEffortXHigh},
			{Label: CodexReviewEffortMax, Value: CodexReviewEffortMax},
		},
		def: CodexReviewEffortHigh,
	},
	{
		pattern: "*",
		choices: []Choice{
			{Label: CodexReviewEffortLow, Value: CodexReviewEffortLow},
			{Label: CodexReviewEffortMedium, Value: CodexReviewEffortMedium},
			{Label: CodexReviewEffortHigh, Value: CodexReviewEffortHigh},
			{Label: CodexReviewEffortXHigh, Value: CodexReviewEffortXHigh},
		},
		def: CodexReviewEffortXHigh,
	},
}

var geminiExtendedEfforts = ReviewChoices([]string{
	GeminiReviewEffortLow,
	GeminiReviewEffortMedium,
	GeminiReviewEffortHigh,
	geminiReviewEffortXHigh,
})

var geminiEffortRules = []reviewEffortRule{
	{pattern: GeminiReviewModel4Neon, choices: geminiExtendedEfforts, def: GeminiReviewEffortHigh},
	{
		pattern: GeminiReviewModel4Hydrogen,
		choices: geminiExtendedEfforts,
		def:     GeminiReviewEffortHigh,
	},
	{
		pattern: geminiModelPattern31Pro,
		choices: []Choice{
			{Label: GeminiReviewEffortLow, Value: GeminiReviewEffortLow},
			{Label: GeminiReviewEffortHigh, Value: GeminiReviewEffortHigh},
		},
		def: GeminiReviewEffortHigh,
	},
	{
		pattern: geminiModelPatternAll,
		choices: []Choice{
			{Label: GeminiReviewEffortLow, Value: GeminiReviewEffortLow},
			{Label: GeminiReviewEffortMedium, Value: GeminiReviewEffortMedium},
			{Label: GeminiReviewEffortHigh, Value: GeminiReviewEffortHigh},
		},
		def: GeminiReviewEffortHigh,
	},
}

type reviewProviderConfig struct {
	Models       []Choice `json:"-"`
	defaultModel string
}

type reviewEffortRule struct {
	pattern string
	choices []Choice
	def     string
}

func ReviewChoices(values []string) []Choice {
	return xslices.Map(values, func(value string) Choice {
		return Choice{Label: value, Value: value}
	})
}

func IsChoiceValue(choices []Choice, value string) bool {
	for _, choice := range choices {
		if choice.Value == value {
			return true
		}
	}
	return false
}

func ReviewProviderChoices(cfg *Config) []Choice {
	if cfg == nil || len(cfg.TUI.Review.Enabled) == 0 {
		return builtInReviewProviderChoices
	}
	return ReviewChoices(cfg.TUI.Review.Enabled)
}

func ReviewModelChoices(cfg *Config, provider ReviewProvider) []Choice {
	return reviewConfig(cfg, provider).Models
}

func DefaultReviewModel(cfg *Config, provider ReviewProvider) string {
	return reviewConfig(cfg, provider).defaultModel
}

func ReviewEffortChoices(cfg *Config, provider ReviewProvider, model string) []Choice {
	if model == "" {
		model = DefaultReviewModel(cfg, provider)
	}
	return ReviewEffortChoicesForModel(cfg, provider, model)
}

func DefaultReviewEffort(cfg *Config, provider ReviewProvider, model string) string {
	if model == "" {
		model = DefaultReviewModel(cfg, provider)
	}
	return defaultReviewEffortForModel(cfg, provider, model)
}

func ReviewEffortChoicesForModel(
	cfg *Config,
	provider ReviewProvider,
	model string,
) []Choice {
	if cfg != nil {
		override := cfg.TUI.Review.providerConfig(provider)
		if len(override.Efforts) > 0 {
			return ReviewChoices(override.Efforts)
		}
	}
	switch provider {
	case ReviewProviderCodex:
		return matchingReviewEffortRule(codexEffortRules, model).choices
	case ReviewProviderGemini:
		return matchingReviewEffortRule(geminiEffortRules, model).choices
	case ReviewProviderClaude, ReviewProviderUnknown:
		return matchingReviewEffortRule(claudeEffortRules, model).choices
	}
	return nil
}

func MatchesPattern(pattern, value string) bool {
	if !strings.ContainsAny(pattern, "*?[") {
		return pattern == value
	}
	match, err := path.Match(pattern, value)
	return err == nil && match
}

func IsValidReviewModel(cfg *Config, provider ReviewProvider, model string) bool {
	for _, choice := range ReviewModelChoices(cfg, provider) {
		if choice.Value == model {
			return true
		}
	}
	return false
}

func IsValidReviewEffort(cfg *Config, provider ReviewProvider, model, effort string) bool {
	for _, choice := range ReviewEffortChoicesForModel(cfg, provider, model) {
		if choice.Value == effort {
			return true
		}
	}
	return false
}

// Use Codex's suggested upgrades unless a custom model list explicitly keeps the old ID.
func upgradeReviewModel(cfg *Config, provider ReviewProvider, model string) string {
	if provider != ReviewProviderCodex ||
		(cfg != nil && slices.Contains(cfg.TUI.Review.Providers.Codex.Models, model)) {
		return model
	}
	switch model {
	case CodexReviewModel56Sol:
		return CodexReviewModel62Sol
	case CodexReviewModel56Terra:
		return CodexReviewModel61Terra
	}
	return model
}

func NormalizeReviewModel(cfg *Config, provider ReviewProvider, model string) string {
	model = upgradeReviewModel(cfg, provider, model)
	if IsValidReviewModel(cfg, provider, model) {
		return model
	}
	return DefaultReviewModel(cfg, provider)
}

func NormalizeReviewEffort(cfg *Config, provider ReviewProvider, model, effort string) string {
	if IsValidReviewEffort(cfg, provider, model, effort) {
		return effort
	}
	return DefaultReviewEffort(cfg, provider, model)
}

func ConfiguredReviewProvider(cfg *Config) ReviewProvider {
	if cfg == nil {
		return DefaultReviewProvider
	}
	if provider := NormalizeReviewProvider(
		cfg.TUI.Review.Default.Provider,
	); provider != ReviewProviderUnknown &&
		IsChoiceValue(ReviewProviderChoices(cfg), string(provider)) {
		return provider
	}
	if IsChoiceValue(ReviewProviderChoices(cfg), string(DefaultReviewProvider)) {
		return DefaultReviewProvider
	}
	if choices := ReviewProviderChoices(cfg); len(choices) > 0 {
		return NormalizeReviewProvider(choices[0].Value)
	}
	return DefaultReviewProvider
}

func ConfiguredReviewModel(cfg *Config, provider ReviewProvider) string {
	if cfg == nil {
		return DefaultReviewModel(nil, provider)
	}
	return NormalizeReviewModel(cfg, provider, cfg.TUI.Review.Default.Model)
}

func ConfiguredReviewEffort(cfg *Config, provider ReviewProvider, model string) string {
	if cfg == nil {
		return DefaultReviewEffort(nil, provider, model)
	}
	return NormalizeReviewEffort(cfg, provider, model, cfg.TUI.Review.Default.Effort)
}

func ReviewProviderHasEffort(cfg *Config, provider ReviewProvider, model string) bool {
	model = NormalizeReviewModel(cfg, provider, model)
	if model == "" {
		model = DefaultReviewModel(cfg, provider)
	}
	return len(ReviewEffortChoicesForModel(cfg, provider, model)) > 0
}

func NormalizeReviewFilterValue(value string) string {
	return strings.ReplaceAll(strings.ToLower(value), "-", "_")
}

func reviewConfig(cfg *Config, provider ReviewProvider) reviewProviderConfig {
	base := builtInReviewConfig(provider)
	if cfg == nil {
		return base
	}

	override := cfg.TUI.Review.providerConfig(provider)
	if len(override.Models) > 0 {
		base.Models = ReviewChoices(override.Models)
	}

	if !IsChoiceValue(base.Models, base.defaultModel) && len(base.Models) > 0 {
		base.defaultModel = base.Models[0].Value
	}

	return base
}

func builtInReviewConfig(provider ReviewProvider) reviewProviderConfig {
	switch provider {
	case ReviewProviderCodex:
		return codexReviewConfig
	case ReviewProviderGemini:
		return GeminiReviewConfig
	case ReviewProviderClaude, ReviewProviderUnknown:
		return claudeReviewConfig
	}
	return claudeReviewConfig
}

func defaultReviewEffortForModel(cfg *Config, provider ReviewProvider, model string) string {
	if cfg != nil {
		override := cfg.TUI.Review.providerConfig(provider)
		if len(override.Efforts) > 0 {
			return override.Efforts[0]
		}
	}
	switch provider {
	case ReviewProviderCodex:
		return matchingReviewEffortRule(codexEffortRules, model).def
	case ReviewProviderGemini:
		return matchingReviewEffortRule(geminiEffortRules, model).def
	case ReviewProviderClaude, ReviewProviderUnknown:
		return matchingReviewEffortRule(claudeEffortRules, model).def
	}
	return ""
}

func matchingReviewEffortRule(rules []reviewEffortRule, model string) reviewEffortRule {
	for _, rule := range rules {
		if MatchesPattern(rule.pattern, model) {
			return rule
		}
	}
	return reviewEffortRule{}
}
