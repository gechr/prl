package github

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gechr/prl/internal/constant"
)

// Bot author constants.
const (
	BotName   = "Bot"   // Display name indicating a bot in config authors.
	BotSuffix = "[bot]" // Suffix for GitHub bot accounts.
)

const (
	MergeStatusUnknown         MergeStatus = iota
	MergeStatusReady                       // CI passing + approved
	MergeStatusBlocked                     // CI passing, awaiting review/approval
	MergeStatusCIPending                   // CI in progress
	MergeStatusCIFailed                    // CI failed or errored
	MergeStatusConflict                    // merge conflicts with base branch
	MergeStatusCIError                     // a workflow failed to start; no check failed
	MergeStatusBehind                      // CI passing + approved, but the base requires an up-to-date head
	MergeStatusApprovedBlocked             // approved, but GitHub reports a merge blocker
	MergeStatusConversations               // required review conversations remain open
)

const (
	ResolvedClosed          ResolvedStatus = iota
	ResolvedMerged                         // merged
	ResolvedDraft                          // open + draft
	ResolvedDraftCIFail                    // open + draft + CI failed
	ResolvedReady                          // open + CI pass + approved
	ResolvedCIPending                      // open + CI in progress
	ResolvedCIFailed                       // open + CI failed
	ResolvedCIError                        // open + workflow failed to start
	ResolvedBlocked                        // open + awaiting review
	ResolvedConflict                       // open + merge conflicts
	ResolvedBehind                         // open + CI pass + approved, but out of date
	ResolvedUnknown                        // unknown state
	ResolvedApprovedBlocked                // open + approved, but blocked from merging
	ResolvedConversations                  // open + blocked by required conversation resolution
)

const (
	SortName SortField = iota
	SortCreated
	SortUpdated
)

const (
	StateOpen State = iota
	StateClosed
	StateReady
	StateMerged
	StateAll
)

const (
	CINone CIStatus = iota
	CISuccess
	CIFailure
	CIPending
)

const (
	CIConclusionActionRequired = "action_required"
	CIConclusionCancelled      = "cancelled"
	CIConclusionNeutral        = "neutral"
	CIConclusionSkipped        = "skipped"
	CIConclusionStale          = "stale"
	CIConclusionTimedOut       = "timed_out"
	CIStatusFailure            = "failure"
	CIStatusPending            = "pending"
	CIStatusSuccess            = "success"
	CIFilterNotFailing         = "!" + CIStatusFailure
)

// RefSingleOwner is set when all results belong to a single owner,
// causing Ref to omit the owner prefix for brevity.
var RefSingleOwner string

// ciStatuses lists the filterable CI statuses in canonical order.
var ciStatuses = [...]CIStatus{CISuccess, CIFailure, CIPending}

// MergeStatus represents the CI/review readiness of a PR.
type MergeStatus int

func (m MergeStatus) String() string {
	switch m {
	case MergeStatusUnknown:
		return constant.ValueUnknown
	case MergeStatusReady:
		return constant.ValueReady
	case MergeStatusBlocked, MergeStatusApprovedBlocked:
		return constant.ValueBlocked
	case MergeStatusConversations:
		return constant.ValueUnresolvedConversations
	case MergeStatusCIPending:
		return valueMergeCIPending
	case MergeStatusCIFailed:
		return valueMergeCIFailed
	case MergeStatusConflict:
		return valueConflict
	case MergeStatusCIError:
		return valueMergeCIError
	case MergeStatusBehind:
		return constant.ValueBehind
	}
	return "unknown"
}

func (m MergeStatus) MarshalJSON() ([]byte, error) {
	return []byte(`"` + m.String() + `"`), nil
}

// ResolvedStatus is the fully resolved display status of a PR,
// combining State, MergeStatus, and IsDraft into a single value.
type ResolvedStatus uint8

type Author struct {
	Login string `json:"login"`
}

type Label struct {
	Name string `json:"name"`
}

