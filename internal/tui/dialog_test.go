package tui //nolint:testpackage // exercises unexported internals

import (
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"bloomfx.dev/bloom/canvas"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep"
	"getsteep.dev/steep/reel"
	"getsteep.dev/steep/reel/vt"
	"github.com/charmbracelet/x/ansi"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/review"
	"github.com/stretchr/testify/require"
)

type confirmDoneMsg struct{}

func TestPlainConfirmDialogYAccepts(t *testing.T) {
	m := plainConfirmModel()
	started := make(chan int, 1)
	m.confirmOnAccept = func(m *tuiModel) { started <- m.actionsInFlight }
	ran := make(chan struct{})
	m.confirmCmd = func() tea.Msg { close(ran); return confirmDoneMsg{} }
	release := holdPlainConfirm(&m)
	defer release()
	h := newTUIHarness(t, openPlainConfirm(t, m))
	screen := h.Wait(m.confirmPrompt).Key("y").Wait("Approving").AssertNot(m.confirmPrompt).View()
	require.Equal(t, 1, strings.Count(screen, "Approving"))
	require.Len(t, started, 1)
	require.Equal(t, 1, <-started)
	select {
	case <-ran:
	case <-time.After(steep.DefaultTimeout):
		t.Fatal("the confirmation command did not run")
	}
}

func TestPlainConfirmDialogEscDismisses(t *testing.T) {
	m := openPlainConfirm(t, plainConfirmModel())
	h := newTUIHarness(t, m)
	h.Wait(m.confirmPrompt).KeyEsc().WaitNot(m.confirmPrompt).AssertNot("Approving")
}

func TestPlainConfirmDialogEnterOnNoDeclines(t *testing.T) {
	m := openPlainConfirm(t, plainConfirmModel())
	h := newTUIHarness(t, m)
	h.Wait(m.confirmPrompt).KeyLeft().Key("enter").WaitNot(m.confirmPrompt).AssertNot("Approving")
}

func TestPlainConfirmDialogClickButtons(t *testing.T) {
	for _, button := range []string{"Yes", "No"} {
		t.Run(button, func(t *testing.T) {
			m := openPlainConfirm(t, plainConfirmModel())
			release := holdPlainConfirm(&m)
			defer release()
			h := newTUIHarness(t, m)
			h.Locate(reel.Contains(m.confirmPrompt)).LeftClick()
			h.Locate(reel.Contains(button)).Offset(1, 0).LeftClick().WaitNot(m.confirmPrompt)
			if button == "Yes" {
				h.Wait("Approving")
			} else {
				h.AssertNot("Approving")
			}
		})
	}
}

func TestConfirmButtonReleaseUsesRetainedRoot(t *testing.T) {
	m := openPlainConfirm(t, plainConfirmModel())
	painted := m.View()
	no, ok := m.screen.root.Frame().Rect(confirmNoID)
	require.True(t, ok)
	// A width-mode report can rebuild the root with exactly the same
	// painting. Bubble Tea keeps the original view's mouse callback.
	m.screen.resetRoot(m.reviewWidthMethod())
	require.Equal(t, painted.Content, m.View().Content)
	press := tea.MouseClickMsg{X: no.Min.X, Y: no.Min.Y, Button: tea.MouseLeft}
	painted.OnMouse(press)
	m, _ = updateModel(t, m, press)
	m.toasts.Push("Updated", false, false)
	require.NotEqual(t, painted.Content, m.View().Content)
	release := tea.MouseReleaseMsg(press)
	painted.OnMouse(release)
	m, _ = updateModel(t, m, release)
	require.False(t, m.confirmUsesDialog())
	require.Zero(t, m.actionsInFlight)
}

func TestReopenedConfirmationIgnoresPreviousButtonRelease(t *testing.T) {
	m := listTUIModel(prtest.PR(1))
	m.width, m.height = 100, 25
	m, _ = pressKey(t, m, tuiKeybindUpdateBranch)
	m.View()
	rect, ok := m.screen.root.Frame().Rect(confirmYesID)
	require.True(t, ok)
	mouse := tea.Mouse{X: rect.Min.X, Y: rect.Min.Y, Button: tea.MouseLeft}
	m, _ = updateModel(t, m, tea.MouseClickMsg(mouse))
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Empty(t, m.confirmAction)
	m.View()
	m, _ = pressKey(t, m, tuiKeybindUpdateBranch)
	m.View()
	m, _ = updateModel(t, m, tea.MouseReleaseMsg(mouse))
	require.Equal(t, tuiActionUpdateBranch, m.confirmAction)
	require.Zero(t, m.actionsInFlight)
}

