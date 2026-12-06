package main

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	cansi "github.com/charmbracelet/x/ansi"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	"github.com/gechr/primer/filter"
	"github.com/gechr/primer/key"
	"github.com/gechr/primer/layout"
	"github.com/gechr/primer/scrollbar"
	"github.com/gechr/primer/scrollwheel"
	"github.com/gechr/primer/table"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/author"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/markdown"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/prl/internal/review"
	"github.com/gechr/prl/internal/timefmt"
	xansi "github.com/gechr/x/ansi"
	"github.com/gechr/x/human"
	xslices "github.com/gechr/x/slices"
	xterminal "github.com/gechr/x/terminal"
)

const (
	tuiViewList tuiView = iota
	tuiViewDiff
	tuiViewDetail
)

const (
	tuiActionApproved tuiAction = iota
	tuiActionUnapproved
	tuiActionAutomerged
	tuiActionBranchUpdated
	tuiActionClosed
	tuiActionCommented
	tuiActionEnqueued
	tuiActionForceMerged
	tuiActionMarkedDraft
	tuiActionMarkedReady
	tuiActionMerged
	tuiActionOpened
	tuiActionReopened
	tuiActionReviewRequested
	tuiActionUnsubscribed
)

// diffHeaderMinTitle is the narrowest the title may be truncated to before the
// right-aligned status is dropped.
const diffHeaderMinTitle = 20

const detailIndent = "  "

const sortHeaderPrefix = "sort-column/"

type confirmSubmission struct {
	Input        string
	Options      map[string]string
	DeleteBranch bool // close dialog: also delete the PR's head branch
}

func (s confirmSubmission) Option(label string) string {
	if s.Options == nil {
		return ""
	}
	return s.Options[label]
}

type confirmDraftKey struct {
	action string
	url    string
}

// tuiView tracks which view is active in the interactive TUI.
type tuiView int

// tuiStyles holds all styles for the interactive TUI.
type tuiStyles struct {
	confirmNo     lg.Style
	confirmNoDim  lg.Style
	confirmYes    lg.Style
	confirmYesDim lg.Style
	cursor        lg.Style
	defaultChoice lg.Style
	diffHead      lg.Style
	helpKey       lg.Style
	helpText      lg.Style
	overlayBox    lg.Style
	selectedIndex lg.Style
	separator     lg.Style
	statusAction  lg.Style
	statusErr     lg.Style
	statusOK      lg.Style
	statusPending lg.Style
}

func newTuiStyles() tuiStyles {
	return tuiStyles{
		cursor:        render.StyleAccent.Bold(true),
		defaultChoice: render.StyleDefault.Faint(true),
		selectedIndex: render.StyleHighlight.Bold(true),
		statusOK:      render.StyleOK,
		statusErr:     render.StyleDanger,
		statusAction:  render.StyleGreen.Bold(true),
		statusPending: render.StyleAccent.Bold(true),
		helpText:      render.StyleHelp,
		helpKey:       render.StyleAccent.Bold(true),
		separator:     render.StyleAccent.Faint(true),
		diffHead:      render.StyleHeading.Bold(true),
		overlayBox: lg.NewStyle().
			Border(lg.RoundedBorder()).
			BorderForeground(render.ColorAccent).
			Padding(tuiConfirmPadY, tuiConfirmPadX),
		confirmYes: pillButtonStyle(lg.NewStyle().
			Background(render.ColorOK).
			Foreground(render.ColorBlack).
			Bold(true).
			Padding(0, 1), render.ColorOK, false),
		confirmYesDim: pillButtonStyle(lg.NewStyle().
			Foreground(render.ColorOK).
			Padding(0, 1), render.ColorOK, true),
		confirmNo: pillButtonStyle(lg.NewStyle().
			Background(render.ColorDanger).
			Foreground(render.ColorBlack).
			Bold(true).
			Padding(0, 1), render.ColorDanger, false),
		confirmNoDim: pillButtonStyle(lg.NewStyle().
			Foreground(render.ColorDanger).
			Padding(0, 1), render.ColorDanger, true),
	}
}

func (s tuiStyles) scrollPosition(position string) string {
	visible, total, _ := strings.Cut(position, "/")
	slash := s.statusOK.Faint(true).Render("/")
	return s.statusOK.Render(visible) + slash + s.statusOK.Render(total)
}

// tuiAction identifies the type of action performed on a PR.
type tuiAction int

func (a tuiAction) String() string {
	switch a {
	case tuiActionUnapproved:
		return resultUnapproved
	case tuiActionApproved:
		return resultApproved
	case tuiActionAutomerged:
		return action.ResultAutomerged
	case tuiActionBranchUpdated:
		return resultBranchUpdated
	case tuiActionClosed:
		return resultClosed
	case tuiActionCommented:
		return resultCommented
	case tuiActionEnqueued:
		return action.ResultEnqueued
	case tuiActionForceMerged:
		return resultForceMerged
	case tuiActionMarkedDraft:
		return resultMarkedDraft
	case tuiActionMarkedReady:
		return resultMarkedReady
	case tuiActionMerged:
		return action.ResultMerged
	case tuiActionOpened:
		return resultOpened
	case tuiActionReopened:
		return resultReopened
	case tuiActionReviewRequested:
		return resultReviewRequested
	case tuiActionUnsubscribed:
		return resultUnsubscribed
	default:
		return resultUnknown
	}
}

// Verb returns the imperative form of the action (e.g. "Force-merge").
func (a tuiAction) Verb() string {
	switch a {
	case tuiActionUnapproved:
		return "Unapprove"
	case tuiActionApproved:
		return "Approve"
	case tuiActionAutomerged:
		return "Automerge"
	case tuiActionBranchUpdated:
		return "Update branch"
	case tuiActionClosed:
		return "Close"
	case tuiActionCommented:
		return "Comment"
	case tuiActionEnqueued:
		return "Enqueue"
	case tuiActionForceMerged:
		return "Force-merge"
	case tuiActionMarkedDraft:
		return "Mark draft"
	case tuiActionMarkedReady:
		return "Mark ready"
	case tuiActionMerged:
		return "Merge"
	case tuiActionOpened:
		return "Open"
	case tuiActionReopened:
		return "Reopen"
	case tuiActionReviewRequested:
		return "Request review"
	case tuiActionUnsubscribed:
		return "Unsubscribe"
	default:
		return resultUnknown
	}
}

// actionMsg is sent when an async action completes.
type actionMsg struct {
	index  int
	key    github.PRKey // stable lookup after refresh
	ref    string
	url    string
	action tuiAction
	// outcome is set for approvals.
	outcome   action.ApproveOutcome
	approvals []approvalResult // includes the approval leg when a subsequent merge fails
	// navigated is true when navigation is handled at dispatch, so a
	// background completion must preserve the current view.
	navigated bool
	err       error
}

// detailFetchedMsg is sent when PR detail has been fetched.
type detailFetchedMsg struct {
	reviewStamp

	key     github.PRKey
	detail  action.PRDetail
	visited bool
	err     error
}

// diffFetchedMsg is sent when a diff has been fetched.
type diffFetchedMsg struct {
	patch            *diff.Document
	index            int
	key              github.PRKey // stable lookup after refresh
	diff             string
	headSHA          string
	base             action.DiffBase // REST comparison behind the displayed lines
	patchDigest      string          // hash of the raw PR diff, before display formatting
	visited          bool
	fetchedAt        time.Time
	requestedHeadSHA string // head known when the fetch started
	baseRef          string
	headGen          int
	updatedAt        time.Time
	err              error
}

// batchActionMsg is sent when a batch action (multi-select) completes.
type batchActionMsg struct {
	action    tuiAction
	count     int
	failed    int
	keys      []github.PRKey
	failures  []batchResult
	warnings  []batchResult              // succeeded with a follow-up, e.g. a kept branch
	actions   map[github.PRKey]tuiAction // individual merge results
	approvals []approvalResult
}

type batchResult struct {
	key github.PRKey
	ref string
	url string
	err error
}

// aiReviewMsg is sent when the AI review clone+launch completes.
type aiReviewMsg struct {
	index int
	key   github.PRKey // stable lookup after refresh
	err   error
}

// slackSentMsg is sent when a Slack send completes.
type slackSentMsg struct {
	count int
	err   error
}

// jumpTimeoutMsg fires when the digit-input window expires.
type jumpTimeoutMsg struct{ id int }

// refreshTickMsg fires when it's time to start a background refresh.
type refreshTickMsg struct{ id int }

type detailRefreshTickMsg struct {
	id  int
	key github.PRKey
}

type detailChecksRefreshedMsg struct {
	id     int
	key    github.PRKey
	checks []action.PRCheck
	err    error
}

// spinnerTickMsg fires to advance the spinner animation frame.
type spinnerTickMsg struct{ id int }

// screenCheckMsg fires periodically to probe the cursor position and detect
// external screen clears (e.g. Cmd+K in iTerm2).
type screenCheckMsg struct{}

// refreshResultMsg carries the result of a background data refresh.
type refreshResultMsg struct {
	params   *search.Params
	rows     []render.TableRow
	items    []render.PRRowModel
	err      error
	queryGen int // refresh request generation; stale completions are discarded
}

type headValidationMsg struct {
	changed  bool
	err      error
	queryGen int
}

// tuiModel is the Bubble Tea model for the interactive TUI.
//
//nolint:recvcheck // selection helpers use pointer receivers to mutate maps/fields in-place
type tuiModel struct {
	session              *tuiSession
	quitting             bool
	quitAfterActions     bool
	exitErr              error
	contentRevision      int
	resumeTimeCutoff     *time.Time
	resumeRefreshPending bool
	items                []render.PRRowModel // canonical data for rerender on resize/refresh
	rows                 []render.TableRow   // current rendered order; row.Item is the action target
	header               string
	colWidths            []int // widths and names of the rendered table columns
	sortColumns          []string
	stackSuffixWidth     int // measured with the table, including filtered and folded rows
	sortColumn           string
	sortAsc              bool
	cursor               int
	offset               int
	screen               *tuiScreen
	slide                prSlide
	view                 tuiView
	nativeDiffText       bool
	diff                 string
	patch                *diff.Document
	diffKey              github.PRKey
	diffView             *reviewViewport
	diffWordWrap         *bool
	detail               action.PRDetail
	detailLines          []string
	detailKey            github.PRKey
	detailView           *reviewViewport
	detailRefreshID      int
	detailLoading        bool
	detailAwaitKey       github.PRKey
	detailAwaitFrom      fx.Direction
	detailCache          map[github.PRKey]detailFetchedMsg
	detailInFlight       github.PRKeys
	toasts               toastStack
	completingToast      toastID
	detailToast          toastID
	diffToast            toastID
	diffOpenCount        int
	diffOpenErr          error
	refreshToast         toastID
	toastBorder          *anim.Sequence
	actions              *action.Runner
	width                int
	height               int
	styles               tuiStyles
	selected             github.PRKeys

	// Filter options overlay.
	showOptions     bool
	optionsPicker   *filterPicker
	presetMenu      presetMenuState
	showPresetHover bool // Keyboard and resize hide hover until the next pointer motion.
	collapsedStacks github.PRKeys
	// filterHidden holds rows hidden client-side because they no longer match
	// the search filters just applied via the overlay, or because an approval
	// took them out of the filter. It keeps the list responsive while the
	// authoritative refresh runs, and is rebuilt once it lands. The CI filter
	// and presets are separate: they always apply when rows are shown.
	filterHidden github.PRKeys

	// Confirmed actions retained while the search index catches up.
	pendingActions map[github.PRKey]pendingAction

	// Successful mutations awaiting a targeted read when review ends.
	changedPRs             github.PRKeys
	prChangeGen            map[github.PRKey]int
	prEventGen             map[github.PRKey]int
	changedRefreshInFlight bool

	// Optimistic approvals: sent but not yet confirmed. approvalGen bumps on
	// every begin and settlement so stale status responses are ignored.
	pendingApprovals map[github.PRKey]pendingApproval
	approvalGen      map[github.PRKey]int

	// Tracked actions sent but not yet returned (see trackAction).
	actionsInFlight int

	// Background reads tracked independently of mutations and refresh scheduling.
	readsInFlight int

	// Diff queue for sequential multi-PR review.
	diffQueue      []github.PRKey // remaining PR keys to diff through
	diffHistory    []github.PRKey // previously viewed PR keys (for going back)
	diffQueueTotal int            // total PRs in the queue (for counter display)
	diffQueuePos   int            // position of the displayed diff, including while the next PR loads
	diffLoading    bool
	diffAwaitKey   github.PRKey                    // diff the view is waiting to show
	diffAwaitFrom  fx.Direction                    // slide direction for that request
	diffCache      map[github.PRKey]diffFetchedMsg // completed foreground and prefetched diffs
	diffHeadGen    map[github.PRKey]int
	diffStatus     map[github.PRKey]reviewStamp
	diffInFlight   github.PRKeys // diff fetches not yet returned

	inline           *inlineComposer
	inlineDrafts     map[inlineTarget]inlineDraft
	inlinePosts      map[string]*inlineComposer // outstanding submissions by draft filename
	inlineDraftGen   int
	lastInlineDraft  inlineTarget
	draftDir         string
	threadFoldDir    string
	reanchorDrafts   map[github.PRKey]inlineTarget
	threadCache      map[github.PRKey]*threadCacheEntry
	resolvingThreads map[string]bool
	deletingComments map[int64]bool

	// Empty overlay dismissed (esc to dismiss, then esc again to quit).
	dismissedEmpty bool

	// Filter mode.
	filterInput textinput.Model

	// Pending digit jump (e.g. "1" waiting for second digit).
	jumpDigit int // first digit (1-9), 0 = no pending jump
	jumpID    int // timeout generation

	// Pending confirmation (e.g. close/merge).
	confirmAction           string  // "close", "merge", "diff"
	confirmPrompt           string  // prompt text for modal
	confirmSubject          string  // target description for progress (e.g. "data-team#8", "3 PRs")
	confirmURL              string  // optional URL for hyperlinking the subject in progress
	confirmCmd              tea.Cmd // command to run on confirmation
	confirmCmdFn            func(confirmSubmission) tea.Cmd
	confirmOnAccept         func(*tuiModel) // runs when the dialog is accepted
	confirmReview           *reviewConfirmation
	confirmOptionValues     []int               // initially selected value for each option row
	confirmHasInput         bool                // true when the dialog includes a text input
	confirmInputLabel       string              // label above the textarea (default: "Comment")
	confirmInputValue       string              // initial text input value
	confirmInputPlaceholder string              // empty text input hint
	confirmOptions          []filterOptionDef   // optional selectable rows shown in the dialog
	confirmReviewPR         *github.PullRequest // selected PR when the dialog is for AI review
	confirmDrafts           map[confirmDraftKey]string

	// Background auto-refresh.
	eventStreams           *event.Streams
	eventTargets           event.Targets
	eventAttachGen         int
	pendingEvents          event.Changes
	readingEvents          event.Changes
	nextEventListRead      time.Time
	eventListReadScheduled bool
	streamFailed           bool
	autoRefresh            bool
	refreshing             bool      // true while a background refresh is in-flight
	lastInteraction        time.Time // tracks last user keypress for idle-based refresh decay
	lastRefreshAt          time.Time // last accepted membership check
	confirmed              confirmedPRList
	// showRefreshStatus is true when the in-flight refresh was triggered by
	// applying options and should show an in-progress toast.
	showRefreshStatus  bool
	refreshCancellable bool    // only periodic reads may yield to targeted refreshes
	refreshID          int     // generation counter to discard stale refresh ticks
	spinner            spinner // spinner animation frames
	spinnerTick        int     // current spinner frame index
	queryGen           int     // generation counter to discard stale ticks and results
	repaintTick        bool    // toggled each heartbeat to invalidate the renderer cache
	help               *helpSheet

	// Cached GitHub login of the authenticated user (resolved lazily).
	login string

	// Retained for re-rendering the table on resize and background refresh.
	p             *render.Renderer
	cli           *cli.CLI
	cfg           *config.Config
	tty           bool
	resolver      *author.Resolver
	gql           *api.GraphQLClient
	rest          *api.RESTClient
	params        *search.Params
	metadataCache *search.MetadataCache
	initCmd       tea.Cmd
}

