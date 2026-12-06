package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/kong"
	"github.com/charmbracelet/colorprofile"
	cansi "github.com/charmbracelet/x/ansi"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clive"
	"github.com/gechr/clive/notify"
	"github.com/gechr/clive/updater/brew"
	"github.com/gechr/clog"
	cspinner "github.com/gechr/clog/fx/spinner"
	"github.com/gechr/conductor"
	kongcli "github.com/gechr/conductor/cli/kong"
	"github.com/gechr/primer/pick"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/desktop"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/plugin"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/vcs"
	xansi "github.com/gechr/x/ansi"
	xslices "github.com/gechr/x/slices"
	"github.com/gechr/x/terminal"
)

var spinnerStyles = map[string]spinnerStyle{
	config.SpinnerDots: {
		glyphs:   []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
		interval: 80 * time.Millisecond, //nolint:mnd // spinner tick rate
	},
	config.SpinnerStars: {
		glyphs:   []string{"·", "✢", "✳", "✶", "✻", "✽"},
		interval: 150 * time.Millisecond, //nolint:mnd // spinner tick rate
	},
}

var noResults = "\n  " + render.StyleDraft.Bold(true).Render("[no results]")

// command is the kong root: the flags plus the entry point.
type command struct {
	cli.CLI
}

// Run implements the kong entry point: conductor dispatches here after
// completion preflight, parsing, standard-flag application and the passive
// update check.
func (r *command) Run(rt *conductor.Runtime) error {
	c := &r.CLI
	p := render.NewWithTheme(c.Theme)
	if c.Version {
		return run(c, rt, p)
	}
	app.ReportStatus(clog.ProgramStateWorking, "")
	err := run(c, rt, p)
	state := app.CompletedState(err)
	app.ReportStatus(state, "")
	if state == clog.ProgramStateIdle {
		return app.ErrCanceled
	}
	return err
}

type spinner struct {
	frames   []string
	interval time.Duration
}

// spinnerStyle defines the raw glyphs and tick rate for a spinner style.
type spinnerStyle struct {
	glyphs   []string
	interval time.Duration
}

func main() {
	application := conductor.New(conductor.App{
		Name:        app.Name,
		Description: "Search, filter, display, and act on GitHub pull requests",
		Module:      "github.com/gechr/prl",
		HelpShort:   "Short help",
		HelpLong:    "Long help",
		Updater: brew.New(
			clive.Info{Module: "github.com/gechr/prl"},
			brew.WithFormula("prl"),
			brew.WithTap("gechr/tap"),
		),
		NotifyOptions: []notify.Option{notify.WithOutdatedHintCommand("prl +update")},
		ConfigureLog:  configureClog,
	})

	cfg, err := config.Load()
	if err != nil {
		clog.Fatal().Err(err).Msg("Failed to load config")
	}
	mode, _ := config.ParseIconMode(cfg.Icons)
	render.UseIcons(render.IconsFor(render.ResolveIconMode(mode)))

	root := command{Config: cfg}
	prog, err := kongcli.New(application, &root,
		// prl renders its own config-aware help, overriding conductor's
		// default help wiring.
		kongcli.WithKongOptions(kong.Help(func(options kong.HelpOptions, ctx *kong.Context) error {
			// Kong prints help before applying parsed flags to root.
			var mode string
			for _, step := range ctx.Path {
				if step.Flag != nil && step.Flag.Name == "theme" {
					mode, _ = ctx.FlagValue(step.Flag).(string)
				}
			}
			return helpPrinter(render.NewWithTheme(mode), cfg)(options, ctx)
		})),
		kongcli.WithCompletionHandler(func(shell, kind string, _ []string) {
			if completeErr := handleComplete(render.New(), shell, kind, cfg); completeErr != nil {
				clog.Error().Msg(completeErr.Error())
			}
		}),
		kongcli.WithExitCode(exitCode),
	)
	if err != nil {
		clog.Fatal().Err(err).Msg("Failed to build CLI")
	}
	code := prog.Run(os.Args[1:])
	if code != 0 {
		app.ReportStatus(clog.ProgramStateError, "")
	}
	os.Exit(code)
}