func TestConfirmDragMovesButtonsAndReopeningCentersDialog(t *testing.T) {
	for _, view := range []tuiView{tuiViewList, tuiViewDetail, tuiViewDiff} {
		t.Run(fmt.Sprint(view), func(t *testing.T) {
			m := actionViewTestModel(view, prtest.PR(1))
			h := newTUIHarness(t, m)
			const prompt = "Update branch for owner/repo#1?"
			h.Key(tuiKeybindUpdateBranch).Wait(prompt)
			label := h.Locate(reel.Contains(prompt))
			border := label.Offset(0, -2)
			no := h.Locate(reel.Contains(" No "))
			h.LeftDrag(border.X, border.Y, border.X+9, border.Y+3)
			h.WaitFor(reel.ScreenFunc(func(screen string) bool {
				line := strings.Split(screen, constant.Newline)[label.Y+3]
				return ansi.Cut(line, label.X+9, label.X+9+len(prompt)) == prompt
			}))
			no.LeftClick().Assert(prompt)
			h.Locate(reel.Contains(" No ")).
				LeftClick().
				WaitNot(prompt).
				Key(tuiKeybindUpdateBranch).
				Wait(prompt)
			at := h.Locate(reel.Contains(prompt))
			require.Equal(t, label.X, at.X)
			require.Equal(t, label.Y, at.Y)
		})
	}
}

func TestConfirmFitsShortTerminalAndGuardsHiddenActions(t *testing.T) {
	m := openPlainConfirm(t, plainConfirmModel())
	m.width, m.height = 90, 6
	buttonVisible := func() bool {
		m.View()
		_, ok := m.screen.root.Frame().Rect(confirmYesID)
		return ok
	}
	require.True(t, buttonVisible())
	for _, size := range []tea.WindowSizeMsg{{Width: 90, Height: 3}, {Width: 18, Height: 24}} {
		m, _ = updateModel(t, m, size)
		m, _ = pressKey(t, m, "y")
		require.False(t, buttonVisible())
		m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		require.Equal(t, tuiActionApprove, m.confirmAction)
		require.Zero(t, m.actionsInFlight)
	}
	m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: 90, Height: 4})
	require.True(t, buttonVisible())
	m, _ = pressKey(t, m, "y")
	require.Empty(t, m.confirmAction)
	require.Equal(t, 1, m.actionsInFlight)
}

func TestLongConfirmPromptsWrapInSplitPane(t *testing.T) {
	m := plainConfirmModel()
	m.width, m.height = 40, 12
	pr := prtest.Review()
	pr.Repository.Name = "service-with-a-long-repository-name"
	pr.Repository.NameWithOwner = "example/" + pr.Repository.Name
	m.confirmPrompt = "Approve " + styledRef(&pr) + "?"
	m.confirmSubject = pr.Ref()
	release := holdPlainConfirm(&m)
	defer release()
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait("name#42?").Assert("Approve").Assert(" No ")
	h.Locate(reel.Contains(" Yes ")).LeftClick().Wait("Approving")
}

func TestLongInfoPromptScrollsWithPinnedButton(t *testing.T) {
	m := plainConfirmModel()
	m.width, m.height = 40, 10
	m.showInfo("First item " + strings.Repeat("has details ", 30) + "last item")
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait("First item").Assert(" OK ").AssertNot("last item")
	h.Locate(reel.Contains("╵")).LeftClick().Wait("last item").Assert(" OK ")
	h.Locate(reel.Contains(" OK ")).LeftClick().WaitNot("last item")
}

func TestConfirmDropStaysPutWhenTerminalGrows(t *testing.T) {
	m := openPlainConfirm(t, plainConfirmModel())
	m.width, m.height = 100, 24
	m.View()
	rect, ok := m.screen.root.Frame().Rect(confirmHandleID)
	require.True(t, ok)
	down := tea.MouseClickMsg{X: rect.Min.X + 1, Y: rect.Min.Y, Button: tea.MouseLeft}
	up := tea.MouseReleaseMsg{X: m.width - 1, Y: m.height - 1, Button: tea.MouseLeft}
	m, _ = updateModel(t, m, down)
	m, _ = updateModel(t, m, up)
	m.View()
	dropped, ok := m.screen.root.Frame().Rect(confirmPanelID)
	require.True(t, ok)
	require.Equal(t, m.width, dropped.Max.X)
	require.Equal(t, m.height, dropped.Max.Y)
	m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: 160, Height: 70})
	m.View()
	widened, ok := m.screen.root.Frame().Rect(confirmPanelID)
	require.True(t, ok)
	require.Equal(t, dropped, widened)
}

