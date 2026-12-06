package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	clib "github.com/gechr/clib/cli/kong"
	"github.com/gechr/clog"
	"github.com/gechr/conductor"
	cli "github.com/gechr/conductor/cli/kong"
	"github.com/gechr/forge"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xfilepath "github.com/gechr/x/filepath"
	xslices "github.com/gechr/x/slices"
	xstrings "github.com/gechr/x/strings"
)

// CSVFlag is a comma-separated value flag backed by clib.
type CSVFlag = clib.CSVFlag

// formatCSV joins string values with commas.
func formatCSV(values []string) string {
	return strings.Join(values, ",")
}

var userAliases = map[string]string{
	valueCopilot: copilotReviewer,
	"me":         constant.ValueAtMe,
}

func normalizeUserAlias(value string) string {
	prefix := ""
	user := value
	if strings.HasPrefix(user, "!") || strings.HasPrefix(user, "-") {
		prefix, user = user[:1], user[1:]
	}
	if resolved, ok := userAliases[strings.ToLower(user)]; ok {
		return prefix + resolved
	}
	return value
}

// CLI represents the command-line interface.
type CLI struct {
	// Embedded flags (hidden)
	clib.CompletionFlags
	cli.SelfUpdateFlag

	// Positional
	Query []string `help:"Search term(s) to filter pull requests, or pull request URL(s) to load" arg:"" optional:""`

	// Filter flags
	Owner           CSVFlag  `help:"Limit to GitHub owner"                                        short:"O" clib:"terse='Owner',group='Filters/1'"`
	Repo            CSVFlag  `help:"Limit to specific repo(s)"                                    short:"R" clib:"terse='Repository',complete='predictor=repo,comma',group='Filters/1'"                                                                                                                                 aliases:"repository"`
	Filter          []string `help:"Search qualifier"                                             short:"f" clib:"terse='Search qualifier',group='Filters/2'"`
	Match           string   `help:"Restrict text search to field"                                          clib:"terse='Search field',complete='values=title body comments',group='Filters/2',enum='title,body,comments',highlight='t,b,c',default='title'"                                                                                               placeholder:"<field>"`
	Author          *CSVFlag `help:"Filter by author"                                             short:"a" clib:"terse='Author',complete='predictor=author',order=keep,group='Filters/3'"                                                                                                                                                                 placeholder:"<user>"`
	Commenter       CSVFlag  `help:"Filter by commenter"                                                    clib:"terse='Commenter',complete='predictor=author',group='Filters/3'"                                                                                                                                                                         placeholder:"<user>"`
	NoBot           bool     "help:\"Exclude bot authors (may return fewer than `--limit`)\"      short:\"B\" aliases:\"no-bots\"                                                                          clib:\"terse='Exclude bots',group='Filters/3'\""
	Team            CSVFlag  `help:"Filter by team authors"                                       short:"t" clib:"terse='Team',complete='predictor=team',group='Filters/3'"                                                                                                                                                                                placeholder:"<slug>"`
	Involves        CSVFlag  `help:"Filter by involvement (author, assignee, mentions, comments)" short:"I" clib:"terse='Involvement',complete='predictor=author',group='Filters/3'"                                                                                                                                                                       placeholder:"<user>"`
	ReviewRequested CSVFlag  `help:"Filter by requested reviewer"                                           clib:"terse='Requested reviewer',complete='predictor=author',group='Filters/3'"                                                                                                                             aliases:"review-requested,request" placeholder:"<user>"     name:"requested"`
	ClosedBy        CSVFlag  `help:"Filter by who closed the PR (post-fetch)"                               clib:"terse='Closed by',complete='predictor=author',group='Filters/3'"                                                                                                                                                                         placeholder:"<user>"`
	MergedBy        CSVFlag  `help:"Filter by who merged the PR (post-fetch)"                               clib:"terse='Merged by',complete='predictor=author',group='Filters/3'"                                                                                                                                                                         placeholder:"<user>"`
	ReviewedBy      CSVFlag  `help:"Filter by reviewer"                                                     clib:"terse='Reviewed by',complete='predictor=author',group='Filters/3'"                                                                                                                                                                       placeholder:"<user>"`
	CI              string   `help:"Filter by CI status (comma-separated, ! or - to exclude)"               clib:"terse='CI status',complete='values=success failure pending,comma',group='Filters/4',enum='success,failure,pending',highlight='s,f,p'"                                                                                                    placeholder:"<status>"`
	Comments        string   `help:"Filter by comment count (>5, 10..20)"                                   clib:"terse='Comment count',group='Filters/4'"                                                                                                                                                                                                 placeholder:"<range>"`
	Language        string   `help:"Filter by language"                                           short:"l" clib:"terse='Language',group='Filters/4'"                                                                                                                                                                                                      placeholder:"<lang>"`
	Review          string   `help:"Filter by review status"                                      short:"r" clib:"terse='Review status',complete='values=none required self-required approved changes-requested',group='Filters/4',enum='none,required,self-required,approved,changes-requested',highlight='n,r,s,a,c'"                                    placeholder:"<status>"`
	State           string   `help:"Filter by state"                                              short:"s" clib:"terse='State',complete='values=open closed ready merged all',group='Filters/4',enum='open,closed,ready,merged,all',highlight='o,c,r,m,a',default='open'"`
	Topic           string   `help:"Filter by repo topic"                                         short:"T" clib:"terse='Topic',complete='predictor=topic',group='Filters/4'"`
	Created         string   `help:"Filter by creation date"                                      short:"c" clib:"terse='Creation date',group='Filters/5'"                                                                                                                                                              aliases:"since"                    placeholder:"<duration>"`
	Drift           string   `help:"Filter by duration between created/updated"                             clib:"terse='Created/updated gap',group='Filters/5'"                                                                                                                                                                                           placeholder:"<duration>"`
	Updated         string   `help:"Filter by last updated date"                                  short:"u" clib:"terse='Updated date',group='Filters/5'"                                                                                                                                                                                                  placeholder:"<duration>"`
	Merged          string   `help:"Filter by merged date"                                        short:"m" clib:"terse='Merged date',group='Filters/5'"                                                                                                                                                                aliases:"merged-at"                placeholder:"<duration>"`
	Archived        bool     `help:"Include archived repos"                                                 clib:"terse='Include archived',group='Filters/6'"`
	Draft           *bool    `help:"Show only draft PRs"                                                    clib:"terse='Draft filter',group='Filters/6'"                                                                                                                                                                                                                                            negatable:""`

	// Interactive flags
	ResumeSession string         `hidden:"" help:"Restore a cached interactive session"`
	Interactive   bool           `          help:"Launch interactive TUI browser"           short:"i" clib:"terse='TUI browser',group='Interactive/0'"`
	Diff          bool           `          help:"Open matching pull requests in diff view" short:"d" clib:"terse='Open diffs',group='Interactive/0'"`
	Interval      *time.Duration "help:\"Override auto-refresh interval for the TUI or `--watch`\" clib:\"terse='Refresh interval',group='Interactive/0'\" placeholder:\"<duration>\""

	Approve      bool   `help:"Approve each PR"                                                 clib:"terse='Approve PRs',group='Interactive/1'"`
	Close        bool   `help:"Close each PR"                                                   clib:"terse='Close PRs',group='Interactive/1'"`
	Copilot      bool   `help:"Request Copilot review on each PR"                               clib:"terse='Copilot review',group='Interactive/1'"`
	DeleteBranch bool   "help:\"Delete branch after close (requires `--close`)\"                                                            clib:\"terse='Delete branch',group='Interactive/1'\""
	Comment      string `help:"Add a comment to each PR"                                        clib:"terse='Add comment',group='Interactive/1'"       placeholder:"<body>"`
	Edit         bool   `help:"Edit title and body of each PR"                                  clib:"terse='Edit PR',group='Interactive/1'"                                short:"e"`
	MarkDraft    bool   `help:"Convert each PR to draft (only targets non-draft PRs)"           clib:"terse='Convert to draft',group='Interactive/1'"`
	MarkReady    bool   `help:"Mark each PR as ready for review (only targets draft PRs)"       clib:"terse='Mark as ready',group='Interactive/1'"`
	Merge        *bool  `help:"Toggle auto-merge (squash) on each PR"                           clib:"terse='Auto-merge',group='Interactive/1'"                                       negatable:""`
	ForceMerge   bool   `help:"Poll for checks, then force-merge (requires bypass permissions)" clib:"terse='Force-merge',group='Interactive/1'"                            short:"M"`
	Unsubscribe  bool   `help:"Remove review request and unsubscribe from each PR"              clib:"terse='Unsubscribe',group='Interactive/1'"                            short:"U"`
	Update       bool   `help:"Update each PR branch from base branch"                          clib:"terse='Update branch',group='Interactive/1'"`
	Yes          bool   `help:"Skip interactive confirmation prompt"                            clib:"terse='Skip confirmation',group='Interactive/2'"                      short:"y"`

	// Action flags
	Clone bool    `help:"Clone unique repos from results (parallel)"                                      clib:"terse='Clone repos',group='Actions/1'"`
	Copy  bool    `help:"Copy output to clipboard"                                                        clib:"terse='Copy clipboard',group='Actions/1'"                                                       short:"C"`
	Count bool    `help:"Print total result count"                                                        clib:"terse='Print count',group='Actions/1'"                                                          short:"N"`
	Group CSVFlag `help:"Break down result counts by field(s) [author, repo, owner, state, draft, label]" clib:"terse='Group by',complete='values=author repo owner state draft label,comma',group='Actions/1'" short:"G" aliases:"group-by,by,breakdown" placeholder:"<field>"`
	Dry   bool    `help:"Show search query without executing"                                             clib:"terse='Dry run',group='Actions/1'"                                                              short:"n" aliases:"dry-run,dryrun"`
	Open  bool    `help:"Open each PR in browser"                                                         clib:"terse='Open in browser',group='Actions/1'"                                                      short:"P"`
	Web   bool    `help:"Open GitHub search in browser"                                                   clib:"terse='Web search',group='Actions/1'"                                                           short:"w"`

	Send   bool   `help:"Send PRs to Slack via plugin"                      clib:"terse='Send to Slack',group='Actions/2'"`
	SendTo string `help:"Override Slack recipient (#channel, @user, email)" clib:"terse='Override Slack recipient',complete='predictor=slack-recipient',group='Actions/2'" placeholder:"<recipient>"`

	// Output flags
	Watch    bool    `help:"Refresh output periodically"                                                                                  short:"W" clib:"terse='Watch mode',group='Output/0'"`
	ExitZero bool    `help:"Exit immediately when there are no results"                                                                   short:"0" clib:"terse='Exit on no match',group='Output/0'"                                                                                                                   name:"exit-0"`
	Columns  CSVFlag `help:"Table columns [index, ref, repo, owner, number, title, labels, author, state, review, created, updated, url]"           clib:"terse='Table columns',complete='predictor=columns,comma',group='Output/1'"                                                                                                 aliases:"col" placeholder:"<cols>"`
	Limit    *int    `help:"Maximum results"                                                                                              short:"L" clib:"terse='Max results',group='Output/1'"                                                                                                                                                    placeholder:"<n>"`
	Output   *string `help:"Output format"                                                                                                short:"o" clib:"terse='Output format',complete='values=url bullet table json repo',group='Output/1',enum='url,bullet,table,json,repo',highlight='u,b,t,j,r',default='table'"                             placeholder:"<fmt>"`
	Reverse  bool    `help:"Show oldest first (top)"                                                                                                clib:"terse='Reverse display order',group='Output/1'"`
	Sort     *string `help:"Sort by"                                                                                                                clib:"terse='Sort field',complete='values=name created updated',group='Output/1',enum='name,created,updated',highlight='n,c,u',default='name'"                                                 placeholder:"<field>"`

	// Miscellaneous
	Init    bool           `help:"Initialize config with defaults"            clib:"terse='Initialize config',group='Miscellaneous/0'"`
	Color   clog.ColorMode `help:"When to use color"                          clib:"terse='Color mode',group='Miscellaneous/1'"                                    default:"auto" enum:"auto,always,never"`
	Theme   string         `help:"Choose the color theme"                     clib:"terse='Color theme',complete='values=auto light dark',group='Miscellaneous/1'" default:"auto" enum:"auto,light,dark"   placeholder:"<theme>"`
	Debug   bool           `help:"Log HTTP requests to stderr"                clib:"terse='Debug mode',group='Miscellaneous/1'"`
	Quick   bool           `help:"Skip enrichment (merge status, auto-merge)" clib:"terse='Skip enrichment',group='Miscellaneous/1'"                                                                                             short:"Q"`
	Verbose bool           `help:"Enable verbose logging"                     clib:"terse='Verbose',group='Miscellaneous/1'"                                                                                                     short:"v"`
	Version bool           `help:"Print version"                              clib:"terse='Version',group='Miscellaneous/2'"                                                                                                     short:"V"`

	archivedExplicit bool `kong:"-"`
	ciExplicit       bool `kong:"-"`
	columnsExplicit  bool `kong:"-"`
	draftExplicit    bool `kong:"-"`
	limitExplicit    bool `kong:"-"`
	noBotExplicit    bool `kong:"-"`
	outputExplicit   bool `kong:"-"`
	reviewExplicit   bool `kong:"-"`
	sortExplicit     bool `kong:"-"`
	stateExplicit    bool `kong:"-"`

	// Names of the active status and time presets (tui.presets).
	preset     string `kong:"-"`
	timePreset string `kong:"-"`

	prl *prl           `kong:"-"`
	cfg *config.Config `kong:"-"`
}

