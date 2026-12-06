package tui //nolint:testpackage // exercises unexported internals

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

func TestInlineDraftSurvivesRestartAndConcurrentEdits(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	setup := func() tuiModel {
		return inlineDiffModel(
			t,
			100,
			config.ThemeDark,
			func(req *http.Request) (*http.Response, error) {
				return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
			},
		)
	}
	m := setup()
	require.NoError(t, m.loadInlineState("writer"))
	a := diff.Anchor{Path: "sample.txt", Line: 2}
	r := diff.LineRange{Start: a, End: a}
	m.showInlineEditor(r, "")
	m.updateInlineInput(tea.PasteMsg{Content: "Pending thought"})
	target := m.inline.target
	info, err := os.Stat(filepath.Join(m.draftDir, target.fileName()))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	disabled := setup()
	disabled.cfg.TUI.Diff.ReviewComments = new(false)
	require.NoError(t, disabled.loadInlineState("writer"))
	require.Empty(t, disabled.inlineDrafts)
	require.Empty(t, disabled.draftDir)

	resumed := setup()
	require.NoError(t, resumed.loadInlineState("writer"))
	resumed.resumeInlineDraft(target)
	require.Equal(t, "Pending thought", resumed.inline.Input.Value())
	resumed.updateInlineInput(tea.PasteMsg{Content: " revised"})
	require.EqualError(
		t,
		m.writeInlineDraft(target, "Pending thought", ""),
		"draft changed in another prl session",
	)
	other := setup()
	require.NoError(t, other.loadInlineState("reader"))
	require.Empty(t, other.inlineDrafts)
	resumed, _ = updateModel(t, resumed, inlineButtonMsg{editor: resumed.inline})
	require.NoFileExists(t, filepath.Join(m.draftDir, target.fileName()))
}

func TestThreadFoldsSurviveRestart(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	open := func(login string, ids ...string) tuiModel {
		t.Helper()
		m := inlineDiffModel(
			t,
			120,
			config.ThemeDark,
			func(req *http.Request) (*http.Response, error) {
				return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
			},
		)
		require.NoError(t, m.loadInlineState(login))
		key := m.diffKey
		m.threadCache = map[github.PRKey]*threadCacheEntry{key: {}}
		var threads []diff.Thread
		for i, id := range ids {
			at := diff.Anchor{Path: "sample.txt", Line: i + 1}
			threads = append(
				threads,
				diff.Thread{
					ID: id, Resolved: id == "resolved",
					Range: diff.LineRange{Start: at, End: at},
				},
			)
		}
		head := m.diffCache[key].headSHA
		m.receiveThreads(
			inlineThreadsMsg{key: key, head: head, requestedHead: head, threads: threads},
		)
		return m
	}
	first := open("reader", "a", "b", "resolved")
	first.toggleThreadFold("resolved")
	second := open("reader", "a", "b")
	first.toggleThreadFold("a")
	second.toggleThreadFold("b")
	require.False(t, second.threadSnapshot(second.diffKey).collapsed("a", false))
	resumed := open("reader", "a", "b", "c", "resolved")
	folds := resumed.threadSnapshot(resumed.diffKey)
	require.True(t, folds.collapsed("a", false))
	require.True(t, folds.collapsed("b", false))
	require.False(t, folds.collapsed("c", false))
	require.False(t, folds.collapsed("resolved", true))
	require.True(t, resumed.loadThreadFolds("sample/other#2").collapsed("resolved", true))

	resumed.toggleThreadFold("")
	resumed.toggleThreadFold("b")
	resumed = open("reader", "a", "b", "c", "d")
	folds = resumed.threadSnapshot(resumed.diffKey)
	require.True(t, folds.collapsed("a", false))
	require.False(t, folds.collapsed("b", false))
	require.True(t, folds.collapsed("d", false))
	require.False(t, resumed.loadThreadFolds("sample/other#2").collapsed("a", false))
	other := open("another-reader", "a", "b")
	require.False(t, other.threadSnapshot(other.diffKey).collapsed("a", false))

	resumed.toggleThreadFold("")
	resumed.toggleThreadFold("")
	path := resumed.threadFoldPath(resumed.diffKey)
	resumed = open("reader", "resolved")
	require.False(t, resumed.threadSnapshot(resumed.diffKey).allCollapsed())
	require.NoError(t, os.WriteFile(path, []byte("{"), inlineStateFileMode))
	resumed = open("reader", "a", "b")
	require.False(t, resumed.threadSnapshot(resumed.diffKey).collapsed("a", false))
	resumed.toggleThreadFold("b")
	resumed = open("reader", "a", "b")
	require.True(t, resumed.threadSnapshot(resumed.diffKey).collapsed("b", false))

	lock, err := lockInlineState(resumed.threadFoldDir)
	require.NoError(t, err)
	defer lock.Close()
	require.NotNil(t, resumed.toggleThreadFold("a"))
	require.True(t, resumed.threadSnapshot(resumed.diffKey).collapsed("a", false))
	require.Equal(
		t,
		"Could not save thread folds: another session is updating inline review state",
		resumed.toasts.Latest().Text,
	)
}

