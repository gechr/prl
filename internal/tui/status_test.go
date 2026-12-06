package tui //nolint:testpackage // exercises unexported internals

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/tui/toast"
	"github.com/stretchr/testify/require"
)

func TestTUIProgramStatus(t *testing.T) {
	var failed toast.Stack
	failed.Push("Action failed", true, false)
	for _, tt := range []struct {
		name  string
		model tuiModel
		state clog.ProgramState
		kind  clog.ProgramStatusKind
	}{
		{name: "browsing", state: clog.ProgramStateIdle},
		{name: "refresh", model: tuiModel{refreshing: true}, state: clog.ProgramStateWorking},
		{name: "changed PR refresh", model: tuiModel{changedRefreshInFlight: true}, state: clog.ProgramStateWorking},
		{name: "queued changes", model: tuiModel{changedPRs: github.PRKeys{"example/repo#1": true}}, state: clog.ProgramStateIdle},
		{name: "error during changed PR refresh", model: tuiModel{toasts: failed, changedRefreshInFlight: true}, state: clog.ProgramStateError},
		{name: "prompt during changed PR refresh", model: tuiModel{confirmAction: tuiActionInfo, changedRefreshInFlight: true}, state: clog.ProgramStateBlocked, kind: clog.ProgramStatusKindQuestion},
		{name: "diff", model: tuiModel{diffLoading: true}, state: clog.ProgramStateWorking},
		{name: "detail", model: tuiModel{detailLoading: true}, state: clog.ProgramStateWorking},
		{name: "approval", model: tuiModel{pendingApprovals: map[github.PRKey]pendingApproval{"example/repo#1": {}}}, state: clog.ProgramStateWorking},
		{name: "action", model: tuiModel{actionsInFlight: 1}, state: clog.ProgramStateWorking},
		{name: "background read", model: tuiModel{readsInFlight: 1}, state: clog.ProgramStateWorking},
		{name: "error", model: tuiModel{toasts: failed}, state: clog.ProgramStateError},
		{name: "error during refresh", model: tuiModel{toasts: failed, refreshing: true}, state: clog.ProgramStateError},
		{name: "failure summary", model: tuiModel{confirmAction: tuiActionInfo, toasts: failed}, state: clog.ProgramStateError},
		{name: "permission", model: tuiModel{confirmAction: tuiActionClose, confirmCmd: func() tea.Msg { return nil }}, state: clog.ProgramStateBlocked, kind: clog.ProgramStatusKindPermission},
		{name: "input", model: tuiModel{confirmAction: tuiActionComment, confirmHasInput: true}, state: clog.ProgramStateBlocked, kind: clog.ProgramStatusKindQuestion},
		{name: "information", model: tuiModel{confirmAction: tuiActionInfo}, state: clog.ProgramStateBlocked, kind: clog.ProgramStatusKindQuestion},
		{name: "prompt during refresh", model: tuiModel{confirmAction: tuiActionInfo, refreshing: true}, state: clog.ProgramStateBlocked, kind: clog.ProgramStatusKindQuestion},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state, kind := tt.model.programStatus()
			require.Equal(t, tt.state, state)
			require.Equal(t, tt.kind, kind)
		})
	}
}

func TestBackgroundReadStatusLifecycle(t *testing.T) {
	m := tuiModel{queryGen: 2}
	require.Nil(t, m.trackRead(nil))
	first := m.trackRead(func() tea.Msg { return diffFetchedMsg{key: "repo#2"} })
	second := m.trackRead(func() tea.Msg { return headValidationMsg{queryGen: 1} })
	state, _ := m.programStatus()
	require.Equal(t, clog.ProgramStateWorking, state)

	m, _ = updateModel(t, m, first())
	state, _ = m.programStatus()
	require.Equal(t, clog.ProgramStateWorking, state, "another read is still running")
	require.Equal(t, 1, m.readsInFlight)

	m, _ = updateModel(t, m, second())
	state, _ = m.programStatus()
	require.Equal(t, clog.ProgramStateIdle, state, "stale results still settle their reads")
	require.Zero(t, m.readsInFlight)

	m.detailLoading, m.detailAwaitKey = true, "repo#1"
	failed := m.trackRead(func() tea.Msg {
		return detailFetchedMsg{key: m.detailAwaitKey, err: errors.New("read failed")}
	})
	m, _ = updateModel(t, m, failed())
	state, _ = m.programStatus()
	require.Equal(t, clog.ProgramStateError, state)
	require.Zero(t, m.readsInFlight)
}

func TestBackgroundReadDispatchReportsWorking(t *testing.T) {
	for _, tt := range []struct {
		name  string
		start func(*tuiModel, github.PRKey) tea.Cmd
	}{
		{name: "diff prefetch", start: func(m *tuiModel, key github.PRKey) tea.Cmd { return m.fetchDiffCmd(key) }},
		{name: "PR status", start: func(m *tuiModel, key github.PRKey) tea.Cmd { return m.statusCmd(key) }},
		{name: "detail refresh", start: func(m *tuiModel, _ github.PRKey) tea.Cmd { return m.refetchDetail() }},
		{name: "head validation", start: func(m *tuiModel, _ github.PRKey) tea.Cmd { return m.startHeadValidation(m.items) }},
		{name: "detail checks", start: func(m *tuiModel, key github.PRKey) tea.Cmd {
			var cmd tea.Cmd
			*m, cmd = updateModel(t, *m, detailRefreshTickMsg{key: key})
			return cmd
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pr := prtest.PR(1)
			m := approvalTestModel("", pr)
			m.actions = action.NewRunner(nil, &api.GraphQLClient{})
			m.gql = m.actions.GQL
			m.view = tuiViewDetail
			m.detailKey = github.MakePRKey(pr)
			require.NotNil(t, tt.start(&m, m.detailKey))
			state, _ := m.programStatus()
			require.Equal(t, clog.ProgramStateWorking, state)
			require.Equal(t, 1, m.readsInFlight)
		})
	}
}