func (m tuiModel) Init() tea.Cmd {
	app.ReportStatus(m.programStatus())
	cmds := []tea.Cmd{m.updateToastBorder(nil)}
	if m.screen != nil {
		cmds = append(cmds, m.screen.root.Init())
	}
	if m.eventStreams != nil {
		cmds = append(cmds, m.eventStreams.Wait)
	}
	if m.initCmd != nil {
		cmds = append(cmds, m.initCmd)
	}
	if m.cfg != nil && m.cfg.TUI.ScreenRepair {
		cmds = append(cmds, m.scheduleScreenCheck())
	}
	if m.autoRefresh {
		cmds = append(
			cmds,
			scheduleRefresh(
				len(m.items),
				m.refreshID,
				time.Since(m.lastInteraction),
				m.refreshIntervalOverride(),
			),
		)
	}
	return tea.Batch(cmds...)
}

// Update runs the real update, then reconciles the dialog stack so a dialog
// set up (or cleared) anywhere opens or closes before the next View.
func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if e, ok := msg.(anim.FrameMsg); ok {
		cmd := m.slide.progress.Update(msg)
		if !m.slide.progress.Animating() {
			m.slide = prSlide{}
		}
		toastCmd := m.updateToastAnimations(e)
		return m, tea.Batch(cmd, m.diffView.updateScrollMotion(e), toastCmd)
	}
	if tick, ok := msg.(textDragTick); ok {
		tick.field.dragTick = false
		if tick.field == m.activeTextField() {
			return m, tick.field.continueDrag()
		}
		tick.field.endSelection()
		return m, nil
	}
	reader := m.activeReviewViewport()
	var painted *pointerFrame
	if s := m.screen; s != nil && s.painted != nil {
		painted = s.painted
		defer func() { s.painted = nil }()
		if painted.layer != m.pointerLayer() {
			// The page or modal under the pointer has already closed.
			return m, nil
		}
	}
	m.interruptNavigation(msg)
	if wheel, ok := msg.(tea.MouseWheelMsg); ok && m.scrollTextFieldWheel(wheel, reader) {
		return m, nil
	}
	previousState, previousKind := m.programStatus()
	var inputCmd tea.Cmd
	switch {
	case reader != nil:
		if mouse, ok := msg.(tea.MouseMsg); ok && reader.projection != nil {
			if cmd, handled := m.inlineMouse(reader, mouse); handled {
				return m, cmd
			}
			reader.projection.TrackSelection(m.screen.inputFrame(reader.root), reviewBodyID, mouse)
		}
		if _, blur := msg.(tea.BlurMsg); blur && reader.projection != nil {
			reader.projection.ClearComment()
		}
		inputCmd = reader.pointer.update(reader.root, painted, msg)
		if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == key.CtrlC {
			if copyCmd := reader.root.CopySelection(); copyCmd != nil {
				return m, tea.Batch(inputCmd, copyCmd)
			}
		}
	case m.view == tuiViewList || m.confirmUsesDialog():
		s := m.ensureScreen()
		s.listOffset = -1
		if _, pressed := msg.(tea.MouseClickMsg); pressed {
			s.listClick = listRowClick{}
		}
		inputCmd = s.pointer.update(s.root, painted, msg)
		if s.listOffset >= 0 && m.listMouseActive() {
			m.setListScrollOffset(s.listOffset)
		}
	}
	m.recordChangedPRs(msg)
	model, cmd := m.update(msg)
	tm, ok := model.(tuiModel)
	if !ok {
		return model, cmd
	}
	if done, ok := msg.(actionDoneMsg); ok && tm.quitAfterActions {
		if tm.toasts.failed(done.toast) || done.toast == 0 && tm.toasts.latest().isErr {
			tm.quitAfterActions = false
		} else if tm.actionsInFlight == 0 {
			return tm, tm.quit()
		}
	}
	cmd = tea.Batch(
		cmd, inputCmd,
		tm.syncVisibleEventStreams(msg),
		tm.refreshChangedPRs(),
		tm.refreshFromEvents(),
	)
	if tm.resumeRefreshPending && tm.view == tuiViewList && !tm.quitting {
		tm.resumeRefreshPending = false
		if !tm.refreshing {
			cmd = tea.Batch(cmd, tm.startRefresh(false))
		}
	}
	tm.syncConfirmDialog()
	if m.showOptions && !tm.showOptions && tm.screen != nil &&
		tm.screen.pointer.last.Button == tea.MouseLeft {
		tm.screen.resetRoot(tm.reviewWidthMethod())
	}
	if tm.view == tuiViewList && m.view != tuiViewList && tm.screen != nil {
		// The review viewport owned pointer movement and any button release.
		tm.screen.resetRoot(tm.reviewWidthMethod())
	}
	if reader != nil && reader != tm.activeReviewViewport() {
		reader.resetInput()
	}
	if tm.view != m.view || tm.confirmUsesDialog() {
		tm.slide = prSlide{}
	}
	if tm.presetMenu.open {
		if tm.canKeepPresetMenuOpen() {
			tm.movePresetMenu(0)
		} else {
			tm.presetMenu.open = false
		}
	}
	if !tm.listMouseActive() || tm.detailLoading || tm.diffLoading {
		tm.showPresetHover = false
	}
	state, kind := tm.programStatus()
	if state != previousState || kind != previousKind {
		app.ReportStatus(state, kind)
	}
	tm.saveSession()
	toastCmd := tm.updateToastAnimations(msg)
	return tm, tea.Batch(cmd, toastCmd)
}

func (m tuiModel) View() tea.View {
	v := m.renderViewWithDiffBanner()
	v.ReportFocus = true
	if m.session != nil && m.session.lastPosition != nil {
		v.ProgramResume = m.session.command
	}
	return v
}

func (m tuiModel) indexGap() string {
	if m.stacksEnabled() {
		return " "
	}
	return tuiNonCursorPrefix
}

func (m tuiModel) tablePrefixWidth(total int) int {
	width := tuiListPrefixWidth(total) + m.stackExtraWidth()
	return width + len(m.indexGap()) - len(tuiNonCursorPrefix)
}

func (m tuiModel) listPrefixWidth() int {
	return m.tablePrefixWidth(len(m.rows))
}

func (m tuiModel) renderTuiIndexLabel(label string, selected bool) string {
	return m.renderTuiIndexWidth(label, selected, m.listIndexWidth())
}

func (m tuiModel) renderTuiIndexWidth(label string, selected bool, width int) string {
	text := fmt.Sprintf("%-*s", width, label)
	if selected {
		return m.styles.selectedIndex.Render(text)
	}
	if m.p != nil && m.p.Theme != nil {
		return m.p.RenderDim(text)
	}
	return render.StyleDim.Render(text)
}

// isCurrentUserPR reports whether the given PR was authored by the authenticated user.
func (m tuiModel) isCurrentUserPR(pr github.PullRequest) bool {
	return m.login != "" && strings.EqualFold(pr.Author.Login, m.login)
}

func (m tuiModel) selectedConfirmOptionValue(row int) string {
	if row < 0 || row >= len(m.confirmOptions) {
		return ""
	}
	choices := m.confirmOptions[row].choices
	if len(choices) == 0 {
		return ""
	}
	idx := 0
	if row < len(m.confirmOptionValues) {
		idx = min(max(m.confirmOptionValues[row], 0), len(choices)-1)
	}
	return choices[idx].Value
}

func (m tuiModel) refreshIntervalOverride() *time.Duration {
	if m.cli == nil {
		return nil
	}
	return m.cli.Interval
}

func (m tuiModel) scheduleSpinnerTick() tea.Cmd {
	return scheduleTick(m.spinner.interval, spinnerTickMsg{id: m.queryGen})
}

func (m tuiModel) scheduleScreenCheck() tea.Cmd {
	return scheduleTick(tuiScreenCheckInt, screenCheckMsg{})
}

// applyRepaintMarker toggles the WindowTitle between two values so that
// the renderer's viewEquals check sees a changed View on every heartbeat tick.
// This forces a periodic full repaint, recovering from external screen clears
// (e.g. Cmd+K in iTerm2) that the differential renderer cannot detect.
func (m tuiModel) applyRepaintMarker(v *tea.View) {
	if m.cfg == nil || !m.cfg.TUI.ScreenRepair {
		return
	}
	if m.repaintTick {
		v.WindowTitle = " "
	}
}

// touchInteraction records that the user interacted with the TUI,
// resetting the idle decay for auto-refresh scheduling.
func (m *tuiModel) touchInteraction() { m.lastInteraction = time.Now() }

func (m tuiModel) detailHasPendingChecks() bool {
	for _, check := range m.detail.Checks {
		if check.Status != action.CIStatusCompleted {
			return true
		}
	}
	return false
}

func (m tuiModel) scheduleDetailRefresh() tea.Cmd {
	if m.view != tuiViewDetail || m.diffLoading || m.detailKey == "" ||
		!m.detailHasPendingChecks() {
		return nil
	}
	id := m.detailRefreshID
	key := m.detailKey
	return tea.Tick(github.RefreshCooldownDelay(detailCheckInterval), func(time.Time) tea.Msg {
		return detailRefreshTickMsg{id: id, key: key}
	})
}

func (m tuiModel) isStaleDetailRefresh(id int, key github.PRKey) bool {
	return id != m.detailRefreshID || key != m.detailKey || m.view != tuiViewDetail || m.diffLoading
}

func (m *tuiModel) stopDetailRefresh(clearKey bool) {
	m.dismissToast(m.detailToast)
	m.detailToast = 0
	m.detailRefreshID++
	m.detailAwaitKey, m.detailAwaitFrom = "", 0
	if clearKey {
		m.detailLoading = false
		m.detailKey = ""
	}
}

// clearDiffState ends navigation. In-flight reads can still populate the cache.
func (m *tuiModel) clearDiffState() {
	m.closeInlineEditor(true)
	m.diffQueue = nil
	m.diffHistory = nil
	m.diffQueueTotal = 0
	m.diffQueuePos = 0
	m.diffKey = ""
	m.clearDiffLoading()
}

func (m *tuiModel) startRefresh(showStatus bool) tea.Cmd {
	return m.startRefreshWithPolicy(showStatus, nil)
}

func (m *tuiModel) startRefreshWithPolicy(showStatus bool, policy *search.RefreshPolicy) tea.Cmd {
	m.refreshCancellable = false
	m.refreshing = true
	m.showRefreshStatus = showStatus
	m.spinnerTick = 0
	m.queryGen++
	m.dismissToast(m.refreshToast)
	m.refreshToast = 0
	if showStatus {
		m.refreshToast = m.setPendingToast("Filtering", "", "")
	}
	snapshot := newRefreshSnapshot(*m)
	snapshot.policy = policy
	queryGen := m.queryGen
	return tea.Batch(
		m.scheduleSpinnerTick(),
		func() tea.Msg {
			result := snapshot.run()
			result.queryGen = queryGen
			return result
		},
	)
}

func (m *tuiModel) startHeadValidation(items []render.PRRowModel) tea.Cmd {
	if m.gql == nil || m.metadataCache == nil || len(items) == 0 {
		return nil
	}

	prs := prItems(items)
	queryGen := m.queryGen
	gql := m.gql
	cache := m.metadataCache
	return m.trackRead(func() tea.Msg {
		changed, err := search.ValidateCachedHeads(gql, prs, cache)
		return headValidationMsg{changed: changed, err: err, queryGen: queryGen}
	})
}

func (m *tuiModel) invalidateRefresh() { m.refreshID++ }

// rescheduleRefresh invalidates older refresh ticks and schedules a new one.
func (m *tuiModel) rescheduleRefresh() tea.Cmd {
	if m.autoRefresh {
		m.invalidateRefresh()
		return scheduleRefresh(
			len(m.items),
			m.refreshID,
			time.Since(m.lastInteraction),
			m.refreshIntervalOverride(),
		)
	}
	return nil
}

func (m *tuiModel) refreshOrReschedule() tea.Cmd {
	if len(m.changedPRs) > 0 || m.changedRefreshInFlight || m.actionsInFlight > 0 {
		return m.rescheduleRefresh()
	}
	if !m.autoRefresh {
		return nil
	}
	if m.refreshing {
		return nil
	}
	if time.Since(
		m.lastRefreshAt,
	) >= refreshDelay(
		len(m.items),
		time.Since(m.lastInteraction),
		m.refreshIntervalOverride(),
	) {
		m.invalidateRefresh()
		return m.startPeriodicRefresh()
	}
	return m.rescheduleRefresh()
}

func (m *tuiModel) exitDetailView() tea.Cmd {
	m.stopDetailRefresh(true)
	m.view = tuiViewList
	return m.refreshOrReschedule()
}

func (m *tuiModel) exitDiffView() tea.Cmd {
	if m.cli.DiffOnly() {
		m.clearDiffLoading()
		if m.actionsInFlight > 0 {
			m.quitAfterActions = true
			return nil
		}
		return m.quit()
	}
	m.clearDiffState()
	m.view = tuiViewList
	return m.refreshOrReschedule()
}