// exitCode maps prl's sentinel errors to process exit codes; the Fatal branch
// prints and exits directly, preserving the pre-conductor output.
func exitCode(err error) int {
	switch {
	case errors.Is(err, app.ErrOK), errors.Is(err, app.ErrCanceled):
		return 0
	case errors.Is(err, app.ErrFatal):
		return 1
	default:
		clog.Fatal().Err(github.WithErrorDetail(err)).Send()
	}
	return 1
}

// configureClog layers prl's voice over conductor's defaults; conductor runs
// it via App.ConfigureLog.
func configureClog() {
	clog.ApplyPreset(clog.TersePreset())
	clog.SetOmitEmpty(true)
}

func run(c *cli.CLI, rt *conductor.Runtime, prl *render.Renderer) error {
	cfg, cli := c.Config, c

	if cli.Version {
		rt.PrintVersion(false)
		return app.ErrOK
	}

	// Init mode: write default config and exit
	if cli.Init {
		return config.Init()
	}

	mode := cli.TUIMode()
	var terminalEnv []string
	if mode != "" && !cli.Dry {
		// Give only the renderer the terminal capability. Helpers and plugins
		// started during query resolution or from the TUI inherit the scrubbed environment.
		terminalEnv = os.Environ()
		if err := os.Unsetenv(cansi.ProgramResumeTokenEnv); err != nil {
			return err
		}
	}
	tty := applyColorMode(cli.Color)

	// Validate
	if vErr := cli.Validate(); vErr != nil {
		return vErr
	}

	// Track which flags were explicitly set on CLI (before Normalize applies config defaults).
	// Bool flags: true iff --flag was passed. Strings: non-empty iff --flag was passed.
	// *bool: non-nil iff --flag was passed.
	cli.StateExplicit = cli.State != ""
	cli.DraftExplicit = cli.Draft != nil
	cli.NoBotExplicit = cli.NoBot
	cli.ArchivedExplicit = cli.Archived
	cli.CIExplicit = cli.CI != ""
	cli.ReviewExplicit = cli.Review != ""

	// Normalize with config defaults
	cli.Normalize(cfg)

	// When a single owner is active, Ref() omits the owner prefix for brevity.
	github.RefSingleOwner = render.SingleOwner(cli.Owner.Values)

	// Apply output mode overrides based on action flags
	cli.ApplyOutputOverrides()

	// The browser applies its saved filters before resolving the query.
	var params *search.Params
	var err error
	if mode == "" || cli.Dry {
		params, err = search.BuildQuery(cli, cfg)
		if err != nil {
			return err
		}
	}

	// Dry run mode
	if cli.Dry {
		lipgloss.Println(buildDryRunOutput(prl, params, cli))
		return nil
	}

	// Web mode
	if cli.Web {
		return search.ExecuteWebSearch(params)
	}

	if mode != "" && !terminal.Is(os.Stdout) {
		return fmt.Errorf("%s requires a TTY", mode)
	}

	// Ensure GitHub authentication before any API calls
	if err = github.EnsureAuth(); err != nil {
		return err
	}

	// Create REST client
	clients, err := github.NewClients(cli.Debug)
	if err != nil {
		return err
	}

	// Count mode: use API total_count (single lightweight request)
	if cli.Count {
		count, cErr := search.ExecuteCount(clients.REST, params)
		if cErr != nil {
			return cErr
		}
		fmt.Println(count)
		return nil
	}

	s := buildSpinner(cfg.Spinner)
	clog.SetSpinnerDefaults(cspinner.WithFrames(s.frames...), cspinner.WithInterval(s.interval))

	// Watch mode: loop search+render with screen clear
	if cli.Watch {
		return runWatch(prl, clients, cli, cfg, tty, params, s)
	}

	// Interactive TUI browser
	if mode != "" {
		cli.SetOutput(constant.ValueTable)
		clog.SetLevel(clog.LevelFatal) // TUI manages its own notifications
		return runTui(prl, clients, cli, cfg, tty, terminalEnv, s)
	}

	// Watch mode and the TUI handle interrupts themselves.
	stopInterrupt := app.IdleOnInterrupt()
	defer stopInterrupt()

	var output string
	if err := withSpinner(tty && !cli.Debug, s, func(stopSpinner func()) error {
		var runErr error
		output, runErr = runOnce(prl, clients, cli, cfg, tty, params, stopSpinner)
		return runErr
	}); err != nil {
		return err
	}
	if output != "" {
		lipgloss.Println(output)
	}
	return nil
}