func TestMovedFormFitsAfterResizeAndKeepsDraft(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait(m.confirmPrompt).Paste("first line").Wait("first line")
	label := h.Locate(reel.Contains(m.confirmPrompt))
	h.LeftDrag(label.X, label.Y-2, 0, 0)
	h.WaitFor(reel.ScreenFunc(func(screen string) bool { return strings.HasPrefix(screen, "╭─") }))
	h.Resize(90, 18).Wait("first line").Paste(" plus edit").Wait("first line plus edit")
}

func TestConfirmButtonHover(t *testing.T) {
	for _, light := range []bool{false, true} {
		for _, mode := range []config.IconMode{config.IconUnicode, config.IconNerd} {
			t.Run(fmt.Sprintf("light=%t/%s", light, mode), func(t *testing.T) {
				oldLight, oldIcons := render.PaletteIsLight, render.ActiveIcons
				render.InitPalette(light)
				render.UseIcons(render.IconsFor(mode))
				t.Cleanup(func() {
					render.InitPalette(oldLight)
					render.UseIcons(oldIcons)
				})

				h := newTUIHarness(t, openPlainConfirm(t, plainConfirmModel()))
				yes := h.Locate(reel.Contains(" Yes ")).Offset(1, 0)
				no := h.Locate(reel.Contains(" No ")).Offset(1, 0)
				defaultYes, defaultNo := cellStyle(h, yes), cellStyle(h, no)
				requireScreenColor(t, defaultYes.Bg, render.ColorOK)
				no.Hover()
				waitCellStyle(t, h, no, func(s reel.CellStyle) bool { return s != defaultNo })
				requireScreenColor(t, cellStyle(h, no).Bg, render.ColorDanger)
				requireScreenColor(t, cellStyle(h, yes).Fg, render.ColorOK)
				require.NotEqual(t, defaultYes.Bg, cellStyle(h, yes).Bg)
				if mode == config.IconNerd {
					requireScreenColor(t, cellStyle(h, no.Offset(-2, 0)).Fg, render.ColorDanger)
				}
				no.Offset(0, -1).Hover()
				waitCellStyle(t, h, no, func(s reel.CellStyle) bool { return s == defaultNo })
				require.Equal(t, defaultYes, cellStyle(h, yes))
				h.KeyLeft()
				waitCellStyle(t, h, no, func(s reel.CellStyle) bool { return s != defaultNo })
				yes.Hover()
				waitCellStyle(t, h, yes, func(s reel.CellStyle) bool { return s == defaultYes })
				require.Equal(t, defaultNo, cellStyle(h, no))
				yes.Offset(0, -1).Hover()
				waitCellStyle(t, h, no, func(s reel.CellStyle) bool { return s != defaultNo })
				yes.Hover()
				waitCellStyle(t, h, yes, func(s reel.CellStyle) bool { return s == defaultYes })
				no.Hover()
				waitCellStyle(t, h, yes, func(s reel.CellStyle) bool { return s != defaultYes })
				h.Key("enter").WaitNot("Approve owner/repo#42?").AssertNot("Approving")
			})
		}
	}
}

func TestPlainConfirmDialogRendersPromptAndButtons(t *testing.T) {
	m := openPlainConfirm(t, plainConfirmModel())
	h := newTUIHarness(t, m)
	screen := h.Wait(m.confirmPrompt).View()
	for _, label := range []string{m.confirmPrompt, "No", "Yes"} {
		require.Equal(t, 1, strings.Count(screen, label), label)
	}
}

func TestNerdConfirmDialogsRenderPillCapsWithoutShifting(t *testing.T) {
	previous := render.ActiveIcons
	render.UseIcons(render.IconsFor(config.IconNerd))
	t.Cleanup(func() { render.UseIcons(previous) })
	assertCaps := func(t *testing.T, h *steep.Harness, label string) {
		t.Helper()
		at := h.Locate(
			reel.Contains(
				render.ActiveIcons.PillLeft + " " + label + " " + render.ActiveIcons.PillRight,
			),
		)
		line := strings.Split(h.View(), constant.Newline)[at.Y]
		require.Equal(t, 1, strings.Count(line, render.ActiveIcons.PillLeft))
		require.Equal(t, 1, strings.Count(line, render.ActiveIcons.PillRight))
	}
	t.Run("confirmation", func(t *testing.T) {
		h := newTUIHarness(t, openPlainConfirm(t, plainConfirmModel()))
		assertCaps(t, h, "Yes")
		yes, no := h.Locate(reel.Contains("Yes")), h.Locate(reel.Contains("No"))
		h.KeyLeft()
		assertCaps(t, h, "No")
		require.Equal(t, yes.X, h.Locate(reel.Contains("Yes")).X)
		require.Equal(t, no.X, h.Locate(reel.Contains("No")).X)
	})
	t.Run("message", func(t *testing.T) {
		m := plainConfirmModel()
		m.confirmAction, m.confirmCmd = tuiActionInfo, nil
		assertCaps(t, newTUIHarness(t, openPlainConfirm(t, m)), "OK")
	})
}

