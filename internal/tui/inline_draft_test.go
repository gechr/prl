package tui //nolint:testpackage // exercises unexported internals

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

func TestInlineRetargetPreservesReviewedLines(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(
			map[bool]string{false: "overlapping lines", true: "empty diff"}[empty],
			func(t *testing.T) {
				t.Setenv("XDG_STATE_HOME", t.TempDir())
				m := inlineDiffModel(
					t,
					100,
					config.ThemeDark,
					func(r *http.Request) (*http.Response, error) {
						t.Fatalf("unexpected %s", r.Method)
						return nil, githubtest.ErrUnexpectedGraphQLCall
					},
				)
				require.NoError(t, m.loadInlineState("reviewer"))
				line := diff.Anchor{Path: "sample.txt", Line: 1, Old: true}
				lines := diff.LineRange{Start: line, End: line}
				m.showInlineEditor(lines, "")
				m.updateInlineInput(tea.PasteMsg{Content: "Check this deletion"})
				old, oldPatch := m.inline.target, m.patch
				changed := m.diffCache[m.diffKey]
				changed.base.Ref = "release"
				changed.diff = strings.Replace(changed.diff, "old version", "different deletion", 1)
				if empty {
					changed.diff = ""
				}
				changed.patch = parseDiff(m.diffConfig(), changed.diff, "")
				changed.patchDigest = search.HashString(changed.diff)
				m, _ = updateModel(t, m, changed)
				require.Same(t, oldPatch, m.patch)
				require.Equal(t, action.ErrInlineHeadChanged.Error(), m.inline.err)
				require.Nil(t, m.postInlineComment())
				require.Zero(t, m.actionsInFlight)
				m.dismissInlineEditor(true)
				require.Same(t, changed.patch, m.patch)
				require.Equal(t, old, m.reanchorDrafts[m.diffKey])
				if !empty {
					m.showInlineEditor(lines, "")
					require.Equal(t, "Check this deletion", m.inline.input.Value())
					require.Equal(t, changed.base.Ref, m.inline.target.base.Ref)
					require.NotEqual(t, old.fileName(), m.inline.target.fileName())
					require.NoFileExists(t, filepath.Join(m.draftDir, old.fileName()))
				}
			},
		)
	}
}

func TestInlineRechecksBaseBeforePosting(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		base                   action.DiffBase
		changed                bool
		wantPatches, wantPosts int
	}{
		{"same comparison", action.DiffBase{Ref: "main", SHA: "base-one"}, false, 0, 1},
		{"unchanged patch after push", action.DiffBase{Ref: "main", SHA: "base-two"}, false, 1, 1},
		{"changed patch after push", action.DiffBase{Ref: "main", SHA: "base-two"}, true, 1, 0},
		{"retarget with identical lines", action.DiffBase{Ref: "release", SHA: "base-one"}, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var patches, posts int
			m := inlineDiffModel(
				t,
				100,
				config.ThemeDark,
				func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodPost {
						posts++
						require.JSONEq(
							t,
							`{"body":"Review these lines","commit_id":"revision-one","path":"sample.txt","line":1,"side":"LEFT"}`,
							githubtest.ReadBody(t, r.Body),
						)
						return githubtest.JSONResponse(r, http.StatusCreated, "{}"), nil
					}
					require.Equal(t, http.MethodGet, r.Method)
					body := `{"head":{"sha":"revision-one"},"base":{"ref":"` + tc.base.Ref + `","sha":"` + tc.base.SHA + `"}}`
					return githubtest.JSONResponse(r, http.StatusOK, body), nil
				},
			)
			raw := m.diff
			if tc.changed {
				raw = strings.Replace(raw, "old version", "unreviewed deletion", 1)
			}
			m.actions.DiffClient = actiontest.Runner(
				t,
				func(r *http.Request) (*http.Response, error) {
					patches++
					return githubtest.JSONResponse(r, http.StatusOK, raw), nil
				},
			).REST
			a := diff.Anchor{Path: "sample.txt", Line: 1, Old: true}
			m.showInlineEditor(diff.LineRange{Start: a, End: a}, "")
			m.updateInlineInput(tea.PasteMsg{Content: "Review these lines"})
			done, ok := m.postInlineComment()().(actionDoneMsg)
			require.True(t, ok)
			msg, ok := done.msg.(inlinePostedMsg)
			require.True(t, ok)
			if tc.wantPosts == 0 {
				require.ErrorIs(t, msg.err, action.ErrInlineHeadChanged)
			} else {
				require.NoError(t, msg.err)
			}
			require.Equal(t, tc.wantPatches, patches)
			require.Equal(t, tc.wantPosts, posts)
		})
	}
}

