package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/search"
	xos "github.com/gechr/x/os"
)

// Each PR remembers its explicit fold choices. A nil bulk choice follows GitHub resolution.
type threadFolds struct {
	FoldNew   *bool           `json:"fold_new,omitempty"`
	Overrides map[string]bool `json:"overrides,omitempty"`
}

func (f threadFolds) collapsed(id string, resolved bool) bool {
	if folded, ok := f.Overrides[id]; ok {
		return folded
	}
	if f.FoldNew != nil {
		return *f.FoldNew
	}
	return resolved
}

func (f threadFolds) withFold(id string, collapsed bool) threadFolds {
	if id == "" {
		return threadFolds{FoldNew: new(collapsed)}
	}
	f.Overrides = maps.Clone(f.Overrides)
	if f.FoldNew != nil && collapsed == *f.FoldNew {
		delete(f.Overrides, id)
	} else {
		if f.Overrides == nil {
			f.Overrides = make(map[string]bool)
		}
		f.Overrides[id] = collapsed
	}
	return f
}

func (m tuiModel) threadFoldPath(key github.PRKey) string {
	return filepath.Join(m.threadFoldDir, search.HashString(strings.ToLower(string(key)))+".json")
}

func (m tuiModel) loadThreadFolds(key github.PRKey) threadFolds {
	if m.threadFoldDir != "" {
		folds, err := readThreadFolds(m.threadFoldPath(key))
		if err == nil {
			return folds
		}
		clog.Warn().Err(err).Msg("Failed to load thread folds")
	}
	return threadFolds{}
}

// Merge the individual action under the lock so concurrent sessions keep each other's choices.
func (m tuiModel) saveThreadFold(key github.PRKey, id string, collapsed bool) error {
	if m.threadFoldDir == "" {
		return nil
	}
	lock, err := lockInlineState(m.threadFoldDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	path := m.threadFoldPath(key)
	folds, err := readThreadFolds(path)
	if err != nil {
		return err
	}
	folds = folds.withFold(id, collapsed)
	data, err := json.Marshal(folds)
	if err != nil {
		return err
	}
	return xos.AtomicWrite(path, data, inlineStateFileMode, xos.WithNoSync())
}

func readThreadFolds(path string) (threadFolds, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return threadFolds{}, nil
	}
	if err != nil {
		return threadFolds{}, err
	}
	var folds threadFolds
	if err := json.Unmarshal(data, &folds); err != nil {
		clog.Warn().Err(err).Msg("Ignoring invalid thread fold state")
		return threadFolds{}, nil
	}
	return folds, nil
}