// PullRequest represents a GitHub pull request.
type PullRequest struct {
	Automerge      bool        `json:"automerge"`
	Author         Author      `json:"author"`
	CreatedAt      time.Time   `json:"createdAt"`
	IsDraft        bool        `json:"draft"`
	Labels         []Label     `json:"labels"`
	MergeStatus    MergeStatus `json:"mergeStatus"`
	NodeID         string      `json:"-"`
	Number         int         `json:"number"`
	HeadSHA        string      `json:"-"`
	HeadRefName    string      `json:"-"`
	BaseRefName    string      `json:"-"`
	HeadRepoNWO    string      `json:"-"`
	Stack          *Stack      `json:"-"`
	StackPosition  int         `json:"-"`
	ReviewDecision string      `json:"-"`
	Repository     Repository  `json:"repository"`
	State          string      `json:"state"`
	Title          string      `json:"title"`
	TitleRaw       string      `json:"-"`
	UpdatedAt      time.Time   `json:"updatedAt"`
	URL            string      `json:"url"`

	RequestedRef    string    `json:"-"` // original CLI reference when GitHub redirects a renamed repository
	StatusFetchedAt time.Time `json:"-"` // last successful merge/review status read
	AwaitingChecks  bool      `json:"-"` // latest status read found no CI state on this head
	HeadValidated   bool      `json:"-"` // direct head read in this fetch, never persisted
	AutomergeLoaded bool      `json:"-"`
	// Behind is whether the base branch requires the head to be brought up
	// to date before merging.
	Behind               bool `json:"-"`
	ReviewDecisionLoaded bool `json:"-"`
	ViewerApproved       bool `json:"-"`
	ViewerApprovalLoaded bool `json:"-"`
	ViewerIsAuthor       bool `json:"-"`
}

// Ref returns a short GitHub-style reference.
// When a single owner is active, returns "repo#123"; otherwise "owner/repo#123".
func (pr PullRequest) Ref() string {
	name := pr.Repository.NameWithOwner
	if RefSingleOwner != "" {
		name = pr.Repository.Name
	}
	return fmt.Sprintf("%s#%d", name, pr.Number)
}

type Repository struct {
	Name          string `json:"name"`
	NameWithOwner string `json:"nameWithOwner"`
}

// SortField determines the sort order for results.
type SortField int

func (f SortField) String() string {
	switch f {
	case SortName:
		return constant.ValueName
	case SortCreated:
		return constant.ValueCreated
	case SortUpdated:
		return constant.ValueUpdated
	default:
		return constant.ValueUnknown
	}
}

// State filters pull requests by state.
type State int

func (s State) String() string {
	switch s {
	case StateOpen:
		return constant.ValueOpen
	case StateClosed:
		return constant.ValueClosed
	case StateMerged:
		return constant.ValueMerged
	case StateAll:
		return constant.ValueAll
	case StateReady:
		return constant.ValueReady
	default:
		return constant.ValueUnknown
	}
}

// CIStatus represents CI check status.
type CIStatus int

func (c CIStatus) String() string {
	switch c {
	case CISuccess:
		return CIStatusSuccess
	case CIFailure:
		return CIStatusFailure
	case CIPending:
		return CIStatusPending
	case CINone:
		return ""
	}
	return ""
}

// CIFilter selects PRs by CI status. A PR must match one of the included
// statuses (when any are set) and none of the excluded ones.
type CIFilter struct {
	include []CIStatus
	exclude []CIStatus
}

// Active reports whether the filter constrains anything.
func (f CIFilter) Active() bool {
	return len(f.include) > 0 || len(f.exclude) > 0
}

// Matches reports whether a PR's enriched MergeStatus satisfies the filter.
// PRs without a CI status (unknown, conflict) only pass exclusion-only filters.
func (f CIFilter) Matches(pr PullRequest) bool {
	if len(f.include) > 0 && !slices.ContainsFunc(f.include, func(ci CIStatus) bool {
		return MatchesCI(pr, ci)
	}) {
		return false
	}
	return !slices.ContainsFunc(f.exclude, func(ci CIStatus) bool {
		return MatchesCI(pr, ci)
	})
}

// String returns the canonical form: included statuses, then negated ones.
func (f CIFilter) String() string {
	return f.Join(func(ci CIStatus) string { return ci.String() })
}

// Join renders each status with name and negates excluded ones with "!".
func (f CIFilter) Join(name func(CIStatus) string) string {
	parts := make([]string, 0, len(f.include)+len(f.exclude))
	for _, ci := range f.include {
		parts = append(parts, name(ci))
	}
	for _, ci := range f.exclude {
		parts = append(parts, "!"+name(ci))
	}
	return strings.Join(parts, ",")
}