// withSpinner runs fn in a goroutine while displaying an inline spinner on a TTY.
// Returns fn's result. On non-TTY it just runs fn directly.
func withSpinner[T any](tty bool, s spinner, fn func(stop func()) T) T {
	if !tty {
		return fn(func() {})
	}

	stopReq := make(chan struct{})
	stopAck := make(chan struct{})
	done := make(chan T, 1)

	// Clear the spinner line before any clog write so output doesn't interleave.
	clog.AddHook(clog.HookBeforeWrite, func() { fmt.Print(ansiSpinnerClear) })
	defer clog.ClearHooks(clog.HookBeforeWrite)

	go func() {
		var once sync.Once
		stop := func() {
			once.Do(func() {
				stopReq <- struct{}{}
				<-stopAck
			})
		}
		done <- fn(stop)
	}()

	fmt.Print(xansi.HideCursor)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	i := 0
	for {
		select {
		case result := <-done:
			fmt.Print(ansiSpinnerClear)
			return result
		case <-stopReq:
			fmt.Print(ansiSpinnerClear)
			stopAck <- struct{}{}
			return <-done
		case <-ticker.C:
			fmt.Print("\r" + s.frames[i%len(s.frames)])
			i++
		}
	}
}

// defaultSpinnerColors returns the default spinner colors for the active
// background.
func defaultSpinnerColors() []string {
	if render.PaletteIsLight {
		return config.DefaultSpinnerColorsLight
	}
	return config.DefaultSpinnerColorsDark
}

