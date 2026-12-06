package config

import (
	"slices"
	"strings"

	"github.com/gechr/prl/internal/constant"
)

// ColumnNames lists every name --columns and default.columns accept. It mirrors
// the keys of allColumnDefs, which TestColumnNamesMatchDefs enforces.
var ColumnNames = []string{
	constant.ColIndex,
	constant.ColIdx,
	constant.ColI,
	constant.ColOwner,
	constant.ColRef,
	constant.ValueRepo,
	constant.ColNumber,
	constant.ColTitle,
	constant.ColLabels,
	constant.ColAuthor,
	constant.ColState,
	constant.ColStatus,
	constant.ColReason,
	constant.ColReview,
	constant.ValueCreated,
	constant.ValueUpdated,
	constant.ValueURL,
}

// knownColumn reports whether name is a recognised column.
func knownColumn(name string) bool {
	return slices.Contains(ColumnNames, name)
}

// NormalizeColumns lowercases and trims column names.
func NormalizeColumns(values []string) []string {
	var cols []string
	for _, v := range values {
		col := strings.TrimSpace(strings.ToLower(v))
		if col != "" {
			cols = append(cols, col)
		}
	}
	return cols
}
