package command

import (
	"fmt"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/gechr/clog"
	"github.com/gechr/primer/input"
	"github.com/gechr/primer/pick"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/render"
	xslices "github.com/gechr/x/slices"
)

const (
	maxSelectHeight = 50
)

// prlHuhTheme implements huh.Theme with prl's custom styling.
type prlHuhTheme struct{}

func (prlHuhTheme) Theme(isDark bool) *huh.Styles {
	t := huh.ThemeBase(isDark)

	// Remove the thick left border that ThemeBase adds.
	t.Focused.Base = lipgloss.NewStyle()
	t.Blurred.Base = lipgloss.NewStyle()

	// Header: orange bold.
	t.Focused.Title = render.StyleHeading.Bold(true)
	t.Blurred.Title = render.StyleHeading.Bold(true)
	t.Group.Title = render.StyleHeading.Bold(true)

	// Cursor: ❯ in orchid.
	t.Focused.MultiSelectSelector = render.StyleLabel.SetString("❯ ")

	// Unselected prefix: ○.
	t.Focused.UnselectedPrefix = lipgloss.NewStyle().SetString("○ ")

	// Selected prefix: ● in spring green.
	t.Focused.SelectedPrefix = render.StyleOK.SetString("● ")

	// Selected option text: spring green.
	t.Focused.SelectedOption = render.StyleOK

	return t
}

// interactiveSelect presents a multi-select UI for PR selection.
// Returns selected TableRows, or pick.ErrCanceled if user cancels.
func interactiveSelect(rows []render.TableRow, header string) ([]render.TableRow, error) {
	if len(rows) == 0 {
		return nil, nil
	}

	items := xslices.Map(rows, func(row render.TableRow) pick.Item[render.TableRow] {
		return pick.Item[render.TableRow]{
			Display:  row.Display,
			Value:    row,
			Selected: true,
		}
	})

	app.ReportStatus(clog.ProgramStateBlocked, clog.ProgramStatusKindQuestion)
	defer app.ReportStatus(clog.ProgramStateWorking, "")
	return pick.MultiSelect(header, items, prlHuhTheme{}, maxSelectHeight, true)
}

// interactiveEdit presents an edit TUI for the selected PRs with ctrl+n/ctrl+p navigation.
// Bodies are fetched lazily. Changes are only submitted on ctrl+s.
func interactiveEdit(actions *action.Runner, prs []github.PullRequest) error {
	entries := make([]input.EditorEntry, len(prs))
	for i, pr := range prs {
		entries[i] = input.EditorEntry{Label: pr.Ref(), Title: pr.Title}
	}

	app.ReportStatus(clog.ProgramStateBlocked, clog.ProgramStatusKindQuestion)
	results, submitted, err := input.Run(entries,
		input.WithEditorStyles(render.EditorStyles()),
		input.WithBodyFetch(func(index int) (string, error) {
			pr := prs[index]
			owner, repo := github.OwnerRepo(pr)
			return actions.FetchPRBody(owner, repo, pr.Number)
		}),
	)
	if err != nil {
		return err
	}
	if !submitted {
		return app.ErrCanceled
	}

	app.ReportStatus(clog.ProgramStateWorking, "")
	for i, result := range results {
		pr := prs[i]
		if !result.Changed {
			clog.Debug().
				Link("pr", pr.URL, pr.Ref()).
				Msg("No changes")
			continue
		}

		owner, repo := github.OwnerRepo(pr)
		if err := actions.UpdatePR(owner, repo, pr.Number, result.Title, result.Body); err != nil {
			return fmt.Errorf("updating %s: %w", pr.URL, err)
		}
		clog.Success().
			Link("pr", pr.URL, pr.Ref()).
			Str("title", render.TruncateTitle(result.Title)).
			Msg("Updated")
	}
	return nil
}