func TestInlineBasePushPreservesDraftAcrossSessions(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := inlineDiffModel(t, 100, config.ThemeDark, nil)
	require.NoError(t, m.loadInlineState("reader"))
	a := diff.Anchor{Path: "sample.txt", Line: 1, Old: true}
	lines := diff.LineRange{Start: a, End: a}
	m.showInlineEditor(lines, "")
	m.updateInlineInput(tea.PasteMsg{Content: "Recheck this removal"})
	target := m.inline.target
	current := m.diffCache[m.diffKey]
	current.base.SHA = "base-two"
	m, _ = updateModel(t, m, current)
	require.Empty(t, m.inline.err)
	m.dismissInlineEditor(true)
	require.Empty(t, m.reanchorDrafts)
	m.showInlineEditor(lines, "")
	require.Equal(t, target, m.inline.target)
	require.Equal(t, "Recheck this removal", m.inline.input.Value())

	restarted := inlineDiffModel(t, 100, config.ThemeDark, nil)
	require.NoError(t, restarted.loadInlineState("reader"))
	restarted, _ = updateModel(t, restarted, current)
	require.Equal(t, []inlineTarget{target}, restarted.draftTargets(restarted.diffKey))
	restarted.resumeInlineDraft(target)
	require.Equal(t, target, restarted.inline.target)
	require.Equal(t, "Recheck this removal", restarted.inline.input.Value())

	current.diff = strings.Replace(current.diff, "old version", "unreviewed deletion", 1)
	current.patch = parseDiff(restarted.diffConfig(), current.diff, "")
	current.patchDigest = search.HashString(current.diff)
	current.base.SHA = "other-base"
	restarted, _ = updateModel(t, restarted, current)
	require.Equal(t, action.ErrInlineHeadChanged.Error(), restarted.inline.err)
	restarted.dismissInlineEditor(true)
	require.Equal(t, target, restarted.reanchorDrafts[restarted.diffKey])
}

func TestInlineLegacyDraftMoveReconcilesConcurrentEdits(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := inlineDiffModel(t, 100, config.ThemeDark, nil)
	require.NoError(t, m.loadInlineState("reader"))
	line := diff.Anchor{Path: "sample.txt", Line: 1}
	r := diff.LineRange{Start: line, End: line}
	old := inlineTarget{key: m.diffKey, head: m.diffCache[m.diffKey].headSHA, lines: r}
	// A pre-comparison draft has the same head and lines as the live diff.
	require.NoError(t, m.writeInlineDraft(old, "", "First text"))
	require.NoError(t, m.loadInlineState("reader"))
	m.resumeInlineDraft(old)
	require.Nil(t, m.inline)
	next := old
	next.base.Ref, next.patchDigest = m.diffCache[m.diffKey].base.Ref, m.diffCache[m.diffKey].patchDigest
	other := inlineDiffModel(t, 100, config.ThemeDark, nil)
	require.NoError(t, other.loadInlineState("reader"))
	require.NoError(t, other.writeInlineDraft(old, "First text", "Revised text"))
	m.showInlineEditor(r, "")
	require.Nil(t, m.inline)
	require.NoFileExists(t, filepath.Join(m.draftDir, next.fileName()))
	require.Equal(t, "Revised text", m.inlineDrafts[old].body)
	m.resumeInlineDraft(old)
	require.NoError(t, other.writeInlineDraft(next, "", "Destination draft"))
	m.showInlineEditor(r, "")
	require.Nil(t, m.inline)
	require.FileExists(t, filepath.Join(m.draftDir, old.fileName()))
	require.NoError(t, other.writeInlineDraft(next, "Destination draft", ""))
	m.showInlineEditor(r, "")
	require.Equal(t, "Revised text", m.inline.input.Value())
	require.NoFileExists(t, filepath.Join(m.draftDir, old.fileName()))
	require.NoError(t, other.loadInlineState("reader"))
	require.Equal(
		t,
		map[inlineTarget]inlineDraft{next: {body: "Revised text", saved: "Revised text"}},
		other.inlineDrafts,
	)
}