// ConductorFlags implements [conductor.FlagSource].
func (c *CLI) ConductorFlags() conductor.Flags {
	return conductor.Flags{Verbose: c.Verbose, Color: c.Color}
}

// tuiFlag names the interactive browser mode requested on the command line.
func (c *CLI) tuiFlag() string {
	if c.Diff {
		return "--diff"
	}
	if c.Interactive {
		return "--interactive"
	}
	return ""
}

func (c *CLI) diffOnly() bool {
	return c != nil && c.Diff && !c.Interactive
}

func (c *CLI) validateApprovalUpdate() error {
	if c.Update && c.Approve && (c.ForceMerge || (c.Merge != nil && *c.Merge)) {
		return fmt.Errorf(
			"run --update first, then review the updated head before using --approve with --merge or --force-merge",
		)
	}
	return nil
}

// Validate checks for mutually exclusive options.
func (c *CLI) Validate() error {
	c.Review = config.NormalizeReviewFilterValue(c.Review)

	// Resolve repository URLs and filesystem paths to owner/repo.
	for i, v := range c.Repo.Values {
		value := strings.TrimLeft(v, "-!")
		prefix := v[:len(v)-len(value)]
		var owner, repo string
		var err error
		if xfilepath.LooksLikePath(value) {
			owner, repo, err = gitRemoteOwnerRepo(value)
		} else if ref, ok := forge.ParseURL(value); ok {
			if ref.Host != forge.HostGitHub {
				return fmt.Errorf("--repo URL must refer to a GitHub repository")
			}
			owner, repo = ref.Owner, ref.Name
		} else {
			if strings.Contains(value, "://") || strings.HasPrefix(value, "git@") ||
				strings.HasPrefix(value, forge.HostGitHub+"/") {
				return fmt.Errorf("invalid --repo URL")
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("invalid --repo value: %w", err)
		}
		c.Repo.Values[i] = prefix + owner + "/" + repo
	}
	for i, v := range c.Owner.Values {
		if !xfilepath.LooksLikePath(v) {
			continue
		}
		owner, _, err := gitRemoteOwnerRepo(v)
		if err != nil {
			return err
		}
		c.Owner.Values[i] = owner
	}

	if err := c.validateApprovalUpdate(); err != nil {
		return err
	}
	if c.Close && c.Approve {
		return fmt.Errorf("--close and --approve are mutually exclusive")
	}
	if c.Close && c.Merge != nil && *c.Merge {
		return fmt.Errorf("--close and --merge are mutually exclusive")
	}
	if c.Close && c.Update {
		return fmt.Errorf("--close and --update are mutually exclusive")
	}
	if c.Copilot && c.Close {
		return fmt.Errorf("--copilot and --close are mutually exclusive")
	}
	if c.MarkDraft && c.MarkReady {
		return fmt.Errorf("--mark-draft and --mark-ready are mutually exclusive")
	}
	if c.MarkDraft && c.Close {
		return fmt.Errorf("--mark-draft and --close are mutually exclusive")
	}
	if c.MarkDraft && c.Merge != nil && *c.Merge {
		return fmt.Errorf("--mark-draft and --merge are mutually exclusive")
	}
	if c.ForceMerge && c.Close {
		return fmt.Errorf("--force-merge and --close are mutually exclusive")
	}
	if c.ForceMerge && c.Merge != nil {
		return fmt.Errorf("--force-merge and --merge are mutually exclusive")
	}
	if c.ForceMerge && c.MarkDraft {
		return fmt.Errorf("--force-merge and --mark-draft are mutually exclusive")
	}
	if c.Edit && c.Yes {
		return fmt.Errorf("--edit requires interactive mode (cannot use --yes)")
	}
	if c.Edit && c.Close {
		return fmt.Errorf("--edit and --close are mutually exclusive")
	}
	if c.Edit && c.ForceMerge {
		return fmt.Errorf("--edit and --force-merge are mutually exclusive")
	}
	if c.DeleteBranch && !c.Close {
		return fmt.Errorf("--delete-branch requires --close")
	}
	if c.Clone && c.HasAction() {
		return fmt.Errorf("--clone cannot be combined with PR action flags")
	}
	if c.Unsubscribe {
		for _, requested := range c.ReviewRequested.Values {
			teamRequested := strings.TrimPrefix(requested, "team:")
			if hasNegatedValue([]string{requested}) || hasNegatedValue([]string{teamRequested}) {
				return fmt.Errorf("--unsubscribe cannot use negated --requested values")
			}
		}
	}
	sending := c.Send || c.SendTo != ""
	if sending && c.Clone {
		return fmt.Errorf("--send and --clone are mutually exclusive")
	}
	if sending && c.Open {
		return fmt.Errorf("--send and --open are mutually exclusive")
	}
	if sending && c.Web {
		return fmt.Errorf("--send and --web are mutually exclusive")
	}
	mode := c.tuiFlag()
	if mode != "" && c.HasAction() {
		return fmt.Errorf("%s cannot be combined with action flags", mode)
	}
	if mode != "" && c.Yes {
		return fmt.Errorf("%s and --yes are mutually exclusive", mode)
	}
	if mode != "" && c.Watch {
		return fmt.Errorf("%s and --watch are mutually exclusive", mode)
	}
	if mode != "" && sending {
		return fmt.Errorf("%s and --send are mutually exclusive", mode)
	}
	if mode != "" && c.Clone {
		return fmt.Errorf("%s and --clone are mutually exclusive", mode)
	}
	if mode != "" && c.Web {
		return fmt.Errorf("%s and --web are mutually exclusive", mode)
	}
	if mode != "" && c.Open {
		return fmt.Errorf("%s and --open are mutually exclusive", mode)
	}
	if mode != "" && c.Count {
		return fmt.Errorf("%s and --count are mutually exclusive", mode)
	}
	if c.Interval != nil && mode == "" && !c.Watch {
		return fmt.Errorf("--interval requires --diff, --interactive, or --watch")
	}
	if c.Interval != nil && *c.Interval <= 0 {
		return fmt.Errorf("--interval must be greater than 0")
	}
	if c.Watch && c.Count {
		return fmt.Errorf("--watch and --count are mutually exclusive")
	}
	if c.Watch && c.HasAction() {
		return fmt.Errorf("--watch cannot be combined with action flags")
	}
	if c.Watch && c.Send {
		return fmt.Errorf("--watch and --send are mutually exclusive")
	}
	if c.Watch && c.Clone {
		return fmt.Errorf("--watch and --clone are mutually exclusive")
	}
	if c.Watch && c.Open {
		return fmt.Errorf("--watch and --open are mutually exclusive")
	}
	if c.Watch && c.Web {
		return fmt.Errorf("--watch and --web are mutually exclusive")
	}

	// --count overrides --group: just print the total.
	if c.Count {
		c.Group.Values = nil
	}

	if c.GroupActive() {
		if _, err := c.GroupKeys(); err != nil {
			return err
		}
		switch {
		case mode != "":
			return fmt.Errorf("--group and %s are mutually exclusive", mode)
		case c.Watch:
			return fmt.Errorf("--group and --watch are mutually exclusive")
		case sending:
			return fmt.Errorf("--group and --send are mutually exclusive")
		case c.Clone:
			return fmt.Errorf("--group and --clone are mutually exclusive")
		case c.Open:
			return fmt.Errorf("--group and --open are mutually exclusive")
		case c.Web:
			return fmt.Errorf("--group and --web are mutually exclusive")
		case c.HasAction():
			return fmt.Errorf("--group cannot be combined with action flags")
		}
	}

	for _, f := range c.Filter {
		lower := strings.ToLower(f)
		if strings.HasPrefix(lower, "type:") || strings.HasPrefix(lower, "-type:") {
			return fmt.Errorf("--filter %q conflicts with the implicit pull request qualifier", f)
		}
	}

	// Validate limit
	if c.Limit != nil && *c.Limit <= 0 {
		return fmt.Errorf("--limit must be greater than 0")
	}

	// Validate drift
	if c.Drift != "" {
		if _, _, err := parseDrift(c.Drift); err != nil {
			return fmt.Errorf("invalid --drift value: %w", err)
		}
	}

	// Validate enum values
	if c.Output != nil {
		if _, ok := config.ParseOutputFormat(*c.Output); !ok {
			return fmt.Errorf(
				"invalid --output value %q (valid: table/t, url/u, bullet/b, json/j, repo/r)",
				*c.Output,
			)
		}
	}
	if c.Sort != nil {
		if _, ok := github.ParseSortField(*c.Sort); !ok {
			return fmt.Errorf(
				"invalid --sort value %q (valid: name/n, created/c, updated/u)",
				*c.Sort,
			)
		}
	}
	if c.State != "" {
		if _, ok := github.ParseState(c.State); !ok {
			return fmt.Errorf(
				"invalid --state value %q (valid: open/o, closed/c, ready/r, merged/m, all/a)",
				c.State,
			)
		}
	}
	if c.CI != "" {
		if _, ok := github.ParseCIFilter(c.CI); !ok {
			return fmt.Errorf(
				"invalid --ci value %q (valid: success/pass/passed/s, failure/fail/failed/f, pending/p, comma-separated, prefix with ! or - to exclude)",
				c.CI,
			)
		}
	}
	if c.Review != "" {
		switch c.Review {
		case constant.ReviewFilterNone,
			constant.ReviewFilterRequired,
			constant.ReviewFilterSelfRequired,
			constant.ReviewFilterApproved,
			constant.ReviewFilterChanges:
			// valid
		default:
			return fmt.Errorf(
				"invalid --review value %q (valid: none, required, self-required, approved, changes-requested)",
				c.Review,
			)
		}
	}
	if c.Match != "" {
		switch c.Match {
		case constant.ColTitle, constant.KeyBody, "comments":
			// valid
		default:
			return fmt.Errorf(
				"invalid --match value %q (valid: title, body, comments)",
				c.Match,
			)
		}
	}
	return nil
}

// Normalize applies post-parse normalization.
func (c *CLI) Normalize(cfg *config.Config) {
	// Normalize "any" -> "all" for author
	if c.Author != nil {
		for i, v := range c.Author.Values {
			if strings.ToLower(v) == constant.ValueAny {
				c.Author.Values[i] = constant.ValueAll
			} else {
				c.Author.Values[i] = normalizeUserAlias(v)
			}
		}
	}
	// Normalize other CSV flags
	normalizeCSV := func(values []string) []string {
		for i, v := range values {
			if strings.ToLower(v) == constant.ValueAny {
				values[i] = constant.ValueAll
			}
		}
		return values
	}
	c.Commenter.Values = normalizeCSV(c.Commenter.Values)
	c.Involves.Values = normalizeCSV(c.Involves.Values)
	c.ReviewRequested.Values = normalizeCSV(c.ReviewRequested.Values)
	c.ReviewedBy.Values = normalizeCSV(c.ReviewedBy.Values)
	for _, values := range [][]string{
		c.Commenter.Values,
		c.Involves.Values,
		c.ReviewRequested.Values,
		c.ReviewedBy.Values,
		c.ClosedBy.Values,
		c.MergedBy.Values,
	} {
		for i, value := range values {
			values[i] = normalizeUserAlias(value)
		}
	}

	// Normalize owner
	c.Owner.Values = normalizeCSV(c.Owner.Values)

	c.Comment = strings.TrimSpace(c.Comment)

	// Apply config defaults where CLI didn't set them
	if len(c.Owner.Values) == 0 && len(cfg.Default.Owners) > 0 {
		c.Owner.Values = cfg.Default.Owners
	}
	c.limitExplicit = c.Limit != nil
	if c.Limit == nil {
		// A --group breakdown defaults to the full result set (bounded by
		// GitHub's 1000-result cap), not the small table default, so the counts
		// aren't silently truncated. An explicit --limit still wins.
		if c.GroupActive() {
			limit := maxGroupResults
			c.Limit = &limit
		} else {
			c.Limit = &cfg.Default.Limit
		}
	}
	if c.Match == "" {
		c.Match = cfg.Default.Match
	}
	c.sortExplicit = c.Sort != nil
	if c.Sort == nil {
		c.Sort = &cfg.Default.Sort
	}
	// --closed-by / --merged-by imply state and sort-by-updated
	if len(c.ClosedBy.Values) > 0 && !c.stateExplicit {
		c.State = constant.ValueClosed
		clog.Debug().Msgf("--closed-by implied --state=%s", constant.ValueClosed)
	}
	if len(c.MergedBy.Values) > 0 && !c.stateExplicit {
		c.State = constant.ValueMerged
		clog.Debug().Msgf("--merged-by implied --state=%s", constant.ValueMerged)
	}
	if (len(c.ClosedBy.Values) > 0 || len(c.MergedBy.Values) > 0) && !c.sortExplicit {
		updated := constant.ValueUpdated
		c.Sort = &updated
		if len(c.ClosedBy.Values) > 0 {
			clog.Debug().Msg("--closed-by implied --sort=updated")
		} else {
			clog.Debug().Msg("--merged-by implied --sort=updated")
		}
	}
	if c.State == "" {
		c.State = cfg.Default.State
	}
	c.outputExplicit = c.Output != nil
	if c.Output == nil {
		c.Output = &cfg.Default.Output
	}

	// Author defaults
	// User-oriented filters imply --author=any (don't restrict to self)
	hasUserFilter := len(c.ReviewRequested.Values) > 0 ||
		len(c.Involves.Values) > 0 ||
		len(c.Commenter.Values) > 0 ||
		len(c.ReviewedBy.Values) > 0 ||
		len(c.ClosedBy.Values) > 0 ||
		len(c.MergedBy.Values) > 0 ||
		len(c.Team.Values) > 0 ||
		c.Unsubscribe ||
		c.Approve
	if c.Author == nil && hasUserFilter {
		c.Author = &CSVFlag{Values: []string{constant.ValueAll}}
		clog.Debug().Msg("user-oriented filter implied --author=any")
	}
	// --send is restricted to your own PRs, so default to @me rather than the
	// configured default authors when --author wasn't given explicitly.
	if c.Author == nil && (c.Send || c.SendTo != "") {
		c.Author = &CSVFlag{Values: []string{constant.ValueAtMe}}
		clog.Debug().Msg("--send implied --author=@me")
	}
	if c.Author == nil {
		c.Author = &CSVFlag{Values: cfg.Default.Authors}
	}

	// Bots: config bots=false implies --no-bot
	if !cfg.Default.Bots && !c.NoBot {
		c.NoBot = true
		clog.Debug().Msg("config bots=false implied --no-bot")
	}

	// Reverse: XOR with config default so --reverse toggles the configured direction
	c.Reverse = cfg.Default.Reverse != c.Reverse

	// Columns: --columns wins over config, and only the flag implies table
	// output when --output is not explicit - a configured column list is a
	// display preference that default.output still governs.
	c.columnsExplicit = len(c.Columns.Values) > 0
	if c.columnsExplicit {
		if !c.outputExplicit {
			c.setOutput(constant.ValueTable)
		}
	} else if len(cfg.Default.Columns) > 0 {
		c.Columns.Values = slices.Clone(cfg.Default.Columns)
	}

	// Team alias resolution
	for i, t := range c.Team.Values {
		if positive, negative := splitNegated([]string{t}); len(negative) > 0 {
			c.Team.Values[i] = "!" + cfg.ResolveTeamAlias(negative[0])
		} else {
			c.Team.Values[i] = cfg.ResolveTeamAlias(positive[0])
		}
	}
}

// HasAction returns true if any action flag is set.
func (c *CLI) HasAction() bool {
	return c.Approve || c.Close || c.Comment != "" || c.Copilot || c.Edit || c.ForceMerge ||
		c.MarkDraft ||
		c.MarkReady ||
		c.Merge != nil ||
		c.Unsubscribe ||
		c.Update
}

// IsInteractive returns true if interactive selection should be shown.
// Note: --no-merge does NOT trigger interactive mode.
func (c *CLI) IsInteractive() bool {
	if c.Yes {
		return false
	}
	return c.Approve || c.Clone || c.Close || c.Comment != "" || c.Copilot || c.Edit ||
		c.ForceMerge ||
		c.MarkDraft ||
		c.MarkReady ||
		(c.Merge != nil && *c.Merge) ||
		c.Unsubscribe ||
		c.Update ||
		c.Send
}

// setOutput sets the output format string.
func (c *CLI) setOutput(s string) {
	c.Output = &s
}

func normalizeSendToRecipient(recipient string) string {
	if recipient == "" ||
		strings.HasPrefix(recipient, "#") ||
		xstrings.ContainsAny(recipient, ",", "@") ||
		looksLikeSlackRecipientID(recipient) {
		return recipient
	}
	return "#" + recipient
}

func looksLikeSlackRecipientID(recipient string) bool {
	if len(recipient) <= 1 {
		return false
	}

	switch recipient[0] {
	case 'C', 'D', 'G', 'U', 'W':
		return true
	default:
		return false
	}
}

// OutputFormat returns the parsed output format.
func (c *CLI) OutputFormat() config.OutputFormat {
	if c.Output == nil {
		return config.OutputTable
	}
	f, ok := config.ParseOutputFormat(*c.Output)
	if !ok {
		return config.OutputTable
	}
	return f
}

// SortField returns the parsed sort field.
func (c *CLI) SortField() github.SortField {
	if c.Sort == nil {
		return github.SortName
	}
	f, ok := github.ParseSortField(*c.Sort)
	if !ok {
		return github.SortName
	}
	return f
}

// SortExplicit returns true if --sort was explicitly provided on the CLI.
func (c *CLI) SortExplicit() bool {
	return c.sortExplicit
}

// PRState returns the parsed PR state.
func (c *CLI) PRState() github.State {
	s, ok := github.ParseState(c.State)
	if !ok {
		return github.StateOpen
	}
	return s
}

// CIFilter returns the parsed CI filter.
func (c *CLI) CIFilter() github.CIFilter {
	f, _ := github.ParseCIFilter(c.CI)
	return f
}

func (c *CLI) ReviewSelfRequired() bool {
	return c.Review == constant.ReviewFilterSelfRequired
}

// LimitValue returns the effective limit value. Normalize resolves the default
// (including the raised --group default) into c.Limit before this is called.
func (c *CLI) LimitValue() int {
	if c.Limit == nil {
		if c.GroupActive() {
			// A breakdown should reflect the full result set by default, not the
			// small table default. Bounded by GitHub's 1000-result search cap.
			return maxGroupResults
		}
		return constant.DefaultLimit
	}
	return *c.Limit
}

// GroupActive reports whether a --group breakdown was requested.
func (c *CLI) GroupActive() bool {
	return len(c.Group.Values) > 0
}

// GroupKeys returns the parsed --group fields in the order given.
func (c *CLI) GroupKeys() ([]groupKey, error) {
	keys := make([]groupKey, 0, len(c.Group.Values))
	for _, v := range c.Group.Values {
		k, ok := parseGroupKey(v)
		if !ok {
			return nil, fmt.Errorf(
				"invalid --group value %q (valid: author, repo, owner, state, draft, label)",
				v,
			)
		}
		keys = append(keys, k)
	}
	return xslices.Unique(keys), nil
}

// QueryString joins positional arguments into a search query.
// A leading "-" or "!" on any term is converted to the GitHub "NOT" keyword
// because GitHub search uses "-" only for qualifier negation (e.g. -author:foo),
// not for free-text negation. Multi-word terms are quoted so the phrase is
// treated as a unit (e.g. -"foo bar" -> NOT "foo bar").
func (c *CLI) QueryString() string {
	parts := make([]string, len(c.Query))
	for i, q := range c.Query {
		if rest := strings.TrimLeft(q, "-!"); rest != "" && rest != q {
			parts[i] = "NOT " + quoteIfNeeded(rest)
		} else {
			parts[i] = quoteIfNeeded(q)
		}
	}
	return strings.Join(parts, " ")
}

// quoteIfNeeded wraps s in double quotes if it contains spaces.
func quoteIfNeeded(s string) string {
	if strings.Contains(s, " ") {
		return `"` + s + `"`
	}
	return s
}

// ApplyOutputOverrides adjusts output mode based on action flags.
func (c *CLI) ApplyOutputOverrides() {
	if c.Open {
		c.setOutput(constant.ValueURL)
	}
	if c.HasAction() || c.Clone {
		if c.IsInteractive() {
			c.setOutput(constant.ValueTable)
		} else {
			c.setOutput(constant.ValueURL)
		}
	}
	// --columns defaults to table output (re-check after overrides)
	if c.columnsExplicit && !c.outputExplicit {
		c.setOutput(constant.ValueTable)
	}

	// --send-to implies --send
	if c.SendTo != "" {
		c.SendTo = normalizeSendToRecipient(c.SendTo)
		c.Send = true
		clog.Debug().Msg("--send-to implied --send")
	}

	// --send: table for interactive selection; url for non-interactive (--yes)
	if c.Send {
		if c.IsInteractive() {
			c.setOutput(constant.ValueTable)
		} else {
			c.setOutput(constant.ValueURL)
		}
		// --send implies --no-draft unless draft was explicitly set
		if !c.draftExplicit {
			c.Draft = new(false)
			clog.Debug().Msg("--send implied --no-draft")
		}
	}
}
