package action

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	cfx "github.com/gechr/clog/fx"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/desktop"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
)

const (
	ApprovePosted           ApproveOutcome = iota // submitted an approving review
	ApproveAlreadyViewer                          // the viewer had already approved
	ApproveSkippedAggregate                       // viewer state unknown; others' approvals suffice
)

const CIStatusCompleted = "completed"

const (
	valueDeleted = "deleted"
	ValueRemoved = "removed"
	// KeyAfter is the GraphQL pagination cursor variable.
	KeyAfter            = "after"
	mediaTypeGitHubDiff = "application/vnd.github.diff"
	ResultAutomerged    = "Automerge enabled"
	ResultEnqueued      = "Enqueued"
	ResultMerged        = "Merged"
)

const (
	checksSuccess checkState = iota
	checksPending
	checksFailed
	checksNone
)

// Check sort priorities: failures first, in-progress, successes, skipped last.
const (
	checkOrderFailure    = iota // 0
	checkOrderInProgress        // 1
	checkOrderSuccess           // 2
	checkOrderSkipped           // 3
)

const (
	forceMergeInterval   = 5 * time.Second // polling interval for check status
	forceMergeMaxRetries = 3               // silent retry attempts for the merge mutation
)

// GitHub API status values.
const (
	valueCIInProgress = "IN_PROGRESS"
	valueCIQueued     = "QUEUED"
	valueCIUnknown    = "UNKNOWN"
)

var ErrReviewChanged = errors.New("the pull request changed, review its current revision")

// HintError wraps an error with a command suggestion for the user.
// The TUI displays the hint as an info popover instead of a hard failure.
type HintError struct {
	Err  error
	Hint string
}

func (e *HintError) Error() string { return e.Err.Error() }

func (e *HintError) Unwrap() error { return e.Err }

// BranchKeptError reports a PR that closed but whose head branch was not deleted.
type BranchKeptError struct {
	Reason string
	Err    error // nil when the branch was kept on purpose
}

// Detail describes the kept branch without restating that the PR closed.
func (e *BranchKeptError) Detail() string {
	if e.Err != nil {
		return fmt.Sprintf("branch kept (%s): %v", e.Reason, e.Err)
	}
	return "branch kept (" + e.Reason + ")"
}

func (e *BranchKeptError) Error() string { return "PR closed, " + e.Detail() }

func (e *BranchKeptError) Unwrap() error { return e.Err }

// Runner executes PR actions using GitHub REST and GraphQL APIs.
type Runner struct {
	REST *api.RESTClient    `json:"-"`
	GQL  *api.GraphQLClient `json:"-"`

	currentLoginOnce sync.Once
	currentLogin     string
	currentLoginErr  error

	diffClientOnce sync.Once
	DiffClient     *api.RESTClient `json:"-"`
	diffClientErr  error
}

// NewRunner creates an Runner with the given API clients.
// gql may be nil if no GraphQL actions are needed.
func NewRunner(rest *api.RESTClient, gql *api.GraphQLClient) *Runner {
	return &Runner{REST: rest, GQL: gql}
}

// Execute runs PR actions (approve, close, merge, etc.) on the given PRs.
func (a *Runner) Execute(cli *cli.CLI, prs []github.PullRequest) error {
	if len(prs) == 0 {
		return nil
	}

	if err := cli.ValidateApprovalUpdate(); err != nil {
		return err
	}

	if cli.Unsubscribe && len(cli.ReviewRequested.Values) == 0 {
		if _, err := a.cachedCurrentLogin(); err != nil {
			return err
		}
	}

	revisions := make([]*DiffComparison, len(prs))
	if cli.Approve {
		for i, pr := range prs {
			revisions[i] = SelectedPRHead(pr)
		}
	}
	if cli.Approve && a.GQL != nil {
		if err := search.EnsureReviewDecisions(a.GQL, prs); err != nil {
			clog.Debug().Err(err).Msg("Failed to preload review decisions")
		}
	}

	// Phase 1: Comments (if --comment without --close)
	if cli.Comment != "" && !cli.Close {
		if err := a.runParallel(prs, func(_ int, pr github.PullRequest) error {
			owner, repo := github.OwnerRepo(pr)
			if err := a.Comment(owner, repo, pr.Number, cli.Comment); err != nil {
				return err
			}
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Commented")
			return nil
		}); err != nil {
			return err
		}
	}

	// Phase 2: All other actions (parallel per-PR)
	if err := a.runParallel(prs, func(i int, pr github.PullRequest) error {
		return a.executeForPR(cli, pr, revisions[i])
	}); err != nil {
		return err
	}

	// Phase 3: Force-merge (parallel per-PR so multiple selections wait concurrently)
	var forceMergeErr error
	if cli.ForceMerge {
		forceMergeErr = a.forceMergeAll(prs, revisions)
	}

	// Phase 4: Open in browser (if --open)
	if cli.Open {
		urls := make([]string, len(prs))
		for i, pr := range prs {
			urls[i] = pr.URL
		}
		if err := desktop.OpenURL(urls...); err != nil {
			return fmt.Errorf("failed to open browser: %w", err)
		}
	}

	return forceMergeErr
}

// REST actions

func (a *Runner) Comment(owner, repo string, number int, body string) error {
	path := fmt.Sprintf("repos/%s/%s/issues/%d/comments", owner, repo, number)
	return a.REST.Post(path, jsonBody(map[string]string{constant.KeyBody: body}), nil)
}

func (a *Runner) ApprovePRAt(
	pr github.PullRequest,
	comparison *DiffComparison,
) (ApproveOutcome, error) {
	owner, repo := github.OwnerRepo(pr)
	if comparison == nil {
		comparison = SelectedPRHead(pr)
	}

	// Re-check unless already known approved: list data can be stale (another
	// client, or an approve-and-merge whose merge leg failed).
	if !pr.ViewerApproved && a.GQL != nil && pr.NodeID != "" {
		snapshot := []github.PullRequest{pr}
		_, err := search.HydrateMetadata(
			a.GQL,
			snapshot,
			search.MetadataRequest{ViewerApproval: true},
		)
		if err == nil {
			pr = snapshot[0]
		}
	}

	if github.IsViewerApproved(pr) {
		return ApproveAlreadyViewer, nil
	}
	if !pr.ViewerApprovalLoaded && a.aggregateApproved(pr) {
		return ApproveSkippedAggregate, nil
	}

	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, pr.Number)
	head, err := comparison.checkedHead(a, path, ErrReviewChanged)
	if err != nil {
		return ApprovePosted, err
	}
	body := map[string]string{"event": "APPROVE", "commit_id": head}
	return ApprovePosted, a.REST.Post(path+"/reviews", jsonBody(body), nil)
}

func (a *Runner) ReopenPR(owner, repo string, number int) error {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	return a.REST.Patch(
		path,
		jsonBody(map[string]string{constant.ColState: constant.ValueOpen}),
		nil,
	)
}

// ClosePR closes a PR, posting comment first when given, and optionally
// deletes its head branch. A PR that closed but kept its branch returns a
// *BranchKeptError.
func (a *Runner) ClosePR(
	owner, repo string,
	number int,
	comment string,
	deleteBranch bool,
) error {
	head, err := a.ClosePRHead(owner, repo, number, comment)
	if err != nil || !deleteBranch {
		return err
	}
	return a.DeleteHeadBranch(head)
}

// ClosePRHead closes a PR, posting comment first when given, and returns its head.
func (a *Runner) ClosePRHead(
	owner, repo string,
	number int,
	comment string,
) (PRHead, error) {
	if comment != "" {
		if err := a.Comment(owner, repo, number, comment); err != nil {
			return PRHead{}, fmt.Errorf("comment: %w", err)
		}
	}

	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	var pr struct {
		Head PRHead `json:"head"`
	}
	if err := a.REST.Patch(
		path,
		jsonBody(map[string]string{constant.ColState: constant.ValueClosed}),
		&pr,
	); err != nil {
		return PRHead{}, fmt.Errorf("close PR: %w", err)
	}
	return pr.Head, nil
}

