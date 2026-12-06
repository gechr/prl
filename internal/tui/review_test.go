package tui //nolint:testpackage // exercises unexported internals

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"getsteep.dev/steep/reel"
	"github.com/gechr/primer/key"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestReviewMergedPR(t *testing.T) {
	bin := t.TempDir()
	require.NoError(
		t,
		os.WriteFile(filepath.Join(bin, "herdr"), []byte("#!/bin/sh\nexit 0\n"), 0o700),
	)
	t.Setenv("PATH", bin)
	t.Setenv(herdrEnvVar, "1")
	pr := prtest.Review()
	pr.State = "MERGED"
	for view, hints := range map[tuiView]func(tuiModel) []key.Hint{
		tuiViewList: tuiModel.listHelpPairs, tuiViewDetail: tuiModel.detailHelpPairs, tuiViewDiff: tuiModel.diffHelpPairs,
	} {
		m := actionViewTestModel(view, pr)
		m.cli.State = constant.ValueAll
		require.Contains(t, hints(m), key.Hint{Key: tuiKeybindReview, Desc: tuiHelpReview})
		m, _ = pressKey(t, m, tuiKeybindReview)
		require.Equal(t, tuiActionReview, m.confirmAction, "view %v", view)
		require.Equal(t, pr.URL, m.confirmReviewPR.URL)
	}
	m := actionViewTestModel(tuiViewList, pr)
	m.cli.State = constant.ValueAll
	m, _ = pressKey(t, m, tuiKeybindReviewNoConfirm)
	require.Equal(t, 1, m.actionsInFlight)
}

func TestReviewDialogDefaults(t *testing.T) {
	for _, provider := range []config.ReviewProvider{config.DefaultReviewProvider, config.ReviewProviderGemini} {
		t.Run(string(provider), func(t *testing.T) {
			pr := prtest.Review()
			m := listTUIModel(pr)
			m.width, m.height = 120, 40
			if provider == config.ReviewProviderGemini {
				m.cfg.TUI.Review.Default = config.TUIReviewDefaultConfig{
					Provider: string(provider), Model: config.GeminiReviewModel31Pro,
				}
			}
			m = m.prepareAIReviewConfirm(pr, 0)
			require.NotNil(t, m.confirmCmdFn)
			require.Equal(t, config.ReviewPrompt(pr, m.cfg, provider), m.confirmInputValue)
			m.syncConfirmDialog()
			h := newTUIHarness(t, m)
			model := config.ConfiguredReviewModel(m.cfg, provider)
			rows := []struct{ label, value string }{
				{"Provider", string(provider)},
				{"Model", model},
				{"Effort", config.ConfiguredReviewEffort(m.cfg, provider, model)},
				{"YOLO", "no"},
			}
			title := h.Locate(reel.Contains("Launch AI review for " + pr.Ref() + "?"))
			lastY := title.Y
			for _, row := range rows {
				want := regexp.QuoteMeta(row.label) + " +❮ " + regexp.QuoteMeta(row.value) + " ❯"
				at := h.Locate(reel.Matches(regexp.MustCompile(want)))
				require.Greater(t, at.Y, lastY)
				lastY = at.Y
			}
			require.Greater(t, h.Locate(reel.Contains("Prompt (optional)")).Y, lastY)
			h.Key("tab").Key("tab").Key("tab").KeyRight().Wait("❮ yes ❯")
			h.KeyLeft().Wait("❮ no ❯")
		})
	}
}
