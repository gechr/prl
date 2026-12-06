package render

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom/flex"
	"github.com/gechr/clog"
	"github.com/gechr/primer/table"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/x/ansi"
	xterminal "github.com/gechr/x/terminal"
)

// DotSeparator separates inline display values.
const DotSeparator = " · "

// ValueEllipsis is the Unicode ellipsis character (U+2026).
const ValueEllipsis = "…"

// Layout: terminal width thresholds and column width estimates.
const (
	compactTimeThreshold = 120 // use compact time format below this terminal width
	ColumnGap            = 2   // spaces between columns (matches internal/table defaultColumnPadding)
)

// Defaults.
const (
	maxTitleLen = 100
)

// ColumnWidthEstimate holds estimated column widths for layout decisions
// (compact mode, column hiding).
// These are rough estimates - actual truncation is handled by the grid's flex
// column support, which uses real measured widths.
//
//nolint:mnd // width estimates are inherently magic numbers
var ColumnWidthEstimate = map[string]int{
	constant.ColIndex: 3, constant.ColIdx: 3, constant.ColI: 3,
	constant.ColRef: 20, constant.ValueRepo: 15, constant.ColOwner: 25,
	constant.ColNumber: 5, constant.ColAuthor: 12, constant.ColState: 6, constant.ColLabels: 15,
	constant.ColStatus: 8, constant.ColReason: 12, constant.ColReview: 17, constant.ValueURL: 50,
	constant.ValueCreated: 14, constant.ValueUpdated: 14,
	constant.ColTitle: 30,
}

//nolint:mnd // width estimates are inherently magic numbers
var columnWidthEstimateCompact = map[string]int{
	constant.ValueCreated: 7, constant.ValueUpdated: 7,
}

// Optional columns in the order they disappear as the terminal narrows.
var collapsibleColumns = []string{constant.ValueCreated, constant.ValueUpdated, constant.ColTitle}

// TableLayout holds width-aware rendering decisions.
type TableLayout struct {
	compact bool            // use compact time format
	hidden  map[string]bool // columns to hide due to narrow terminal
}

// Type aliases for generic table types parameterized on PRRowModel.
type (
	Column   = table.Column[PRRowModel]
	TableRow = table.Row[PRRowModel]
)

// NewTableRenderer creates a table renderer for pull request row models.
func (p *Renderer) NewTableRenderer(
	cli *cli.CLI, tty bool, opts ...table.Option,
) *table.Renderer[PRRowModel] {
	return p.NewTableRendererWidth(cli, tty, xterminal.Width(os.Stdout), opts...)
}

func (p *Renderer) NewTableRendererWidth(
	cli *cli.CLI, tty bool, termWidth int, opts ...table.Option,
) *table.Renderer[PRRowModel] {
	ansiOpts := []ansi.Option{ansi.WithTerminal(tty)}
	if !tty {
		ansiOpts = append(ansiOpts, ansi.WithHyperlinkFallback(ansi.HyperlinkFallbackURL))
	}
	ctx := table.NewRenderContext(p, ansi.New(ansiOpts...))
	columns := resolveColumns(cli)
	layout := computeLayout(termWidth, columns)
	defs := p.AllColumnDefs(layout)

	var showIndex bool
	var cols []Column

	for _, colName := range columns {
		if layout.hidden[colName] {
			continue
		}
		if colName == constant.ColIndex || colName == constant.ColIdx || colName == constant.ColI {
			if !cli.IsInteractive() {
				showIndex = true
			}
			continue
		}
		if def, ok := defs[colName]; ok {
			cols = append(cols, def)
			// Inject status column after ref when not a terminal (plain text
			// substitute for the color-coded merge status).
			if colName == constant.ColRef && !tty {
				cols = append(cols, defs[constant.ColStatus])
				cols = append(cols, defs[constant.ColReason])
			}
		} else {
			clog.Warn().Str("column", colName).Msg("unknown column, ignoring")
		}
	}

	renderOpts := []table.Option{
		table.WithGridOptions(table.WithWidthMethod(p.WidthMethod())),
		// prl default: newest at top -> clib reverse=true.
		// --reverse flag means oldest at top -> clib reverse=false.
		// Non-TTY / interactive multi-select: always newest at top.
		table.WithReverse(cli.TUIMode() != "" || cli.IsInteractive() || !cli.Reverse || !tty),
		table.WithShowIndex(showIndex),
		table.WithTermWidth(termWidth),
	}
	renderOpts = append(renderOpts, opts...)

	return table.NewRenderer[PRRowModel](cols, ctx, renderOpts...)
}