// DeleteHeadBranch deletes the head branch of a closed PR. Like GitHub's own
// button, it keeps a branch that another open PR still uses, and it keeps the
// branch whenever that check is inconclusive. Failures return a
// *BranchKeptError, since the PR itself has closed.
func (a *Runner) DeleteHeadBranch(head PRHead) error {
	// A deleted fork has taken its branch with it.
	if head.Ref == "" || head.Repo == nil || head.Repo.FullName == "" {
		return nil
	}
	// The branch lives in the head repository, which differs from the base
	// for fork PRs.
	headOwner, headName, ok := strings.Cut(head.Repo.FullName, "/")
	if !ok {
		return &BranchKeptError{Reason: "unknown head repository " + head.Repo.FullName}
	}
	type openPRs struct {
		Nodes []struct {
			Number     int `json:"number"`
			Repository struct {
				NameWithOwner string `json:"nameWithOwner"`
			} `json:"repository"`
		} `json:"nodes"`
	}
	var result struct {
		Repository *struct {
			Ref *struct {
				AssociatedPullRequests openPRs `json:"associatedPullRequests"`
			} `json:"ref"`
			PullRequests openPRs `json:"pullRequests"`
		} `json:"repository"`
	}
	// associatedPullRequests finds open PRs from this exact branch into any
	// repository, and pullRequests finds PRs stacked on it, which must live
	// in the head repository.
	if err := a.GQL.Do(
		`query BranchUsers($owner: String!, $name: String!, $qualified: String!, $ref: String!) {
			repository(owner: $owner, name: $name) {
				ref(qualifiedName: $qualified) {
					associatedPullRequests(states: OPEN, first: 1) {
						nodes { number repository { nameWithOwner } }
					}
				}
				pullRequests(baseRefName: $ref, states: OPEN, first: 1) {
					nodes { number repository { nameWithOwner } }
				}
			}
		}`,
		map[string]any{
			"owner":     headOwner,
			"name":      headName,
			"qualified": "refs/heads/" + head.Ref,
			"ref":       head.Ref,
		},
		&result,
	); err != nil {
		return &BranchKeptError{Reason: "checking for other PRs failed", Err: err}
	}
	if result.Repository == nil || result.Repository.Ref == nil {
		return nil // the branch is already gone
	}
	for _, users := range []openPRs{
		result.Repository.Ref.AssociatedPullRequests,
		result.Repository.PullRequests,
	} {
		if len(users.Nodes) > 0 {
			user := users.Nodes[0]
			return &BranchKeptError{Reason: fmt.Sprintf(
				"%s#%d still uses it", user.Repository.NameWithOwner, user.Number,
			)}
		}
	}
	segments := strings.Split(head.Ref, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	refPath := "repos/" + head.Repo.FullName + "/git/refs/heads/" + strings.Join(segments, "/")
	if err := a.REST.Delete(refPath, nil); err != nil {
		return &BranchKeptError{Reason: "deleting it failed", Err: err}
	}
	return nil
}

// MergeOrAutomerge executes merge fallbacks using GitHub's API responses rather
// than the UI-oriented MergeStatus heuristic:
//   - try direct merge first
//   - then try merge queue
//   - then try enabling auto-merge
//
// Returns the log message on success.
func (a *Runner) MergeOrAutomerge(owner, repo string, pr github.PullRequest) (string, error) {
	return a.MergeOrAutomergeAt(owner, repo, pr, nil)
}

func (a *Runner) MergeOrAutomergeAt(
	owner, repo string,
	pr github.PullRequest,
	comparison *DiffComparison,
) (string, error) {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, pr.Number)
	head, err := comparison.checkedHead(a, path, ErrReviewChanged)
	if err != nil {
		return "", err
	}
	mergeErr := a.mergePR(owner, repo, pr.Number, head)
	if mergeErr == nil {
		return ResultMerged, nil
	}
	if e, ok := errors.AsType[*api.HTTPError](
		mergeErr,
	); head != "" && ok &&
		e.StatusCode == http.StatusConflict {
		return "", fmt.Errorf("%w: %w", ErrReviewChanged, mergeErr)
	}

	if _, err := comparison.checkedHead(a, path, ErrReviewChanged); err != nil {
		return "", err
	}
	queueErr := a.enqueuePR(pr.NodeID, head)
	if queueErr == nil {
		return ResultEnqueued, nil
	}
	if isNoMergeQueueError(queueErr) {
		queueErr = nil
	}

	if _, err := comparison.checkedHead(a, path, ErrReviewChanged); err != nil {
		return "", err
	}
	autoErr := a.enableAutomerge(pr.NodeID, head)
	if autoErr == nil {
		return ResultAutomerged, nil
	}

	errs := []error{
		fmt.Errorf("merge PR: %w", mergeErr),
		fmt.Errorf("enable automerge: %w", autoErr),
	}
	if queueErr != nil {
		errs = append(errs, fmt.Errorf("enqueue PR: %w", queueErr))
	}
	return "", errors.Join(errs...)
}

func (a *Runner) UpdatePR(owner, repo string, number int, title, body string) error {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	return a.REST.Patch(
		path,
		jsonBody(map[string]string{constant.ColTitle: title, constant.KeyBody: body}),
		nil,
	)
}

func (a *Runner) FetchPRBody(owner, repo string, number int) (string, error) {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	var pr struct {
		Body string `json:"body"`
	}
	if err := a.REST.Get(path, &pr); err != nil {
		return "", err
	}
	return pr.Body, nil
}

func (a *Runner) FetchPRDetail(
	owner, repo string,
	number int,
	nodeID string,
) (PRDetail, error) {
	if nodeID == "" || a.GQL == nil {
		return a.fetchPRDetailREST(owner, repo, number, nodeID)
	}

	firstPage, err := a.FetchPRDetailFirstPage(nodeID)
	if err != nil {
		clog.Debug().
			Err(err).
			Str("node_id", nodeID).
			Msg("Falling back to REST detail loading")
		return a.fetchPRDetailREST(owner, repo, number, nodeID)
	}

	detail := PRDetail{
		HeadSHA:        firstPage.HeadSHA,
		BaseRef:        firstPage.BaseRef,
		Body:           firstPage.Body,
		MergeableState: firstPage.MergeableState,
		MergeStatus:    &firstPage.MergeStatus,
		Files:          append([]PRFile(nil), firstPage.Files...),
		Checks:         append([]PRCheck(nil), firstPage.Checks...),
	}

	seenReviews := make(map[string]int)
	appendLatestReviews(&detail, seenReviews, firstPage.Reviews)

	reviewsPage := firstPage.ReviewsPage
	for reviewsPage.HasNextPage {
		reviews, nextPage, pageErr := a.fetchPRDetailReviewPage(nodeID, reviewsPage.EndCursor)
		if pageErr != nil {
			return detail, pageErr
		}
		appendLatestReviews(&detail, seenReviews, reviews)
		reviewsPage = nextPage
	}

	filesPage := firstPage.FilesPage
	for filesPage.HasNextPage {
		files, nextPage, pageErr := a.fetchPRDetailFilePage(nodeID, filesPage.EndCursor)
		if pageErr != nil {
			return detail, pageErr
		}
		detail.Files = append(detail.Files, files...)
		filesPage = nextPage
	}

	checksPage := firstPage.ChecksPage
	for checksPage.HasNextPage {
		checks, nextPage, pageErr := a.fetchPRDetailCheckPage(nodeID, checksPage.EndCursor)
		if pageErr != nil {
			return detail, pageErr
		}
		detail.Checks = append(detail.Checks, checks...)
		checksPage = nextPage
	}

	sortChecks(detail.Checks)
	return detail, nil
}