func TestInfoInterruptsFormAndPreservesDraft(t *testing.T) {
	m := listTUIModel(prtest.PR(1))
	m, _ = pressKey(t, m, tuiKeybindComment)
	m, _ = updateModel(t, m, tea.PasteMsg{Content: "draft comment"})
	m, _ = updateModel(t, m, batchActionMsg{count: 1, failed: 1})
	require.Equal(t, tuiActionInfo, m.confirmAction)
	require.Nil(t, m.screen.dialog.form)
	require.True(t, m.screen.focus.Is(confirmOKID))
	m, _ = pressKey(t, m, "y")
	require.Zero(t, m.actionsInFlight)
	m, _ = pressKey(t, m, tuiKeybindComment)
	require.Equal(t, "draft comment", m.screen.dialog.field.Input.Value())
}

func TestInfoConfirmDialogQDismisses(t *testing.T) {
	m := listTUIModel(prtest.PR(1))
	m.confirmAction, m.confirmPrompt = tuiActionInfo, "Approve failed"
	m.syncConfirmDialog()
	require.True(t, m.screen.focus.Is(confirmOKID))
	h := newTUIHarness(t, m)
	screen := h.Wait(m.confirmPrompt).Assert("OK").View()
	require.Equal(t, 1, strings.Count(screen, m.confirmPrompt))
	h.Key("q").WaitNot(m.confirmPrompt).Assert("Options")
}

func TestInputConfirmUsesFormDialog(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	m.confirmCmd = nil
	m.confirmCmdFn = func(confirmSubmission) tea.Cmd { return nil }
	require.True(t, m.confirmUsesDialog())
	m.syncConfirmDialog()
	require.NotNil(t, m.screen.dialog.form)
}

func TestInputConfirmDialogSeparatesAndAccentsField(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	m.confirmCmd = nil
	m.confirmCmdFn = func(confirmSubmission) tea.Cmd { return nil }
	h := newTUIHarness(t, openPlainConfirm(t, m))
	prompt := h.Locate(reel.Contains(m.confirmPrompt))
	top := "╭ Comment (optional) " + strings.Repeat("─", 48) + "╮"
	border := h.Locate(reel.Contains(top))
	require.Equal(t, prompt.Y+2, border.Y)
	gap := strings.Split(h.View(), constant.Newline)[prompt.Y+1]
	require.Empty(t, strings.TrimSpace(ansi.Cut(gap, border.X, border.X+ansi.StringWidth(top))))
	for _, at := range []steep.Location{border, border.Offset(2, 0)} {
		style := cellStyle(h, at)
		require.NotZero(t, style.Attrs&vt.AttrBold)
		requireScreenColor(t, style.Fg, render.ColorAccent)
	}
}

func TestInputConfirmDialogSubmitsTrimmedText(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	m.confirmCmd = nil
	submitted := make(chan string, 1)
	pending, release := holdTUIRequest()
	defer release()
	m.confirmCmdFn = func(s confirmSubmission) tea.Cmd {
		submitted <- s.Input
		return func() tea.Msg {
			<-pending
			return confirmDoneMsg{}
		}
	}
	m.syncConfirmDialog()
	h := newTUIHarness(t, m)
	h.Wait(m.confirmPrompt).Paste("  line one\nline two  ").
		Wait("line two").Key("alt+enter").Wait("Approving").AssertNot(m.confirmPrompt)
	require.Len(t, submitted, 1)
	require.Equal(t, "line one\nline two", <-submitted)
}