// NeedsReview reports whether a PR is awaiting review rather than ready to
// merge, still a draft, or waiting for requested changes.
func NeedsReview(pr PullRequest) bool {
	if !strings.EqualFold(pr.State, constant.ValueOpen) || pr.IsDraft ||
		pr.MergeStatus == MergeStatusReady {
		return false
	}
	return !pr.ReviewDecisionLoaded ||
		(pr.ReviewDecision != constant.ReviewApproved && pr.ReviewDecision != constant.ReviewChanges)
}

// ResolveStatus maps a PullRequest to its display status.
func ResolveStatus(pr PullRequest) ResolvedStatus {
	state := strings.ToLower(pr.State)
	if state == constant.ValueClosed {
		return ResolvedClosed
	}
	if state == constant.ValueMerged {
		return ResolvedMerged
	}
	if state != constant.ValueOpen {
		return ResolvedUnknown
	}
	if pr.IsDraft {
		if pr.MergeStatus == MergeStatusCIFailed {
			return ResolvedDraftCIFail
		}
		return ResolvedDraft
	}
	switch pr.MergeStatus {
	case MergeStatusReady:
		return ResolvedReady
	case MergeStatusCIPending:
		return ResolvedCIPending
	case MergeStatusCIFailed:
		return ResolvedCIFailed
	case MergeStatusCIError:
		return ResolvedCIError
	case MergeStatusBlocked:
		return ResolvedBlocked
	case MergeStatusApprovedBlocked:
		return ResolvedApprovedBlocked
	case MergeStatusConversations:
		return ResolvedConversations
	case MergeStatusConflict:
		return ResolvedConflict
	case MergeStatusBehind:
		return ResolvedBehind
	case MergeStatusUnknown:
		return ResolvedUnknown
	}
	return ResolvedUnknown
}

func ParseSortField(s string) (SortField, bool) {
	switch s {
	case constant.ValueName, "n":
		return SortName, true
	case constant.ValueCreated, "c":
		return SortCreated, true
	case constant.ValueUpdated, "u":
		return SortUpdated, true
	default:
		return 0, false
	}
}

func ParseState(s string) (State, bool) {
	switch s {
	case constant.ValueOpen, "o":
		return StateOpen, true
	case constant.ValueClosed, "c":
		return StateClosed, true
	case constant.ValueReady, "r":
		return StateReady, true
	case constant.ValueMerged, "m":
		return StateMerged, true
	case constant.ValueAll, constant.ValueAny, "a":
		return StateAll, true
	default:
		return 0, false
	}
}

func ParseCIStatus(s string) (CIStatus, bool) {
	switch s {
	case CIStatusSuccess, "s", "pass", "passed":
		return CISuccess, true
	case CIStatusFailure, "f", "fail", "failed":
		return CIFailure, true
	case CIStatusPending, "p":
		return CIPending, true
	default:
		return 0, false
	}
}

// ParseCIFilter parses a comma-separated list of CI statuses, each optionally
// negated with a leading "!" or "-" (e.g. "!failure" or "success,pending").
// Every token is canonicalised before a status that is both included and
// excluded cancels out. Empty tokens, bare negators and unknown statuses are
// rejected.
func ParseCIFilter(s string) (CIFilter, bool) {
	if strings.TrimSpace(s) == "" {
		return CIFilter{}, true
	}
	var include, exclude [len(ciStatuses) + 1]bool
	for token := range strings.SplitSeq(s, ",") {
		token = strings.TrimSpace(token)
		value := strings.TrimLeft(token, "-!")
		if value == "" {
			return CIFilter{}, false
		}
		status, ok := ParseCIStatus(value)
		if !ok {
			return CIFilter{}, false
		}
		if value != token {
			exclude[status] = true
		} else {
			include[status] = true
		}
	}
	var f CIFilter
	for _, status := range ciStatuses {
		if include[status] && exclude[status] {
			continue
		}
		if include[status] {
			f.include = append(f.include, status)
		}
		if exclude[status] {
			f.exclude = append(f.exclude, status)
		}
	}
	return f, true
}

// OwnerRepo splits NameWithOwner into owner and repo.
func OwnerRepo(pr PullRequest) (string, string) {
	const numParts = 2
	parts := strings.SplitN(pr.Repository.NameWithOwner, "/", numParts)
	if len(parts) == numParts {
		return parts[0], parts[1]
	}
	return "", pr.Repository.Name
}