// AllColumnDefs returns all available column definitions.
// Columns render from PRRowModel; enrichment (author resolution, ref text,
// merge reason) is pre-computed in BuildPRRowModels.
func (p *Renderer) AllColumnDefs(layout TableLayout) map[string]Column {
	return map[string]Column{
		constant.ColIndex: {Name: constant.ColIndex, Header: "", Render: nil},
		constant.ColIdx:   {Name: constant.ColIndex, Header: "", Render: nil},
		constant.ColI:     {Name: constant.ColIndex, Header: "", Render: nil},
		constant.ColOwner: {
			Name:   constant.ColOwner,
			Header: "OWNER",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.Owner)
			},
		},
		constant.ColRef: {
			Name:   constant.ColRef,
			Header: "PR",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				style := p.prMergeStyle(row.PR)
				display := ctx.Ansi.Hyperlink(row.URL, style.Render(row.Ref))
				return table.StyledCell(display, row.Ref)
			},
		},
		constant.ColStatus: {
			Name:   constant.ColStatus,
			Header: "STATUS",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(p.renderMergeStatus(row.PR))
			},
		},
		constant.ColReason: {
			Name:   constant.ColReason,
			Header: "REASON",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.MergeReason)
			},
		},
		constant.ColReview: {
			Name:   constant.ColReview,
			Header: "REVIEW",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.Review)
			},
		},
		constant.ValueRepo: {
			Name:   constant.ValueRepo,
			Header: "REPO",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				url := fmt.Sprintf("https://github.com/%s", row.RepoNWO)
				display := ctx.Ansi.Hyperlink(url, row.Repo)
				return table.StyledCell(display, row.Repo)
			},
		},
		constant.ColNumber: {
			Name:   constant.ColNumber,
			Header: "NUMBER",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				num := fmt.Sprintf("#%d", row.Number)
				style := p.prMergeStyle(row.PR)
				display := ctx.Ansi.Hyperlink(row.URL, style.Render(num))
				return table.SortableCell(display, num, row.Number)
			},
		},
		constant.ColTitle: {
			Name:   constant.ColTitle,
			Header: "TITLE",
			Flex:   true,
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				title := TruncateTitle(row.Title)
				if ctx.Ansi.Terminal() {
					displayTitle := p.DisplayText(title)
					if rendered := p.Theme.RenderMarkdown(displayTitle); rendered != "" {
						return table.StyledCell(rendered, title)
					}
					return table.StyledCell(displayTitle, title)
				}
				return table.TextCell(title)
			},
		},
		constant.ColLabels: {
			Name:   constant.ColLabels,
			Header: "LABELS",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(strings.Join(row.Labels, ", "))
			},
		},
		constant.ColAuthor: {
			Name:   constant.ColAuthor,
			Header: "AUTHOR",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				am := row.Author
				if !ctx.Ansi.Terminal() {
					return table.TextCell(am.Display)
				}
				style := p.AuthorStyle(am)
				display := ctx.Ansi.Hyperlink(am.URL, style.Render(am.Display))
				return table.StyledCell(display, am.Display)
			},
		},
		constant.ColState: {
			Name:   constant.ColState,
			Header: "STATE",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.State)
			},
		},
		constant.ValueCreated: {
			Name:   constant.ValueCreated,
			Header: "CREATED",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				text := p.RenderTimeAgo(row.CreatedAt, layout.compact, ctx.Ansi.Terminal())
				return table.TimeCell(text, row.CreatedAt)
			},
		},
		constant.ValueUpdated: {
			Name:   constant.ValueUpdated,
			Header: "UPDATED",
			Render: func(row PRRowModel, ctx *table.RenderContext) table.Cell {
				text := p.RenderTimeAgo(row.UpdatedAt, layout.compact, ctx.Ansi.Terminal())
				return table.TimeCell(text, row.UpdatedAt)
			},
		},
		constant.ValueURL: {
			Name:   constant.ValueURL,
			Header: "URL",
			Render: func(row PRRowModel, _ *table.RenderContext) table.Cell {
				return table.TextCell(row.URL)
			},
		},
	}
}

