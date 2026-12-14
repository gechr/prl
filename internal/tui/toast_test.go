package tui //nolint:testpackage // exercises unexported internals

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"getsteep.dev/steep/reel"
	"github.com/charmbracelet/x/ansi"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/tui/toast"
	"github.com/stretchr/testify/require"
)

func TestStatusToastSlidesFromRight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := listTUIModel(prtest.PR(1))
		m.cfg.TUI.Animations.Enabled = true
		id := m.setPendingToast("Saving draft", "", "")
		layerID := m.toasts.Latest().LayerID()
		root := bloom.New()
		tree := func() bloom.Child { return m.withStatusToast(bloom.Space(), m.height) }
		render := func() string { return ansi.Strip(root.Render(m.width, m.height, tree())) }
		target, ok := bloom.Solve(m.width, m.height, tree()).Rect(layerID)
		require.True(t, ok)
		require.Empty(t, strings.TrimSpace(render()))

		m, cmd := updateModel(t, m, tea.FocusMsg{})
		require.NotNil(t, cmd)
		frames, ok := cmd().(tea.BatchMsg)
		require.True(t, ok)
		require.Len(t, frames, 2)
		// The batch contains a border frame followed by an entrance frame.
		m, next := updateModel(t, m, frames[1]())
		lines := strings.Split(render(), constant.Newline)
		moving, ok := root.Frame().Rect(layerID)
		require.True(t, ok)
		require.Greater(t, moving.Min.X, target.Min.X)
		require.Greater(t, moving.Max.X, m.width)
		require.Equal(t, target.Min.Y, moving.Min.Y)
		require.Equal(t, m.width, ansi.StringWidth(lines[moving.Min.Y]))
		require.Equal(t, "╭", ansi.Cut(lines[moving.Min.Y], moving.Min.X, moving.Min.X+1))

		m.finishToast(id, "Stored draft", false)
		render()
		completed, ok := root.Frame().Rect(layerID)
		require.True(t, ok)
		require.Equal(t, moving, completed)

		for steps := 0; next != nil; steps++ {
			require.Less(t, steps, tuiRenderFPS)
			m, next = updateModel(t, m, next())
		}
		require.Equal(t, []string{"│ Stored draft │"}, toastLabels(render()))
		settled, ok := root.Frame().Rect(layerID)
		require.True(t, ok)
		require.Equal(t, target, settled)
	})
}

func TestPRCloseToastsStackAndCompleteIndependently(t *testing.T) {
	prs := []github.PullRequest{prtest.PR(1), prtest.PR(2), prtest.PR(3)}
	m := listTUIModel(prs...)
	m.actions = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodPatch, req.Method)
		return githubtest.JSONResponse(req, http.StatusOK, "{}"), nil
	})
	var done []actionDoneMsg
	for _, pr := range prs {
		m.cursor = m.resolveIndex(github.MakePRKey(pr), -1)
		require.NotEqual(t, -1, m.cursor)
		m, _ = pressKey(t, m, tuiKeybindClose)
		model, cmd := m.confirmAccept()
		var ok bool
		m, ok = model.(tuiModel)
		require.True(t, ok)
		require.NotNil(t, cmd)
		msg, ok := cmd().(actionDoneMsg)
		require.True(t, ok)
		done = append(done, msg)
	}

	render := func(m tuiModel) []string {
		return toastLabels(
			bloom.Render(m.width, m.height, m.withStatusToast(bloom.Space(), m.height)),
		)
	}
	third := "│ Closing " + prs[2].Ref() + " │"
	require.Equal(
		t,
		[]string{"│ Closing " + prs[0].Ref() + " │", "│ Closing " + prs[1].Ref() + " │", third},
		render(m),
	)

	m, _ = updateModel(t, m, done[1])
	m, _ = updateModel(t, m, done[0])
	first := "│ Closed " + prs[0].Ref() + " │"
	second := "│ Closed " + prs[1].Ref() + " │"
	require.Equal(t, []string{first, second, third}, render(m))

	m, _ = updateModel(t, m, toast.ExpiredMsg(done[1].toast))
	require.Equal(t, []string{first, third}, render(m))
}