func (m tuiModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if done, ok := msg.(readDoneMsg); ok {
		m.readsInFlight = max(m.readsInFlight-1, 0)
		if done.msg == nil {
			return m, nil
		}
		return m.update(done.msg)
	}
	if done, ok := msg.(actionDoneMsg); ok {
		m.actionsInFlight = max(m.actionsInFlight-1, 0)
		if done.msg == nil {
			m.dismissToast(done.toast)
			return m, nil
		}
		m.completingToast = done.toast
		model, cmd := m.update(done.msg)
		if updated, ok := model.(tuiModel); ok && updated.completingToast != 0 {
			updated.dismissToast(updated.completingToast)
			updated.completingToast = 0
			model = updated
		}
		return model, cmd
	}
	switch msg.(type) {
	case tea.KeyReleaseMsg:
		// A key released after dismissing a modal must not activate a list action.
		return m, nil
	case tea.KeyPressMsg, tea.WindowSizeMsg:
		m.showPresetHover = false
	}
	if m.inline != nil && m.view == tuiViewDiff && !m.confirmUsesDialog() && m.help == nil {
		switch msg.(type) {
		case tea.KeyPressMsg, tea.PasteMsg:
			cmd := m.updateInlineInput(msg)
			return m, cmd
		}
	}
	if keyMsg, ok := msg.(tea.KeyMsg); ok &&
		(keyMsg.String() == key.CtrlC || keyMsg.String() == key.CtrlD) &&
		!m.filterInput.Focused() {
		return m, m.quit()
	}

	if keypress, ok := msg.(tea.KeyPressMsg); ok && m.help != nil {
		return m.updateHelp(keypress), nil
	}

	// Handle filter options overlay keys.
	if key, ok := msg.(tea.KeyMsg); ok && m.showOptions {
		return m.updateOptionsOverlay(key)
	}
	if key, ok := msg.(tea.KeyMsg); ok && m.presetMenu.open {
		m.touchInteraction()
		return m.updatePresetMenuKey(key)
	}

	switch msg := msg.(type) {
	case tea.EnvMsg:
		if !m.quitting && m.session == nil && msg.Getenv(cansi.ProgramResumeTokenEnv) != "" {
			if root, err := sessionRoot(); err == nil {
				if m.cli.ResumeSession == "" {
					pruneSessions(root)
				}
				m.session = newTUISession(root, os.Args[1:], m.cli.ResumeSession)
			}
		}
		return m, nil

	case bloom.CopyMsg:
		if msg.Err != nil {
			cmd := tuiFlashMessage(
				&m,
				"System clipboard unavailable (sent to terminal clipboard)",
				true,
			)
			return m, cmd
		}
		return m, nil

	case tea.WindowSizeMsg:
		m.applyWindowSize(msg.Width, msg.Height)
		return m, nil

	case tea.BackgroundColorMsg:
		s := m.ensureScreen()
		s.bg = msg.Color
		s.root.SetColors(s.fg, s.bg)
		return m, nil

	case tea.ForegroundColorMsg:
		s := m.ensureScreen()
		s.fg = msg.Color
		s.root.SetColors(s.fg, s.bg)
		return m, nil

	case tea.ModeReportMsg:
		return m.applyModeReport(msg), nil

	case tea.MouseClickMsg:
		m.touchInteraction()
		if m.help != nil {
			return m, nil
		}
		if m.showOptions {
			return m.clickFilterOptions(msg)
		}
		if m.confirmUsesDialog() {
			return m.updateConfirmDialog(msg)
		}
		if m.presetMenu.open {
			return m.updatePresetMenuClick(msg)
		}
		if msg.Button == tea.MouseLeft {
			if binding, ok := m.footerKeyAt(msg.X, msg.Y); ok {
				return m.update(key.Replay(binding))
			}
		}
		if msg.Button == tea.MouseLeft && m.canOpenPresetMenu(msg.Y) {
			switch m.screen.hitID(msg.X, msg.Y) {
			case filterTagsID:
				m.openOptions()
				return m, nil
			case timePresetID:
				m.openFilterPresetMenu(true)
				return m, nil
			case prPresetID:
				m.openPresetMenu()
				return m, nil
			}
		}
		if m.view == tuiViewList && msg.Button == tea.MouseLeft {
			id := m.screen.hitID(msg.X, msg.Y)
			if slot, ok := strings.CutPrefix(string(id), sortHeaderPrefix); ok {
				_, col, _ := strings.Cut(slot, "/")
				return m.toggleSort(col)
			}
			m.applyListClick(m.screen.listClick)
		}
		return m, nil

	case tea.MouseMotionMsg:
		if msg.Button != tea.MouseNone {
			m.touchInteraction()
		}
		m.showPresetHover = true
		if m.presetMenu.open {
			if idx, ok := m.presetMenuIndex(m.screen.hitID(msg.X, msg.Y)); ok {
				m.presetMenu.cursor = idx
			}
		}
		return m, nil

	case tea.MouseReleaseMsg:
		m.touchInteraction()
		if m.view == tuiViewList {
			click := m.screen.listClick
			m.screen.listClick = listRowClick{}
			if click.open && m.listMouseActive() && !m.detailLoading && !m.diffLoading {
				cmd := m.applyListClick(click)
				return m, cmd
			}
		}
		if m.confirmUsesDialog() && !m.confirmHasInput {
			return m.updateConfirmDialog(msg)
		}
		return m, nil

	case scrollwheel.Msg[wheelTarget]:
		m.touchInteraction()
		m.applyWheelScroll(msg.Target, msg.Delta)
		return m, nil

	case actionMsg:
		// Settle first: the row may already have left the list, and a failed
		// merge may still have submitted its approval successfully.
		var settleCmd tea.Cmd
		if len(msg.approvals) > 0 {
			settleCmd = m.settleApprovals(msg.approvals)
		} else if msg.action == tuiActionApproved {
			settleCmd = m.settleApprovals([]approvalResult{
				{key: msg.key, outcome: msg.outcome, err: msg.err},
			})
		}
		if errors.Is(msg.err, action.ErrReviewChanged) {
			flash := m.actionFlash(msg)
			if m.view == tuiViewDiff && m.diffKey == msg.key {
				return m, tea.Batch(flash, settleCmd, m.refreshOpenReview())
			}
			return m, tea.Batch(flash, settleCmd)
		}
		if msg.action == tuiActionApproved || msg.action == tuiActionUnapproved {
			if msg.navigated || m.resolveIndex(msg.key, msg.index) < 0 {
				return m, tea.Batch(m.approvalFlash(msg), settleCmd)
			}
		}
		model, cmd := m.handleActionResult(msg)
		return model, tea.Batch(cmd, settleCmd)

	case batchActionMsg:
		var settleCmd tea.Cmd
		if len(msg.approvals) > 0 {
			settleCmd = m.settleApprovals(msg.approvals)
		}
		for _, key := range msg.keys {
			action := msg.action
			if result, ok := msg.actions[key]; ok {
				action = result
			}
			m.applyActionState(key, action)
		}
		m.resyncCursorAndOffset()
		m.selected = make(github.PRKeys)
		status := fmt.Sprintf("%d/%d", msg.count-msg.failed, msg.count)
		if msg.failed > 0 || len(msg.warnings) > 0 {
			m.showInfo(renderBatchFailurePrompt(msg))
		}
		if msg.failed > 0 {
			return m, tea.Batch(settleCmd, flashResult(
				&m,
				msg.action.String(),
				status+" ("+fmt.Sprintf("%d failed", msg.failed)+")",
				"",
				true,
			))
		}
		return m, tea.Batch(
			settleCmd,
			flashResult(&m, msg.action.String(), status+" PRs", "", false),
		)

	case toastExpiredMsg:
		m.dismissToast(toastID(msg))
		return m, nil

	case inlineEditMsg:
		cmd := m.toggleInlineEdit(msg)
		return m, cmd
	case deleteCommentRequest:
		m.confirmDeleteComment(msg)
		return m, nil
	case deleteCommentResult:
		cmd := m.finishDeleteComment(msg)
		return m, cmd
	case threadResolutionRequest:
		cmd := m.setThreadResolution(msg)
		return m, cmd
	case threadResolutionResult:
		cmd := m.finishThreadResolution(msg)
		return m, cmd
	case inlinePostedMsg:
		cmd := m.finishInlinePost(msg)
		return m, cmd
	case inlineThreadsMsg:
		cmd := m.receiveThreads(msg)
		return m, cmd
	case inlinePasteMsg:
		if m.inline == msg.editor && !m.inline.sending {
			cmd := m.updateInlineInput(msg.msg)
			return m, cmd
		}
		return m, nil
	case inlineFoldMsg:
		if m.view == tuiViewDiff && m.diffKey == msg.key && !m.confirmUsesDialog() &&
			m.help == nil {
			previous := m.diffView
			cmd := m.toggleThreadFold(msg.thread)
			if previous != m.diffView {
				// Keep the pointer over the rebuilt header until the mouse moves.
				m.diffView.root = previous.root
			}
			return m, cmd
		}
		return m, nil
	case inlineReplyMsg:
		if m.view == tuiViewDiff && m.diffKey == msg.key && !m.confirmUsesDialog() {
			cmd := m.showInlineEditor(diff.LineRange{}, msg.thread)
			return m, cmd
		}
		return m, nil
	case inlineButtonMsg:
		if m.inline != msg.editor || m.inline.sending || m.confirmUsesDialog() || m.help != nil {
			return m, nil
		}
		if msg.post {
			cmd := m.postInlineComment()
			return m, cmd
		}
		cmd := m.dismissInlineEditor(false)
		return m, cmd
	case diffFetchedMsg:
		return m.handleDiffFetched(msg)

	case prStatusMsg:
		m.applyPRStatus(msg)
		if m.view == tuiViewDiff && msg.key == m.diffKey && !m.diffLoading && msg.err == nil {
			cmd := m.refreshCachedDiff(msg.key)
			return m, cmd
		}
		return m, nil

	case detailFetchedMsg:
		cmd := m.handleDetailFetched(msg)
		return m, cmd

	case detailRefreshTickMsg:
		if m.isStaleDetailRefresh(msg.id, msg.key) {
			return m, nil
		}
		pr := m.prForKey(msg.key)
		if pr == nil || pr.NodeID == "" {
			return m, nil
		}
		actions := m.actions
		key := msg.key
		id := msg.id
		nodeID := pr.NodeID
		cmd := m.trackRead(func() tea.Msg {
			checks, err := actions.FetchChecksGraphQL(nodeID)
			return detailChecksRefreshedMsg{id: id, key: key, checks: checks, err: err}
		})
		return m, cmd

	case detailChecksRefreshedMsg:
		if m.isStaleDetailRefresh(msg.id, msg.key) {
			return m, nil
		}
		if msg.err != nil {
			clog.Debug().
				Err(msg.err).
				Str("detail_key", string(msg.key)).
				Msg("Detail check refresh failed")
			return m, m.scheduleDetailRefresh()
		}
		m.detail.Checks = msg.checks
		if cached, ok := m.detailCache[msg.key]; ok {
			cached.detail.Checks = msg.checks
			m.detailCache[msg.key] = cached
		}
		m.contentRevision++
		m.detailLines = m.renderDetailContent()
		m.syncDetailView()
		return m, m.scheduleDetailRefresh()

	case aiReviewMsg:
		if msg.err != nil {
			return m, flashResult(&m, "AI review failed:", fmt.Sprintf("%v", msg.err), "", true)
		}
		idx := m.resolveIndex(msg.key, msg.index)
		if idx < 0 {
			return m, nil
		}
		pr := m.rows[idx].Item.PR
		return m, flashResult(
			&m,
			"AI review launched",
			pr.Ref(),
			pr.URL,
			false,
		)

	case slackSentMsg:
		if msg.err != nil {
			return m, flashResult(&m, "Slack failed:", fmt.Sprintf("%v", msg.err), "", true)
		}
		status := human.Pluralize(msg.count, "PR", "PRs")
		return m, flashResult(&m, "Slacked", status, "", false)

	case jumpTimeoutMsg:
		if msg.id == m.jumpID && m.jumpDigit > 0 {
			visible := m.jumpIndices()
			target := m.jumpDigit - 1
			if target >= 0 && target < len(visible) {
				m.cursor = visible[target]
				m.offset = m.scrolledOffset()
			}
			m.jumpDigit = 0
		}
		return m, nil

	case screenCheckMsg:
		if m.cfg == nil || !m.cfg.TUI.ScreenRepair {
			return m, nil
		}
		return m, tea.Batch(tea.Raw(xansi.RequestExtendedCursorPosition), m.scheduleScreenCheck())

	case tea.CursorPositionMsg:
		if m.cfg == nil || !m.cfg.TUI.ScreenRepair {
			return m, nil
		}
		// After an external screen clear (e.g. Cmd+K in iTerm2) the cursor
		// ends up on the first row, which should never happen in a full-screen
		// alt-screen view. Toggle repaintTick to invalidate viewEquals and
		// sequence a ClearScreen (erases the renderer's internal screen state)
		// followed by another cursor probe. On the second probe the scr is
		// already erased and the toggled view forces a full repaint.
		if msg.Y == 0 && m.height > 1 {
			m.touchInteraction()
			m.repaintTick = !m.repaintTick
			return m, tea.Sequence(tea.ClearScreen, tea.Raw(xansi.RequestExtendedCursorPosition))
		}
		return m, nil

	case eventListReadTickMsg:
		m.eventListReadScheduled = false
		return m, nil

	case event.ChangesMsg:
		cmd := m.queueReviewEvents()
		return m, tea.Batch(cmd, m.eventStreams.Wait)

	case event.FailureMsg:
		m.streamFailed = true
		if m.autoRefresh {
			return m, m.eventStreams.Wait
		}
		return m, tea.Batch(m.eventStreams.Wait, tuiFlashMessage(&m,
			"Event stream unavailable for a PR (press R for periodic refresh)", true))

	case changedPRsMsg:
		cmd := m.applyChangedPRs(msg)
		return m, tea.Batch(cmd, m.refreshOpenReview())

	case tea.FocusMsg:
		m.touchInteraction()
		if m.view == tuiViewList {
			return m, m.refreshOrReschedule()
		}
		cmd := m.refreshThreads()
		return m, cmd

	case refreshTickMsg:
		if !m.autoRefresh || m.view != tuiViewList || msg.id != m.refreshID || m.refreshing {
			return m, nil
		}
		if len(m.changedPRs) > 0 || m.changedRefreshInFlight {
			return m, m.rescheduleRefresh()
		}
		return m, m.startPeriodicRefresh()

	case spinnerTickMsg:
		if !m.refreshing || msg.id != m.queryGen {
			return m, nil
		}
		m.spinnerTick++
		return m, m.scheduleSpinnerTick()

	case refreshResultMsg:
		if msg.queryGen != m.queryGen {
			return m, nil
		}
		m.refreshing = false
		m.showRefreshStatus = false
		m.dismissToast(m.refreshToast)
		m.refreshToast = 0
		if msg.err != nil {
			return m, tea.Batch(
				tuiFlashMessage(&m, "Refresh failed: "+msg.err.Error(), true),
				m.rescheduleRefresh(),
			)
		}
		m.lastRefreshAt = time.Now()
		m.resumeTimeCutoff = nil
		m.dismissedEmpty = false
		// Saved here, once the result is accepted as current, so writes stay
		// in order and a superseded refresh never overwrites a newer one.
		// Fresh results are authoritative; drop the optimistic client-side
		// filtering, except for approvals still in flight, before recomputing
		// cursor/offset against the new rows.
		// Render with the current stack/sort settings; a refresh may have
		// captured settings from before the options menu was applied.
		if msg.params != nil {
			m.params = msg.params
		}
		m.replaceListItems(msg.items)
		m.applyPendingActions()
		m.saveSnapshot()
		m.applyPendingApprovals()
		header, rows, widths := m.rerender()
		m = m.mergeRefresh(rows)
		m.header, m.colWidths = header, widths
		return m, tea.Batch(
			m.rescheduleRefresh(),
			m.startHeadValidation(msg.items),
			m.refreshOpenReview(),
		)

	case headValidationMsg:
		if msg.queryGen != m.queryGen {
			return m, nil
		}
		if msg.err != nil {
			clog.Debug().Err(msg.err).Msg("Head validation failed")
			return m, nil
		}
		if msg.changed && !m.refreshing && m.view == tuiViewList {
			m.invalidateRefresh()
			return m, m.startRefresh(false)
		}
		return m, nil

	case tea.PasteMsg:
		m.touchInteraction()
		if m.help != nil || m.showOptions || m.presetMenu.open {
			return m, nil
		}
		return m.doPaste(msg)

	case tea.KeyMsg:
		m.touchInteraction()
		if m.confirmUsesDialog() {
			return m.updateConfirmDialog(msg)
		}
		switch m.view {
		case tuiViewDiff:
			return m.updateDiffView(msg)
		case tuiViewDetail:
			return m.updateDetailView(msg)
		case tuiViewList:
			return m.updateListView(msg)
		}
	}

	return m, nil
}

// handleActionResult reports a finished single-PR action and moves the view
// on: to the next queued diff, back to the list, or by refreshing the detail.
func (m tuiModel) handleActionResult(msg actionMsg) (tea.Model, tea.Cmd) {
	idx := m.resolveIndex(msg.key, msg.index)
	if msg.ref == "" {
		msg.ref = string(msg.key)
		if idx >= 0 {
			pr := m.rows[idx].Item.PR
			msg.ref, msg.url = pr.Ref(), pr.URL
		}
	}
	// HintError: action succeeded but has a follow-up hint for the user.
	hint, isHint := errors.AsType[*action.HintError](msg.err)
	// BranchKeptError: the PR closed, but its branch is still there.
	kept, isKept := errors.AsType[*action.BranchKeptError](msg.err)
	if isHint || isKept {
		msg.err = nil // treat as success
	}
	if idx >= 0 && msg.err == nil {
		m.applyActionState(msg.key, msg.action)
		m.resyncCursorAndOffset()
	}
	flashCmd := m.actionFlash(msg)
	if kept != nil {
		flashCmd = flashResult(&m, msg.action.String(), msg.ref+", "+kept.Detail(), "", true)
	}
	if hint != nil {
		cmd := render.StyleAccent.Bold(true).Render(hint.Hint)
		m.showInfo("To also mute notifications, run:\n\n" + cmd)
	}
	if idx < 0 {
		return m, flashCmd // PR no longer in list (removed by refresh)
	}
	if m.cli.DiffOnly() && (msg.err != nil || hint != nil || kept != nil) {
		return m, flashCmd
	}
	// A completed action may belong to a PR the user has already navigated away from.
	if m.view == tuiViewDiff && !m.diffLoading && m.diffKey == msg.key {
		nextCmd := m.advanceOrExitDiff()
		return m, tea.Batch(flashCmd, nextCmd)
	}
	if msg.err == nil && m.view == tuiViewDetail && m.detailKey == msg.key {
		return m, tea.Batch(flashCmd, m.refetchDetail())
	}
	return m, flashCmd
}