func TestInlinePostFinishesAfterNavigation(t *testing.T) {
	for _, result := range []string{"posted", "edited elsewhere", "failed"} {
		t.Run(result, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			m := inlineDiffModel(t, 100, config.ThemeDark, nil)
			require.NoError(t, m.loadInlineState("reader"))
			a := diff.Anchor{Path: "sample.txt", Line: 1}
			m.showInlineEditor(diff.LineRange{Start: a, End: a}, "")
			m.updateInlineInput(tea.PasteMsg{Content: "Pending text"})
			e := m.inline
			require.NotNil(t, m.postInlineComment())
			m, _ = updateModel(t, m, actionMsg{key: m.diffKey, action: tuiActionCommented})
			require.Nil(t, m.inline)
			require.Equal(t, tuiViewList, m.view)
			msg := inlinePostedMsg{editor: e}
			if result == "edited elsewhere" {
				require.NoError(t, m.writeInlineDraft(e.target, "Pending text", "Newer text"))
			}
			if result == "failed" {
				msg.err = errors.New("review unavailable")
			}
			m, _ = updateModel(t, m, actionDoneMsg{msg: msg})
			switch result {
			case "posted":
				require.Empty(t, m.inlineDrafts)
				require.NoFileExists(t, filepath.Join(m.draftDir, e.target.fileName()))
			case "edited elsewhere":
				require.Equal(t, "Newer text", m.inlineDrafts[e.target].body)
			case "failed":
				require.True(t, m.toasts.latest().isErr)
				require.Equal(t, "Pending text", m.inlineDrafts[e.target].body)
			}
		})
	}
}

func TestInlineThreadRetryAndReplyPermissions(t *testing.T) {
	tr := githubtest.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(r, http.StatusServiceUnavailable, "{}"), nil
	})
	m := inlineDiffModel(t, 100, config.ThemeDark, tr)
	var err error
	m.actions.GQL, err = api.NewGraphQLClient(githubtest.ClientOptions(tr))
	require.NoError(t, err)
	m, _ = updateModel(t, m, m.refreshThreads()())
	m, cmd := pressKey(t, m, "]")
	require.NotNil(t, cmd)
	a := diff.Anchor{Path: "sample.txt", Line: 3}
	thread := diff.Thread{ID: "locked", Range: diff.LineRange{Start: a, End: a}, RootID: 17}
	target := inlineTarget{
		key:    m.diffKey,
		thread: thread.ID,
		rootID: thread.RootID,
		lines:  thread.Range,
	}
	m.resumeInlineDraft(target)
	m.updateInlineInput(tea.PasteMsg{Content: "Reply draft"})
	m.receiveThreads(
		inlineThreadsMsg{
			key:           m.diffKey,
			head:          "revision-one",
			requestedHead: "revision-one",
			threads:       []diff.Thread{thread},
		},
	)
	require.Nil(t, m.postInlineComment())
	require.Equal(t, "Cannot reply to this review thread", m.inline.err)
	m.dismissInlineEditor(true)
	m, _ = pressKey(t, m, "]")
	require.Equal(t, thread.ID, m.diffView.threadFocus)
	for _, hint := range m.diffHelpPairs() {
		require.NotEqual(t, "reply", hint.Desc)
	}
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Nil(t, m.inline)
	m.resumeInlineDraft(target)
	require.Empty(t, m.reanchorDrafts)
	require.Equal(t, "Reply draft", m.inline.input.Value())
	require.Nil(t, m.postInlineComment())
	m.dismissInlineEditor(false)
	require.Empty(t, m.inlineDrafts)
}