func TestInputConfirmDialogRestoresCanceledDraftForSamePR(t *testing.T) {
	first, second := prtest.PR(1), prtest.PR(2)
	first.Title, second.Title = "First change", "Second change"
	second.URL = "https://example.com/pulls/2"
	m := listTUIModel(first, second)
	m.actions = actiontest.Runner(t, func(r *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/repos/owner/repo/issues/1/comments", r.URL.Path)
		return githubtest.JSONResponse(r, http.StatusCreated, "{}"), nil
	})
	h := newTUIHarness(t, m)
	firstPrompt, secondPrompt := "Comment on "+first.Ref()+"?", "Comment on "+second.Ref()+"?"
	h.Locate(reel.Contains(first.Title)).
		LeftClick().
		Key("c").
		Wait(firstPrompt).
		Paste("half-written\ncomment body").
		Wait("comment body").
		KeyEsc().
		WaitNot(firstPrompt)
	h.Locate(reel.Contains(second.Title)).
		LeftClick().
		Key("c").
		Wait(secondPrompt).
		AssertNot("half-written").
		KeyEsc().
		WaitNot(secondPrompt)
	h.Locate(reel.Contains(first.Title)).
		LeftClick().
		Key("c").
		Wait(firstPrompt).
		Wait([]string{"half-written", "comment body"})
	h.Key("ctrl+s").Wait("Commented").Key("c").Wait(firstPrompt).AssertNot("comment body")
}

func TestReviewConfirmDialogUpdatesDependentFields(t *testing.T) {
	m := approvalTestModel("", prtest.Review())
	m.width, m.height = 120, 40
	m = m.prepareAIReviewConfirm(prtest.Review(), 0)
	m.syncConfirmDialog()
	h := newTUIHarness(t, m)
	for _, provider := range []config.ReviewProvider{config.ReviewProviderGemini, config.ReviewProviderClaude} {
		model := config.DefaultReviewModel(nil, provider)
		h.KeyRight().
			Wait([]string{string(provider), model, config.DefaultReviewEffort(nil, provider, model)})
	}
}

func TestReviewConfirmDialogClickChevrons(t *testing.T) {
	for _, mode := range []config.IconMode{config.IconUnicode, config.IconNerd} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			old := render.ActiveIcons
			render.UseIcons(render.IconsFor(mode))
			t.Cleanup(func() { render.UseIcons(old) })

			pr := prtest.Review()
			m := approvalTestModel("", pr)
			m.width, m.height = 100, 36
			m = m.prepareAIReviewConfirm(pr, 0)
			h := newTUIHarness(t, openPlainConfirm(t, m))
			const left, right = "❮", "❯"
			for i, def := range m.confirmOptions {
				row := h.Locate(reel.Contains(def.label))
				line := strings.Split(h.View(), constant.Newline)[row.Y]
				require.Equal(t, []string{def.label, left, m.selectedConfirmOptionValue(i), right},
					strings.Fields(strings.Trim(strings.TrimSpace(line), "│")))
			}
			selector := func(value string) steep.Location {
				return h.Locate(reel.Contains(left + " " + value + " " + right))
			}
			start := selector(review.YoloNo)
			at := selector(review.YoloNo).Offset(3+len(review.YoloNo), 0)
			normalLeft, normalRight := cellStyle(h, start), cellStyle(h, at)
			at.Hover()
			waitCellStyle(t, h, at, func(s reel.CellStyle) bool { return s.Fg != normalRight.Fg })
			requireScreenColor(t, cellStyle(h, at).Fg, render.ColorTitle)
			require.Equal(t, normalRight.Bg, cellStyle(h, at).Bg)
			require.Equal(t, normalRight.Attrs, cellStyle(h, at).Attrs)
			require.Equal(t, normalLeft, cellStyle(h, start))
			start.Offset(1, 0).Hover()
			waitCellStyle(t, h, at, func(s reel.CellStyle) bool { return s == normalRight })
			require.Equal(t, normalLeft, cellStyle(h, start))
			start.Offset(1, 0).LeftClick().Assert(left + " " + review.YoloNo + " " + right)
			start.Offset(2, 0).LeftClick()
			at.LeftClick().Wait(left + " " + review.YoloYes + " " + right)
			selector(review.YoloYes).LeftClick().Wait(left + " " + review.YoloNo + " " + right)

			provider := string(config.DefaultReviewProvider)
			selector(provider).Offset(3+len(provider), 0).LeftClick().
				Wait(left + " " + string(config.ReviewProviderGemini) + " " + right).
				Assert(config.DefaultReviewModel(nil, config.ReviewProviderGemini))
			selector(
				string(config.ReviewProviderGemini),
			).LeftClick().
				Wait(config.DefaultReviewModel(nil, config.DefaultReviewProvider))
			h.KeyRight().Wait(left + " " + review.YoloYes + " " + right)

			h.Key("ctrl+x").Paste("example text").Wait("example text").KeyLeft()
			selector(review.YoloYes).LeftClick().Wait(left + " " + review.YoloNo + " " + right)
			h.Paste("!").Wait("example tex!t")
		})
	}
}