// actionFlash shows the result of an action.
func (m *tuiModel) actionFlash(msg actionMsg) tea.Cmd {
	if msg.action == tuiActionApproved || msg.action == tuiActionUnapproved {
		return m.approvalFlash(msg)
	}
	if msg.err != nil {
		detail := fmt.Sprint(github.WithErrorDetail(msg.err))
		if msg.action == tuiActionClosed && msg.ref != "" {
			return flashResult(m, "Close failed:", msg.ref+": "+detail, "", true)
		}
		return flashResult(
			m,
			msg.action.String()+" failed:",
			detail,
			"",
			true,
		)
	}
	return flashResult(m, msg.action.String(), msg.ref, msg.url, false)
}

// applyDetailMergeStatus replaces list enrichment for a single PR with the
// uncapped status fetched specifically for its detail view.
func (m *tuiModel) applyDetailMergeStatus(key github.PRKey, status *github.MergeStatus) {
	if status == nil {
		return
	}

	m.updateConfirmed(key, func(pr *github.PullRequest) { pr.MergeStatus = *status })
	m.rerenderList()
}

func (m tuiModel) doPaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if m.confirmUsesDialog() {
		return m.updateConfirmDialog(msg)
	}
	if m.filterInput.Focused() {
		prev := m.filterInput.Value()
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(msg)
		if m.filterInput.Value() != prev {
			if vis := m.visibleIndices(); len(vis) > 0 {
				m.cursor = vis[0]
			}
			m.offset = 0
		}
		return m, cmd
	}
	return m, nil
}

func (m tuiModel) updateListView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Handle filter input mode.
	if m.filterInput.Focused() {
		switch msg.String() {
		case key.Enter:
			m.filterInput.Blur()
			m.offset = m.scrolledOffset()
			return m, nil
		case key.Esc, key.CtrlC, key.CtrlD:
			m.filterInput.SetValue("")
			m.filterInput.Blur()
			m.resyncCursorAndOffset()
			return m, nil
		case key.Up, key.Down:
			dir := 1
			if msg.String() == key.Up {
				dir = -1
			}
			if next, ok := m.nextVisible(dir); ok {
				m.cursor = next
				m.offset = m.scrolledOffset()
			}
			return m, nil
		default:
			prev := m.filterInput.Value()
			var cmd tea.Cmd
			m.filterInput, cmd = m.filterInput.Update(msg)
			if m.filterInput.Value() == prev {
				return m, cmd
			}
			if vis := m.visibleIndices(); len(vis) > 0 {
				m.cursor = vis[0]
			}
			m.offset = 0
			return m, cmd
		}
	}

	// Freeze interactions while a view is loading in the background.
	if m.detailLoading || m.diffLoading {
		switch msg.String() {
		case key.Esc, tuiKeybindQuit:
			return m, m.quit()
		default:
			return m, nil
		}
	}

	if stack := m.cursorStackKey(); stack != "" {
		switch msg.String() {
		case key.Left, tuiKeybindVimLeft:
			if !m.collapsedStacks[stack] {
				m.toggleStack(stack)
			}
			return m, nil
		case key.Right, tuiKeybindVimRight, key.Enter:
			if m.collapsedStacks[stack] {
				m.toggleStack(stack)
				return m, nil
			}
		}
	}

	// Try action keybinds first.
	if result, cmd, handled := m.updateListActions(msg); handled {
		return result, cmd
	}

	switch msg.String() {
	case key.Esc:
		if m.filterInput.Value() != "" {
			m.filterInput.SetValue("")
			m.resyncCursorAndOffset()
			return m, nil
		}
		if len(m.visibleIndices()) == 0 && !m.dismissedEmpty {
			m.dismissedEmpty = true
			return m, nil
		}
		return m, m.quit()

	case tuiKeybindQuit:
		return m, m.quit()

	case tuiKeybindFilter:
		cmd := m.filterInput.Focus()
		m.offset = m.scrolledOffset()
		return m, cmd

	case key.Enter:
		cmd := m.openCurrentDetail()
		return m, cmd

	case tuiKeybindVimDown, key.Down:
		if next, ok := m.nextVisible(1); ok {
			m.cursor = next
			m.offset = m.scrolledOffset()
		}
		return m, nil

	case tuiKeybindVimUp, key.Up:
		if next, ok := m.nextVisible(-1); ok {
			m.cursor = next
			m.offset = m.scrolledOffset()
		}
		return m, nil

	case key.CtrlF:
		viewport := m.listViewport()
		for range viewport {
			if next, ok := m.nextVisible(1); ok {
				m.cursor = next
			}
		}
		m.offset = m.scrolledOffset()
		return m, nil

	case key.CtrlB:
		viewport := m.listViewport()
		for range viewport {
			if next, ok := m.nextVisible(-1); ok {
				m.cursor = next
			}
		}
		m.offset = m.scrolledOffset()
		return m, nil

	case tuiKeybindTop:
		visible := m.visibleIndices()
		if len(visible) > 0 {
			m.cursor = visible[0]
			m.offset = m.scrolledOffset()
		}
		return m, nil

	case tuiKeybindBottom:
		visible := m.visibleIndices()
		if len(visible) > 0 {
			m.cursor = visible[len(visible)-1]
			m.offset = m.scrolledOffset()
		}
		return m, nil

	case key.Space:
		m.toggleCurrentSelection()
		return m, nil

	case key.ShiftDown:
		m.extendSelectionAndMove(1)
		return m, nil

	case key.ShiftUp:
		m.extendSelectionAndMove(-1)
		return m, nil

	case tuiKeybindSelectAll:
		visible := m.visibleIndices()
		allSelected := len(visible) > 0
		for _, idx := range visible {
			if m.isCollapsedRow(idx) {
				continue
			}
			if !m.selected[m.rowKeyAt(idx)] {
				allSelected = false
				break
			}
		}
		if allSelected {
			m.selected = make(github.PRKeys)
		} else {
			for _, idx := range visible {
				if !m.isCollapsedRow(idx) {
					m.selected[m.rowKeyAt(idx)] = true
				}
			}
		}
		return m, nil

	case tuiKeybindInvertSelection:
		for _, idx := range m.visibleIndices() {
			if m.isCollapsedRow(idx) {
				continue
			}
			key := m.rowKeyAt(idx)
			if m.selected[key] {
				delete(m.selected, key)
			} else {
				m.selected[key] = true
			}
		}
		return m, nil

	case tuiKeybindOptions:
		m.openOptions()
		return m, nil

	case tuiKeybindHelp:
		m.help = &helpSheet{}
		return m, nil

	case tuiKeybindCycleTimePreset:
		return m.cycleTimePreset(1)

	case tuiKeybindCycleTimePresetBack:
		return m.cycleTimePreset(-1)

	case tuiKeybindClearPresets:
		return m.clearFilterPresets()

	case tuiKeybindCyclePreset:
		return m.cyclePreset(1)

	case tuiKeybindCyclePresetBack:
		return m.cyclePreset(-1)

	case tuiKeybindToggleRefresh:
		m.autoRefresh = !m.autoRefresh
		// Mirror into config and persist the snapshot to the state file.
		m.cfg.TUI.AutoRefresh.Enabled = m.autoRefresh
		if err := config.SaveTUIState(m.cfg); err != nil {
			config.WarnStateSaveErr(err, "auto-refresh setting")
		}
		if m.autoRefresh {
			return m, m.rescheduleRefresh()
		}
		m.invalidateRefresh()
		return m, nil

	case key.Tab:
		if m.sortColumn != "" {
			return m.toggleSort(m.sortColumn)
		}
		return m, nil

	case key.Zero,
		key.One,
		key.Two,
		key.Three,
		key.Four,
		key.Five,
		key.Six,
		key.Seven,
		key.Eight,
		key.Nine:
		digit := int(msg.String()[0] - '0')
		if m.jumpDigit > 0 {
			// Second digit: combine with first (e.g. 1,0 -> row 10).
			target := m.jumpDigit*10 + digit - 1
			m.jumpDigit = 0
			visible := m.jumpIndices()
			if target >= 0 && target < len(visible) {
				m.cursor = visible[target]
				m.offset = m.scrolledOffset()
			}
			return m, nil
		}
		visible := m.jumpIndices()
		if digit*10 > len(visible) {
			target := digit - 1
			if target >= 0 && target < len(visible) {
				m.cursor = visible[target]
				m.offset = m.scrolledOffset()
			}
			return m, nil
		}
		// First digit: wait for possible second digit.
		m.jumpDigit = digit
		m.jumpID++
		id := m.jumpID
		return m, tea.Tick(tuiJumpTimeout, func(time.Time) tea.Msg {
			return jumpTimeoutMsg{id: id}
		})
	}

	return m, nil
}

func (m *tuiModel) quit() tea.Cmd {
	m.quitting = true
	if m.session != nil {
		_ = m.session.lock.Close()
		_ = os.RemoveAll(m.session.dir)
		m.session = nil
	}
	return tea.Quit
}

func (m tuiModel) renderView() tea.View {
	switch m.view {
	case tuiViewDiff:
		return m.viewDiff()
	case tuiViewDetail:
		return m.viewDetail()
	case tuiViewList:
	}
	return m.viewList()
}

func (m tuiModel) viewList() tea.View {
	screen := m.ensureScreen()
	visible := m.listLines()
	var viewport int
	var footer bloom.Child
	junction := -1
	if m.filterInput.Focused() {
		footer, viewport, junction = m.filterFooter(visible)
	} else {
		viewport = m.listViewport()
		footer = m.shortcutFooter(m.listHelpPairs(), m.listScrollPosition(visible, viewport))
	}
	rowWidth := m.width
	if len(visible) > viewport {
		rowWidth = max(0, rowWidth-tuiScrollbarWidth)
	}
	indexWidth := m.listIndexWidth()
	indexPad := strings.Repeat(" ", indexWidth)
	indexGap := m.indexGap()
	method := m.reviewWidthMethod()
	rowText := func(line string, stackHeader bool) string {
		line = layout.ExpandTabs(line)
		if stackHeader || rowWidth < m.width {
			return truncateTableLine(line, rowWidth, method)
		}
		return line
	}

	var rows []bloom.Child
	if m.header != "" {
		prefix := tuiNonCursorPrefix + indexPad + indexGap
		if m.refreshing && len(m.spinner.frames) > 0 {
			frame := m.spinner.frames[m.spinnerTick%len(m.spinner.frames)]
			prefix = frame + " " + indexPad + indexGap
		}
		start := method.StringWidth(layout.ExpandTabs(prefix))
		if m.stackSuffixWidth > 0 {
			start += stackTreeWidth
		}
		header := m.sortHeader(rowText(prefix+m.header, false), start, rowWidth)
		rows = append(rows, bloom.Fixed(1, header))
	}

	rowBackground := func(line, bg string) string {
		padding := strings.Repeat(" ", max(0, rowWidth-method.StringWidth(line)))
		return layout.PreserveBackground(line+padding, bg)
	}
	rowHover := lg.NewStyle().Background(render.ColorSelectionBG)
	listHeight := viewport + m.listHeaderAndFilterRows()
	hoverEnabled := m.canOpenPresetMenu(listHeight) && !m.presetMenu.open
	treeX := m.listPrefixWidth() - stackTreeWidth
	var body bloom.Child = bloom.List(len(visible), func(pos int) bloom.Child {
		entry := visible[pos]
		idx := entry.row
		rowKey := m.rowKeyAt(idx)
		selected := m.selected[rowKey]
		index := m.renderTuiIndexWidth(entry.label(), selected, indexWidth)
		stackHeader := entry.header != ""
		var line string
		if stackHeader {
			line = m.stackHeaderLine(entry, index+indexGap)
		} else {
			tree := entry.tree
			if m.p != nil && m.p.Theme != nil && m.p.Theme.MarkdownText != nil {
				tree = m.p.Theme.MarkdownText.Render(tree)
			}
			prefix := m.rowGutter(idx)
			if idx == m.cursor {
				prefix = m.rowCursor(idx)
			}
			line = prefix + index + indexGap + tree + m.rows[idx].Display
		}
		line = rowText(line, stackHeader)
		if idx == m.cursor && (stackHeader || len(visible) > 1) {
			bg := render.CursorLineBG
			if selected && !stackHeader {
				bg = render.CursorLineSelectedBG
			}
			line = rowBackground(line, bg)
		}
		node := bloom.Text(line).NoWrap()
		highlight := func(content bloom.Child) bloom.Child {
			if hoverEnabled && idx >= 0 && idx != m.cursor {
				// Hover belongs to the screen row when scrolling changes the PR underneath it.
				return bloom.Box(lg.NewStyle(), content).
					ID(bloom.ID("pr-row/" + strconv.Itoa(pos-m.offset))).
					HoverStyle(rowHover)
			}
			return content
		}
		if stackHeader {
			return bloom.Auto(highlight(node)).
				On(screen.clickRow(rowKey, entry.stackKey, stackHeader, treeX))
		}
		start := method.StringWidth(
			layout.ExpandTabs(m.rowGutter(idx) + index + indexGap + entry.tree),
		)
		cells := []bloom.Child{bloom.Fixed(start, bloom.Text(" ").NoWrap())}
		row := m.rows[idx]
		count := min(len(m.sortColumns), len(m.colWidths))
		for i := range count {
			size := m.colWidths[i]
			cell := bloom.Fixed(size, bloom.Space())
			switch m.sortColumns[i] {
			case constant.ColTitle:
				if i < len(row.Cells) {
					title := row.Cells[i]
					visible := min(size, rowWidth-start)
					if title.Plain != row.Item.Title ||
						method.StringWidth(layout.ExpandTabs(title.Text)) > visible {
						cell = cell.Tooltip(row.Item.Title)
					}
				}
			case constant.ValueCreated:
				cell = cell.Tooltip(timefmt.Tooltip(row.Item.CreatedAt, time.Now()))
			case constant.ValueUpdated:
				cell = cell.Tooltip(timefmt.Tooltip(row.Item.UpdatedAt, time.Now()))
			}
			cells = append(cells, cell)
			if i < count-1 {
				cells = append(cells, bloom.Fixed(render.ColumnGap, bloom.Space()))
			}
			start += size + render.ColumnGap
		}
		label := bloom.Layer(node).Place(image.Rect(0, 0, rowWidth, 1))
		content := bloom.Overlay(bloom.Row(cells...), label)
		// Both clicks must land on the same PR.
		return bloom.Auto(highlight(content)).ID(bloom.ID("pr/" + string(rowKey))).
			On(screen.clickRow(rowKey, entry.stackKey, false, treeX)).On(screen.openRow(rowKey))
	}).Offset(m.offset).ID(prListID)
	if len(visible) > viewport {
		body = bloom.Row(
			bloom.Fill(body),
			bloom.Fixed(tuiScrollbarWidth, verticalScrollbar(screen.listScrollbar())),
		)
	}
	if len(visible) == 0 && !m.dismissedEmpty && m.toasts.count == 0 && m.help == nil &&
		!m.showOptions && !m.confirmUsesDialog() {
		body = bloom.Overlay(body, m.emptyLayer(viewport))
	}
	rows = append(rows, bloom.Fixed(viewport, m.withStatusToast(body, viewport)))
	filterVal := m.filterInput.Value()
	if m.filterInput.Focused() || filterVal != "" {
		rows = append(
			rows,
			bloom.Fixed(1, screen.search.line(&m.filterInput, filterVal, m.width, method)),
		)
	} else {
		screen.search = filterWindow{}
	}
	var list bloom.Child = bloom.Column(rows...)

	presets := m.presetControls()
	var page bloom.Child = bloom.Column(
		bloom.Fixed(listHeight, list),
		bloom.Fixed(1, m.listSeparator(junction, presets, hoverEnabled && m.showPresetHover)),
		bloom.Fill(footer),
	)
	switch {
	case m.help != nil:
		page = bloom.Overlay(page, m.helpLayer())
	case m.showOptions:
		page = bloom.Overlay(page, m.filterLayer())
	case m.confirmUsesDialog() && screen.dialog != nil:
		page = bloom.Overlay(page, m.confirmLayer())
	case m.presetMenu.open:
		page = bloom.Overlay(page, m.presetMenuLayer(presets))
	}
	return m.pointerView(screen.root, page)
}

