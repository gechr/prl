package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/search"
	xos "github.com/gechr/x/os"
	"github.com/gechr/x/shell"
	"github.com/gofrs/flock"
)

const inlineStateFileMode = 0o600

type inlineDraft struct {
	body, saved string // current text and the version last saved by this editor
}

type draftConflictError struct{ current string }

func (*draftConflictError) Error() string { return "draft changed in another prl session" }

// Drafts live outside the terminal resume cache: quitting an interactive
// session must leave unpublished text available on the next launch.
type storedInlineDraft struct {
	PR          github.PRKey    `json:"pr"`
	Head        string          `json:"head,omitempty"`
	Base        action.DiffBase `json:"base,omitzero"`
	PatchDigest string          `json:"patch_digest,omitempty"`
	Lines       diff.LineRange  `json:"lines"`
	Thread      string          `json:"thread,omitempty"`
	CommentID   int64           `json:"comment_id,omitempty"`
	RootID      int64           `json:"root_id,omitempty"`
	Body        string          `json:"body"`
}

func (t inlineTarget) fileName() string {
	if t.commentID != 0 {
		return search.HashString(fmt.Sprintf("%q/edit/%d", t.key, t.commentID)) + ".json"
	}
	if t.thread != "" {
		return search.HashString(fmt.Sprintf("%q/thread/%q", t.key, t.thread)) + ".json"
	}
	// Preserve existing same-side draft filenames. A unified range can start
	// on the other side at the same numeric coordinate.
	side := ""
	if t.lines.Start.Old != t.lines.End.Old {
		side = "/mixed"
	}
	if t.patchDigest != "" {
		side += fmt.Sprintf("/%q/patch/%q", t.base.Ref, t.patchDigest)
	} else if t.base != (action.DiffBase{}) {
		side += fmt.Sprintf("/%q/%q", t.base.Ref, t.base.SHA)
	}
	return search.HashString(
		fmt.Sprintf(
			"%q/%q/%q/%t/%d/%d%s",
			t.key,
			t.head,
			t.lines.End.Path,
			t.lines.End.Old,
			t.lines.Start.Line,
			t.lines.End.Line, side,
		),
	) + ".json"
}

func (m *tuiModel) loadInlineState(login string) error {
	if !m.diffConfig().ReviewCommentsEnabled() {
		return nil
	}
	dir, err := shell.StateDir()
	if err != nil {
		return err
	}
	account := strings.ToLower(login)
	if account == "" {
		account = search.HashString(github.Token())
	}
	accountDir := search.HashString(account)
	m.draftDir = filepath.Join(dir, app.Name, "drafts", accountDir)
	m.threadFoldDir = filepath.Join(dir, app.Name, "thread-folds", accountDir)
	_, err = os.Stat(m.draftDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	lock, err := lockInlineState(m.draftDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	entries, err := os.ReadDir(m.draftDir)
	if err != nil {
		return err
	}
	m.inlineDrafts = make(map[inlineTarget]inlineDraft, len(entries))
	var firstErr error
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		d, err := readInlineDraft(filepath.Join(m.draftDir, entry.Name()))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		t := inlineTarget{
			key:         d.PR,
			head:        d.Head,
			base:        d.Base,
			patchDigest: d.PatchDigest,
			lines:       d.Lines,
			thread:      d.Thread,
			rootID:      d.RootID,
			commentID:   d.CommentID,
		}
		if t.fileName() == entry.Name() && d.Body != "" {
			m.inlineDrafts[t] = inlineDraft{body: d.Body, saved: d.Body}
		}
	}
	return firstErr
}

// Compare the previous body under the lock so another running browser cannot
// overwrite newer edits or remove them when an older submission finishes.
func (m tuiModel) writeInlineDraft(t inlineTarget, previous, body string) error {
	if m.draftDir == "" {
		return nil
	}
	lock, err := lockInlineState(m.draftDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	path := filepath.Join(m.draftDir, t.fileName())
	prior, err := readInlineDraft(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if prior.Body == body {
		return nil
	}
	if prior.Body != previous {
		return &draftConflictError{current: prior.Body}
	}
	if body == "" {
		return os.Remove(path)
	}
	return storeInlineDraft(path, t, body)
}

// Validate both versions under the same lock as writers and startup readers.
func (m tuiModel) relocateInlineDraft(from, to inlineTarget, draft inlineDraft) error {
	if m.draftDir == "" {
		return nil
	}
	lock, err := lockInlineState(m.draftDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	src, dst := filepath.Join(m.draftDir, from.fileName()), filepath.Join(m.draftDir, to.fileName())
	original, err := readInlineDraft(src)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if original.Body != draft.saved {
		return &draftConflictError{current: original.Body}
	}
	_, err = os.Stat(dst)
	if err == nil {
		return errors.New("another draft exists at the selected lines")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := storeInlineDraft(dst, to, draft.body); err != nil {
		return err
	}
	if original.Body != "" {
		if err := os.Remove(src); err != nil {
			return errors.Join(err, os.Remove(dst))
		}
	}
	return nil
}

func (m *tuiModel) saveInlineInput(e *inlineComposer) error {
	body := e.draftBody()
	if body == e.saved {
		return nil
	}
	if err := m.writeInlineDraft(e.target, e.saved, body); err != nil {
		return err
	}
	e.saved = body
	return nil
}

func readInlineDraft(path string) (storedInlineDraft, error) {
	var d storedInlineDraft
	b, err := os.ReadFile(path)
	if err != nil {
		return d, err
	}
	err = json.Unmarshal(b, &d)
	return d, err
}

func lockInlineState(dir string) (*flock.Flock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, "write.lock"))
	const wait, retry = 75 * time.Millisecond, 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	locked, err := lock.TryLockContext(ctx, retry)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	if !locked {
		return nil, errors.New("another session is updating inline review state")
	}
	return lock, nil
}

func storeInlineDraft(path string, t inlineTarget, body string) error {
	data, err := json.Marshal(
		storedInlineDraft{
			PR:          t.key,
			Head:        t.head,
			Base:        t.base,
			PatchDigest: t.patchDigest,
			Lines:       t.lines,
			Thread:      t.thread,
			RootID:      t.rootID,
			CommentID:   t.commentID,
			Body:        body,
		},
	)
	if err != nil {
		return err
	}
	// Each edit is visible to other sessions immediately. As with session resume
	// state, avoid a power-loss sync on the input loop for every keystroke.
	return xos.AtomicWrite(path, data, inlineStateFileMode, xos.WithNoSync())
}
