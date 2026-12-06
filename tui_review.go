package main

import (
	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/review"
	xslices "github.com/gechr/x/slices"
)

func (m tuiModel) prepareAIReviewConfirm(pr github.PullRequest, idx int) tuiModel {
	prCopy := pr
	provider := config.ConfiguredReviewProvider(m.cfg)
	model := config.ConfiguredReviewModel(m.cfg, provider)
	effort := config.ConfiguredReviewEffort(m.cfg, provider, model)
	m.confirmAction = tuiActionReview
	m.confirmHasInput = true
	m.confirmInputLabel = "Prompt"
	m.confirmOptions = reviewConfirmOptions(m.cfg, provider, model)
	m.confirmOptionValues = reviewConfirmOptValues(m.cfg, provider, model, effort, review.YoloNo)
	m.confirmReviewPR = &prCopy
	m.confirmSubject = prCopy.Ref()
	m.confirmURL = prCopy.URL
	m.confirmInputPlaceholder = "Leave blank to use the default prompt"
	m.confirmInputValue = config.ReviewPrompt(pr, m.cfg, provider)
	m.confirmPrompt = "Launch AI review for " + styledRef(&prCopy) + "?"
	m.confirmCmdFn = func(submission confirmSubmission) tea.Cmd {
		prompt := submission.Input
		provider := config.NormalizeReviewProvider(submission.Option(review.ProviderOptionLabel))
		if provider == config.ReviewProviderUnknown {
			provider = config.ConfiguredReviewProvider(m.cfg)
		}
		model := config.NormalizeReviewModel(
			m.cfg,
			provider,
			submission.Option(review.ModelOptionLabel),
		)
		effort := ""
		if config.ReviewProviderHasEffort(m.cfg, provider, model) {
			effort = config.NormalizeReviewEffort(
				m.cfg,
				provider,
				model,
				submission.Option(review.EffortOptionLabel),
			)
		}
		launch := review.Options{
			Provider: provider,
			Model:    model,
			Effort:   effort,
			IsYolo: review.NormalizeYolo(
				submission.Option(review.YoloOptionLabel),
			) == review.YoloYes,
		}
		return func() tea.Msg {
			err := review.Launch(prCopy, prompt, m.cfg, launch)
			return aiReviewMsg{index: idx, key: github.MakePRKey(prCopy), err: err}
		}
	}
	return m
}

// reviewOptionRow finds row by label, -1 when absent. Rows conditional, so
// positions shift per provider.
func reviewOptionRow(defs []filterOptionDef, label string) int {
	return xslices.LastIndexFunc(defs, func(def filterOptionDef) bool {
		return def.label == label
	})
}

func reviewConfirmOptions(
	cfg *config.Config,
	provider config.ReviewProvider,
	model string,
) []filterOptionDef {
	model = config.NormalizeReviewModel(cfg, provider, model)
	opts := []filterOptionDef{
		{
			label:   review.ProviderOptionLabel,
			choices: config.ReviewProviderChoices(cfg),
		},
		{
			label:   review.ModelOptionLabel,
			choices: config.ReviewModelChoices(cfg, provider),
		},
	}
	if config.ReviewProviderHasEffort(cfg, provider, model) {
		opts = append(opts, filterOptionDef{
			label:   review.EffortOptionLabel,
			choices: config.ReviewEffortChoicesForModel(cfg, provider, model),
		})
	}
	opts = append(opts, filterOptionDef{
		label:   review.YoloOptionLabel,
		choices: review.YoloChoices,
	})
	return opts
}

func reviewConfirmOptValues(
	cfg *config.Config,
	provider config.ReviewProvider,
	model, effort, yolo string,
) []int {
	model = config.NormalizeReviewModel(cfg, provider, model)
	effort = config.NormalizeReviewEffort(cfg, provider, model, effort)
	vals := []int{
		choiceIndex(config.ReviewProviderChoices(cfg), string(provider)),
		choiceIndex(config.ReviewModelChoices(cfg, provider), model),
	}
	if config.ReviewProviderHasEffort(cfg, provider, model) {
		vals = append(
			vals,
			choiceIndex(config.ReviewEffortChoicesForModel(cfg, provider, model), effort),
		)
	}
	vals = append(vals, choiceIndex(review.YoloChoices, review.NormalizeYolo(yolo)))
	return vals
}