func TestReviewConfirmDialogWrappedChevron(t *testing.T) {
	pr := prtest.Review()
	m := approvalTestModel("", pr)
	m.width, m.height = 28, 20
	m = m.prepareAIReviewConfirm(pr, 0)
	h := newTUIHarness(t, openPlainConfirm(t, m))
	model := strings.TrimPrefix(
		config.DefaultReviewModel(nil, config.DefaultReviewProvider),
		"gpt-",
	)
	end := h.Locate(reel.Contains(model+" ❯")).Offset(len(model)+1, 0)
	require.Greater(t, end.Y, h.Locate(reel.Contains("Model")).Y)
	end.LeftClick().WaitNot(model + " ❯")
	h.Locate(reel.Contains("Model")).LeftClick().KeyLeft().Wait(model + " ❯")
}

func TestReviewChevronKeepsFocusWhenEffortRowDisappears(t *testing.T) {
	pr := prtest.Review()
	m := approvalTestModel("", pr)
	m.cfg = &config.Config{}
	m.cfg.TUI.Review.Providers.Codex.Models = []string{
		config.CodexReviewModel62Astra,
		"example/model",
	}
	m.width, m.height = 100, 36
	m = m.prepareAIReviewConfirm(pr, 0)
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Locate(reel.Contains("YOLO")).LeftClick()
	h.Locate(reel.Contains(config.CodexReviewModel62Astra+" ❯")).
		Offset(len(config.CodexReviewModel62Astra)+1, 0).
		LeftClick().
		Wait("example/model").
		AssertNot("Effort")
	h.KeyRight().Wait("❮ yes ❯")
}

func TestReviewConfirmDialogClearPrompt(t *testing.T) {
	pr := prtest.Review()
	m := approvalTestModel("", pr)
	m.width, m.height = 100, 36
	m = m.prepareAIReviewConfirm(pr, 0)
	m.confirmInputValue = "First line\nSecond line"
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait("Second line").Key("ctrl+x").Wait(m.confirmInputPlaceholder).
		AssertNot("First line").Paste("Replacement").Wait("Replacement")
	h.Paste("\nAnother line").
		Wait("Another line").
		Key("ctrl+u").
		WaitNot("Another line").
		Assert("Replacement")
	h.Locate(reel.Contains("clear prompt")).LeftClick().Wait(m.confirmInputPlaceholder).
		AssertNot("Replacement")
}

func TestModalBackdropTracksTerminalColors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		light bool
		bg    color.Color
	}{
		{"dark", false, lg.Color("#222430")},
		{"light", true, lg.Color("#f1efe9")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := render.PaletteIsLight
			render.InitPalette(tc.light)
			t.Cleanup(func() { render.InitPalette(previous) })

			m := numberedListTestModel(3)
			m.width, m.height = 140, 52
			h := newTUIHarness(t, m)
			cell := h.Locate(reel.Contains("❯ 1")).Offset(2, 0)
			original := cellStyle(h, cell)
			require.Nil(t, original.Fg.Color)
			fg := lg.LightDark(!tc.light)(lg.Color("#242f39"), lg.Color("#bfcde1"))
			h.SendProgram(tea.ForegroundColorMsg{Color: fg})
			h.SendProgram(tea.BackgroundColorMsg{Color: tc.bg})
			var mixer canvas.Mixer
			for _, modal := range []struct{ key, label string }{
				{"?", "Press any key to dismiss"},
				{"O", "enter apply"},
				{"c", "Comment (optional)"},
			} {
				h.Key(modal.key).Wait(modal.label)
				requireScreenColor(t, cellStyle(h, cell).Fg, mixer.Mix(fg, tc.bg, 0.5))
				border := h.Locate(reel.Contains("╭"))
				requireScreenColor(t, cellStyle(h, border).Fg, render.ColorAccent)
				requireScreenColor(t, cellStyle(h, border).Bg, tc.bg)
				cell.Wheel(vt.MouseWheelDown)
				if modal.key == "?" {
					h.LeftClick(cell.X, cell.Y+1)
				}
				h.KeyEsc().WaitNot(modal.label).Assert("❯ 1")
				require.Equal(t, original, cellStyle(h, cell))
			}
		})
	}
}

