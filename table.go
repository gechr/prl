package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom/flex"
	"github.com/gechr/clog"
	"github.com/gechr/primer/table"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/x/ansi"
	xterminal "github.com/gechr/x/terminal"
)

// tableLayout holds width-aware rendering decisions.
type tableLayout struct {
	compact bool            // use compact time format
	hidden  map[string]bool // columns to hide due to narrow terminal
}

// Type aliases for generic table types parameterized on PRRowModel.
type (
	Column   = table.Column[PRRowModel]
	TableRow = table.Row[PRRowModel]
)

// NewTableRenderer creates a table renderer for pull request row models.
func (p *prl) NewTableRenderer(
	cli *CLI, tty bool, opts ...table.Option,
) *table.Renderer[PRRowModel] {
	return p.newTableRenderer(cli, tty, xterminal.Width(os.Stdout), opts...)
}

func (p *prl) newTableRenderer(
	cli *CLI, tty bool, termWidth int, opts ...table.Option,
) *table.Renderer[PRRowModel] {
	ansiOpts := []ansi.Option{ansi.WithTerminal(tty)}
	if !tty {
		ansiOpts = append(ansiOpts, ansi.WithHyperlinkFallback(ansi.HyperlinkFallbackURL))
	}
	ctx := table.NewRenderContext(p, ansi.New(ansiOpts...))
	columns := resolveColumns(cli)
	layout := computeLayout(termWidth, columns)
	defs := p.allColumnDefs(layout)

	var showIndex bool
	var cols []Column

	for _, colName := range columns {
		if layout.hidden[colName] {
			continue
		}
		if colName == colIndex || colName == colIdx || colName == colI {
			if !cli.IsInteractive() {
				showIndex = true
			}
			continue
		}
		if def, ok := defs[colName]; ok {
			cols = append(cols, def)
			// Inject status column after ref when not a terminal (plain text
			// substitute for the color-coded merge status).
			if colName == colRef && !tty {
				cols = append(cols, defs[colStatus])
				cols = append(cols, defs[colReason])
			}
		} else {
			clog.Warn().Str("column", colName).Msg("unknown column, ignoring")
		}
	}

	renderOpts := []table.Option{
		table.WithGridOptions(table.WithWidthMethod(p.widthMethod())),
		// prl default: newest at top -> clib reverse=true.
		// --reverse flag means oldest at top -> clib reverse=false.
		// Non-TTY / interactive multi-select: always newest at top.
		table.WithReverse(cli.tuiFlag() != "" || cli.IsInteractive() || !cli.Reverse || !tty),
		table.WithShowIndex(showIndex),
		table.WithTermWidth(termWidth),
	}
	renderOpts = append(renderOpts, opts...)

	return table.NewRenderer[PRRowModel](cols, ctx, renderOpts...)
}