func TestInlineDraftReanchorsOnNewRevision(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := inlineDiffModel(t, 100, config.ThemeDark, func(r *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(r, http.StatusNotFound, "{}"), nil
	})
	require.NoError(t, m.loadInlineState("reader"))
	line := diff.Anchor{Path: "sample.txt", Line: 1}
	lines := diff.LineRange{Start: line, End: line}
	previous := inlineTarget{key: m.diffKey, head: "older-revision", lines: lines}
	require.NoError(t, m.writeInlineDraft(previous, "", "Saved text"))
	require.NoError(t, m.loadInlineState("reader"))
	m.resumeInlineDraft(previous)
	require.Nil(t, m.inline)
	line.Line++
	m.showInlineEditor(diff.LineRange{Start: line, End: line}, "")
	require.Equal(t, "Saved text", m.inline.Input.Value())
	require.Equal(t, m.diffCache[m.diffKey].headSHA, m.inline.target.head)
	require.NoFileExists(t, filepath.Join(m.draftDir, previous.fileName()))
	require.FileExists(t, filepath.Join(m.draftDir, m.inline.target.fileName()))
}

func TestInlineDraftConflictCanDismiss(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := inlineDiffModel(t, 100, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	require.NoError(t, m.loadInlineState("reader"))
	at := diff.Anchor{Path: "sample.txt", Line: 1}
	r := diff.LineRange{Start: at, End: at}
	m.showInlineEditor(r, "")
	target := m.inline.target
	m.updateInlineInput(tea.PasteMsg{Content: "First"})
	require.NoError(t, m.writeInlineDraft(target, "First", "Other session"))
	m.updateInlineInput(tea.PasteMsg{Content: " edit"})
	require.NotEmpty(t, m.inline.err)
	m, _ = updateModel(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Nil(t, m.inline)
	m.resumeInlineDraft(target)
	require.Equal(t, "First edit", m.inline.Input.Value())
	m, _ = updateModel(t, m, inlineButtonMsg{editor: m.inline})
	require.Nil(t, m.inline)
	d, err := readInlineDraft(filepath.Join(m.draftDir, target.fileName()))
	require.NoError(t, err)
	require.Equal(t, "Other session", d.Body)
}

func TestInlineReplyStaysVisibleAsThreadsArrive(t *testing.T) {
	m := inlineDiffModel(t, 170, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	first := diff.Anchor{Path: "sample.txt", Line: 1}
	target := inlineTarget{
		key:    m.diffKey,
		lines:  diff.LineRange{Start: first, End: first},
		thread: "thread-a",
		rootID: 19,
	}
	m.resumeInlineDraft(target)
	m.updateInlineInput(tea.PasteMsg{Content: "Saved reply"})
	assertVisible := func() {
		t.Helper()
		row, geo := m.diffView.projection.EditorRow(), m.diffView.geometry()
		require.GreaterOrEqual(t, row, geo.Row)
		require.LessOrEqual(t, row+m.diffView.editorHeight, geo.Row+geo.Rows)
	}
	assertVisible()
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {loading: true}}
	m.receiveThreads(inlineThreadsMsg{
		key: m.diffKey, head: "revision-one", requestedHead: "revision-one",
		threads: []diff.Thread{
			{
				ID:       target.thread,
				Range:    target.lines,
				CanReply: true,
				RootID:   target.rootID,
				Comments: []diff.Comment{
					{Author: "reader", Body: strings.Repeat("Earlier paragraph\n\n", 15)},
				},
			},
		},
	})
	assertVisible()
	require.Equal(t, "Saved reply", m.inline.Input.Value())
}

func TestInlineThreadRefreshWhileReadingPastComposer(t *testing.T) {
	m := inlineDiffModel(t, 170, config.ThemeDark, func(req *http.Request) (*http.Response, error) {
		return githubtest.JSONResponse(req, http.StatusNotFound, "{}"), nil
	})
	line := diff.Anchor{Path: "sample.txt", Line: 1}
	m.showInlineEditor(diff.LineRange{Start: line, End: line}, "")
	m.updateInlineInput(tea.PasteMsg{Content: "In progress"})
	m.diffView.setOffset(30)
	before := m.diffView.geometry()
	require.GreaterOrEqual(t, before.Row, m.diffView.projection.EditorRow()+m.diffView.editorHeight)

	line.Old = true
	m.threadCache = map[github.PRKey]*threadCacheEntry{m.diffKey: {loading: true}}
	m.receiveThreads(inlineThreadsMsg{
		key: m.diffKey, head: "revision-one", requestedHead: "revision-one",
		threads: []diff.Thread{{
			ID: "earlier", Range: diff.LineRange{Start: line, End: line},
			Comments: []diff.Comment{{Author: "reader", Body: "Earlier observation"}},
		}},
	})
	after := m.diffView.geometry()
	require.Greater(t, after.TotalRows, before.TotalRows)
	require.Equal(t, before.TotalRows-before.Row, after.TotalRows-after.Row)
	require.Equal(t, "In progress", m.inline.Input.Value())
}