func (a *Runner) FetchPRDetailFirstPage(nodeID string) (PRDetailFirstPage, error) {
	var result struct {
		Node *struct {
			HeadRefOID       string  `json:"headRefOid"`
			BaseRefName      string  `json:"baseRefName"`
			Body             string  `json:"body"`
			MergeStateStatus string  `json:"mergeStateStatus"`
			ReviewDecision   *string `json:"reviewDecision"`
			Reviews          struct {
				PageInfo search.DetailPageInfo `json:"pageInfo"`
				Nodes    []struct {
					Author *struct {
						Login string `json:"login"`
					} `json:"author"`
					State string `json:"state"`
				} `json:"nodes"`
			} `json:"reviews"`
			Files struct {
				PageInfo search.DetailPageInfo `json:"pageInfo"`
				Nodes    []struct {
					Path       string `json:"path"`
					ChangeType string `json:"changeType"`
					Additions  int    `json:"additions"`
					Deletions  int    `json:"deletions"`
				} `json:"nodes"`
			} `json:"files"`
			Commits struct {
				Nodes []struct {
					Commit search.CheckStatusCommit `json:"commit"`
				} `json:"nodes"`
			} `json:"commits"`
		} `json:"node"`
	}

	err := a.GQL.Do(
		`query PRDetailPage($id: ID!) {
			node(id: $id) {
				... on PullRequest {
					body
					headRefOid
					baseRefName
					mergeStateStatus
					reviewDecision
					reviews(first: 100) {
						pageInfo {
							hasNextPage
							endCursor
						}
						nodes {
							author { login }
							state
						}
					}
					files(first: 100) {
						pageInfo {
							hasNextPage
							endCursor
						}
						nodes {
							path
							changeType
							additions
							deletions
						}
					}
					commits(last: 1) {
						nodes {
							commit {
								id
								checkSuites(first: 50) {
									totalCount
									pageInfo { hasNextPage endCursor }
									nodes {
										conclusion
										checkRuns(first: 1) { totalCount }
									}
								}
								statusCheckRollup {
									state
									contexts(first: 100) {
										totalCount
										pageInfo {
											hasNextPage
											endCursor
										}
										nodes {
											__typename
											... on CheckRun {
												name
												status
												conclusion
												startedAt
												completedAt
											}
											... on StatusContext {
												context
												state
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}`,
		map[string]any{"id": nodeID},
		&result,
	)
	if err != nil && (result.Node == nil || !search.DeniedCheckSuites(err)["node"]) {
		return PRDetailFirstPage{}, err
	}
	if result.Node == nil {
		return PRDetailFirstPage{}, fmt.Errorf("pull request not found")
	}

	ciState := ""
	if result.Node.MergeStateStatus != constant.ValueMergeStateDirty &&
		len(result.Node.Commits.Nodes) > 0 {
		commit := &result.Node.Commits.Nodes[0].Commit
		if err := search.FetchCheckSuitePages(
			a.GQL,
			[]*search.CheckStatusCommit{commit},
		); err != nil {
			return PRDetailFirstPage{}, err
		}
		ciState = commit.CIState()
	}
	mergeStatus := search.ResolveMergeStatus(
		ciState,
		result.Node.ReviewDecision,
		result.Node.MergeStateStatus,
	)
	if mergeStatus == github.MergeStatusApprovedBlocked &&
		slices.Contains(search.ConversationBlocks(a.GQL, []string{nodeID}), nodeID) {
		mergeStatus = github.MergeStatusConversations
	}
	if result.Node.MergeStateStatus == constant.ValueMergeStateDirty {
		mergeStatus = github.MergeStatusConflict
	}

	page := PRDetailFirstPage{
		HeadSHA:        result.Node.HeadRefOID,
		BaseRef:        result.Node.BaseRefName,
		Body:           result.Node.Body,
		MergeableState: strings.ToLower(result.Node.MergeStateStatus),
		MergeStatus:    mergeStatus,
		ReviewsPage:    result.Node.Reviews.PageInfo,
		FilesPage:      result.Node.Files.PageInfo,
	}
	for _, review := range result.Node.Reviews.Nodes {
		if review.Author == nil || review.Author.Login == "" {
			continue
		}
		page.Reviews = append(page.Reviews, PRReview{
			User:  review.Author.Login,
			State: review.State,
		})
	}
	for _, file := range result.Node.Files.Nodes {
		page.Files = append(page.Files, PRFile{
			Filename:  file.Path,
			Status:    normalizePRFileStatus(file.ChangeType),
			Additions: file.Additions,
			Deletions: file.Deletions,
		})
	}
	if len(result.Node.Commits.Nodes) > 0 {
		if rollup := result.Node.Commits.Nodes[0].Commit.StatusCheckRollup; rollup != nil {
			page.Checks = appendCheckNodes(nil, rollup.Contexts.Nodes)
			page.ChecksPage = rollup.Contexts.PageInfo
		}
	}
	return page, nil
}

func (a *Runner) UpdateBranch(
	owner, repo string,
	number int,
	comparison *DiffComparison,
) error {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	head, err := comparison.checkedHead(a, path, ErrReviewChanged)
	if err != nil {
		return err
	}
	var body io.Reader
	if head != "" {
		body = jsonBody(map[string]string{"expected_head_sha": head})
	}
	return a.REST.Put(path+"/update-branch", body, nil)
}

func (a *Runner) MarkReady(nodeID string) error {
	return a.doNodeMutation(
		`mutation MarkReady($id: ID!) {
			markPullRequestReadyForReview(input: {pullRequestId: $id}) {
				clientMutationId
			}
		}`, nodeID)
}

func (a *Runner) MarkDraft(nodeID string) error {
	return a.doNodeMutation(
		`mutation MarkDraft($id: ID!) {
			convertPullRequestToDraft(input: {pullRequestId: $id}) {
				clientMutationId
			}
		}`, nodeID)
}

func (a *Runner) RequestReview(
	owner, repo string,
	number int,
	login string,
) error {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d/requested_reviewers", owner, repo, number)
	body := jsonBody(map[string][]string{"reviewers": {login}})
	return a.REST.Do(http.MethodPost, path, body, nil)
}

func (a *Runner) RemoveReviewRequest(
	owner, repo string,
	number int,
	login, nodeID string,
) error {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d/requested_reviewers", owner, repo, number)
	body := jsonBody(map[string][]string{"reviewers": {login}})
	if err := a.REST.Do(http.MethodDelete, path, body, nil); err != nil {
		return err
	}
	if err := a.unsubscribe(nodeID); err != nil {
		return &HintError{
			Err:  err,
			Hint: "gh auth refresh -s notifications",
		}
	}
	return nil
}