func TestFormClickAfterWideCharacter(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	h := newTUIHarness(t, openPlainConfirm(t, m))
	const wide = "\u5c71"
	const draft = wide + "ab"

	h.Wait(m.confirmPrompt).Paste(draft).Wait(draft)
	h.Locate(reel.Contains(draft)).Offset(2, 0).LeftClick().Paste("!").Wait(wide + "!ab")
}

func TestFormResizePreservesDraft(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait(m.confirmPrompt).Paste("draft in progress").Wait("draft in progress").
		KeyLeft().Resize(32, 10).Wait("draft in progress").
		Paste("!").Wait("draft in progres!s").
		Resize(100, 24).Wait("draft in progres!s")
}

func TestFormScrollFollowsCaretAfterResize(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait(m.confirmPrompt).Resize(32, 10).Paste(strings.Repeat("earlier line\n", 12) + "last line")
	h.Wait("last line").Key("home").Paste("edited ").Wait("edited last line")
	h.Resize(100, 24).Wait("edited last line").KeyEsc().WaitNot(m.confirmPrompt)
}

func TestFormFooterClicksValidateAndSubmit(t *testing.T) {
	m := plainConfirmModel()
	m.confirmAction, m.confirmHasInput = tuiActionUnapprove, true
	m.confirmCmd = nil
	submitted := make(chan string, 1)
	m.confirmCmdFn = func(s confirmSubmission) tea.Cmd {
		submitted <- s.Input
		return func() tea.Msg { return confirmDoneMsg{} }
	}
	m.width, m.height = 34, 18
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait(m.confirmPrompt)
	submit := h.Locate(reel.Contains("ctrl+submit"))
	submit.LeftClick().Paste("review note").Wait("review note")
	require.Empty(t, submitted)
	submit = h.Locate(reel.Contains("ctrl+submit"))
	h.RightClick(submit.X, submit.Y).Paste("!").Wait("review note!")
	require.Empty(t, submitted)
	h.Locate(reel.Contains("ctrl+submit")).LeftClick().WaitNot(m.confirmPrompt)
	require.Len(t, submitted, 1)
	require.Equal(t, "review note!", <-submitted)
}

func TestWrappedFormShortcutKeepsTextAndHitTargets(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	m = openPlainConfirm(t, m)
	const width = 7
	footer := m.formFooter(width)
	root := m.screen.root
	base := ansi.Strip(root.Render(width, 0, footer))
	require.Equal(t, " ctrl+s\n ubmit \nesc    \ncancel ", base)
	require.NotEmpty(t, hitID(root, 5, 1))
	require.Empty(t, hitID(root, 6, 1))
	root.Update(tea.MouseMotionMsg{X: 1, Y: 0})
	require.Equal(t, base, ansi.Strip(root.Render(width, 0, footer)))
}

func TestReviewPromptAcceptsPasteBeforeRepaint(t *testing.T) {
	pr := prtest.Review()
	m := approvalTestModel("", pr)
	m.width, m.height = 100, 30
	m = m.prepareAIReviewConfirm(pr, 0)
	m.confirmInputValue = ""
	m = openPlainConfirm(t, m)
	m.View()
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	m, _ = updateModel(t, m, tea.PasteMsg{Content: "Prompt text"})
	require.Equal(t, "Prompt text", m.screen.dialog.field.Input.Value())
}

func TestShortFormFollowsMultilineCaret(t *testing.T) {
	m := plainConfirmModel()
	m.confirmHasInput = true
	m.width, m.height = 36, 8
	m.confirmInputValue = "first line\nsecond line\nlast line"
	h := newTUIHarness(t, openPlainConfirm(t, m))
	h.Wait("last line").Key("home").Paste("edited ").Wait("edited last line")
}