// allColumnDefs returns all available column definitions.
// Columns render from PRRowModel; enrichment (author resolution, ref text,
// merge reason) is pre-computed in buildPRRowModels.
func (p *prl) allColumnDefs(layout tableLayout) map[string]Column {
	return map[string]Column{
		colIndex: {Name: colIndex, Header: "", Render: nil},
		colIdx:   {Name: colIndex, Header: "", Render: nil},
		colI:     {Name: colIndex, Header: "", Render: nil},
		colOwner: {
			Name:   colOwner,
			Header: "OWNER",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.Owner)
			},
		},
		colRef: {
			Name:   colRef,
			Header: "PR",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				style := p.prMergeStyle(row.PR)
				display := ctx.Ansi.Hyperlink(row.URL, style.Render(row.Ref))
				return table.StyledCell(display, row.Ref)
			},
		},
		colStatus: {
			Name:   colStatus,
			Header: "STATUS",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(p.renderMergeStatus(row.PR))
			},
		},
		colReason: {
			Name:   colReason,
			Header: "REASON",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.MergeReason)
			},
		},
		colReview: {
			Name:   colReview,
			Header: "REVIEW",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.Review)
			},
		},
		valueRepo: {
			Name:   valueRepo,
			Header: "REPO",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				url := fmt.Sprintf("https://github.com/%s", row.RepoNWO)
				display := ctx.Ansi.Hyperlink(url, row.Repo)
				return table.StyledCell(display, row.Repo)
			},
		},
		colNumber: {
			Name:   colNumber,
			Header: "NUMBER",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				num := fmt.Sprintf("#%d", row.Number)
				style := p.prMergeStyle(row.PR)
				display := ctx.Ansi.Hyperlink(row.URL, style.Render(num))
				return table.SortableCell(display, num, row.Number)
			},
		},
		colTitle: {
			Name:   colTitle,
			Header: "TITLE",
			Flex:   true,
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				title := truncateTitle(row.Title)
				if ctx.Ansi.Terminal() {
					displayTitle := p.displayText(title)
					if rendered := p.theme.RenderMarkdown(displayTitle); rendered != "" {
						return table.StyledCell(rendered, title)
					}
					return table.StyledCell(displayTitle, title)
				}
				return table.TextCell(title)
			},
		},
		colLabels: {
			Name:   colLabels,
			Header: "LABELS",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(strings.Join(row.Labels, ", "))
			},
		},
		colAuthor: {
			Name:   colAuthor,
			Header: "AUTHOR",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				am := row.Author
				if !ctx.Ansi.Terminal() {
					return table.TextCell(am.Display)
				}
				style := p.authorStyle(am)
				display := ctx.Ansi.Hyperlink(am.URL, style.Render(am.Display))
				return table.StyledCell(display, am.Display)
			},
		},
		colState: {
			Name:   colState,
			Header: "STATE",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.State)
			},
		},
		constant.ValueCreated: {
			Name:   constant.ValueCreated,
			Header: "CREATED",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				text := p.renderTimeAgo(row.CreatedAt, layout.compact, ctx.Ansi.Terminal())
				return table.TimeCell(text, row.CreatedAt)
			},
		},
		constant.ValueUpdated: {
			Name:   constant.ValueUpdated,
			Header: "UPDATED",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				text := p.renderTimeAgo(row.UpdatedAt, layout.compact, ctx.Ansi.Terminal())
				return table.TimeCell(text, row.UpdatedAt)
			},
		},
		valueURL: {
			Name:   valueURL,
			Header: "URL",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.URL)
			},
		},
	}
}

func (p *prl) renderTimeAgo(stamp time.Time, compact, tty bool) string {
	if compact {
		return p.theme.RenderTimeAgoCompact(stamp, tty)
	}
	return p.theme.RenderTimeAgo(stamp, tty)
}

// defaultColumns returns the default column names for standard mode.
func defaultColumns() []string {
	return []string{colIndex, colTitle, colRef, constant.ValueCreated, constant.ValueUpdated}
}

// defaultColumnsWithAuthor returns columns with the author column added.
func defaultColumnsWithAuthor() []string {
	return []string{
		colIndex,
		colTitle,
		colRef,
		constant.ValueCreated,
		constant.ValueUpdated,
		colAuthor,
	}
}

// columnNames lists every name --columns and default.columns accept. It mirrors
// the keys of allColumnDefs, which TestColumnNamesMatchDefs enforces.
var columnNames = []string{
	colIndex,
	colIdx,
	colI,
	colOwner,
	colRef,
	valueRepo,
	colNumber,
	colTitle,
	colLabels,
	colAuthor,
	colState,
	colStatus,
	colReason,
	colReview,
	constant.ValueCreated,
	constant.ValueUpdated,
	valueURL,
}

// knownColumn reports whether name is a recognised column.
func knownColumn(name string) bool {
	return slices.Contains(columnNames, name)
}

// truncateTitle truncates a title to maxTitleLen runes, appending an ellipsis if needed.
func truncateTitle(title string) string {
	if runes := []rune(title); len(runes) > maxTitleLen {
		return string(runes[:maxTitleLen-1]) + valueEllipsis
	}
	return title
}

// widthMethod returns the display-width measurement that matches how the
// terminal draws text.
func (p *prl) widthMethod() ansi.Method {
	if p.grapheme {
		return ansi.GraphemeWidth
	}
	return ansi.WcWidth
}