func (a *Runner) FetchChecksGraphQL(nodeID string) ([]PRCheck, error) {
	if a.GQL == nil {
		return nil, fmt.Errorf("GraphQL client is not configured")
	}

	query := `query DetailChecks($id: ID!, $after: String) {
		node(id: $id) {
			... on PullRequest {
				commits(last: 1) {
					nodes {
						commit {
							statusCheckRollup {
								contexts(first: 100, after: $after) {
									pageInfo {
										hasNextPage
										endCursor
									}
									nodes {
										__typename
										... on CheckRun {
											name
											status
											conclusion
											startedAt
											completedAt
										}
										... on StatusContext {
											context
											state
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}`

	var (
		after  *string
		checks []PRCheck
	)

	for {
		var result struct {
			Node *struct {
				Commits struct {
					Nodes []struct {
						Commit struct {
							StatusCheckRollup *struct {
								Contexts struct {
									PageInfo search.DetailPageInfo    `json:"pageInfo"`
									Nodes    []search.DetailCheckNode `json:"nodes"`
								} `json:"contexts"`
							} `json:"statusCheckRollup"`
						} `json:"commit"`
					} `json:"nodes"`
				} `json:"commits"`
			} `json:"node"`
		}

		if err := a.GQL.Do(
			query,
			map[string]any{"id": nodeID, KeyAfter: after},
			&result,
		); err != nil {
			return nil, err
		}

		if result.Node == nil || len(result.Node.Commits.Nodes) == 0 {
			return nil, nil
		}
		rollup := result.Node.Commits.Nodes[0].Commit.StatusCheckRollup
		if rollup == nil {
			return nil, nil
		}

		contexts := rollup.Contexts
		checks = appendCheckNodes(checks, contexts.Nodes)

		if !contexts.PageInfo.HasNextPage || contexts.PageInfo.EndCursor == nil {
			break
		}
		after = contexts.PageInfo.EndCursor
	}

	sortChecks(checks)
	return checks, nil
}

// RetryForceMergePR calls forceMergePR up to forceMergeMaxRetries times with a delay
// between attempts. Used by the TUI path which does not poll checks first.
func (a *Runner) RetryForceMergePR(ctx context.Context, nodeID string) error {
	var lastErr error
	for attempt := range forceMergeMaxRetries {
		lastErr = a.forceMergePR(nodeID, "")
		if lastErr == nil {
			return nil
		}
		if attempt+1 < forceMergeMaxRetries {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(forceMergeInterval):
			}
		}
	}
	return lastErr
}

func (a *Runner) cachedCurrentLogin() (string, error) {
	a.currentLoginOnce.Do(func() {
		a.currentLogin, a.currentLoginErr = github.CurrentLogin(a.REST)
	})
	return a.currentLogin, a.currentLoginErr
}

func (a *Runner) diffRESTClient() (*api.RESTClient, error) {
	a.diffClientOnce.Do(func() {
		if a.DiffClient != nil {
			return
		}
		opts, err := github.APIOptions(api.ClientOptions{})
		if err != nil {
			a.diffClientErr = err
			return
		}
		opts.Headers["Accept"] = mediaTypeGitHubDiff
		a.DiffClient, a.diffClientErr = api.NewRESTClient(opts)
	})
	return a.DiffClient, a.diffClientErr
}

// forceMergeAll logs each failure and returns app.ErrFatal if any PR failed.
func (a *Runner) forceMergeAll(prs []github.PullRequest, revisions []*DiffComparison) error {
	if len(prs) == 0 {
		return nil
	}

	pollerCtx, cancelPoller := context.WithCancel(context.Background())
	defer cancelPoller()
	checks := newCheckStateBatcher(a, prs)
	go checks.run(pollerCtx)

	group := clog.Group(
		context.Background(),
		cfx.WithParallelism(constant.MaxConcurrency),
		cfx.WithHideDone(),
		cfx.WithMaxHeightPercent(0.5), //nolint:mnd // half the terminal window
		cfx.WithFooter(
			clog.Spinner("Force-merging"),
			func(done, total int, u *clog.Update) {
				msg := "Force-merging"
				if done == total {
					msg = "Force-merged"
				}
				u.Msg(msg).Fraction("progress", done, total).Send()
			},
		),
	)

	type forceMergeTask struct {
		pr     github.PullRequest
		result *clog.TaskResult
	}

	tasks := make([]forceMergeTask, 0, len(prs))
	for i, pr := range prs {
		b := clog.Spinner("Waiting for checks").
			Symbol("·").
			Link("pr", pr.URL, pr.Ref())
		if pr.Title != "" {
			b = b.Str("title", render.TruncateTitle(pr.Title))
		}
		result := group.Add(b).Progress(func(ctx context.Context, update *clog.Update) error {
			return a.forceMerge(ctx, pr, update, checks, revisions[i])
		})
		tasks = append(tasks, forceMergeTask{pr: pr, result: result})
	}

	_ = group.Wait().Silent()

	var failed []github.PullRequest
	for _, task := range tasks {
		if err := task.result.Silent(); err != nil {
			failed = append(failed, task.pr)
			clog.Warn().
				Err(err).
				Link("pr", task.pr.URL, task.pr.Ref()).
				Str("title", render.TruncateTitle(task.pr.Title)).
				Msg("Force-merge failed")
		}
	}

	if len(failed) > 0 {
		return app.ErrFatal
	}
	clog.Success().
		Int("count", len(prs)).
		Msg("All PRs force-merged")
	return nil
}