// rowCursor renders the cursor prefix for row idx, in the approval check's
// green when the viewer has approved it.
func (m tuiModel) rowCursor(idx int) string {
	if github.IsViewerApproved(m.rows[idx].Item.PR) {
		return m.styles.statusOK.Bold(true).Render(tuiCursorPrefix)
	}
	return m.styles.cursor.Render(tuiCursorPrefix)
}

// rowGutter returns the prefix for a non-cursor row: a check mark when the
// viewer has approved the PR, otherwise blank.
func (m tuiModel) rowGutter(idx int) string {
	if !github.IsViewerApproved(m.rows[idx].Item.PR) {
		return tuiNonCursorPrefix
	}
	mark := render.ActiveIcons.Check
	pad := max(0, lg.Width(tuiNonCursorPrefix)-lg.Width(mark))
	return m.styles.statusOK.Render(mark) + strings.Repeat(" ", pad)
}

func (m tuiModel) viewDiff() tea.View {
	if m.diffKey == "" {
		screen := m.ensureScreen()
		return m.pointerView(screen.root, m.withStatusToast(bloom.Space(), m.height))
	}
	var header bloom.Child
	headerStyle := render.StyleLabel.Bold(true)
	if idx := m.resolveIndex(m.diffKey, -1); idx >= 0 && idx < len(m.rows) {
		pr := m.rows[idx].Item.PR
		var headerLine string
		if m.diffQueueTotal > 0 {
			headerLine = headerStyle.Render(
				fmt.Sprintf("[%d/%d]", m.diffQueuePos, m.diffQueueTotal),
			) +
				" "
		}
		ref := fmt.Sprintf("%s#%d", pr.Repository.NameWithOwner, pr.Number)
		headerLine += xansi.Force().Hyperlink(pr.URL,
			headerStyle.Render(ref)+render.StyleText.Render(" » ")+
				render.StyleTitle.Render(m.p.DisplayText(pr.Title)))
		author := m.rows[idx].Item.Author
		if author.Display != "" {
			headerLine += render.StyleDim.Render(
				render.DotSeparator,
			) + xansi.Force().
				Hyperlink(author.URL,
					m.p.AuthorStyle(author).Render(author.Display))
		}
		status := m.renderPRStatusLine(pr)
		if m.reviewOutdated() {
			status = "Diff outdated"
		}
		header = diffHeader(headerLine, status)
	}
	return m.renderFullScreenView(
		header,
		m.diffView,
		m.diffHelpPairs(),
	)
}

// renderPRStatusLine summarises a PR's CI, review and viewer-approval state
// as pills for the diff header.
func (m tuiModel) renderPRStatusLine(pr github.PullRequest) string {
	open := strings.EqualFold(pr.State, constant.ValueOpen)
	// "Needs your review" already implies both "Needs review" and a required
	// review, so those pills are dropped alongside it.
	needsViewer := github.NeedsReview(pr) && !m.isCurrentUserPR(pr) &&
		pr.ViewerApprovalLoaded && !pr.ViewerApproved
	var parts []string
	if !needsViewer || github.ResolveStatus(pr) != github.ResolvedBlocked {
		if badge := m.renderDetailStatus(pr); badge != "" {
			parts = append(parts, badge)
		}
	}
	if open {
		if badge := renderReviewBadge(pr, needsViewer); badge != "" {
			parts = append(parts, badge)
		}
		switch {
		case m.isCurrentUserPR(pr):
			parts = append(
				parts,
				statusBadge("Your PR", "", render.ColorGitHubDraft, render.StyleDim),
			)
		case github.IsViewerApproved(pr):
			parts = append(parts, statusBadge(
				"Approved by you",
				render.ActiveIcons.Check,
				render.ColorGitHubOpen,
				render.StyleGreen,
			))
		case needsViewer:
			// Blue rather than amber, so it stands apart from the status pills.
			parts = append(parts, statusBadge(
				"Needs your review", "", render.ColorGitHubAccent,
				lg.NewStyle().Foreground(render.ColorGitHubAccent),
			))
		}
	}
	// Pills are self-delimiting; plain-text badges need a separator.
	sep := " "
	if render.ActiveIcons.PillLeft == "" {
		sep = render.StyleDim.Render(render.DotSeparator)
	}
	return strings.Join(parts, sep)
}

// The rule fills the space to the left of the clickable controls. A focused
// filter joins it to the help line below at junction.
func (m tuiModel) listSeparator(junction int, presets presetControls, hover bool) bloom.Child {
	separator := m.styles.separator
	method := m.reviewWidthMethod()
	if m.cli == nil {
		return bloom.Text(separator.Render(layout.Separator(max(0, m.width), junction))).NoWrap()
	}
	room := m.width - method.StringWidth(presetIndicatorPrefix+presetIndicatorSuffix)
	if room <= 0 {
		return bloom.Text(separator.Render(method.Truncate(presetIndicatorSuffix, max(0, m.width), ""))).
			NoWrap()
	}
	rule := bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		return bloom.Text(separator.Render(layout.Separator(ctx.Width(), junction))).NoWrap()
	})
	parts := []bloom.Child{bloom.Fill(rule), bloom.Text(separator.Render(presetIndicatorPrefix))}
	gap := bloom.Text(separator.Render(config.TimePresetSeparator))
	gapWidth := method.StringWidth(config.TimePresetSeparator)
	room -= method.StringWidth(presets.pr + presets.time)
	if presets.time != "" && presets.pr != "" {
		room -= gapWidth
	}
	if presets.pr != "" && room > gapWidth {
		if tags := m.filterTagText(room - gapWidth); tags != "" {
			parts = append(parts, footerButton(tags, filterTagsID, hover), gap)
		}
	}
	if presets.time != "" {
		parts = append(parts, footerButton(presets.time, timePresetID, hover))
		if presets.pr != "" {
			parts = append(parts, gap)
		}
	}
	if presets.pr != "" {
		parts = append(parts, footerButton(presets.pr, prPresetID, hover))
	}
	parts = append(parts, bloom.Text(separator.Render(presetIndicatorSuffix)))
	return bloom.Row(parts...)
}

func (m tuiModel) filterTagText(width int) string {
	style := render.StyleFilterTag.Faint(false)
	var labels []string
	for _, tag := range m.activeFilterTags() {
		if key, value, ok := strings.Cut(tag, ":"); ok {
			labels = append(labels, style.Bold(true).Render(key)+style.Render(":"+value))
		} else {
			labels = append(labels, style.Bold(true).Render(tag))
		}
	}
	if len(labels) == 0 {
		return ""
	}
	method := m.reviewWidthMethod()
	return method.Truncate(
		strings.Join(labels, style.Faint(true).Render(render.DotSeparator)),
		width,
		render.ValueEllipsis,
	)
}

func (m tuiModel) viewDetail() tea.View {
	return m.renderFullScreenView(
		nil,
		m.detailView,
		m.detailHelpPairs(),
	)
}

func (m tuiModel) renderFullScreenView(
	header bloom.Child,
	vp *reviewViewport,
	hints []key.Hint,
) tea.View {
	if vp == nil {
		vp = m.reviewViewport(nil, "", "", nil, bloom.WrapNone, 0, 0)
	}
	chrome := 1 + m.helpLines(hints) // separator and footer
	if header != nil {
		chrome += 2 // header and separator
	}
	horizontalTarget, horizontal := vp.sizeBody(m.height - chrome)
	geo := vp.geometry()
	status := ""
	if geo.TotalRows > geo.Rows {
		end := min(geo.Row+geo.Rows, geo.TotalRows)
		pct := int(math.Round(geo.Percent() * 100)) //nolint:mnd // percent
		status = m.styles.scrollPosition(
			fmt.Sprintf(
				"%s-%s/%s (%d%%)",
				human.FormatNumber(int64(geo.Row+1), ","),
				human.FormatNumber(int64(end), ","),
				human.FormatNumber(int64(geo.TotalRows), ","),
				pct,
			),
		)
	}

	body := vp.node()
	if m.slide.progress.Animating() && vp.width > 0 && vp.height > 0 {
		body = m.slide.layout(vp.width, vp.height, body)
	}
	separator := bloom.Fixed(
		1,
		bloom.Text(m.styles.separator.Render(layout.Separator(max(0, m.width), -1))).NoWrap(),
	)
	var rows []bloom.Child
	if header != nil {
		rows = append(rows, bloom.Fixed(1, header), separator)
	}
	body = m.withStatusToast(vp.withScrollbar(body), vp.height)
	rows = append(rows, bloom.Fixed(vp.height, body))
	if horizontal {
		bar := horizontalScrollbar(horizontalTarget)
		rows = append(
			rows,
			bloom.Fixed(
				1,
				bloom.Row(bloom.Fill(bar), bloom.Fixed(vp.barGap+tuiScrollbarWidth, bloom.Space())),
			),
		)
	}
	rows = append(rows, separator, bloom.Fill(m.shortcutFooter(hints, status)))
	var page bloom.Child = bloom.Column(rows...)
	root := vp.root
	if m.confirmUsesDialog() && m.screen != nil && m.screen.dialog != nil {
		page = bloom.Overlay(page, m.confirmLayer())
		root = m.screen.root
	}
	return m.pointerView(root, page)
}

func (m *tuiModel) refreshTerminalSize() {
	width, height := xterminal.Size(os.Stdout)
	if width <= 0 || height <= 0 {
		return
	}
	if width == m.width && height == m.height {
		return
	}
	m.applyWindowSize(width, height)
}

// applyModeReport follows bubbletea's own reaction to a mode 2027 report: once
// the terminal answers, bubbletea measures its cells in grapheme clusters, so
// prl has to pad rows the same way or every VS16 emoji shifts its row by a
// cell. The values accepted here mirror bubbletea's.
func (m tuiModel) applyModeReport(msg tea.ModeReportMsg) tuiModel {
	if msg.Mode != cansi.ModeUnicodeCore || m.p.Grapheme {
		return m
	}
	if msg.Value != cansi.ModeReset &&
		msg.Value != cansi.ModeSet &&
		msg.Value != cansi.ModePermanentlySet {
		return m
	}
	m.p = m.p.WithGraphemeWidth()
	if m.screen != nil {
		m.screen.resetRoot(m.reviewWidthMethod())
	}
	m.applyWindowSize(m.width, m.height)
	return m
}

func (m *tuiModel) applyWindowSize(width, height int) {
	m.width = width
	m.height = height
	m.header, m.rows, m.colWidths = m.rerender()
	if m.view == tuiViewList {
		m.offset = m.scrolledOffset()
	}
	if m.view == tuiViewDiff {
		m.syncDiffView()
		m.revealInlineEditor()
	}
	if m.view == tuiViewDetail && len(m.detailLines) > 0 {
		m.detailLines = m.renderDetailContent()
		m.syncDetailView()
	}
}

// renderDetailContent builds the detail view lines from the PR and its detail data.
func (m tuiModel) renderDetailContent() []string {
	idx := m.resolveIndex(m.detailKey, -1)
	if idx < 0 {
		return []string{
			render.StyleDim.Render("Pull request no longer available."),
		}
	}
	pr := m.rows[idx].Item.PR

	headerStyle := render.StyleHelp.Bold(true)
	labelStyle := render.StyleOK.Bold(true)
	styleText := render.StyleText

	authorName := m.resolver.Resolve(pr.Author.Login)
	var lines []string
	lines = append(lines, headerStyle.Render("Overview"))
	lines = append(lines, "")
	authorLink := "https://github.com/" + pr.Author.Login
	authorDisplay := "@" + pr.Author.Login
	if authorName != pr.Author.Login {
		authorDisplay += " (" + authorName + ")"
	}
	styledAuthor := xansi.Force().Hyperlink(authorLink, styleText.Render(authorDisplay))
	lines = append(
		lines,
		detailIndent+labelStyle.Render(
			"  Title: ",
		)+xansi.Force().Hyperlink(pr.URL, styleText.Render(
			m.p.DisplayText(pr.Title),
		)),
	)
	lines = append(lines, detailIndent+labelStyle.Render(" Author: ")+styledAuthor)
	if pr.HeadRefName != "" {
		lines = append(lines, detailIndent+labelStyle.Render(" Branch: ")+renderHeadBranch(pr))
	}
	styledURL := xansi.Force().Hyperlink(pr.URL, styleText.Render(pr.URL))
	lines = append(lines, detailIndent+labelStyle.Render("    URL: ")+styledURL)
	if len(m.detail.Reviews) > 0 {
		var parts []string
		for _, r := range m.detail.Reviews {
			name := m.resolver.Resolve(r.User)
			var link string
			if author.IsBot(r.User) {
				link = "https://github.com/apps/" + strings.TrimSuffix(r.User, "[bot]")
			} else {
				link = "https://github.com/" + r.User
			}
			styled := xansi.Force().Hyperlink(link, styleText.Render(name))
			parts = append(parts, renderReviewIcon(r)+" "+styled)
		}
		lines = append(lines, detailIndent+labelStyle.Render("Reviews: ")+
			strings.Join(parts, render.DotSeparator))
	}
	lines = append(lines, detailIndent+labelStyle.Render(" Status: ")+m.renderDetailStatus(pr))
	// The Outdated badge already says so.
	if m.detail.MergeableState == constant.ValueBehind &&
		github.ResolveStatus(pr) != github.ResolvedBehind {
		lines = append(lines, detailIndent+labelStyle.Render(" State: ")+
			render.StyleWarning.Render("Branch out-of-date"))
	}
	lines = append(lines, "")

	// Checks.
	if len(m.detail.Checks) > 0 {
		lines = append(lines, headerStyle.Render("Checks"))
		lines = append(lines, "")
		for _, c := range m.detail.Checks {
			var icon string
			var iconStyle lg.Style
			switch {
			case c.Status != action.CIStatusCompleted:
				icon = render.ActiveIcons.CIInProgress
				iconStyle = render.StyleWarning
			case c.Conclusion == github.CIStatusSuccess:
				icon = render.ActiveIcons.Approved
				iconStyle = render.StyleOK
			case c.Conclusion == github.CIStatusFailure:
				icon = render.ActiveIcons.Rejected
				iconStyle = render.StyleDanger
			case c.Conclusion == github.CIConclusionCancelled:
				icon = render.ActiveIcons.Dismissed
				iconStyle = render.StyleDismiss
			case c.Conclusion == github.CIConclusionSkipped:
				icon = render.ActiveIcons.CISkipped
				iconStyle = render.StyleDim
			case c.Conclusion == github.CIConclusionTimedOut:
				icon = render.ActiveIcons.CITimedOut
				iconStyle = render.StyleDanger
			case c.Conclusion == github.CIConclusionActionRequired:
				icon = render.ActiveIcons.CIActionRequired
				iconStyle = render.StyleWarning
			case c.Conclusion == github.CIConclusionNeutral:
				icon = render.ActiveIcons.CINeutral
				iconStyle = render.StyleDim
			case c.Conclusion == github.CIConclusionStale:
				icon = render.ActiveIcons.CIStale
				iconStyle = render.StyleDim
			default:
				icon = render.ActiveIcons.CIUnknown
				iconStyle = render.StyleDim
			}
			icon = iconStyle.Render(icon)
			line := fmt.Sprintf("%s%s %s", detailIndent, icon, c.Name)
			if c.Duration > 0 {
				line += " " + render.StyleCheckDur.Render(
					fmt.Sprintf("[%s]", c.Duration.Round(time.Second)),
				)
			}
			lines = append(lines, m.p.DisplayText(line))
		}
		lines = append(lines, "")
	}

	// Body (rendered as markdown via glamour).
	if m.detail.Body != "" {
		lines = append(lines, headerStyle.Render("Description"))
		lines = append(
			lines,
			markdown.Lines(
				string(m.detailKey),
				m.detail.Body,
				m.width-tuiScrollbarWidth,
				m.reviewWidthMethod(),
				render.PaletteIsLight,
			)...)
	} else {
		lines = append(lines, render.StyleDim.Render("No description provided."))
	}

	// Changed files.
	if len(m.detail.Files) > 0 {
		lines = append(lines, "")
		lines = append(lines, headerStyle.Render("Files Changed"))
		lines = append(lines, "")
		for _, f := range m.detail.Files {
			var prefix string
			switch f.Status {
			case valueAdded:
				prefix = render.StyleGreen.Bold(true).Render("A")
			case action.ValueRemoved:
				prefix = render.StyleRed.Bold(true).Render("D")
			case valueRenamed:
				prefix = render.StyleMagenta.Bold(true).Render("R")
			default:
				prefix = render.StyleYellow.Bold(true).Render("M")
			}
			line := detailIndent + prefix + " " + f.Filename
			if stat := diff.LineStats(
				int64(f.Additions),
				int64(f.Deletions),
				render.StyleAdd,
				render.StyleDelete,
			); stat != "" {
				line += "  " + stat
			}
			lines = append(lines, line)
		}
		lines = append(lines, "")
	}

	return lines
}