func buildSpinner(cfg config.SpinnerConfig) spinner {
	style, ok := spinnerStyles[cfg.Style]
	if !ok {
		clog.Warn().
			Msgf("Invalid spinner '%s' defined in config - falling back to '%s'", cfg.Style, config.DefaultSpinner)
		style = spinnerStyles[config.DefaultSpinner]
	}

	colors := cfg.Colors
	if len(colors) == 0 {
		colors = defaultSpinnerColors()
	}

	frames := make([]string, len(style.glyphs))
	for i, glyph := range style.glyphs {
		c := colors[i%len(colors)]
		frames[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Render(glyph)
	}

	return spinner{frames: frames, interval: style.interval}
}

// watchInterval returns a refresh duration scaled by result count:
// fewer results refresh faster, more results refresh slower to conserve API calls.
func watchInterval(n int) time.Duration {
	d := constant.WatchMinInterval + time.Duration(n)*watchScalePer
	if d > watchMaxInterval {
		return watchMaxInterval
	}
	return github.RefreshCooldownDelay(d)
}

func watchRefreshBaseDelay(n int, override *time.Duration) time.Duration {
	d := watchInterval(n)
	if override != nil && *override > d {
		return github.RefreshCooldownDelay(*override)
	}
	return d
}

// runWatch refreshes search membership periodically and updates streamed PRs by reference.
func runWatch(
	p *render.Renderer,
	clients *github.Clients,
	opts *cli.CLI,
	cfg *config.Config,
	tty bool,
	params *search.Params,
	s spinner,
) error {
	// First fetch with spinner before entering the alternate screen.
	type fetchResult struct {
		output string
		prs    []github.PullRequest
		events event.Changes
		err    error
	}
	type validationResult struct {
		changed bool
		err     error
	}
	cache := search.NewMetadataCache()
	read := func(readCLI *cli.CLI, previous []github.PullRequest, changed event.Changes) fetchResult {
		if len(changed) == 0 {
			out, prs, err := buildOutput(p, clients, readCLI, cfg, tty, params, cache)
			return fetchResult{output: out, prs: prs, err: err}
		}
		gql, err := clients.GraphQL()
		if err != nil {
			return fetchResult{events: changed, err: err}
		}
		prs, err := search.RefreshWatchEvents(gql, readCLI, params, previous, changed, cache)
		var out string
		if err == nil && len(prs) > 0 {
			out, err = renderOutput(p, readCLI, cfg, tty, prs)
		}
		return fetchResult{output: out, prs: prs, events: changed, err: err}
	}
	initialCLI := opts
	initialFetchDeferred := shouldDeferInitialWatchEnrichment(opts, tty)
	if initialFetchDeferred {
		initialCLI = cloneCLI(opts)
		initialCLI.Quick = true
	}
	// Watch mode keeps its previous startup behaviour and can render any saved
	// result immediately while it refreshes in the background.
	cachedPRs, membershipAt, cachedErr := search.LoadResultSnapshot(opts, params, 0)
	cachedOK := !membershipAt.IsZero()
	if cachedErr != nil {
		clog.Debug().Err(cachedErr).Msg("list cache load failed")
	}

	var r fetchResult
	if cachedOK {
		out, renderErr := renderOutput(p, opts, cfg, tty, cachedPRs)
		r = fetchResult{output: out, prs: cachedPRs, err: renderErr}
	} else {
		r = withSpinner(tty && !opts.Debug, s, func(func()) fetchResult {
			return read(initialCLI, nil, nil)
		})
		if r.err == nil && !initialFetchDeferred {
			if err := search.SaveResultCache(opts, params, r.prs); err != nil {
				clog.Debug().Err(err).Msg("list cache save failed")
			}
		}
	}
	if r.err != nil {
		return r.err
	}
	if !cachedOK && r.output == "" && opts.ExitZero {
		return app.ErrFatal
	}

	fmt.Print(xansi.EnterAltScreen + xansi.HideCursor)
	cleanup := func() { fmt.Print(xansi.ShowCursor + xansi.ExitAltScreen) }
	defer cleanup()

	// Restore terminal on interrupt.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	// Re-render cached PRs on terminal resize (SIGWINCH on Unix; a no-op on
	// platforms without an equivalent, such as Windows).
	winch := make(chan os.Signal, 1)
	notifyResize(winch)
	defer signal.Stop(winch)

	results := make(chan fetchResult, 1)
	validations := make(chan validationResult, 1)
	validating := 0
	refreshFailed := false
	fetch := func(previous []github.PullRequest, changed event.Changes) {
		refreshFailed = false
		go func() { results <- read(opts, previous, changed) }()
	}
	validate := func(prs []github.PullRequest) {
		validationClient, err := clients.GraphQL()
		if err != nil {
			clog.Debug().Err(err).Msg("Head validation unavailable")
			return
		}
		validating++
		go func(prs []github.PullRequest, cache *search.MetadataCache) {
			changed, err := search.ValidateCachedHeads(validationClient, prs, cache)
			validations <- validationResult{changed: changed, err: err}
		}(append([]github.PullRequest(nil), prs...), cache)
	}

	var (
		fetching     bool
		interval     time.Duration
		lastOutput   string
		lastPRs      []github.PullRequest
		nextFetchAt  time.Time
		eventRetryAt time.Time
		spinnerTick  int
	)

	streams := event.NewStreams(cfg.Features.EventStreams, event.PullRequestEvents, clients.Events)
	defer streams.Close()
	streams.Sync(r.prs)

	// Use the first fetch result.
	lastPRs = r.prs
	if r.output != "" {
		lastOutput = r.output
	} else {
		lastOutput = noResults
	}
	interval = watchRefreshBaseDelay(len(lastPRs), opts.Interval)
	nextFetchAt = time.Now().Add(interval)
	if !cachedOK {
		membershipAt = time.Now()
	}
	if initialFetchDeferred || cachedOK {
		fetching = true
		nextFetchAt = time.Time{}
		fetch(nil, nil)
	}

	lastStatus := app.WatchStatus(fetching, validating, refreshFailed)
	app.ReportStatus(lastStatus, "")
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-sig:
			app.ReportStatus(clog.ProgramStateIdle, "")
			return nil
		case <-ticker.C:
		}

		// Check for fetch completion (non-blocking).
		select {
		case r := <-results:
			fetching = false
			refreshFailed = r.err != nil
			switch {
			case r.err != nil:
				if r.events != nil {
					eventRetryAt = streams.RetryRead(r.events, r.err)
				}
				clog.Error().Err(github.WithErrorDetail(r.err)).Msg("Refresh failed")
			case r.output != "":
				lastOutput = r.output
				lastPRs = r.prs
			case opts.ExitZero && r.events == nil:
				return app.ErrFatal
			default:
				lastOutput = noResults
				lastPRs = nil
			}
			streams.Sync(lastPRs)
			if r.events != nil && r.err == nil && search.NeedsMergeStatus(opts) {
				for _, pr := range r.prs {
					streams.FollowUpHead(pr, r.events[github.MakePRKey(pr)])
				}
			}
			if r.events == nil {
				interval = watchRefreshBaseDelay(len(lastPRs), opts.Interval)
				nextFetchAt = time.Now().Add(interval)
				if r.err == nil {
					membershipAt = time.Now()
				}
				if len(lastPRs) > 0 {
					validate(lastPRs)
				}
			}
			if r.err == nil && !membershipAt.IsZero() {
				if err := search.SaveResultCacheAt(
					opts,
					params,
					lastPRs,
					membershipAt,
				); err != nil {
					clog.Debug().Err(err).Msg("list cache save failed")
				}
			}
		case v := <-validations:
			validating--
			if v.err != nil {
				clog.Debug().Err(v.err).Msg("Head validation failed")
				break
			}
			if v.changed {
				// A targeted read may already be in flight. Keep the membership
				// check due until the loop can start it.
				nextFetchAt = time.Now()
			}
		default:
		}

		// Re-render on terminal resize.
		select {
		case <-winch:
			if len(lastPRs) > 0 {
				if out, err := renderOutput(p, opts, cfg, tty, lastPRs); err == nil && out != "" {
					lastOutput = out
				}
			}
		default:
		}

		// Repaint.
		fmt.Print(xansi.EraseEntireScreen + xansi.CursorHomePosition)
		if lastOutput != "" {
			fmt.Println(lastOutput)
		}
		if fetching && lastOutput != "" {
			frame := s.frames[spinnerTick%len(s.frames)]
			fmt.Print(xansi.CursorHomePosition + frame)
			spinnerTick++
		}

		// A due membership check takes priority. Events stay queued through
		// in-flight reads and never advance the polling deadline.
		if !fetching {
			switch {
			case !nextFetchAt.IsZero() && !time.Now().Before(nextFetchAt):
				fetching = true
				spinnerTick = 0
				fetch(nil, nil)
			case !time.Now().Before(eventRetryAt):
				if changed := streams.TakeChanges(); len(changed) > 0 {
					fetching = true
					spinnerTick = 0
					fetch(lastPRs, changed)
				}
			}
		}
		state := app.WatchStatus(fetching, validating, refreshFailed)
		if state != lastStatus {
			app.ReportStatus(state, "")
			lastStatus = state
		}
	}
}