func (a *Runner) executeForPR(
	cli *cli.CLI,
	pr github.PullRequest,
	revision *DiffComparison,
) error {
	var errs []string
	owner, repo := github.OwnerRepo(pr)

	var approvalErr error
	if cli.Approve {
		approvalErr = a.executeApproval(pr, revision, cli.ForceMerge)
		if approvalErr != nil {
			errs = append(errs, fmt.Sprintf("approve %s: %v", pr.URL, approvalErr))
		}
	}

	if cli.Update && approvalErr == nil {
		switch err := a.UpdateBranch(owner, repo, pr.Number, revision); {
		case err == nil:
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Requested branch update")
		case isBranchUpToDateErr(err):
			clog.Warn().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Branch already up-to-date")
		default:
			errs = append(errs, fmt.Sprintf("update-branch %s: %v", pr.URL, err))
		}
	}

	if cli.Close {
		err := a.ClosePR(owner, repo, pr.Number, cli.Comment, cli.DeleteBranch)
		if err != nil {
			errs = append(errs, fmt.Sprintf("close %s: %v", pr.URL, err))
		}
		// A kept branch still fails the run, but the PR did close.
		if _, kept := errors.AsType[*BranchKeptError](err); err == nil || kept {
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Closed")
		}
	}

	if cli.MarkDraft {
		if err := a.MarkDraft(pr.NodeID); err != nil {
			errs = append(errs, fmt.Sprintf("mark-draft %s: %v", pr.URL, err))
		} else {
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Marked as draft")
		}
	}

	if cli.MarkReady {
		if err := a.MarkReady(pr.NodeID); err != nil {
			errs = append(errs, fmt.Sprintf("mark-ready %s: %v", pr.URL, err))
		} else {
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Marked as ready")
		}
	}

	if cli.Merge != nil && *cli.Merge && approvalErr == nil {
		msg, err := a.MergeOrAutomergeAt(owner, repo, pr, revision)
		if err != nil {
			errs = append(errs, fmt.Sprintf("merge %s: %v", pr.URL, err))
		} else {
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg(msg)
		}
	}
	if cli.Merge != nil && !*cli.Merge {
		if err := a.disableAutomerge(pr.NodeID); err != nil {
			errs = append(errs, fmt.Sprintf("disable-auto-merge %s: %v", pr.URL, err))
		} else {
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Disabled automerge")
		}
	}

	if cli.Copilot {
		if err := a.RequestReview(owner, repo, pr.Number, constant.CopilotReviewer); err != nil {
			errs = append(errs, fmt.Sprintf("copilot-review %s: %v", pr.URL, err))
		} else {
			clog.Success().
				Link("pr", pr.URL, pr.Ref()).
				Str("title", render.TruncateTitle(pr.Title)).
				Msg("Copilot review requested")
		}
	}

	if cli.Unsubscribe {
		if unsubErrs := a.unsubscribeAll(cli, owner, repo, pr); len(unsubErrs) > 0 {
			errs = append(errs, unsubErrs...)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (a *Runner) executeApproval(
	pr github.PullRequest,
	revision *DiffComparison,
	forceMerge bool,
) error {
	outcome, err := a.ApprovePRAt(pr, revision)
	if err != nil {
		return err
	}
	if forceMerge && outcome != ApprovePosted {
		// Pin even an already-approved PR before the force-merge wait.
		owner, repo := github.OwnerRepo(pr)
		path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, pr.Number)
		if _, err := revision.checkedHead(a, path, ErrReviewChanged); err != nil {
			return err
		}
	}
	msg := "Approved"
	if outcome == ApproveAlreadyViewer {
		msg = "Already approved"
	}
	clog.Success().
		Link("pr", pr.URL, pr.Ref()).
		Str("title", render.TruncateTitle(pr.Title)).
		Msg(msg)
	return nil
}

func (a *Runner) unsubscribeAll(
	cli *cli.CLI,
	owner, repo string,
	pr github.PullRequest,
) []string {
	logins := cli.ReviewRequested.Values
	if len(logins) == 0 {
		login, err := a.cachedCurrentLogin()
		if err != nil {
			return []string{fmt.Sprintf("unsubscribe %s: %v", pr.URL, err)}
		}
		logins = []string{login}
	}
	var errs []string
	for _, login := range logins {
		if err := a.RemoveReviewRequest(owner, repo, pr.Number, login, pr.NodeID); err != nil {
			errs = append(errs, fmt.Sprintf("unsubscribe %s: %v", pr.URL, err))
			continue
		}
		clog.Success().
			Link("pr", pr.URL, pr.Ref()).
			Str("title", render.TruncateTitle(pr.Title)).
			Msg("Unsubscribed")
	}
	return errs
}

func (a *Runner) runParallel(
	prs []github.PullRequest,
	fn func(int, github.PullRequest) error,
) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []string

	sem := make(chan struct{}, constant.MaxConcurrency)
	for i, pr := range prs {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			if err := fn(i, pr); err != nil {
				mu.Lock()
				errs = append(errs, err.Error())
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(errs) > 0 {
		return fmt.Errorf("action errors:\n%s", strings.Join(errs, constant.Newline))
	}
	return nil
}

// approvePR submits an approving review unless the viewer already approved.
// When the viewer's own state can't be established, it falls back to skipping
// PRs whose overall review decision is already APPROVED.
func (a *Runner) approvePR(pr github.PullRequest) (ApproveOutcome, error) {
	return a.ApprovePRAt(pr, nil)
}

// aggregateApproved reports whether the PR's overall review decision is
// already APPROVED, loading the decision if needed.
func (a *Runner) aggregateApproved(pr github.PullRequest) bool {
	if !pr.ReviewDecisionLoaded && a.GQL != nil && pr.NodeID != "" {
		snapshot := []github.PullRequest{pr}
		if err := search.EnsureReviewDecisions(a.GQL, snapshot); err == nil {
			pr = snapshot[0]
		}
	}
	return pr.ReviewDecisionLoaded && pr.ReviewDecision == constant.ReviewApproved
}

func (a *Runner) mergePR(owner, repo string, number int, head string) error {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d/merge", owner, repo, number)
	body := map[string]string{"merge_method": "squash"}
	if head != "" {
		body["sha"] = head
	}
	return a.REST.Put(path, jsonBody(body), nil)
}

func (a *Runner) fetchPRDetailREST(
	owner, repo string,
	number int,
	nodeID string,
) (PRDetail, error) {
	var detail PRDetail

	var (
		pr struct {
			Head           struct{ SHA string }
			Base           struct{ Ref string }
			Body           string `json:"body"`
			MergeableState string `json:"mergeable_state"`
		}
		reviews []struct {
			User  struct{ Login string } `json:"user"`
			State string                 `json:"state"`
		}
		files []struct {
			Filename  string `json:"filename"`
			Status    string `json:"status"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		}
		checks   []PRCheck
		prErr    error
		revErr   error
		filesErr error
	)

	var wg sync.WaitGroup

	wg.Go(func() {
		prPath := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
		prErr = a.REST.Get(prPath, &pr)
	})

	wg.Go(func() {
		reviewPath := fmt.Sprintf("repos/%s/%s/pulls/%d/reviews", owner, repo, number)
		revErr = a.REST.Get(reviewPath, &reviews)
	})

	wg.Go(func() {
		filesPath := fmt.Sprintf("repos/%s/%s/pulls/%d/files", owner, repo, number)
		filesErr = a.REST.Get(filesPath, &files)
	})

	if nodeID != "" {
		wg.Go(func() {
			var err error
			checks, err = a.FetchChecksGraphQL(nodeID)
			if err != nil {
				clog.Debug().Err(err).Str("node_id", nodeID).Msg("Failed to fetch detail checks")
			}
		})
	}

	wg.Wait()

	if prErr != nil {
		return detail, prErr
	}
	if revErr != nil {
		return detail, revErr
	}
	if filesErr != nil {
		return detail, filesErr
	}

	detail.Body = pr.Body
	detail.HeadSHA = pr.Head.SHA
	detail.BaseRef = pr.Base.Ref
	detail.MergeableState = pr.MergeableState
	detail.Checks = checks

	seen := make(map[string]int)
	for _, r := range reviews {
		appendLatestReviews(&detail, seen, []PRReview{{
			User:  r.User.Login,
			State: r.State,
		}})
	}

	detail.Files = make([]PRFile, len(files))
	for i, f := range files {
		detail.Files[i] = PRFile{
			Filename:  f.Filename,
			Status:    f.Status,
			Additions: f.Additions,
			Deletions: f.Deletions,
		}
	}

	return detail, nil
}

func (a *Runner) fetchPRDetailReviewPage(
	nodeID string,
	after *string,
) ([]PRReview, search.DetailPageInfo, error) {
	var result struct {
		Node *struct {
			Reviews struct {
				PageInfo search.DetailPageInfo `json:"pageInfo"`
				Nodes    []struct {
					Author *struct {
						Login string `json:"login"`
					} `json:"author"`
					State string `json:"state"`
				} `json:"nodes"`
			} `json:"reviews"`
		} `json:"node"`
	}

	err := a.GQL.Do(
		`query PRDetailReviews($id: ID!, $after: String) {
			node(id: $id) {
				... on PullRequest {
					reviews(first: 100, after: $after) {
						pageInfo {
							hasNextPage
							endCursor
						}
						nodes {
							author { login }
							state
						}
					}
				}
			}
		}`,
		map[string]any{"id": nodeID, KeyAfter: after},
		&result,
	)
	if err != nil {
		return nil, search.DetailPageInfo{}, err
	}
	if result.Node == nil {
		return nil, search.DetailPageInfo{}, fmt.Errorf("pull request not found")
	}

	reviews := make([]PRReview, 0, len(result.Node.Reviews.Nodes))
	for _, review := range result.Node.Reviews.Nodes {
		if review.Author == nil || review.Author.Login == "" {
			continue
		}
		reviews = append(reviews, PRReview{
			User:  review.Author.Login,
			State: review.State,
		})
	}
	return reviews, result.Node.Reviews.PageInfo, nil
}

func (a *Runner) fetchPRDetailFilePage(
	nodeID string,
	after *string,
) ([]PRFile, search.DetailPageInfo, error) {
	var result struct {
		Node *struct {
			Files struct {
				PageInfo search.DetailPageInfo `json:"pageInfo"`
				Nodes    []struct {
					Path       string `json:"path"`
					ChangeType string `json:"changeType"`
					Additions  int    `json:"additions"`
					Deletions  int    `json:"deletions"`
				} `json:"nodes"`
			} `json:"files"`
		} `json:"node"`
	}

	err := a.GQL.Do(
		`query PRDetailFiles($id: ID!, $after: String) {
			node(id: $id) {
				... on PullRequest {
					files(first: 100, after: $after) {
						pageInfo {
							hasNextPage
							endCursor
						}
						nodes {
							path
							changeType
							additions
							deletions
						}
					}
				}
			}
		}`,
		map[string]any{"id": nodeID, KeyAfter: after},
		&result,
	)
	if err != nil {
		return nil, search.DetailPageInfo{}, err
	}
	if result.Node == nil {
		return nil, search.DetailPageInfo{}, fmt.Errorf("pull request not found")
	}

	files := make([]PRFile, 0, len(result.Node.Files.Nodes))
	for _, file := range result.Node.Files.Nodes {
		files = append(files, PRFile{
			Filename:  file.Path,
			Status:    normalizePRFileStatus(file.ChangeType),
			Additions: file.Additions,
			Deletions: file.Deletions,
		})
	}
	return files, result.Node.Files.PageInfo, nil
}

func (a *Runner) fetchPRDetailCheckPage(
	nodeID string,
	after *string,
) ([]PRCheck, search.DetailPageInfo, error) {
	var result struct {
		Node *struct {
			Commits struct {
				Nodes []struct {
					Commit struct {
						StatusCheckRollup *struct {
							Contexts struct {
								PageInfo search.DetailPageInfo    `json:"pageInfo"`
								Nodes    []search.DetailCheckNode `json:"nodes"`
							} `json:"contexts"`
						} `json:"statusCheckRollup"`
					} `json:"commit"`
				} `json:"nodes"`
			} `json:"commits"`
		} `json:"node"`
	}

	err := a.GQL.Do(
		`query PRDetailChecks($id: ID!, $after: String) {
			node(id: $id) {
				... on PullRequest {
					commits(last: 1) {
						nodes {
							commit {
								statusCheckRollup {
									contexts(first: 100, after: $after) {
										pageInfo {
											hasNextPage
											endCursor
										}
										nodes {
											__typename
											... on CheckRun {
												name
												status
												conclusion
												startedAt
												completedAt
											}
											... on StatusContext {
												context
												state
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}`,
		map[string]any{"id": nodeID, KeyAfter: after},
		&result,
	)
	if err != nil {
		return nil, search.DetailPageInfo{}, err
	}
	if result.Node == nil || len(result.Node.Commits.Nodes) == 0 {
		return nil, search.DetailPageInfo{}, nil
	}
	rollup := result.Node.Commits.Nodes[0].Commit.StatusCheckRollup
	if rollup == nil {
		return nil, search.DetailPageInfo{}, nil
	}
	return appendCheckNodes(nil, rollup.Contexts.Nodes), rollup.Contexts.PageInfo, nil
}

// GraphQL actions

// doNodeMutation runs a GraphQL mutation that takes a single node ID variable.
func (a *Runner) doNodeMutation(query, nodeID string) error {
	return a.doMutation(query, map[string]any{"id": nodeID})
}

func (a *Runner) doMutation(query string, variables map[string]any) error {
	if a.GQL == nil {
		return fmt.Errorf("GraphQL client is not configured")
	}
	var result map[string]any
	return a.GQL.Do(query, variables, &result)
}

func (a *Runner) enableAutomerge(nodeID, head string) error {
	return a.mergeMutation(
		`mutation EnableAutomerge($id: ID!, $head: GitObjectID) {
			enablePullRequestAutoMerge(input: {pullRequestId: $id, mergeMethod: SQUASH, expectedHeadOid: $head}) {
				clientMutationId
			}
		}`, nodeID, head)
}

func (a *Runner) enqueuePR(nodeID, head string) error {
	return a.mergeMutation(
		`mutation EnqueuePR($id: ID!, $head: GitObjectID) {
			enqueuePullRequest(input: {pullRequestId: $id, expectedHeadOid: $head}) {
				clientMutationId
			}
		}`, nodeID, head)
}

func (a *Runner) mergeMutation(query, nodeID, head string) error {
	variables := map[string]any{"id": nodeID}
	if head != "" {
		variables["head"] = head
	}
	return a.doMutation(query, variables)
}

func (a *Runner) disableAutomerge(nodeID string) error {
	return a.doNodeMutation(
		`mutation DisableAutomerge($id: ID!) {
			disablePullRequestAutoMerge(input: {pullRequestId: $id}) {
				clientMutationId
			}
		}`, nodeID)
}

func (a *Runner) unsubscribe(nodeID string) error {
	return a.doNodeMutation(
		`mutation Unsubscribe($id: ID!) {
			updateSubscription(input: {subscribableId: $id, state: UNSUBSCRIBED}) {
				clientMutationId
			}
		}`, nodeID)
}

// Force-merge: poll for checks, then merge with bypass.

// forceMerge polls checks until they pass, then merges the PR using the standard
// mergePullRequest mutation. This works like gh pr merge --admin: the mutation
// itself requires the caller to have bypass/admin permissions on the repo;
// no special API field is needed.
func (a *Runner) forceMerge(
	ctx context.Context,
	pr github.PullRequest,
	update *clog.Update,
	batcher *checkStateBatcher,
	revision *DiffComparison,
) error {
	if err := a.waitForChecks(ctx, pr, update, batcher); err != nil {
		return err
	}
	if update != nil {
		update.Msg("Force-merging with bypass permissions").Send()
	}
	owner, repo := github.OwnerRepo(pr)
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, pr.Number)
	for attempt := range forceMergeMaxRetries {
		head, err := revision.checkedHead(a, path, ErrReviewChanged)
		if err != nil {
			return err
		}
		if err := a.forceMergePR(pr.NodeID, head); err == nil {
			return nil
		} else if attempt+1 >= forceMergeMaxRetries {
			return err
		}
		// Checks may have been rescheduled after a recent push; wait for GitHub
		// to register the new runs, then re-poll silently before retrying.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(forceMergeInterval):
		}
		if err := a.waitForChecks(ctx, pr, nil, batcher); err != nil {
			return err
		}
	}
	return nil
}

// waitForChecks polls the PR's statusCheckRollup until checks pass, fail, or the PR is no longer open.
func (a *Runner) waitForChecks(
	ctx context.Context,
	pr github.PullRequest,
	update *clog.Update,
	batcher *checkStateBatcher,
) error {
	if batcher != nil {
		return batcher.wait(ctx, pr, update)
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		state, prState, err := a.queryCheckState(pr.NodeID)
		if err != nil {
			return fmt.Errorf("querying check status for %s: %w", pr.URL, err)
		}

		// Check if PR state changed
		if prState == "MERGED" {
			if update != nil {
				update.Msg("PR already merged").SetSymbol(render.ActiveIcons.Check).Send()
			}
			return fmt.Errorf("PR already merged: %s", pr.URL)
		}
		if prState == "CLOSED" {
			if update != nil {
				update.Msg("PR was closed").
					SetSymbol(render.ActiveIcons.Cross).
					SetLevel(clog.LevelWarn).
					Send()
			}
			return fmt.Errorf("PR was closed: %s", pr.URL)
		}

		switch state {
		case checksSuccess:
			if update != nil {
				update.Msg("All checks passed").Send()
			}
			return nil
		case checksFailed:
			if update != nil {
				update.Msg("Checks failed").
					SetSymbol(render.ActiveIcons.Cross).
					SetLevel(clog.LevelError).
					Send()
			}
			return fmt.Errorf("checks failed for %s", pr.URL)
		case checksPending:
			if update != nil {
				update.Msg("Waiting for checks").Send()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(forceMergeInterval):
			}
		case checksNone:
			// No checks configured - proceed immediately
			if update != nil {
				update.Msg("No checks configured").Send()
			}
			return nil
		}
	}
}

func (a *Runner) queryCheckStates(nodeIDs []string) (map[string]checkStateSnapshot, error) {
	if a.GQL == nil {
		return nil, fmt.Errorf("GraphQL client is not configured")
	}
	if len(nodeIDs) == 0 {
		return map[string]checkStateSnapshot{}, nil
	}

	var result struct {
		Nodes []checkStateQueryNode `json:"nodes"`
	}

	err := a.GQL.Do(
		`query CheckStates($ids: [ID!]!) {
			nodes(ids: $ids) {
				... on PullRequest {
					id
					state
					mergeStateStatus
					commits(last: 1) {
						nodes {
							commit {
								statusCheckRollup {
									state
									contexts(last: 100) {
										nodes {
											... on CheckRun { status }
											... on StatusContext { state }
										}
									}
								}
							}
						}
					}
				}
			}
		}`,
		map[string]any{constant.KeyIDs: nodeIDs},
		&result,
	)
	if err != nil {
		return nil, err
	}

	states := make(map[string]checkStateSnapshot, len(nodeIDs))
	for _, id := range nodeIDs {
		states[id] = checkStateSnapshot{state: checksNone}
	}
	for _, node := range result.Nodes {
		states[node.ID] = resolveCheckStateSnapshot(node)
	}
	return states, nil
}

// queryCheckState fetches the aggregate CI status and PR state in a single GraphQL query.
func (a *Runner) queryCheckState(nodeID string) (checkState, string, error) {
	states, err := a.queryCheckStates([]string{nodeID})
	if err != nil {
		return checksNone, "", err
	}
	snapshot := states[nodeID]
	return snapshot.state, snapshot.prState, nil
}

// forceMergePR merges a PR via the mergePullRequest GraphQL mutation with SQUASH method.
// This is the same mutation gh uses - admin/bypass permissions are enforced server-side
// based on the caller's token permissions, not via a special field.
func (a *Runner) forceMergePR(nodeID, head string) error {
	if a.GQL == nil {
		return fmt.Errorf("GraphQL client is not configured")
	}
	var result map[string]any
	input := map[string]any{"pullRequestId": nodeID, "mergeMethod": "SQUASH"}
	if head != "" {
		input["expectedHeadOid"] = head
	}
	return a.GQL.Do(
		`mutation ForceMerge($input: MergePullRequestInput!) {
			mergePullRequest(input: $input) {
				clientMutationId
			}
		}`,
		map[string]any{"input": input},
		&result,
	)
}

// ApproveOutcome reports what approvePR did.
type ApproveOutcome int

// PRHead identifies a PR's head branch. Repo is nil once a fork is deleted.
type PRHead struct {
	Ref  string `json:"ref"`
	Repo *struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

// PRDetail holds the full detail for a PR detail view.
type PRDetail struct {
	HeadSHA        string              `json:"-"`
	BaseRef        string              `json:"-"`
	Body           string              `json:"body"`
	MergeableState string              `json:"mergeableState"` // clean, dirty, unstable, behind, blocked, unknown
	MergeStatus    *github.MergeStatus `json:"mergeStatus"`
	Reviews        []PRReview          `json:"reviews"`
	Checks         []PRCheck           `json:"checks"`
	Files          []PRFile            `json:"files"`
}

// PRCheck holds a single CI check run.
type PRCheck struct {
	Name       string        `json:"name"`
	Status     string        `json:"status"`     // queued, in_progress, completed, waiting, requested, pending
	Conclusion string        `json:"conclusion"` // success, failure, neutral, cancelled, skipped, timed_out, action_required, stale
	Duration   time.Duration `json:"duration"`
}

// PRReview holds a single review.
type PRReview struct {
	User  string `json:"user"`
	State string `json:"state"` // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED, PENDING
}

// PRFile holds a changed file in a PR.
type PRFile struct {
	Filename  string `json:"filename"`
	Status    string `json:"status"` // added, modified, removed, renamed
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

type PRDetailFirstPage struct {
	BaseRef        string
	HeadSHA        string
	Body           string
	MergeableState string
	MergeStatus    github.MergeStatus
	Reviews        []PRReview
	ReviewsPage    search.DetailPageInfo
	Files          []PRFile
	FilesPage      search.DetailPageInfo
	Checks         []PRCheck
	ChecksPage     search.DetailPageInfo
}

// checkState represents the aggregate CI check state for a PR.
type checkState int

type checkStateSnapshot struct {
	state   checkState
	prState string
	err     error
}

type checkStateQueryNode struct {
	ID               string `json:"id"`
	State            string `json:"state"`
	MergeStateStatus string `json:"mergeStateStatus"`
	Commits          struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State    string `json:"state"`
					Contexts struct {
						Nodes []struct {
							Status string `json:"status"` // CheckRun: QUEUED, IN_PROGRESS, COMPLETED
							State  string `json:"state"`  // StatusContext: ERROR, EXPECTED, FAILURE, PENDING, SUCCESS
						} `json:"nodes"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

type checkStateBatcher struct {
	runner         *Runner
	mu             sync.Mutex
	initialWaiters map[string]chan checkStateSnapshot
	waiters        map[string][]chan checkStateSnapshot
	wake           chan struct{}
}

func newCheckStateBatcher(a *Runner, prs []github.PullRequest) *checkStateBatcher {
	b := &checkStateBatcher{
		runner:         a,
		initialWaiters: make(map[string]chan checkStateSnapshot, len(prs)),
		waiters:        make(map[string][]chan checkStateSnapshot, len(prs)),
		wake:           make(chan struct{}, 1),
	}
	// The first batch can finish before a merge task starts waiting.
	for _, pr := range prs {
		if pr.NodeID == "" || b.initialWaiters[pr.NodeID] != nil {
			continue
		}
		ch := make(chan checkStateSnapshot, 1)
		b.initialWaiters[pr.NodeID] = ch
		b.waiters[pr.NodeID] = []chan checkStateSnapshot{ch}
	}
	return b
}

func (b *checkStateBatcher) notify() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *checkStateBatcher) register(nodeID string) chan checkStateSnapshot {
	b.mu.Lock()
	ch := b.initialWaiters[nodeID]
	if ch != nil {
		delete(b.initialWaiters, nodeID)
	} else {
		ch = make(chan checkStateSnapshot, 1)
		b.waiters[nodeID] = append(b.waiters[nodeID], ch)
	}
	b.mu.Unlock()

	b.notify()
	return ch
}

func (b *checkStateBatcher) unregister(nodeID string, ch chan checkStateSnapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()

	waiters := b.waiters[nodeID]
	for i, waiter := range waiters {
		if waiter != ch {
			continue
		}
		waiters = append(waiters[:i], waiters[i+1:]...)
		break
	}
	if len(waiters) == 0 {
		delete(b.waiters, nodeID)
		return
	}
	b.waiters[nodeID] = waiters
}

func (b *checkStateBatcher) pendingIDs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	ids := make([]string, 0, len(b.waiters))
	for id := range b.waiters {
		ids = append(ids, id)
	}
	return ids
}

func (b *checkStateBatcher) broadcast(nodeID string, snapshot checkStateSnapshot) {
	b.mu.Lock()
	waiters := append([]chan checkStateSnapshot(nil), b.waiters[nodeID]...)
	b.mu.Unlock()

	for _, ch := range waiters {
		deliverCheckState(ch, snapshot)
	}
}

func (b *checkStateBatcher) run(ctx context.Context) {
	for {
		ids := b.pendingIDs()
		if len(ids) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-b.wake:
				continue
			}
		}

		results, err := b.runner.queryCheckStates(ids)
		if err != nil {
			for _, id := range ids {
				b.broadcast(id, checkStateSnapshot{state: checksNone, err: err})
			}
		} else {
			for _, id := range ids {
				b.broadcast(id, results[id])
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(forceMergeInterval):
		}
	}
}

func (b *checkStateBatcher) wait(
	ctx context.Context,
	pr github.PullRequest,
	update *clog.Update,
) error {
	ch := b.register(pr.NodeID)
	defer b.unregister(pr.NodeID, ch)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case snapshot := <-ch:
			if snapshot.err != nil {
				return fmt.Errorf("querying check status for %s: %w", pr.URL, snapshot.err)
			}
			if snapshot.prState == "MERGED" {
				if update != nil {
					update.Msg("PR already merged").SetSymbol(render.ActiveIcons.Check).Send()
				}
				return fmt.Errorf("PR already merged: %s", pr.URL)
			}
			if snapshot.prState == "CLOSED" {
				if update != nil {
					update.Msg("PR was closed").
						SetSymbol(render.ActiveIcons.Cross).
						SetLevel(clog.LevelWarn).
						Send()
				}
				return fmt.Errorf("PR was closed: %s", pr.URL)
			}

			switch snapshot.state {
			case checksSuccess:
				if update != nil {
					update.Msg("All checks passed").Send()
				}
				return nil
			case checksFailed:
				if update != nil {
					update.Msg("Checks failed").
						SetSymbol(render.ActiveIcons.Cross).
						SetLevel(clog.LevelError).
						Send()
				}
				return fmt.Errorf("checks failed for %s", pr.URL)
			case checksPending:
				if update != nil {
					update.Msg("Waiting for checks").Send()
				}
			case checksNone:
				if update != nil {
					update.Msg("No checks configured").Send()
				}
				return nil
			}
		}
	}
}

// FetchPRStatus also checks lifecycle state when a cached review is reopened.
func FetchPRStatus(gql *api.GraphQLClient, pr github.PullRequest) (github.PullRequest, error) {
	if gql == nil || pr.NodeID == "" {
		return pr, fmt.Errorf("GraphQL client unavailable")
	}
	snapshot := []github.PullRequest{pr}
	err := search.RefreshEventFields(
		gql,
		snapshot,
		event.Changes{github.MakePRKey(pr): event.ScopeStatusAndReviews},
		search.MetadataRequest{Automerge: true, MergeStatus: true, ViewerApproval: true},
	)
	return snapshot[0], err
}

// jsonBody marshals v to a JSON io.Reader for REST API calls.
func jsonBody(v any) *bytes.Buffer {
	// json.Marshal only fails for unmarshalable types (channels, funcs, etc.);
	// all callers pass simple map[string]string literals, so the error is safe to ignore.
	b, _ := json.Marshal(v)
	return bytes.NewBuffer(b)
}

func isNoMergeQueueError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "no merge queue found")
}

func normalizePRFileStatus(changeType string) string {
	switch strings.ToLower(changeType) {
	case valueDeleted:
		return ValueRemoved
	default:
		return strings.ToLower(changeType)
	}
}

func appendLatestReviews(detail *PRDetail, seen map[string]int, reviews []PRReview) {
	for _, review := range reviews {
		if review.User == "" {
			continue
		}
		if idx, ok := seen[review.User]; ok {
			detail.Reviews[idx] = review
			continue
		}
		seen[review.User] = len(detail.Reviews)
		detail.Reviews = append(detail.Reviews, review)
	}
}

// isBranchUpToDateErr reports whether err is GitHub's 422 response indicating
// the PR branch has no new commits on the base branch (i.e. already up-to-date).
func isBranchUpToDateErr(err error) bool {
	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnprocessableEntity {
		return false
	}
	return strings.Contains(httpErr.Message, "no new commits")
}

func deliverCheckState(ch chan checkStateSnapshot, snapshot checkStateSnapshot) {
	select {
	case ch <- snapshot:
	default:
		select {
		case <-ch:
		default:
		}
		ch <- snapshot
	}
}

func sortChecks(checks []PRCheck) {
	slices.SortStableFunc(checks, func(a, b PRCheck) int {
		if d := checkSortOrder(a) - checkSortOrder(b); d != 0 {
			return d
		}
		if a.Duration != b.Duration {
			return int(a.Duration - b.Duration)
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

func mapStatusContextState(state string) (string, string) {
	switch strings.ToUpper(state) {
	case constant.ValueCISuccess:
		return CIStatusCompleted, github.CIStatusSuccess
	case constant.ValueCIFailure, constant.ValueCIError:
		return CIStatusCompleted, github.CIStatusFailure
	case constant.ValueCIPending, constant.ValueCIExpected:
		return github.CIStatusPending, ""
	default:
		return github.CIStatusPending, ""
	}
}

func appendCheckNodes(checks []PRCheck, nodes []search.DetailCheckNode) []PRCheck {
	for _, node := range nodes {
		switch node.TypeName {
		case "CheckRun":
			var dur time.Duration
			if node.StartedAt != nil && node.CompletedAt != nil {
				dur = node.CompletedAt.Sub(*node.StartedAt)
			}
			checks = append(checks, PRCheck{
				Name:       node.Name,
				Status:     strings.ToLower(node.Status),
				Conclusion: strings.ToLower(node.Conclusion),
				Duration:   dur,
			})
		case "StatusContext":
			status, conclusion := mapStatusContextState(node.State)
			checks = append(checks, PRCheck{
				Name:       node.Context,
				Status:     status,
				Conclusion: conclusion,
			})
		}
	}
	return checks
}

// checkSortOrder returns a sort key for PRCheck: failures first, then
// in-progress, then successes, then skipped/neutral last.
func checkSortOrder(c PRCheck) int {
	if c.Status != CIStatusCompleted {
		return checkOrderInProgress
	}
	switch c.Conclusion {
	case github.CIStatusFailure, github.CIConclusionTimedOut, github.CIConclusionCancelled,
		github.CIConclusionActionRequired, github.CIConclusionStale:
		return checkOrderFailure
	case github.CIStatusSuccess:
		return checkOrderSuccess
	case github.CIConclusionSkipped, github.CIConclusionNeutral:
		return checkOrderSkipped
	default:
		return checkOrderSuccess
	}
}

func resolveCheckStateSnapshot(node checkStateQueryNode) checkStateSnapshot {
	prState := node.State

	var rollupState string
	var contexts []struct {
		Status string `json:"status"`
		State  string `json:"state"`
	}
	if len(node.Commits.Nodes) > 0 {
		if r := node.Commits.Nodes[0].Commit.StatusCheckRollup; r != nil {
			rollupState = r.State
			contexts = r.Contexts.Nodes
		}
	}

	anyInProgress := false
	for _, c := range contexts {
		if c.Status == valueCIInProgress || c.Status == valueCIQueued ||
			c.State == constant.ValueCIPending || c.State == constant.ValueCIExpected {
			anyInProgress = true
			break
		}
	}

	// UNKNOWN means GitHub hasn't determined merge-readiness yet - checks are
	// being rescheduled after a recent push. Treat it as pending regardless of
	// what statusCheckRollup reports.
	if node.MergeStateStatus == valueCIUnknown {
		return checkStateSnapshot{state: checksPending, prState: prState}
	}

	// Empty rollup with a non-CLEAN merge state means checks are still being
	// registered (e.g. immediately after a push). Treat as pending, not as
	// "no checks configured".
	if rollupState == "" {
		if node.MergeStateStatus == "CLEAN" {
			return checkStateSnapshot{state: checksNone, prState: prState}
		}
		return checkStateSnapshot{state: checksPending, prState: prState}
	}

	// Even if the aggregate rollup shows SUCCESS, individual runs may still be
	// IN_PROGRESS or QUEUED (e.g. newly scheduled after a push). Wait for them.
	if anyInProgress {
		return checkStateSnapshot{state: checksPending, prState: prState}
	}

	switch rollupState {
	case constant.ValueCISuccess:
		return checkStateSnapshot{state: checksSuccess, prState: prState}
	case constant.ValueCIFailure, constant.ValueCIError:
		return checkStateSnapshot{state: checksFailed, prState: prState}
	case constant.ValueCIPending, constant.ValueCIExpected:
		return checkStateSnapshot{state: checksPending, prState: prState}
	default:
		return checkStateSnapshot{state: checksNone, prState: prState}
	}
}