func (p *Renderer) RenderTimeAgo(stamp time.Time, compact, tty bool) string {
	if compact {
		return p.Theme.RenderTimeAgoCompact(stamp, tty)
	}
	return p.Theme.RenderTimeAgo(stamp, tty)
}

// WidthMethod returns the display-width measurement that matches how the
// terminal draws text.
func (p *Renderer) WidthMethod() ansi.Method {
	if p.Grapheme {
		return ansi.GraphemeWidth
	}
	return ansi.WcWidth
}

// DisplayText prepares text for display, compensating for variation-selector
// sequences only where the measurement calls for it.
func (p *Renderer) DisplayText(text string) string {
	if p.Grapheme {
		return text
	}
	return normalizeTUIDisplayText(text)
}

// DefaultColumns returns the default column names for standard mode.
func DefaultColumns() []string {
	return []string{
		constant.ColIndex,
		constant.ColTitle,
		constant.ColRef,
		constant.ValueCreated,
		constant.ValueUpdated,
	}
}

// TruncateTitle truncates a title to maxTitleLen runes, appending an ellipsis if needed.
func TruncateTitle(title string) string {
	if runes := []rune(title); len(runes) > maxTitleLen {
		return string(runes[:maxTitleLen-1]) + ValueEllipsis
	}
	return title
}

func CompactTimeAtWidth(width int) bool {
	return width > 0 && width < compactTimeThreshold
}

func EstimatedColumnWidth(name string, compact bool) int {
	if compact {
		if width, ok := columnWidthEstimateCompact[name]; ok {
			return width
		}
	}
	return ColumnWidthEstimate[name]
}

// HasTimeColumns returns true if any time column (created, updated) is present.
func HasTimeColumns(columns []string) bool {
	for _, col := range columns {
		if col == constant.ValueCreated || col == constant.ValueUpdated {
			return true
		}
	}
	return false
}

// SingleOwner returns the owner name if exactly one positive owner is specified, otherwise "".
func SingleOwner(values []string) string {
	positive, _ := cli.SplitNegated(search.FilterAllValue(values))
	if len(positive) == 1 {
		return positive[0]
	}
	return ""
}

// defaultColumnsWithAuthor returns columns with the author column added.
func defaultColumnsWithAuthor() []string {
	return []string{
		constant.ColIndex,
		constant.ColTitle,
		constant.ColRef,
		constant.ValueCreated,
		constant.ValueUpdated,
		constant.ColAuthor,
	}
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

func computeLayout(termWidth int, columns []string) TableLayout {
	if termWidth <= 0 {
		return TableLayout{}
	}
	compact := CompactTimeAtWidth(termWidth) && HasTimeColumns(columns)
	tracks := make([]flex.Track, len(columns))
	for i, name := range columns {
		tracks[i] = flex.Fixed(EstimatedColumnWidth(name, compact))
		// Zero keeps unlisted columns visible.
		tracks[i].Collapse = slices.Index(collapsibleColumns, name) + 1
	}

	// The shared table renderer measures the visible cells and truncates the title.
	hidden := make(map[string]bool)
	for i, size := range flex.Split(nil, termWidth, ColumnGap, tracks, flex.ShrinkByBasis) {
		if size == flex.Collapsed {
			hidden[columns[i]] = true
		}
	}
	return TableLayout{compact: compact, hidden: hidden}
}

// resolveColumns returns the column list for rendering.
func resolveColumns(cli *cli.CLI) []string {
	if len(cli.Columns.Values) > 0 {
		return config.NormalizeColumns(cli.Columns.Values)
	}
	if search.ShouldShowAuthor(cli) {
		return defaultColumnsWithAuthor()
	}
	return DefaultColumns()
}