func shouldDeferInitialWatchEnrichment(cli *cli.CLI, tty bool) bool {
	if cli == nil || !tty {
		return false
	}
	if cli.Quick || cli.OutputFormat() != config.OutputTable {
		return false
	}
	if cli.PRState() == github.StateReady || cli.CIFilter().Active() {
		return false
	}
	if len(cli.ClosedBy.Values) > 0 || len(cli.MergedBy.Values) > 0 {
		return false
	}
	return true
}

// buildOutput runs the search+filter+enrich+render pipeline and returns the
// rendered output string, the PRs (for re-rendering on resize), and any error.
func buildOutput(
	p *render.Renderer,
	clients *github.Clients,
	cli *cli.CLI,
	cfg *config.Config,
	tty bool,
	params *search.Params,
	cache *search.MetadataCache,
) (string, []github.PullRequest, error) {
	loader := search.Loader{REST: clients.REST, GraphQL: clients.GraphQL, Cache: cache}
	result, err := loader.Load(cli, params)
	if err != nil || len(result.PRs) == 0 {
		return "", nil, err
	}
	prs := result.PRs

	// Render output
	out, rErr := renderOutput(p, cli, cfg, tty, prs)
	return out, prs, rErr
}

// groupCapSuffix returns a blank-line-separated notice to append after a
// --group breakdown when the match set exceeds GitHub's 1000-result search cap,
// so a recency-biased sample is not read as exhaustive. Returns "" when the
// results fit, an explicit --limit was set, or the true total can't be read.
func groupCapSuffix(
	rest *api.RESTClient,
	cli *cli.CLI,
	params *search.Params,
	rawFetched int,
	tty bool,
) string {
	if cli.LimitExplicit || rawFetched < constant.MaxGroupResults {
		return ""
	}
	total, err := search.ExecuteCount(rest, params)
	if err != nil || total <= rawFetched {
		return ""
	}
	return constant.Newline + constant.Newline + render.GroupCapNotice(rawFetched, total, tty)
}