func TestUnchangedCommentDoesNotBecomeEditDraft(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := inlineDiffModel(t, 100, config.ThemeDark, nil)
	require.NoError(t, m.loadInlineState("reviewer"))
	for _, body := range []string{"Plain comment", "First line\r\n\tindented second line"} {
		line := diff.Anchor{Path: "sample.txt", Line: 1}
		m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {snapshot: &threadSnapshot{
			head: "revision-one", threads: []diff.Thread{{
				ID: "conversation", Range: diff.LineRange{Start: line, End: line},
				Comments: []diff.Comment{{ID: 1, Body: body, CanEdit: true}},
			}},
		}}}
		edit := inlineEditMsg{key: m.diffKey, thread: "conversation", id: 1}
		m.toggleInlineEdit(edit)
		require.NotNil(t, m.inline)
		draftPath := filepath.Join(m.draftDir, m.inline.target.fileName())
		m.updateInlineInput(tea.KeyPressMsg{Code: tea.KeyLeft})
		m.toggleInlineEdit(edit)
		require.Nil(t, m.inline)
		require.Empty(t, m.inlineDrafts)
		require.NoFileExists(t, draftPath)
	}
}

func TestResumeEditBeforeThreadsLoad(t *testing.T) {
	m := inlineDiffModel(t, 100, config.ThemeDark, nil)
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	target := inlineTarget{
		key: m.diffKey, thread: "conversation", commentID: 1,
		lines: diff.LineRange{Start: at, End: at},
	}
	m.rememberInlineDraft(target, inlineDraft{body: "Draft text"})
	m.resumeInlineDraft(target)
	require.Empty(t, m.inline.err)
	require.Nil(t, m.inline.original)
	m.inline.input.MoveToBegin()
	head := m.diffCache[m.diffKey].headSHA
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {}}
	m.receiveThreads(inlineThreadsMsg{
		key: m.diffKey, head: head, requestedHead: head, threads: []diff.Thread{{
			ID: "conversation", Range: target.lines,
			Comments: []diff.Comment{{ID: 1, Body: "Current text", CanEdit: true}},
		}},
	})
	require.Empty(t, m.inline.err)
	require.Equal(t, "Current text", m.inline.originalText)
	require.Equal(t, "Draft text", m.inline.input.Value())
	require.Zero(t, m.inline.input.Column())
}

func TestDeleteCommentClearsEditDraft(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := inlineDiffModel(t, 100, config.ThemeDark, nil)
	require.NoError(t, m.loadInlineState("reviewer"))
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {snapshot: &threadSnapshot{
		head: "revision-one", threads: []diff.Thread{{
			ID: "conversation", Range: diff.LineRange{Start: at, End: at},
			Comments: []diff.Comment{{ID: 1, Body: "Current text", CanEdit: true, CanDelete: true}},
		}},
	}}}
	request := deleteCommentRequest{key: m.diffKey, thread: "conversation", id: 1}
	edit := inlineEditMsg(request)
	m.toggleInlineEdit(edit)
	m.confirmDeleteComment(request)
	require.Nil(t, m.confirmCmd)
	m.updateInlineInput(tea.PasteMsg{Content: " extended"})
	m.toggleInlineEdit(edit)
	require.Len(t, m.inlineDrafts, 1)
	m.confirmDeleteComment(request)
	require.NotNil(t, m.confirmCmd)
	m.confirmOnAccept(&m)
	target := m.draftTargets(request.key)[0]
	m.resumeInlineDraft(target)
	require.Nil(t, m.inline)
	m.openInlineComposer(target) // The gutter draft shortcut opens the same composer.
	require.Nil(t, m.inline)
	require.Len(t, m.inlineDrafts, 1)
	m.finishDeleteComment(deleteCommentResult{deleteCommentRequest: request})
	require.Empty(t, m.inlineDrafts)
	require.NoError(t, m.loadInlineState("reviewer"))
	require.Empty(t, m.inlineDrafts)
}