func TestStatusToastStackFitsViewport(t *testing.T) {
	m := listTUIModel(prtest.PR(1))
	for i := 1; i <= 6; i++ {
		tuiFlashMessage(&m, fmt.Sprintf("Operation %d complete", i), false)
	}
	m, _ = updateModel(t, m, toast.ExpiredMsg(1))
	require.Equal(t, toast.MaxShown, m.toasts.Count)

	for height, want := range map[int]int{3: 1, 7: 2, 16: 5} {
		body := m.withStatusToast(bloom.Space(), height)
		got := toastLabels(bloom.Render(m.width, height, body))
		var labels []string
		for i := 7 - want; i <= 6; i++ {
			labels = append(labels, fmt.Sprintf("│ Operation %d complete │", i))
		}
		require.Equal(t, labels, got)
		frame := bloom.Solve(m.width, height, body)
		for i := 1; i < want; i++ {
			older, ok := frame.Rect(m.toasts.Entries[i].LayerID())
			require.True(t, ok)
			newer, ok := frame.Rect(m.toasts.Entries[i-1].LayerID())
			require.True(t, ok)
			require.Equal(t, newer.Min.Y, older.Max.Y)
		}
	}
}

func TestActionToastFinishesAfterPRLeavesList(t *testing.T) {
	pr, other := prtest.PR(1), prtest.PR(2)
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{name: "success", want: "Merged " + pr.Ref()},
		{name: "failure", err: errors.New("merge rejected"), want: "Merged failed: merge rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := listTUIModel(pr, other)
			toast := flashPending(&m, statusMerging, &pr)
			done := m.trackActionWithToast(func() tea.Msg {
				return actionMsg{key: github.MakePRKey(pr), action: tuiActionMerged, err: tc.err}
			}, toast)
			m, _ = updateModel(t, m, refreshResultMsg{items: []render.PRRowModel{{PR: other}}})
			require.Equal(t, -1, m.resolveIndex(github.MakePRKey(pr), 0))

			m, expiry := updateModel(t, m, done())
			require.NotNil(t, expiry)
			require.Equal(t, toast, m.toasts.Latest().ID)
			require.Equal(t, tc.want, ansi.Strip(m.toasts.Latest().Text))
			require.Equal(t, tc.err != nil, m.toasts.Latest().IsErr)
			require.False(t, m.toasts.Latest().Pending)
		})
	}
}

func TestDiffToastGroupsSelectedPRs(t *testing.T) {
	m := numberedListTestModel(4)
	keys := make([]github.PRKey, 0, len(m.rows))
	m.diffInFlight = make(github.PRKeys)
	for i := range m.rows {
		key := m.rowKeyAt(i)
		keys = append(keys, key)
		m.diffInFlight[key] = true
	}

	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	m, _ = pressKey(t, m, tuiKeybindDiff)
	require.Equal(t, 1, m.toasts.Count)
	require.Equal(t, "Diffing 4 PRs", ansi.Strip(m.toasts.Latest().Text))
	id := m.toasts.Latest().ID
	opened, _ := updateModel(t, m, diffFetchedMsg{key: keys[0]})
	require.Equal(t, tuiViewDiff, opened.view)
	require.Equal(t, keys[0], opened.diffKey)
	require.Zero(t, opened.toasts.Count)

	m, _ = updateModel(t, m, diffFetchedMsg{key: keys[0], err: errors.New("diff unavailable")})
	require.Equal(t, 1, m.toasts.Count)
	require.Equal(t, id, m.toasts.Latest().ID)
	require.Equal(t, keys[1], m.diffAwaitKey)
	var remaining []render.PRRowModel
	for _, item := range m.items {
		if github.MakePRKey(item.PR) != keys[1] {
			remaining = append(remaining, item)
		}
	}
	m, _ = updateModel(t, m, refreshResultMsg{items: remaining})
	m, _ = updateModel(t, m, diffFetchedMsg{key: keys[1], index: -1})
	require.Equal(t, 1, m.toasts.Count)
	require.Equal(t, id, m.toasts.Latest().ID)
	require.Equal(t, keys[2], m.diffAwaitKey)
	m, _ = updateModel(t, m, diffFetchedMsg{key: keys[2]})
	require.Equal(t, 1, m.toasts.Count)
	require.Equal(t, id, m.toasts.Latest().ID)
	require.False(t, m.toasts.Latest().Pending)
	require.Equal(
		t,
		"Diff skipped: "+string(keys[0])+": diff unavailable\n"+
			string(keys[1])+": pull request is no longer in the results",
		ansi.Strip(m.toasts.Latest().Text),
	)
}

