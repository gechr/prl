package tui //nolint:testpackage // exercises unexported internals

import (
	"net/http"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestBulkKeyPressesShowOneToastEach(t *testing.T) {
	prs := make([]github.PullRequest, 5)
	for i := range prs {
		prs[i] = prtest.PR(i + 1)
	}
	m := keypressToastModel(t, prs...)
	closeSelection := func(m tuiModel, selection ...github.PullRequest) (tuiModel, actionDoneMsg) {
		t.Helper()
		selectPRs(&m, selection...)
		m, _ = pressKey(t, m, tuiKeybindClose)
		model, cmd := m.confirmAccept()
		m, ok := model.(tuiModel)
		require.True(t, ok)
		return m, actionDone(t, cmd)
	}

	m, first := closeSelection(m, prs[:3]...)
	m, second := closeSelection(m, prs[3:]...)
	require.Equal(t, []string{"Closing 3 PRs", "Closing 2 PRs"}, toastTexts(m))
	require.NotEqual(t, first.toast, second.toast)

	m, _ = updateModel(t, m, second)
	require.Equal(t, []string{"Closing 3 PRs", "Closed 2/2 PRs"}, toastTexts(m))
	m, _ = updateModel(t, m, first)
	require.Equal(t, []string{"Closed 3/3 PRs", "Closed 2/2 PRs"}, toastTexts(m))
	require.False(t, m.toasts.Failed(first.toast))
	require.False(t, m.toasts.Failed(second.toast))
}

func TestUnconfirmedKeyPressesShowPendingToast(t *testing.T) {
	closed := func(pr github.PullRequest) github.PullRequest {
		pr.State = constant.ValueClosed
		return pr
	}
	for name, tc := range map[string]struct {
		key  string
		prs  []github.PullRequest
		want string
	}{
		"approve": {
			key:  tuiKeybindApproveNoConfirm,
			prs:  []github.PullRequest{prtest.PR(1), prtest.PR(2), prtest.PR(3)},
			want: "Approving 3 PRs",
		},
		"reopen": {
			key:  tuiKeybindClose,
			prs:  []github.PullRequest{closed(prtest.PR(1)), closed(prtest.PR(2))},
			want: "Reopening 2 PRs",
		},
		"reopen one": {
			key:  tuiKeybindClose,
			prs:  []github.PullRequest{closed(prtest.PR(1))},
			want: "Reopening owner/repo#1",
		},
		"unassign": {
			key:  tuiKeybindUnassignNoConfirm,
			prs:  []github.PullRequest{prtest.PR(1), prtest.PR(2), prtest.PR(3)},
			want: "Unassigning 3 PRs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := keypressToastModel(t, tc.prs...)
			m.cli.State = constant.ValueAll
			selectPRs(&m, tc.prs...)
			m, cmd := pressKey(t, m, tc.key)
			require.Equal(t, []string{tc.want}, toastTexts(m))
			pending := m.toasts.Latest()
			require.True(t, pending.Pending)

			done := actionDone(t, cmd)
			require.Equal(t, pending.ID, done.toast)
			m, _ = updateModel(t, m, done)
			require.Equal(t, 1, m.toasts.Count)
			result := m.toasts.Latest()
			require.Equal(t, pending.ID, result.ID)
			require.False(t, result.Pending)
		})
	}
}

func keypressToastTransport(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/user" {
		return githubtest.JSONResponse(req, http.StatusOK, `{"login":"viewer"}`), nil
	}
	return githubtest.JSONResponse(req, http.StatusOK, "{}"), nil
}

func keypressToastModel(t *testing.T, prs ...github.PullRequest) tuiModel {
	t.Helper()
	m := listTUIModel(prs...)
	m.actions = actiontest.Runner(t, keypressToastTransport)
	rest, err := api.NewRESTClient(githubtest.ClientOptions(keypressToastTransport))
	require.NoError(t, err)
	m.rest = rest
	return m
}

// toastTexts lists the stack in key press order, oldest first.
func toastTexts(m tuiModel) []string {
	texts := make([]string, 0, m.toasts.Count)
	for _, toast := range m.toasts.Entries[:m.toasts.Count] {
		texts = append(texts, ansi.Strip(toast.Text))
	}
	slices.Reverse(texts)
	return texts
}

func selectPRs(m *tuiModel, prs ...github.PullRequest) {
	m.selected = make(github.PRKeys)
	for _, pr := range prs {
		m.selected[github.MakePRKey(pr)] = true
	}
}

// actionDone runs a key press's command and returns its tracked result.
func actionDone(t *testing.T, cmd tea.Cmd) actionDoneMsg {
	t.Helper()
	require.NotNil(t, cmd)
	done, ok := findActionDone(cmd())
	require.True(t, ok, "key press did not start a tracked action")
	return done
}

// findActionDone searches nested batches in order, so a pending toast's
// animation command does not hide the action it accompanies.
func findActionDone(msg tea.Msg) (actionDoneMsg, bool) {
	switch msg := msg.(type) {
	case actionDoneMsg:
		return msg, true
	case tea.BatchMsg:
		for _, cmd := range msg {
			if cmd == nil {
				continue
			}
			if done, ok := findActionDone(cmd()); ok {
				return done, true
			}
		}
	}
	return actionDoneMsg{}, false
}