func (m tuiModel) renderDetailStatus(pr github.PullRequest) string {
	switch github.ResolveStatus(pr) {
	case github.ResolvedDraft, github.ResolvedDraftCIFail:
		return statusBadge(
			"Draft",
			render.ActiveIcons.StatusDraft,
			render.ColorGitHubDraft,
			render.StyleDraftLbl,
		)
	case github.ResolvedMerged:
		return statusBadge(
			"Merged",
			render.ActiveIcons.StatusMerged,
			render.ColorGitHubDone,
			render.StyleMerged,
		)
	case github.ResolvedClosed:
		return statusBadge(
			"Closed",
			render.ActiveIcons.StatusClosed,
			render.ColorGitHubClosed,
			render.StyleClosed,
		)
	case github.ResolvedReady:
		return statusBadge(
			"Ready to merge",
			render.ActiveIcons.StatusReady,
			render.ColorGitHubOpen,
			render.StyleGreen,
		)
	case github.ResolvedCIPending:
		return statusBadge(
			"CI pending",
			render.ActiveIcons.StatusCIPending,
			render.ColorGitHubAttention,
			render.StyleWarning,
		)
	case github.ResolvedCIFailed:
		return statusBadge(
			"CI failed",
			render.ActiveIcons.StatusCIFailed,
			render.ColorGitHubClosed,
			render.StyleClosed,
		)
	case github.ResolvedCIError:
		return statusBadge(
			"CI error",
			render.ActiveIcons.StatusCIFailed,
			render.ColorGitHubClosed,
			render.StyleClosed,
		)
	case github.ResolvedBlocked:
		if pr.ReviewDecisionLoaded && pr.ReviewDecision == constant.ReviewChanges {
			return statusBadge(
				"Changes requested",
				"",
				render.ColorGitHubClosed,
				render.StyleClosed,
			)
		}
		return statusBadge(
			"Needs review",
			render.ActiveIcons.StatusNeedsReview,
			render.ColorGitHubAttention,
			render.StyleWarning,
		)
	case github.ResolvedConflict:
		return statusBadge(
			"Merge conflicts",
			render.ActiveIcons.StatusConflict,
			render.ColorGitHubClosed,
			render.StyleHeading,
		)
	case github.ResolvedBehind:
		return statusBadge(
			"Outdated",
			render.ActiveIcons.StatusConflict,
			render.ColorGitHubAttention,
			render.StyleWarning,
		)
	case github.ResolvedUnknown:
		return statusBadge(
			"Unknown",
			render.ActiveIcons.StatusUnknown,
			render.ColorGitHubDraft,
			render.StyleDim,
		)
	}
	return ""
}

// isRowHidden reports whether the row at idx is excluded from the list:
// hidden while a refresh catches up, or outside the active filters.
func (m tuiModel) isRowHidden(idx int) bool {
	return m.rowHiddenBy(m.displayFilter(), idx)
}

func (m tuiModel) rowHiddenBy(df displayFilter, idx int) bool {
	key := m.rowKeyAt(idx)
	return m.filterHidden[key] || !m.shows(df, m.rows[idx].Item)
}

func (m tuiModel) visibleIndices() []int {
	indices := make([]int, 0, len(m.rows))
	f := strings.TrimSpace(m.filterInput.Value())
	df := m.displayFilter()
	if f == "" {
		for i := range m.rows {
			if !m.rowHiddenBy(df, i) {
				indices = append(indices, i)
			}
		}
		return m.visibleStackIndices(indices)
	}

	term := filter.Parse(f)
	for i := range m.rows {
		if m.rowHiddenBy(df, i) {
			continue
		}
		text := rowFilterText(m.rows[i])
		if term.Prefix || term.Suffix {
			text = m.rows[i].Item.PR.Title
		}
		if term.Match(text) {
			indices = append(indices, i)
		}
	}
	return m.visibleStackIndices(indices)
}

func (m tuiModel) nextVisible(dir int) (int, bool) {
	visible := m.visibleIndices()
	visibleSet := make(map[int]bool, len(visible))
	for _, idx := range visible {
		visibleSet[idx] = true
	}
	for i := m.cursor + dir; i >= 0 && i < len(m.rows); i += dir {
		if visibleSet[i] {
			return i, true
		}
	}
	return m.cursor, false
}

func (m *tuiModel) resyncCursorAndOffset() {
	m.cursor = m.adjustedCursor()
	m.offset = m.scrolledOffset()
}

func (m tuiModel) adjustedCursor() int {
	visible := m.visibleIndices()
	if slices.Contains(visible, m.cursor) {
		return m.cursor
	}
	if next, ok := m.nextVisible(1); ok {
		return next
	}
	if prev, ok := m.nextVisible(-1); ok {
		return prev
	}
	return m.cursor
}

func (m tuiModel) scrolledOffset() int {
	visible := m.listLines()
	viewport := m.listViewportFor(visible)
	pos := m.cursorLinePosition(visible)
	top := pos
	if pos > 0 && viewport > 1 && visible[pos-1].row < 0 {
		top-- // keep a stack header visible with its first member
	}
	offset := m.offset
	if top < offset {
		offset = top
	} else if pos >= offset+viewport {
		offset = pos - viewport + 1
	}
	// Clamp so we don't leave blank space at the bottom.
	offset = min(offset, max(0, len(visible)-viewport))
	return offset
}

func (m tuiModel) tableRendererFor(totalRows int) *table.Renderer[render.PRRowModel] {
	opts := make([]table.Option, 0, 1)
	opts = append(opts, table.WithShowIndex(false))
	if m.sortColumn != "" {
		sortColumn := m.sortColumn
		sortAsc := m.sortAsc
		opts = append(opts, table.WithHeaderRenderer(
			func(name, header string, ctx *table.RenderContext) string {
				rendered := ctx.Theme.RenderBold(header)
				if name != sortColumn || header == "" {
					return rendered
				}
				indicator := " " + render.ActiveIcons.SortDescending
				if sortAsc {
					indicator = " " + render.ActiveIcons.SortAscending
				}
				if render.ActiveIcons == render.IconsNerd {
					return rendered + render.StyleStackArrow.Render(indicator)
				}
				return rendered + ctx.Theme.RenderDim(indicator)
			},
		))
	}
	width := max(0, m.width-m.tablePrefixWidth(totalRows))
	return m.p.NewTableRendererWidth(m.cli, m.tty, width, opts...)
}

func (m *tuiModel) rerender() (string, []render.TableRow, []int) {
	m.stackSuffixWidth = m.measureStackSuffix()
	termWidth := max(0, m.width-m.tablePrefixWidth(len(m.items)))
	renderer := m.tableRendererFor(len(m.items))
	m.sortColumns = xslices.Map(
		renderer.Columns(),
		func(col render.Column) string { return col.Name },
	)
	if !m.stacksEnabled() {
		return renderTUITable(renderer, m.items, m.sortColumn, m.sortAsc, termWidth)
	}
	header, rows, widths := renderTUITable(renderer, m.items, "", false, termWidth)
	rows = render.GroupStackRows(rows, renderer.Columns(), m.sortColumn, m.sortAsc)
	if m.stackExtraWidth() > 0 {
		header = strings.Repeat(" ", stackTreeWidth) + header
	}
	return header, rows, widths
}

func (m tuiModel) currentPR() *github.PullRequest {
	if m.cursor < 0 || m.cursor >= len(m.rows) || m.isRowHidden(m.cursor) ||
		m.isCollapsedRow(m.cursor) {
		return nil
	}
	pr := m.rows[m.cursor].Item.PR
	return &pr
}

func (m *tuiModel) toggleCurrentSelection() bool {
	if m.cursor < 0 || m.cursor >= len(m.rows) || m.isRowHidden(m.cursor) ||
		m.isCollapsedRow(m.cursor) {
		return false
	}
	key := m.rowKeyAt(m.cursor)
	if m.selected[key] {
		delete(m.selected, key)
	} else {
		m.selected[key] = true
	}
	return true
}

func (m *tuiModel) extendSelectionAndMove(dir int) {
	if m.cursor < 0 || m.cursor >= len(m.rows) || m.isRowHidden(m.cursor) {
		return
	}
	if !m.isCollapsedRow(m.cursor) {
		m.selected[m.rowKeyAt(m.cursor)] = true
	}
	next, ok := m.nextVisible(dir)
	if !ok {
		return
	}
	m.cursor = next
	m.offset = m.scrolledOffset()
	if !m.isCollapsedRow(m.cursor) {
		m.selected[m.rowKeyAt(m.cursor)] = true
	}
}

func (m tuiModel) listHelpPairs() []key.Hint {
	var pairs []key.Hint
	ctx, hasCursorPR := m.actionContextForCursor()
	switch {
	case hasCursorPR:
		pairs = append(pairs,
			key.Hint{Key: key.Enter, Desc: tuiHelpShow},
			key.Hint{Key: key.Space, Desc: tuiHelpSelect},
		)
	case m.isCollapsedRow(m.cursor):
		pairs = append(pairs, key.Hint{Key: key.Enter, Desc: tuiHelpExpand})
	}
	pairs = append(pairs, key.Hint{Key: tuiKeybindFilter, Desc: tuiHelpFilter})

	targets := m.targetPRs()
	hasTargets := len(targets) > 0
	canClose := hasTargets &&
		(ctx.state == constant.ValueClosed || slices.ContainsFunc(targets, targetPR.isActionable))
	if approvalTargets, _, remove := m.approvalToggleTargets(targets); len(approvalTargets) > 0 {
		pairs = append(pairs, key.Hint{Key: tuiKeybindApprove, Desc: approvalHelp(remove)})
	}
	if hasTargets {
		pairs = append(pairs, key.Hint{Key: tuiKeybindDiff, Desc: tuiHelpDiff})
	}
	if mergeable := mergeableTargets(targets); len(mergeable) > 0 {
		pairs = append(pairs,
			key.Hint{Key: tuiKeybindMerge, Desc: strings.ToLower(batchMergeVerb(mergeable))},
		)
	}
	if hasCursorPR {
		pairs = append(pairs, key.Hint{Key: tuiKeybindComment, Desc: tuiHelpComment})
	}
	if canClose {
		pairs = append(pairs, key.Hint{Key: tuiKeybindClose, Desc: closeReopenHelp(ctx.state)})
	}
	if hasTargets {
		pairs = append(pairs,
			key.Hint{Key: tuiKeybindOpen, Desc: tuiHelpOpen},
			key.Hint{Key: tuiKeybindCopyURL, Desc: tuiHelpCopy},
		)
	}
	if hasCursorPR && review.HasLauncher() {
		pairs = append(pairs, key.Hint{Key: tuiKeybindReview, Desc: tuiHelpReview})
	}
	if m.autoRefresh {
		pairs = append(
			pairs,
			key.Hint{Key: tuiKeybindToggleRefresh, Desc: "refresh " + render.StyledOn},
		)
	} else {
		pairs = append(
			pairs,
			key.Hint{Key: tuiKeybindToggleRefresh, Desc: "refresh " + render.StyledOff},
		)
	}
	pairs = append(pairs,
		key.Hint{Key: tuiKeybindOptions, Desc: tuiHelpOptions},
		key.Hint{Key: tuiKeybindHelp, Desc: tuiHelpHelp},
		key.Hint{Key: tuiKeybindQuit, Desc: tuiHelpQuit},
	)
	return pairs
}

func (m tuiModel) diffHelpPairs() []key.Hint {
	if m.diffLoading && m.diffKey == "" {
		return nil
	}
	dismiss := key.Hint{Key: tuiKeybindDiff, Desc: tuiHelpDismiss}
	if m.cli.DiffOnly() {
		dismiss = key.Hint{Key: tuiKeybindQuit, Desc: tuiHelpQuit}
	}
	if m.inline != nil {
		action := "post"
		if m.inline.target.commentID != 0 {
			action = "update"
		}
		return []key.Hint{{Key: inlinePostKey, Desc: action}, {Key: key.Esc, Desc: "keep draft"}}
	}
	if m.diffView != nil && m.diffView.projection != nil &&
		m.diffView.projection.KeyboardComment() {
		hints := []key.Hint{
			{Key: key.ArrowsVertical, Desc: "line"},
			{Key: "shift+↑/↓", Desc: "extend"},
		}
		if m.diffView.projection.Split {
			hints = append(hints, key.Hint{Key: "←/→", Desc: "side"})
		}
		return append(
			hints,
			key.Hint{Key: key.Enter, Desc: "write"},
			key.Hint{Key: inlineKey, Desc: "cancel"},
		)
	}
	wrapAction := "hard wrap"
	if m.diffConfig().WrapMode() == bloom.WrapNone {
		wrapAction = "soft wrap"
	}
	pairs := []key.Hint{
		{Key: key.ArrowsVertical, Desc: tuiHelpScroll},
		{Key: tuiKeybindWrap, Desc: wrapAction},
	}
	if m.inlineAvailable() {
		pairs = append(pairs, key.Hint{Key: inlineKey, Desc: "inline comment"})
		if n := len(m.draftTargets(m.diffKey)); n > 0 {
			pairs = append(
				pairs,
				key.Hint{Key: inlineDraftKey, Desc: human.Pluralize(n, "draft", "drafts")},
			)
		}
		pairs = m.appendThreadHints(pairs)
	}
	ctx, ok := m.actionContextForKey(m.diffKey)
	actionable := ctx.actionable
	if actionable && !ctx.draft {
		pairs = append(pairs, key.Hint{Key: tuiKeybindMerge, Desc: mergeHelpForPR(&ctx.pr)})
	}
	if actionable {
		pairs = append(
			pairs,
			key.Hint{Key: tuiKeybindDraftToggle, Desc: draftToggleHelp(&ctx.pr)},
		)
	}
	if actionable && !ctx.ownPR && !ctx.draft {
		reason := m.approvalBlockReason(ctx.key, ctx.pr)
		if reason != resultApprovalPending {
			pairs = append(
				pairs,
				key.Hint{
					Key:  tuiKeybindApprove,
					Desc: approvalHelp(github.IsViewerApproved(ctx.pr)),
				},
			)
			pairs = append(pairs, key.Hint{Key: tuiKeybindApproveMerge, Desc: tuiHelpApproveMerge})
		}
	}
	if actionable && !ctx.ownPR {
		pairs = append(pairs, key.Hint{Key: tuiKeybindUnassign, Desc: tuiHelpUnsubscribe})
	}
	pairs = append(pairs, key.Hint{Key: tuiKeybindComment, Desc: tuiHelpComment})
	if ctx.state != constant.ValueMerged {
		pairs = append(pairs, key.Hint{Key: tuiKeybindClose, Desc: closeReopenHelp(ctx.state)})
	}
	pairs = append(pairs, key.Hint{Key: tuiKeybindOpen, Desc: tuiHelpOpen})
	pairs = append(pairs, key.Hint{Key: tuiKeybindCopyURL, Desc: tuiHelpCopy})
	if actionable {
		pairs = append(pairs, key.Hint{Key: tuiKeybindSlack, Desc: tuiHelpSlack})
	}

	if ok && review.HasLauncher() {
		pairs = append(pairs, key.Hint{Key: tuiKeybindReview, Desc: tuiHelpReview})
	}
	if actionable && !ctx.draft {
		pairs = append(pairs, key.Hint{Key: tuiKeybindCopilotReview, Desc: tuiHelpCopilot})
	}
	if m.diffQueueTotal > 0 {
		if len(m.diffHistory) > 0 {
			pairs = append(pairs, key.Hint{Key: tuiKeybindPrev, Desc: tuiHelpPrev})
		}
		if len(m.diffQueue) > 0 {
			pairs = append(pairs, key.Hint{Key: tuiKeybindNext, Desc: tuiHelpNext})
		}
	}
	return append(pairs, dismiss)
}

