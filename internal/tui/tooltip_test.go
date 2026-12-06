package tui //nolint:testpackage // exercises unexported internals

import (
	"strings"
	"testing"
	"time"

	"getsteep.dev/steep/reel"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github/prtest"
)

func TestListTimeTooltips(t *testing.T) {
	pr := prtest.PR(1)
	pr.CreatedAt = time.Now().Add(-23*time.Hour - 15*time.Minute)
	pr.UpdatedAt = time.Now().Add(-48 * time.Hour)
	other := prtest.PR(2)
	other.CreatedAt = time.Now().Add(-6 * 24 * time.Hour)
	other.UpdatedAt = time.Now().Add(-72 * time.Hour)
	m := listTUIModel(pr, other)
	m.width, m.height = 140, 25
	m.cli.Columns.Values = []string{constant.ColTitle, constant.ValueCreated, constant.ValueUpdated}
	m.header, m.rows, m.colWidths = m.rerender()
	h := newTUIHarness(t, m)
	updated := h.Locate(reel.Contains("2 days"))
	created := h.Locate(reel.Contains("CREATED"))
	created.Offset(0, updated.Y-created.Y).Hover()
	h.Wait("23h15m ago")
	h.Locate(reel.Contains("2 days")).Hover()
	h.Wait("2d ago")
	h.Locate(reel.Contains("3 days")).Hover()
	h.Wait("3d ago")
}

func TestTruncatedTitleTooltip(t *testing.T) {
	for _, tc := range []struct {
		name         string
		width, words int
	}{
		{"column width", 70, 13},
		{"title length limit", 160, 21},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := prtest.PR(1)
			pr.Title = "Update " + strings.Repeat("notes ", tc.words) + "appendix"
			m := listTUIModel(pr, prtest.PR(2))
			m.width, m.height, m.tty = tc.width, 25, true
			m.cli.Columns.Values = []string{constant.ColRef, constant.ColTitle}
			m.header, m.rows, m.colWidths = m.rerender()
			h := newTUIHarness(t, m)
			title := h.Locate(reel.Contains("Update"))
			h.AssertNot("appendix")
			title.Hover().Wait("appendix")
		})
	}
}