// renderOutput renders PRs in the requested output format.
func renderOutput(
	p *render.Renderer,
	cli *cli.CLI,
	cfg *config.Config,
	tty bool,
	prs []github.PullRequest,
) (string, error) {
	p = p.ForTerminal(tty)
	switch cli.OutputFormat() {
	case config.OutputTable:
		resolver := author.NewResolver(cfg)
		ownerFilter := render.SingleOwner(cli.Owner.Values)
		models := render.BuildPRRowModels(prs, ownerFilter, resolver)
		renderer := p.NewTableRenderer(cli, tty)
		output := renderer.Render(models).String()
		return output, nil
	case config.OutputURL:
		return render.URLs(prs), nil
	case config.OutputBullet:
		return render.Bullets(prs), nil
	case config.OutputJSON:
		return render.JSON(prs)
	case config.OutputRepo:
		return render.Repos(prs), nil
	default:
		return render.URLs(prs), nil
	}
}

// runOnce executes a single search+render cycle. It returns the output string
// to print (if any) separately from the error, so the caller can print it
// after clearing the spinner.
func runOnce(
	prl *render.Renderer,
	clients *github.Clients,
	cli *cli.CLI,
	cfg *config.Config,
	tty bool,
	params *search.Params,
	stopSpinner func(),
) (string, error) {
	prl = prl.ForTerminal(tty)

	loader := search.Loader{REST: clients.REST, GraphQL: clients.GraphQL}
	result, err := loader.Load(cli, params)
	if err != nil {
		return "", err
	}
	if len(result.PRs) == 0 {
		if cli.ExitZero && !result.Matched {
			return "", app.ErrFatal
		}
		return "", nil
	}
	prs := result.PRs

	// Group-by breakdown: bucket the fetched results locally (no extra API
	// calls) instead of rendering the usual output.
	if cli.GroupActive() {
		keys, keyErr := cli.GroupKeys()
		if keyErr != nil {
			return "", keyErr
		}
		asJSON := cli.OutputFormat() == config.OutputJSON
		groupWidth, groupHeight := 0, 0
		if tty {
			groupWidth, groupHeight = terminal.Size(os.Stdout)
		}
		out, gErr := render.Group(
			prs,
			keys,
			asJSON,
			tty,
			prl.AssignEntityColor,
			groupWidth,
			groupHeight,
			render.GroupAuthorResolver(keys, cfg),
			params,
			render.ShouldStripGroupRepoOwner(prs, cli.Owner.Values),
			prl.WidthMethod(),
		)
		if gErr != nil {
			return "", gErr
		}
		if !asJSON {
			out += groupCapSuffix(clients.REST, cli, params, result.RawFetched, tty)
		}
		return out, nil
	}

	// Render output
	var output string
	var rows []render.TableRow

	switch cli.OutputFormat() {
	case config.OutputTable:
		resolver := author.NewResolver(cfg)
		ownerFilter := render.SingleOwner(cli.Owner.Values)
		models := render.BuildPRRowModels(prs, ownerFilter, resolver)
		renderer := prl.NewTableRenderer(cli, tty)
		rt := renderer.Render(models)
		output = rt.String()
		rows = rt.Rows
	case config.OutputURL:
		output = render.URLs(prs)
	case config.OutputBullet:
		output = render.Bullets(prs)
	case config.OutputJSON:
		output, err = render.JSON(prs)
		if err != nil {
			return "", err
		}
	case config.OutputRepo:
		output = render.Repos(prs)
	default:
		output = render.URLs(prs)
	}

	if output == "" {
		return "", nil
	}

	// Clipboard copy (before interactive selection) - always copy plain URLs.
	if cli.Copy {
		urls := make([]string, len(prs))
		for i, pr := range prs {
			urls[i] = pr.URL
		}
		xslices.SortNatural(urls)
		if err := desktop.Copy(strings.Join(urls, constant.Newline)); err != nil {
			clog.Warn().Err(err).Msg("Clipboard copy failed")
		}
	}

	// Interactive selection (only for table output with action flags)
	if cli.IsInteractive() && rows != nil {
		if stopSpinner != nil {
			stopSpinner()
		}
		return "", runInteractive(cli, clients, cfg, rows)
	}

	// Non-interactive clone: --clone --yes
	if cli.Clone {
		if stopSpinner != nil {
			stopSpinner()
		}
		return "", vcs.Clone(clients, prs, cfg.VCS)
	}

	// Non-interactive actions: pass PRs directly
	if stopSpinner != nil {
		stopSpinner()
	}
	if err := runActions(cli, clients, prs); err != nil {
		return "", err
	}

	// Open in browser
	if cli.Open {
		urls := make([]string, len(prs))
		for i, pr := range prs {
			urls[i] = pr.URL
		}
		return "", desktop.OpenURL(urls...)
	}

	// Send to Slack via plugin
	if cli.Send {
		if err := plugin.SlackSend(cfg, cli.SendTo, prs); err != nil {
			return "", err
		}
	}

	if cli.HasAction() || cli.Clone || cli.Send {
		return "", nil
	}
	return output, nil
}