func (m tuiModel) detailHelpPairs() []key.Hint {
	pairs := []key.Hint{
		{Key: key.ArrowsVertical, Desc: tuiHelpScroll},
		{Key: tuiKeybindDiff, Desc: tuiHelpDiff},
	}
	ctx, ok := m.actionContextForKey(m.detailKey)
	actionable := ctx.actionable
	if actionable && !ctx.draft {
		pairs = append(pairs, key.Hint{Key: tuiKeybindMerge, Desc: mergeHelpForPR(&ctx.pr)})
	}
	if actionable {
		pairs = append(
			pairs,
			key.Hint{Key: tuiKeybindDraftToggle, Desc: draftToggleHelp(&ctx.pr)},
		)
	}
	if actionable && !ctx.draft && !ctx.ownPR &&
		m.approvalBlockReason(ctx.key, ctx.pr) != resultApprovalPending {
		pairs = append(
			pairs,
			key.Hint{Key: tuiKeybindApprove, Desc: approvalHelp(github.IsViewerApproved(ctx.pr))},
		)
	}
	pairs = append(pairs, key.Hint{Key: tuiKeybindComment, Desc: tuiHelpComment})
	pairs = append(pairs, key.Hint{Key: tuiKeybindOpen, Desc: tuiHelpOpen})
	pairs = append(pairs, key.Hint{Key: tuiKeybindCopyURL, Desc: tuiHelpCopy})
	if actionable {
		pairs = append(pairs, key.Hint{Key: tuiKeybindSlack, Desc: tuiHelpSlack})
	}
	if actionable && m.detail.MergeableState == constant.ValueBehind {
		pairs = append(pairs, key.Hint{Key: tuiKeybindUpdateBranch, Desc: tuiHelpUpdateBranch})
	}
	if ok && review.HasLauncher() {
		pairs = append(pairs, key.Hint{Key: tuiKeybindReview, Desc: tuiHelpReview})
	}
	if actionable && !ctx.draft {
		pairs = append(pairs, key.Hint{Key: tuiKeybindCopilotReview, Desc: tuiHelpCopilot})
	}
	prev, next := m.detailNeighbors()
	if prev >= 0 {
		pairs = append(pairs, key.Hint{Key: tuiKeybindPrev, Desc: tuiHelpPrev})
	}
	if next >= 0 {
		pairs = append(pairs, key.Hint{Key: tuiKeybindNext, Desc: tuiHelpNext})
	}
	pairs = append(pairs, key.Hint{Key: tuiKeybindQuit, Desc: tuiHelpDismiss})
	return pairs
}

// listScrollPosition gives the range of visible groups when the list overflows.
func (m tuiModel) listScrollPosition(lines []tuiListLine, viewport int) string {
	total := len(lines)
	if total <= viewport {
		return ""
	}
	start := min(m.offset, total-viewport)
	end := start + viewport - 1
	position := scrollbar.Position(lines[start].group-1, lines[end].group, lines[total-1].group)
	return m.styles.scrollPosition(position)
}

// hasFilteredRows reports whether the query returned any loaded PRs.
func (m tuiModel) hasFilteredRows() bool {
	return len(m.rows) > 0
}

func (m tuiModel) clearConfirm() tuiModel {
	m.confirmAction = ""
	m.confirmPrompt = ""
	m.confirmSubject = ""
	m.confirmURL = ""
	m.confirmCmd = nil
	m.confirmCmdFn = nil
	m.confirmOnAccept = nil
	m.confirmReview = nil
	m.confirmHasInput = false
	m.confirmInputLabel = ""
	m.confirmOptions = nil
	m.confirmOptionValues = nil
	m.confirmReviewPR = nil
	m.confirmInputValue = ""
	m.confirmInputPlaceholder = ""
	return m
}

// resolveIndex resolves a PR key to its current index in the model's row list.
// If the key matches the hint index, it returns the hint directly (fast path).
// Returns -1 if the PR is no longer in the list.
func (m tuiModel) resolveIndex(key github.PRKey, hint int) int {
	if key == "" {
		return -1
	}
	if hint >= 0 && hint < len(m.rows) && github.MakePRKey(m.rows[hint].Item.PR) == key {
		return hint
	}
	for i, row := range m.rows {
		if github.MakePRKey(row.Item.PR) == key {
			return i
		}
	}
	return -1
}

func (m tuiModel) rowKeyAt(idx int) github.PRKey {
	if idx < 0 || idx >= len(m.rows) {
		return ""
	}
	return github.MakePRKey(m.rows[idx].Item.PR)
}

// mergeRefresh replaces the model's data with fresh results while preserving
// cursor position and selections by matching on PR identity.
func (m tuiModel) mergeRefresh(newRows []render.TableRow) tuiModel {
	oldRows := m.rows

	// Try to keep cursor on the same PR.
	cursorKey := github.PRKey("")
	if m.cursor >= 0 && m.cursor < len(oldRows) {
		cursorKey = github.MakePRKey(oldRows[m.cursor].Item.PR)
	}
	screenLine := m.cursorLinePosition(m.listLines()) - m.offset
	newCursor := min(m.cursor, max(0, len(newRows)-1))
	for i, row := range newRows {
		if github.MakePRKey(row.Item.PR) == cursorKey {
			newCursor = i
			break
		}
	}

	m.rows = newRows
	m.cursor = newCursor
	m.restoreFoldedCursor()
	m.cursor = m.adjustedCursor()
	if m.offset > 0 {
		m.offset = max(0, m.cursorLinePosition(m.listLines())-screenLine)
	}
	m.offset = m.scrolledOffset()
	return m
}

// reindexRows remaps the cursor from oldRows order to newRows order using PR identity.
func (m tuiModel) reindexRows(oldRows, newRows []render.TableRow) tuiModel {
	screenLine := m.cursorLinePosition(m.listLines()) - m.offset
	if m.cursor >= 0 && m.cursor < len(oldRows) {
		key := github.MakePRKey(oldRows[m.cursor].Item.PR)
		for i, row := range newRows {
			if github.MakePRKey(row.Item.PR) == key {
				m.cursor = i
				break
			}
		}
	}
	m.cursor = min(m.cursor, max(0, len(newRows)-1))
	m.rows = newRows
	m.restoreFoldedCursor()
	m.cursor = m.adjustedCursor()
	if m.offset > 0 {
		m.offset = max(0, m.cursorLinePosition(m.listLines())-screenLine)
	}
	m.offset = m.scrolledOffset()
	return m
}

// Draw the shared table header over its column hit regions. The visible frame
// retains the column names and clips the regions at the scrollbar gutter.
func (m tuiModel) sortHeader(line string, start, width int) bloom.Child {
	cells := []bloom.Child{bloom.Fixed(start, bloom.Space())}
	count := min(len(m.sortColumns), len(m.colWidths))
	for i := range count {
		id := sortHeaderID(i, m.sortColumns[i])
		size := m.colWidths[i]
		if i < count-1 {
			size += render.ColumnGap
		}
		cells = append(cells, bloom.Fixed(size, bloom.Space()).ID(id))
	}
	label := bloom.Layer(bloom.Text(line).NoWrap()).Place(image.Rect(0, 0, width, 1))
	return bloom.Row(bloom.Fixed(width, bloom.Overlay(bloom.Row(cells...), label)))
}

func (m *tuiModel) applyListClick(click listRowClick) tea.Cmd {
	if click == (listRowClick{}) {
		return nil
	}
	lines := m.listLines()
	for pos, line := range lines {
		if click.stack != "" && click.stack == line.stackKey {
			m.toggleStack(click.stack)
			return nil
		}
		if click.pr != "" && click.pr == m.rowKeyAt(line.row) {
			m.cursor = line.row
			if pos < m.offset || pos >= m.offset+m.listViewportFor(lines) {
				m.offset = m.scrolledOffset()
			}
			if click.open {
				// Details never has a focused filter (Ctrl+C/Ctrl+D would stop quitting).
				m.filterInput.Blur()
				return m.openCurrentDetail()
			}
			return nil
		}
	}
	return nil
}

// toggleSort cycles a column through: default direction -> reverse -> off.
// Clicking a different column activates it with its default direction.
func (m tuiModel) toggleSort(col string) (tea.Model, tea.Cmd) {
	if col == "" || !slices.Contains(m.sortColumns, col) {
		return m, nil
	}

	oldRows := m.rows
	if m.sortColumn == col {
		// Already sorted by this column: cycle direction -> off.
		if m.sortAsc == defaultSortAsc(col) {
			// Currently default direction -> reverse.
			m.sortAsc = !m.sortAsc
		} else {
			// Currently reversed -> turn off.
			m.sortColumn = ""
			m.sortAsc = false
		}
	} else {
		m.sortColumn = col
		m.sortAsc = defaultSortAsc(col)
	}
	header, newRows, colWidths := m.rerender()
	m = m.reindexRows(oldRows, newRows)
	m.header = header
	m.rows = newRows
	m.colWidths = colWidths

	// Mirror sort settings into config and persist the snapshot to state.
	order := ""
	if m.sortColumn != "" {
		order = constant.ValueDesc
		if m.sortAsc {
			order = constant.ValueAsc
		}
	}
	m.cfg.TUI.Sort.Key = m.sortColumn
	m.cfg.TUI.Sort.Order = order
	if err := config.SaveTUIState(m.cfg); err != nil {
		config.WarnStateSaveErr(err, "sort settings")
	}

	return m, nil
}

type refreshSnapshot struct {
	cli      *cli.CLI
	cfg      *config.Config
	p        *render.Renderer
	tty      bool
	gql      *api.GraphQLClient
	resolver *author.Resolver
	rest     *api.RESTClient
	params   *search.Params
	width    int
	cache    *search.MetadataCache
	policy   *search.RefreshPolicy
}

func newRefreshSnapshot(m tuiModel) refreshSnapshot {
	return refreshSnapshot{
		cli:      cloneCLI(m.cli),
		cfg:      m.cfg,
		p:        m.p,
		tty:      m.tty,
		gql:      m.gql,
		resolver: m.resolver,
		rest:     m.rest,
		params:   cloneSearchParams(m.params),
		width:    m.width,
		cache:    m.metadataCache,
	}
}

// fetchAndBuild runs the search, filter, enrich, and build pipeline.
// It returns the built row models, or an error.
func (r refreshSnapshot) fetchAndBuild() ([]render.PRRowModel, error) {
	loader := search.Loader{REST: r.rest, GraphQL: func() (*api.GraphQLClient, error) {
		if r.gql == nil {
			return nil, fmt.Errorf("GraphQL client unavailable")
		}
		return r.gql, nil
	}, Cache: r.cache, Policy: r.policy, Browse: true}
	result, err := loader.Load(r.cli, r.params)
	if err != nil {
		return nil, err
	}
	return render.BuildPRRowModels(
		result.PRs,
		render.SingleOwner(r.cli.Owner.Values),
		r.resolver,
	), nil
}

// run fetches and renders fresh results. The list-result disk cache is saved
// by the Update handler once the result is accepted as current, so a stale
// refresh can never overwrite a newer snapshot.
func (r refreshSnapshot) run() refreshResultMsg {
	// A resumed session can paint its cached view before resolving teams or topics.
	if r.params == nil {
		params, err := search.BuildQuery(r.cli, r.cfg)
		if err != nil {
			return refreshResultMsg{err: err}
		}
		r.params = params
	}
	items, err := r.fetchAndBuild()
	if err != nil {
		return refreshResultMsg{err: err}
	}
	termWidth := max(0, r.width-tuiListPrefixWidth(len(items)))
	renderer := r.p.NewTableRendererWidth(r.cli, r.tty, termWidth, table.WithShowIndex(false))
	_, rows, _ := renderTUITable(renderer, items, "", false, termWidth)
	return refreshResultMsg{rows: rows, items: items, params: r.params}
}

func tuiIndexWidth(total int) int {
	return len(strconv.Itoa(max(1, total)))
}

func tuiListPrefixWidth(total int) int {
	return lg.Width(
		tuiNonCursorPrefix,
	) + tuiIndexWidth(
		total,
	) + lg.Width(
		tuiNonCursorPrefix,
	)
}

// parseMergeResult converts a mergeOrAutomerge result string to a tuiAction.
func parseMergeResult(result string) tuiAction {
	switch result {
	case action.ResultAutomerged:
		return tuiActionAutomerged
	case action.ResultEnqueued:
		return tuiActionEnqueued
	default:
		return tuiActionMerged
	}
}

// draftToggleHelp returns "mark ready" for draft PRs and "mark draft" otherwise.
func draftToggleHelp(pr *github.PullRequest) string {
	if pr != nil && pr.IsDraft {
		return tuiHelpMarkReady
	}
	return tuiHelpMarkDraft
}

// closeReopenHelp returns "reopen" for closed PRs and "close" otherwise.
func closeReopenHelp(state string) string {
	if state == constant.ValueClosed {
		return tuiHelpReopen
	}
	return tuiHelpClose
}

// mergeHelpForPR returns "merge" for ready PRs and "automerge" otherwise.
func mergeHelpForPR(pr *github.PullRequest) string {
	if pr != nil && pr.MergeStatus == github.MergeStatusReady {
		return tuiHelpMerge
	}
	return tuiHelpAutomerge
}

// batchMergeVerb returns "Merge", "Automerge", or "Merge/Automerge"
// depending on the ready-state mix of the batch.
func batchMergeVerb(targets []targetPR) string {
	var ready, notReady int
	for _, t := range targets {
		if t.pr.MergeStatus == github.MergeStatusReady {
			ready++
		} else {
			notReady++
		}
	}
	switch {
	case notReady == 0:
		return "Merge"
	case ready == 0:
		return "Automerge"
	default:
		return "Merge/Automerge"
	}
}

func cloneCSVFlag(src cli.CSVFlag) cli.CSVFlag {
	return cli.CSVFlag{Values: append([]string(nil), src.Values...)}
}

func cloneCSVFlagPtr(src *cli.CSVFlag) *cli.CSVFlag {
	if src == nil {
		return nil
	}
	cloned := cloneCSVFlag(*src)
	return &cloned
}

func cloneSearchParams(src *search.Params) *search.Params {
	if src == nil {
		return nil
	}
	cloned := *src
	return &cloned
}

