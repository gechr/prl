package main

import (
	"time"

	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/search"
)

func (m tuiModel) viewportLines() []tuiListLine {
	lines := m.listLines()
	start := min(m.offset, len(lines))
	end := min(start+m.listViewportFor(lines), len(lines))
	return lines[start:end]
}

func (m tuiModel) refreshPolicy() *search.RefreshPolicy {
	visible := make(github.PRKeys)
	for _, line := range m.viewportLines() {
		if line.row >= 0 {
			visible[m.rowKeyAt(line.row)] = true
		}
	}
	return &search.RefreshPolicy{Now: time.Now(), Visible: visible}
}

func (m *tuiModel) invalidatePRMetadata(keys github.PRKeys) {
	m.metadataCache = m.metadataCache.CloneForRows(m.confirmed.prs, keys)
}

// saveSnapshot writes confirmed rows only. A targeted read never advances the
// membership timestamp or persists optimistic approvals that can still fail.
func (m tuiModel) saveSnapshot() {
	if m.cli == nil || m.params == nil || m.lastRefreshAt.IsZero() {
		return
	}
	if err := search.SaveResultCacheAt(
		m.cli,
		m.params,
		m.confirmed.prs,
		m.lastRefreshAt,
	); err != nil {
		clog.Debug().Err(err).Msg("list cache save failed")
	}
}