// runInteractive shows the multi-select prompt and dispatches to send or action runner.
func runInteractive(
	cli *cli.CLI,
	clients *github.Clients,
	cfg *config.Config,
	rows []render.TableRow,
) error {
	selected, err := interactiveSelect(rows, buildActionHeader(cli))
	if errors.Is(err, pick.ErrCanceled) {
		return app.ErrCanceled
	}
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		return app.ErrCanceled
	}

	selectedPRs := make([]github.PullRequest, len(selected))
	for i, row := range selected {
		selectedPRs[i] = row.Item.PR
	}

	// Clone repos
	if cli.Clone {
		return vcs.Clone(clients, selectedPRs, cfg.VCS)
	}

	// Run actions first (approve, merge, close, etc.)
	if err := runActions(cli, clients, selectedPRs); err != nil {
		return err
	}

	// Then send to Slack
	if cli.Send {
		return runInteractiveSend(cli, cfg, selectedPRs)
	}

	return nil
}

// runActions executes PR action flags (approve, edit, close, etc.) if any are set.
// After enabling automerge (--merge), it updates the in-memory PR structs so
// downstream consumers (e.g. --send Slack reactions) reflect the new state.
func runActions(cli *cli.CLI, clients *github.Clients, prs []github.PullRequest) error {
	if !cli.HasAction() {
		return nil
	}
	actions, err := action.RunnerFor(clients, cli)
	if err != nil {
		return err
	}
	if cli.Edit {
		return interactiveEdit(actions, prs)
	}
	if err := actions.Execute(cli, prs); err != nil {
		return err
	}
	// Reflect automerge state change so --send picks it up.
	if cli.Merge != nil {
		for i := range prs {
			prs[i].Automerge = *cli.Merge
			prs[i].AutomergeLoaded = true
		}
	}
	return nil
}

// runInteractiveSend sends selected PRs to Slack via the plugin.
func runInteractiveSend(cli *cli.CLI, cfg *config.Config, prs []github.PullRequest) error {
	return plugin.SlackSend(cfg, cli.SendTo, prs)
}

// buildActionHeader creates the interactive selection header from active action flags.
func buildActionHeader(cli *cli.CLI) string {
	var parts []string
	if cli.Approve {
		parts = append(parts, "Approve")
	}
	if cli.Clone {
		parts = append(parts, "Clone")
	}
	if cli.Close {
		parts = append(parts, "Close")
	}
	if cli.Copilot {
		parts = append(parts, "Copilot review")
	}
	if cli.Comment != "" {
		parts = append(parts, "Comment")
	}
	if cli.Edit {
		parts = append(parts, "Edit")
	}
	if cli.ForceMerge {
		parts = append(parts, "Force-merge")
	}
	if cli.MarkDraft {
		parts = append(parts, "Mark draft")
	}
	if cli.MarkReady {
		parts = append(parts, "Mark ready")
	}
	if cli.Merge != nil && *cli.Merge {
		parts = append(parts, "Merge")
	}
	if cli.Unsubscribe {
		parts = append(parts, "Unsubscribe")
	}
	if cli.Update {
		parts = append(parts, "Update")
	}
	if cli.Send {
		parts = append(parts, "Send")
	}
	if len(parts) == 0 {
		return "Select PRs:"
	}
	return strings.Join(parts, " / ") + ":"
}

// applyColorMode configures global color settings based on --color and returns
// whether stdout should be treated as a terminal for ANSI sequences.
func applyColorMode(mode clog.ColorMode) bool {
	clog.SetColorMode(mode)
	switch mode {
	case clog.ColorAlways:
		lipgloss.Writer.Profile = colorprofile.TrueColor
		return true
	case clog.ColorNever:
		lipgloss.Writer.Profile = colorprofile.NoTTY
		return false
	case clog.ColorAuto:
		return terminal.Is(os.Stdout)
	}
	return terminal.Is(os.Stdout)
}