func TestCloseDialogBranchShortcuts(t *testing.T) {
	const patch = "PATCH /repos/owner/repo/pulls/1"
	for _, tc := range []struct {
		name         string
		key          string
		deleteStatus int
		want         []string
		wantToast    string
	}{
		{
			name: "delete branch by default",
			key:  "ctrl+s",
			want: []string{
				patch,
				"POST /graphql owner/repo refs/heads/topic base=topic",
				"DELETE /repos/owner/repo/git/refs/heads/topic",
			},
			wantToast: resultClosed + " " + "owner/repo#1",
		},
		{
			name:      "keep branch",
			key:       tuiKeybindCloseKeepBranch,
			want:      []string{patch},
			wantToast: resultClosed + " " + "owner/repo#1",
		},
		{
			// The PR closed, so the row must not offer a retry that reposts the comment.
			name:         "delete fails after close",
			key:          "ctrl+s",
			deleteStatus: http.StatusUnprocessableEntity,
			want: []string{
				patch,
				"POST /graphql owner/repo refs/heads/topic base=topic",
				"DELETE /repos/owner/repo/git/refs/heads/topic",
			},
			wantToast: "owner/repo#1, branch kept (deleting it failed)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := prtest.PR(1)
			pr.Title = "Example change"
			m := listTUIModel(pr)
			fake := &actiontest.BranchAPI{
				Head:         `{"ref":"topic","repo":{"full_name":"owner/repo"}}`,
				DeleteStatus: tc.deleteStatus,
			}
			m.actions = fake.Runner(t)
			h := newTUIHarness(t, m)
			prompt := "Close " + pr.Ref() + "?"
			h.Locate(reel.Contains(pr.Title)).LeftClick().
				Key(tuiKeybindClose).Wait(prompt).
				Assert([]string{"close (delete branch)", "close (keep branch)"}).
				Key(tc.key).WaitNot(prompt).Wait(tc.wantToast).
				WaitNot(pr.Title) // closed rows leave the open-PR list
			require.Equal(t, tc.want, fake.Requests())
		})
	}
}

func TestBatchCloseDeletesStackedBranches(t *testing.T) {
	bottom, top, twin := prtest.PR(1), prtest.PR(2), prtest.PR(3)
	heads := map[string]string{"1": "bottom", "2": "top", "3": "bottom"}
	var mu sync.Mutex
	closed := make(map[string]bool)
	var deleted []string
	transport := func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPatch:
			number := path.Base(r.URL.Path)
			closed[number] = true
			return githubtest.JSONResponse(r, http.StatusOK, fmt.Sprintf(
				`{"head":{"ref":%q,"repo":{"full_name":"owner/repo"}}}`, heads[number])), nil
		case http.MethodPost:
			var body struct {
				Variables map[string]string `json:"variables"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return nil, err
			}
			// top is stacked on bottom, so it uses bottom until it closes.
			stacked := ""
			if body.Variables["ref"] == "bottom" && !closed["2"] {
				stacked = `{"number":2,"repository":{"nameWithOwner":"owner/repo"}}`
			}
			return githubtest.JSONResponse(r, http.StatusOK, `{"data":{"repository":{`+
				`"ref":{"associatedPullRequests":{"nodes":[]}},`+
				`"pullRequests":{"nodes":[`+stacked+`]}}}}`), nil
		default:
			deleted = append(deleted, r.URL.Path)
			return githubtest.JSONResponse(r, http.StatusNoContent, ""), nil
		}
	}
	actions := actiontest.Runner(t, transport)
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	actions.GQL = gql
	targets := []targetPR{{0, bottom}, {1, top}, {2, twin}}
	msg := runBatchClose(actions, targets, "", true)
	require.Zero(t, msg.failed)
	require.Empty(t, msg.warnings)
	require.Len(t, msg.keys, 3)
	require.ElementsMatch(t, []string{
		"/repos/owner/repo/git/refs/heads/bottom",
		"/repos/owner/repo/git/refs/heads/top",
	}, deleted)
}

func TestBatchClosePromptListsKeptBranches(t *testing.T) {
	msg := batchActionMsg{
		action: tuiActionClosed,
		count:  2,
		warnings: []batchResult{{
			ref: "owner/repo#1",
			err: &action.BranchKeptError{Reason: "owner/repo#5 still uses it"},
		}},
	}
	require.Equal(t,
		"Branches kept:\n\nowner/repo#1: PR closed, branch kept (owner/repo#5 still uses it)",
		ansi.Strip(renderBatchFailurePrompt(msg)))
}

func plainConfirmModel() tuiModel {
	m := approvalTestModel("", prtest.Review())
	m.confirmAction = tuiActionApprove
	m.confirmPrompt = "Approve owner/repo#42?"
	m.confirmSubject = "owner/repo#42"
	m.confirmCmd = func() tea.Msg { return confirmDoneMsg{} }
	m.height = 24
	return m
}

// openPlainConfirm opens the pending confirmation as Update would.
func openPlainConfirm(t *testing.T, m tuiModel) tuiModel {
	t.Helper()
	m.syncConfirmDialog()
	require.NotNil(t, m.screen.dialog)
	return m
}

func holdPlainConfirm(m *tuiModel) func() {
	pending, release := holdTUIRequest()
	cmd := m.confirmCmd
	m.confirmCmd = func() tea.Msg {
		msg := cmd()
		<-pending
		return msg
	}
	return release
}