func TestSingleDiffDismissesLoadingToast(t *testing.T) {
	pr := prtest.PR(1)
	key := github.MakePRKey(pr)
	m := listTUIModel(pr)
	m.diffInFlight = github.PRKeys{key: true}
	previous := m.toasts.Push("Draft saved", false, false)

	m, _ = pressKey(t, m, tuiKeybindDiff)
	require.Equal(t, 2, m.toasts.Count)
	require.Equal(t, "Diffing "+pr.Ref(), ansi.Strip(m.toasts.Latest().Text))

	m, _ = updateModel(t, m, diffFetchedMsg{key: key})
	require.Equal(t, tuiViewDiff, m.view)
	require.Equal(t, key, m.diffKey)
	require.Equal(t, 1, m.toasts.Count)
	require.Equal(t, previous, m.toasts.Latest().ID)
}

func TestEnqueuedToastUsesGitHubAttentionColor(t *testing.T) {
	for light, want := range map[bool]string{true: "#9a6700", false: "#d29922"} {
		t.Run(want, func(t *testing.T) {
			previous := render.PaletteIsLight
			render.InitPalette(light)
			t.Cleanup(func() { render.InitPalette(previous) })
			pr := prtest.PR(1)
			m := listTUIModel(pr)
			m.actionFlash(actionMsg{action: tuiActionEnqueued, ref: pr.Ref()})
			h := newTUIHarness(t, m)
			label := h.Locate(reel.Contains("Enqueued " + pr.Ref()))
			requireScreenColor(t, cellStyle(h, label).Fg, lg.Color(want))
		})
	}
}

func TestStatusToastUsesFormBackground(t *testing.T) {
	for name, background := range map[string]string{"dark": "#17212b", "light": "#f1f4f7"} {
		t.Run(name, func(t *testing.T) {
			m := nativeDiffModel(t, 90, config.TUIDiffConfig{})
			bg := lg.Color(background)
			m, _ = updateModel(t, m, tea.BackgroundColorMsg{Color: bg})
			m.toasts.Push("Saved draft", false, false)
			h := newTUIHarness(t, m)
			label := h.Locate(reel.Contains("│ Saved draft │"))
			for dy := -1; dy <= 1; dy++ {
				for dx := range ansi.StringWidth("│ Saved draft │") {
					requireScreenColor(t, cellStyle(h, label.Offset(dx, dy)).Bg, bg)
				}
			}
		})
	}
}

func TestStatusToastEllipsisMarksTruncation(t *testing.T) {
	for name, tc := range map[string]struct {
		msg    string
		height int
		want   []string
	}{
		"bare line": {
			msg:    "Could not reach the server in time",
			height: 1,
			want:   []string{"Could not reach the ser…"},
		},
		"boxed line": {
			msg:    "Could not reach the server in time",
			height: 3,
			want: []string{
				"╭──────────────────────╮",
				"│ Could not reach the… │",
				"╰──────────────────────╯",
			},
		},
		"wrapped lines": {
			msg:    "Could not save the draft today",
			height: 6,
			want: []string{
				"                        ",
				"                        ",
				" ╭───────────────────╮  ",
				" │ Could not save    │  ",
				" │ the draft today   │  ",
				" ╰───────────────────╯  ",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := listTUIModel(prtest.PR(1))
			m.width = 24
			m.toasts.Push(tc.msg, false, false)
			toast := m.withStatusToast(bloom.Space(), tc.height)
			got := strings.Split(
				ansi.Strip(bloom.Render(m.width, tc.height, toast)),
				constant.Newline,
			)
			require.Equal(t, tc.want, got)
		})
	}
}

func toastLabels(screen string) []string {
	var labels []string
	for line := range strings.SplitSeq(ansi.Strip(screen), constant.Newline) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "│ ") {
			labels = append(labels, line)
		}
	}
	return labels
}