// displayText prepares text for display, compensating for variation-selector
// sequences only where the measurement calls for it.
func (p *prl) displayText(text string) string {
	if p.grapheme {
		return text
	}
	return normalizeTUIDisplayText(text)
}

// normalizeTUIDisplayText preserves emoji presentation while compensating for
// variation-selector sequences that some TUI renderers/font combinations draw
// a cell wider than their measured width, visually eating the following space.
// It applies under wcwidth measurement only: a terminal that clusters
// graphemes already counts the emoji as two cells, so the extra space would
// show up as a real gap.
func normalizeTUIDisplayText(text string) string {
	return strings.ReplaceAll(text, "\ufe0f ", "\ufe0f  ")
}

// Estimated column widths for layout decisions (compact mode, column hiding).
// These are rough estimates - actual truncation is handled by the grid's flex
// column support, which uses real measured widths.
//
//nolint:mnd // width estimates are inherently magic numbers
var columnWidthEstimate = map[string]int{
	colIndex: 3, colIdx: 3, colI: 3,
	colRef: 20, valueRepo: 15, colOwner: 25,
	colNumber: 5, colAuthor: 12, colState: 6, colLabels: 15,
	colStatus: 8, colReason: 12, colReview: 17, valueURL: 50,
	constant.ValueCreated: 14, constant.ValueUpdated: 14,
	colTitle: 30,
}

//nolint:mnd // width estimates are inherently magic numbers
var columnWidthEstimateCompact = map[string]int{
	constant.ValueCreated: 7, constant.ValueUpdated: 7,
}

// Optional columns in the order they disappear as the terminal narrows.
var collapsibleColumns = []string{constant.ValueCreated, constant.ValueUpdated, colTitle}

func compactTimeAtWidth(width int) bool {
	return width > 0 && width < compactTimeThreshold
}

func computeLayout(termWidth int, columns []string) tableLayout {
	if termWidth <= 0 {
		return tableLayout{}
	}
	compact := compactTimeAtWidth(termWidth) && hasTimeColumns(columns)
	tracks := make([]flex.Track, len(columns))
	for i, name := range columns {
		tracks[i] = flex.Fixed(estimatedColumnWidth(name, compact))
		// Zero keeps unlisted columns visible.
		tracks[i].Collapse = slices.Index(collapsibleColumns, name) + 1
	}

	// The shared table renderer measures the visible cells and truncates the title.
	hidden := make(map[string]bool)
	for i, size := range flex.Split(nil, termWidth, columnGap, tracks, flex.ShrinkByBasis) {
		if size == flex.Collapsed {
			hidden[columns[i]] = true
		}
	}
	return tableLayout{compact: compact, hidden: hidden}
}

func estimatedColumnWidth(name string, compact bool) int {
	if compact {
		if width, ok := columnWidthEstimateCompact[name]; ok {
			return width
		}
	}
	return columnWidthEstimate[name]
}

// hasTimeColumns returns true if any time column (created, updated) is present.
func hasTimeColumns(columns []string) bool {
	for _, col := range columns {
		if col == constant.ValueCreated || col == constant.ValueUpdated {
			return true
		}
	}
	return false
}

// normalizeColumns lowercases and trims column names.
func normalizeColumns(values []string) []string {
	var cols []string
	for _, v := range values {
		col := strings.TrimSpace(strings.ToLower(v))
		if col != "" {
			cols = append(cols, col)
		}
	}
	return cols
}

// singleOwner returns the owner name if exactly one positive owner is specified, otherwise "".
func singleOwner(values []string) string {
	positive, _ := splitNegated(filterAllValue(values))
	if len(positive) == 1 {
		return positive[0]
	}
	return ""
}

// resolveColumns returns the column list for rendering.
func resolveColumns(cli *CLI) []string {
	if len(cli.Columns.Values) > 0 {
		return normalizeColumns(cli.Columns.Values)
	}
	if shouldShowAuthor(cli) {
		return defaultColumnsWithAuthor()
	}
	return defaultColumns()
}