func cloneCLI(src *cli.CLI) *cli.CLI {
	if src == nil {
		return nil
	}

	dst := *src
	dst.Query = append([]string(nil), src.Query...)
	dst.Owner = cloneCSVFlag(src.Owner)
	dst.Filter = append([]string(nil), src.Filter...)
	dst.Author = cloneCSVFlagPtr(src.Author)
	dst.Commenter = cloneCSVFlag(src.Commenter)
	dst.Team = cloneCSVFlag(src.Team)
	dst.Involves = cloneCSVFlag(src.Involves)
	dst.ReviewRequested = cloneCSVFlag(src.ReviewRequested)
	dst.ReviewedBy = cloneCSVFlag(src.ReviewedBy)
	dst.Columns = cloneCSVFlag(src.Columns)

	if src.Limit != nil {
		limit := *src.Limit
		dst.Limit = &limit
	}
	if src.Output != nil {
		output := *src.Output
		dst.Output = &output
	}
	if src.Sort != nil {
		sort := *src.Sort
		dst.Sort = &sort
	}
	if src.Merge != nil {
		merge := *src.Merge
		dst.Merge = &merge
	}
	if src.Draft != nil {
		draft := *src.Draft
		dst.Draft = &draft
	}

	return &dst
}

func choiceIndex(choices []filterChoice, value string) int {
	for i, c := range choices {
		if c.Value == value {
			return i
		}
	}
	return 0
}

func interactiveRefreshBaseDelay(n int, override *time.Duration) time.Duration {
	d := watchInterval(n)
	if override != nil && *override > d {
		return *override
	}
	return d
}

// refreshDelay returns the next list refresh delay using the adaptive watch-mode
// cadence plus idle-based slowdown.
func refreshDelay(n int, idle time.Duration, override *time.Duration) time.Duration {
	d := interactiveRefreshBaseDelay(n, override)
	if d < watchIdleMax && idle > 0 && idle < watchIdleDecay {
		// Linearly blend from the base interval toward watchIdleMax.
		frac := float64(idle) / float64(watchIdleDecay)
		d = time.Duration(float64(d)*(1-frac) + float64(watchIdleMax)*frac)
	} else if d < watchIdleMax && idle >= watchIdleDecay {
		d = watchIdleMax
	}
	return github.RefreshCooldownDelay(d)
}

// scheduleRefresh returns a tea.Cmd that fires a refreshTickMsg after a delay
// scaled by the number of results (reusing watch-mode intervals) and further
// slowed by user inactivity.
func scheduleRefresh(n, id int, idle time.Duration, override *time.Duration) tea.Cmd {
	d := refreshDelay(n, idle, override)
	return tea.Tick(d, func(time.Time) tea.Msg { return refreshTickMsg{id: id} })
}

func scheduleTick(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

func prItems(items []render.PRRowModel) []github.PullRequest {
	prs := make([]github.PullRequest, len(items))
	for i, item := range items {
		prs[i] = item.PR
	}
	return prs
}

func truncateTableLine(line string, width int, method cansi.Method) string {
	if width <= 0 || method == cansi.GraphemeWidth {
		return method.Truncate(line, width, render.ValueEllipsis)
	}
	if len(line) <= width || method.StringWidth(line) <= width {
		return line
	}
	clipped := method.Truncate(line, width, render.ValueEllipsis)
	if clipped == line {
		// x/ansi v0.12.0 checks grapheme width even in WC-width mode. Force
		// its ANSI-aware cutter past that check. The original already overflows.
		clipped = method.Truncate(line+strings.Repeat(" ", width+1), width, render.ValueEllipsis)
	}
	return clipped
}

func diffHeader(title, status string) bloom.Child {
	const gap = 2
	label := bloom.Text(title).Truncate()
	return bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		if status == "" ||
			ctx.Width() < diffHeaderMinTitle+gap+ctx.WidthMethod().StringWidth(status) {
			return label
		}
		return bloom.Row(bloom.Fill(label), bloom.Text(status).NoWrap()).Gap(gap)
	})
}

// renderReviewBadge renders the PR's review decision, unless another pill
// already says the same thing.
func renderReviewBadge(pr github.PullRequest, needsViewer bool) string {
	if !pr.ReviewDecisionLoaded {
		return ""
	}
	status := github.ResolveStatus(pr)
	switch pr.ReviewDecision {
	case constant.ReviewRequired:
		if needsViewer || status == github.ResolvedBlocked {
			return ""
		}
		return statusBadge("Review required", "", render.ColorGitHubAttention, render.StyleWarning)
	case constant.ReviewApproved:
		if status == github.ResolvedReady {
			return ""
		}
		return statusBadge("Approved", "", render.ColorGitHubOpen, render.StyleGreen)
	case constant.ReviewChanges:
		if status == github.ResolvedBlocked {
			return ""
		}
		return statusBadge("Changes requested", "", render.ColorGitHubClosed, render.StyleClosed)
	}
	return ""
}

func requestWindowSizeCmd() tea.Cmd {
	return tea.RequestWindowSize
}

func renderHeadBranch(pr github.PullRequest) string {
	label := render.StyleText.Render(pr.HeadRefName)
	if pr.HeadRepoNWO == "" {
		return label
	}
	link := url.URL{
		Scheme: "https", Host: "github.com", Path: "/" + pr.HeadRepoNWO + "/tree/" + pr.HeadRefName,
	}
	return xansi.Force().Hyperlink(link.String(), label)
}

func renderReviewIcon(review action.PRReview) string {
	icon := render.ActiveIcons.Commented
	switch review.State {
	case constant.ReviewApproved:
		if render.ActiveIcons == render.IconsNerd {
			return render.StyleOK.Render(render.ActiveIcons.Approved)
		}
		return render.ActiveIcons.Approved
	case constant.ReviewChanges:
		icon = render.ActiveIcons.Rejected
	case constant.ReviewDismissed:
		icon = render.ActiveIcons.Dismissed
	}
	if author.IsBot(review.User) && icon == render.ActiveIcons.Commented {
		return render.ActiveIcons.Copilot
	}
	return icon
}

func statusBadge(label, glyph string, background color.Color, fallback lg.Style) string {
	text := statusPrefix(glyph) + label
	if render.ActiveIcons.PillLeft == "" {
		return fallback.Render(text)
	}
	body := lg.NewStyle().
		Foreground(render.ColorGitHubOnEmphasis).
		Background(background).
		Bold(true).
		Render(text)
	return pillWrap(body, background, false)
}

func statusPrefix(glyph string) string {
	if glyph == "" {
		return ""
	}
	return glyph + " "
}

func renderEstimatedHeader(
	renderer *table.Renderer[render.PRRowModel],
	termWidth int,
) (string, []int) {
	cols := renderer.Columns()
	if len(cols) == 0 {
		return "", nil
	}
	colNames := make([]string, len(cols))
	for i, col := range cols {
		colNames[i] = col.Name
	}
	compact := render.CompactTimeAtWidth(termWidth) && render.HasTimeColumns(colNames)
	sampleWidths := make([]int, len(cols))
	for i, col := range cols {
		sampleWidths[i] = render.EstimatedColumnWidth(col.Name, compact)
	}
	return renderer.RenderHeaderOnly(sampleWidths)
}

func renderTUITable(
	renderer *table.Renderer[render.PRRowModel],
	items []render.PRRowModel,
	sortColumn string,
	sortAsc bool,
	termWidth int,
) (string, []render.TableRow, []int) {
	if len(items) == 0 {
		header, colWidths := renderEstimatedHeader(renderer, termWidth)
		return header, nil, colWidths
	}

	rt := renderer.Render(items)
	rows := rt.Rows
	if sortColumn != "" {
		rows = table.SortRows(rows, renderer.Columns(), sortColumn, sortAsc)
	}
	return rt.Header, rows, rt.ColWidths
}

// styledRef returns a bold, hyperlinked PR ref for use in confirm prompts.
func styledRef(pr *github.PullRequest) string {
	ref := render.StyleRef.Bold(true).Render(pr.Ref())
	return xansi.Force().Hyperlink(pr.URL, ref)
}

// rowFilterText returns the semantic text for a row, used for filtering.
func rowFilterText(row render.TableRow) string {
	parts := make([]string, 0, len(row.Cells))
	for _, cell := range row.Cells {
		if cell.Plain != "" {
			parts = append(parts, cell.Plain)
		}
	}
	return strings.Join(parts, " ")
}

func sortHeaderID(index int, name string) bloom.ID {
	return bloom.ID(sortHeaderPrefix + strconv.Itoa(index) + "/" + name)
}

// defaultSortAsc returns the natural sort direction for a column.
// Time columns default to descending (newest first); strings to ascending (A-Z).
func defaultSortAsc(column string) bool {
	switch column {
	case constant.ValueUpdated, constant.ValueCreated:
		return false
	default:
		return true
	}
}

// Resumed sessions restore their own list and queue. New diff queues need live
// membership because their navigation order is fixed when they open.
func initialTUISnapshot(
	cli *cli.CLI,
	params *search.Params,
	saved *savedSession,
) ([]github.PullRequest, time.Time) {
	if saved != nil {
		return xslices.Map(saved.PRs, search.CachedPullRequest.PullRequest), saved.LastRefresh
	}
	if cli.Diff {
		return nil, time.Time{}
	}
	prs, at, err := search.LoadResultSnapshot(cli, params, search.TUIResultCacheMaxAge)
	if err != nil {
		clog.Debug().Err(err).Msg("list cache load failed")
	}
	return prs, at
}

// runTui launches the interactive TUI.
func runTui(
	p *render.Renderer,
	clients *github.Clients,
	cli *cli.CLI,
	cfg *config.Config,
	tty bool,
	terminalEnv []string,
	s spinner,
) error {
	// Overlay persisted TUI state (sort, filters, auto-refresh) onto config so
	// the user's last interactive choices take precedence over config defaults.
	if st, err := config.LoadTUIState(); err != nil {
		clog.Warn().Err(err).Msg("Failed to load TUI state")
	} else {
		config.ApplyTUIState(cfg, st)
	}

	// Apply persisted TUI filter defaults before the initial fetch.
	var saved *savedSession
	if cli.ResumeSession != "" {
		if root, rootErr := sessionRoot(); rootErr == nil {
			saved = loadSession(root, cli.ResumeSession)
		}
	}
	var params *search.Params
	if saved != nil {
		saved.applySettings(cli, cfg)
	} else {
		var err error
		params, err = initialTUISearchQuery(cli, cfg)
		if err != nil {
			return err
		}
	}

	resolver := author.NewResolver(cfg)
	gql, err := clients.GraphQL()
	if err != nil {
		return err
	}

	type fetchResult struct {
		rows      []render.TableRow
		items     []render.PRRowModel
		header    string
		colWidths []int
		cache     *search.MetadataCache
		err       error
	}

	buildInitialResult := func(prs []github.PullRequest, cache *search.MetadataCache) fetchResult {
		items := render.BuildPRRowModels(prs, render.SingleOwner(cli.Owner.Values), resolver)
		initWidth := max(0, xterminal.Width(os.Stdout)-tuiListPrefixWidth(len(items)))
		renderer := p.NewTableRendererWidth(cli, tty, initWidth, table.WithShowIndex(false))
		header, rows, colWidths := renderTUITable(renderer, items, "", false, initWidth)
		return fetchResult{
			rows: rows, items: items, header: header, colWidths: colWidths, cache: cache,
		}
	}

	cache := search.NewMetadataCache()
	cachedPRs, cachedAt := initialTUISnapshot(cli, params, saved)
	cachedOK := saved != nil || !cachedAt.IsZero()

	var r fetchResult
	if cachedOK {
		r = buildInitialResult(cachedPRs, cache)
	} else {
		r = withSpinner(tty && !cli.Debug, s, func(func()) fetchResult {
			snapshot := refreshSnapshot{
				cli:      cli,
				cfg:      cfg,
				p:        p,
				tty:      tty,
				gql:      gql,
				resolver: resolver,
				rest:     clients.REST,
				params:   params,
				width:    xterminal.Width(os.Stdout),
				cache:    cache,
			}
			items, searchErr := snapshot.fetchAndBuild()
			if searchErr != nil {
				return fetchResult{err: searchErr, cache: cache}
			}
			if saveErr := search.SaveResultCache(cli, params, prItems(items)); saveErr != nil {
				clog.Debug().Err(saveErr).Msg("list cache save failed")
			}
			initWidth := max(0, snapshot.width-tuiListPrefixWidth(len(items)))
			renderer := p.NewTableRendererWidth(cli, tty, initWidth, table.WithShowIndex(false))
			header, rows, colWidths := renderTUITable(renderer, items, "", false, initWidth)
			return fetchResult{
				rows: rows, items: items, header: header, colWidths: colWidths, cache: cache,
			}
		})
	}

	if r.err != nil {
		return r.err
	}

	actions := action.NewRunner(clients.REST, gql)

	fi := textinput.New()
	fi.Prompt = ""
	fiStyles := fi.Styles()
	fiStyles.Focused.Text = render.StyleFilter
	fiStyles.Blurred.Text = render.StyleFilter
	fiStyles.Cursor.Color = render.ColorFilter
	fi.SetStyles(fiStyles)

	// Resolve current user login eagerly so it's cached for View calls.
	var login string
	if saved != nil {
		login = saved.Login
	} else {
		login, _ = github.CurrentLogin(clients.REST)
	}

	model := tuiModel{
		screen:          newTUIScreen(p.WidthMethod()),
		rows:            r.rows,
		header:          r.header,
		colWidths:       r.colWidths,
		actions:         actions,
		login:           login,
		autoRefresh:     cfg.TUI.AutoRefresh.Enabled,
		lastInteraction: time.Now(),
		lastRefreshAt:   time.Now(),
		spinner:         buildSpinner(cfg.Spinner),
		styles:          newTuiStyles(),
		selected:        make(github.PRKeys),
		collapsedStacks: foldedStackKeys(cfg.TUI.FoldedStacks),
		filterInput:     fi,
		p:               p,
		cli:             cli,
		cfg:             cfg,
		tty:             tty,
		resolver:        resolver,
		rest:            clients.REST,
		gql:             gql,
		params:          params,
		metadataCache:   r.cache,
	}

	if stateErr := model.loadInlineState(login); stateErr != nil {
		clog.Warn().Err(stateErr).Msg("Failed to load inline review state")
	}
	model.replaceListItems(r.items)
	model.eventStreams = event.NewStreams(
		cfg.Features.EventStreams,
		event.DiffTypes(cfg.TUI.Diff),
		clients.Events,
	)
	defer model.eventStreams.Close()

	// Apply persisted sort and stack settings before showing the first frame.
	model.sortColumn = cfg.TUI.Sort.Key
	model.sortAsc = cfg.TUI.Sort.Order == constant.ValueAsc
	model.header, model.rows, model.colWidths = model.rerender()
	if visible := model.visibleIndices(); len(visible) > 0 {
		model.cursor = visible[0]
	}
	if cachedOK {
		model.lastRefreshAt = cachedAt
		if saved != nil {
			saved.restore(&model)
		} else {
			model.initCmd = model.startRefresh(false)
		}
	}
	// Restoring a session takes precedence, including a deliberate return to the list.
	startDiff := cli.Diff && (saved == nil || saved.View == tuiViewDiff || cli.DiffOnly())
	if startDiff && model.view == tuiViewList && !model.startInDiff() && cli.DiffOnly() {
		fmt.Fprintln(os.Stderr, "No pull requests found")
		return nil
	}
	var prog *tea.Program
	sw := scrollwheel.New(resolveWheelTarget, func(msg tea.Msg) {
		if prog != nil {
			prog.Send(msg)
		}
	})
	defer sw.Stop()

	opts := []tea.ProgramOption{
		tea.WithEnvironment(terminalEnv),
		tea.WithFPS(tuiRenderFPS),
		tea.WithFilter(textFieldWheelFilter(sw.Filter)),
	}
	if cli.Color == clog.ColorNever || cli.Color == clog.ColorAlways {
		opts = append(opts, tea.WithColorProfile(lg.Writer.Profile))
	}
	if cli.Diff && xterminal.Is(os.Stdout) && supportsDECDiffBanner() {
		model.nativeDiffText = true
		opts = append(opts, tea.WithOutput(&diffBannerOutput{File: os.Stdout}))
	}
	prog = tea.NewProgram(model, opts...)
	final, err := prog.Run()
	if err != nil {
		return fmt.Errorf("interactive TUI: %w", err)
	}
	if m, ok := final.(tuiModel); ok && m.exitErr != nil {
		return m.exitErr
	}
	return app.ErrCanceled
}
