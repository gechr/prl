package tui //nolint:testpackage // exercises unexported internals

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/action/actiontest"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/event/eventtest"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/gechr/prl/internal/render"
	"github.com/stretchr/testify/require"
)

func TestDetailReviewWaitsForCurrentContent(t *testing.T) {
	old := prtest.PR(1)
	old.HeadSHA = "before"
	key := github.MakePRKey(old)
	m := listTUIModel(old)
	m.eventStreams = eventtest.Streams(http.StatusCreated)
	t.Cleanup(m.eventStreams.Close)
	m.openDetail(0, 0)
	m, _ = updateModel(t, m, detailFetchedMsg{
		key: key, reviewVersion: m.reviewVersion(old), fetchedAt: time.Now(),
		detail: action.PRDetail{Body: "Earlier description", HeadSHA: old.HeadSHA},
	})
	m.eventStreams.Pending[key] = event.ScopeNewHead
	m, _ = pressKey(t, m, tuiKeybindApproveNoConfirm)
	require.Zero(t, m.actionsInFlight)
	require.Equal(t, tuiViewDetail, m.view)
	delete(m.eventStreams.Pending, key)
	m.prEventGen = map[github.PRKey]int{key: 1}
	m.readingEvents = event.Changes{key: event.ScopeNewHead | event.ScopeReviews}
	next := old
	next.HeadSHA = "after"
	m, _ = updateModel(t, m, changedPRsMsg{
		events: m.readingEvents,
		items:  render.BuildPRRowModels([]github.PullRequest{next}, "", nil),
	})
	require.False(t, m.eventReadPending(key))
	require.True(t, m.detailInFlight[key])
	m, _ = pressKey(t, m, tuiKeybindApproveNoConfirm)
	require.Zero(t, m.actionsInFlight)
	require.Empty(t, m.confirmAction)
	m, _ = updateModel(t, m, detailFetchedMsg{
		key: key, reviewVersion: m.reviewVersion(next), fetchedAt: time.Now(),
		detail: action.PRDetail{Body: "Current description", HeadSHA: next.HeadSHA},
	})
	m, _ = pressKey(t, m, tuiKeybindApproveNoConfirm)
	require.Equal(t, 1, m.actionsInFlight)
}

func TestReviewConfirmationRejectsChanges(t *testing.T) {
	for _, binding := range []string{tuiKeybindApprove, tuiKeybindMerge} {
		for _, buffered := range []bool{true, false} {
			pr := prtest.PR(1)
			m := listTUIModel(pr)
			key := github.MakePRKey(pr)
			m.view, m.detailKey = tuiViewDetail, key
			m, _ = pressKey(t, m, binding)
			require.NotNil(t, m.confirmReview)
			require.Equal(t, tuiViewList, m.view)
			if buffered {
				m.pendingEvents = event.Changes{key: event.ScopeNewHead}
			} else {
				m.prEventGen = map[github.PRKey]int{key: 1}
			}
			m, _ = pressKey(t, m, "y")
			require.Zero(t, m.actionsInFlight)
			require.Empty(t, m.confirmAction)
			require.True(t, m.toasts.Latest().IsErr)
		}
	}
}

func TestDiffApproveMergeShowsEnqueuedAfterAdvancing(t *testing.T) {
	first, next := prtest.PR(1), prtest.PR(2)
	first.ViewerApproved = true
	m := diffTestModel(first, next)
	m.cfg = &config.Config{}
	m.cacheDiffForTest(m.diffKey, "reviewed")
	m.cacheDiffForTest(github.MakePRKey(next), "other")
	pending, release := holdTUIRequest()
	defer release()
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.Method {
		case http.MethodGet:
			return githubtest.JSONResponse(req, http.StatusOK, githubtest.ReviewComparison), nil
		case http.MethodPut:
			return githubtest.JSONResponse(req, http.StatusMethodNotAllowed, "{}"), nil
		default:
			<-pending
			return githubtest.JSONResponse(req, http.StatusOK, `{"data":{}}`), nil
		}
	})
	m.actions = actiontest.Runner(t, transport)
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	m.actions.GQL = gql

	h := newTUIHarness(t, m)
	header := "[2/2] " + next.Ref()
	result := action.ResultEnqueued + " " + first.Ref()
	h.Wait("[1/2] " + first.Ref()).Key("A").Wait(header).AssertNot(result)
	release()
	h.Wait(result).Assert(header)
}

func TestReviewedApprovalAndMergePinEveryWrite(t *testing.T) {
	pr := prtest.PR(1)
	const head = "reviewed"
	const queue = "mutation EnqueuePR($id: ID!, $head: GitObjectID) { " +
		"enqueuePullRequest(input: {pullRequestId: $id, expectedHeadOid: $head}) { clientMutationId } }"
	const auto = "mutation EnableAutomerge($id: ID!, $head: GitObjectID) { " +
		"enablePullRequestAutoMerge(input: {pullRequestId: $id, mergeMethod: SQUASH, expectedHeadOid: $head}) { clientMutationId } }"
	var writes []string
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodGet:
			return githubtest.JSONResponse(req, http.StatusOK, githubtest.ReviewComparison), nil
		case strings.HasSuffix(req.URL.Path, "/reviews"):
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, head, body["commit_id"])
			writes = append(writes, "approve")
			return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
		case strings.HasSuffix(req.URL.Path, "/merge"):
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, head, body["sha"])
			writes = append(writes, "merge")
			return githubtest.JSONResponse(req, http.StatusMethodNotAllowed, "{}"), nil
		default:
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			if strings.HasPrefix(body.Query, "query") {
				return githubtest.JSONResponse(req, http.StatusOK, `{"data":{"nodes":[]}}`), nil
			}
			require.Equal(t, head, body.Variables["head"])
			mutation := strings.Join(strings.Fields(body.Query), " ")
			if mutation == queue {
				writes = append(writes, "queue")
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"queue unavailable"}]}`,
				), nil
			}
			require.Equal(t, auto, mutation)
			writes = append(writes, "automerge")
			return githubtest.JSONResponse(req, http.StatusOK, `{"data":{}}`), nil
		}
	})
	actions := actiontest.Runner(t, transport)
	var err error
	actions.GQL, err = api.NewGraphQLClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	_, _, err = approveAndMerge(actions, pr, &reviewedRevision{head: head, base: reviewTestBase()})
	require.NoError(t, err)
	require.Equal(t, []string{"approve", "merge", "queue", "automerge"}, writes)
}

func TestReviewWaitsForMissingComparisonMetadata(t *testing.T) {
	for _, field := range []string{"head", "base"} {
		t.Run(field, func(t *testing.T) {
			fresh := prtest.PR(1)
			fresh.HeadSHA, fresh.BaseRefName = "reviewed", "main"
			legacy := fresh
			if field == "head" {
				legacy.HeadSHA = ""
			} else {
				legacy.BaseRefName = ""
			}
			m := diffTestModel(legacy)
			m.cfg = &config.Config{}
			m.cfg.TUI.Diff.ReviewComments = new(false)
			m.gql = eventTestClient(t, "", event.ScopeStatusAndReviews)
			key := m.diffKey
			m.diffCache = map[github.PRKey]diffFetchedMsg{key: {
				key:              key,
				visited:          true,
				requestedHeadSHA: legacy.HeadSHA,
				baseRef:          legacy.BaseRefName,
				fetchedAt:        time.Now(),
				patchDigest:      search.HashString("unchanged patch"),
			}}
			_, err := m.reviewedRevision().resolve(m.actions, legacy)
			require.ErrorIs(t, err, action.ErrReviewChanged)
			m, _ = pressKey(t, m, tuiKeybindApprove)
			require.Zero(t, m.actionsInFlight)
			require.Equal(t, tuiViewDiff, m.view)
			require.True(t, m.reviewOutdated())
			stamp, ok := m.diffStatus[key]
			require.True(t, ok)
			m, _ = updateModel(t, m, prStatusMsg{key: key, stamp: stamp, pr: fresh})
			require.True(t, m.diffInFlight[key])
			m, _ = updateModel(t, m, diffFetchedMsg{
				key: key, requestedHeadSHA: fresh.HeadSHA, baseRef: fresh.BaseRefName,
				diff: "unchanged patch", patchDigest: search.HashString("unchanged patch"),
			})
			require.False(t, m.reviewOutdated())
		})
	}
}

func TestReviewWithoutCommentMetadataVerifiesDiff(t *testing.T) {
	pr := prtest.PR(1)
	const raw = "+displayed"
	revision := &reviewedRevision{
		head:        "revision",
		base:        action.DiffBase{Ref: "main"},
		patchDigest: search.HashString(raw),
		verifyDiff:  true,
	}
	for _, current := range []string{raw, "+different"} {
		written := false
		actions := actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet {
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					`{"head":{"sha":"revision"},"base":{"sha":"parent","ref":"main"}}`,
				), nil
			}
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, "revision", body["commit_id"])
			written = true
			return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
		})
		actions.DiffClient = actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
			return githubtest.JSONResponse(req, http.StatusOK, current), nil
		}).REST
		err := revision.approve(actions, pr).err
		if current == raw {
			require.NoError(t, err)
			require.True(t, written)
		} else {
			require.ErrorIs(t, err, action.ErrReviewChanged)
			require.False(t, written)
		}
	}
}

func TestRetargetBetweenReviewWrites(t *testing.T) {
	const retarget = `{"head":{"sha":"reviewed"},"base":{"sha":"parent","ref":"release"}}`
	for _, tc := range []struct {
		name    string
		changed int
		writes  []string
	}{
		{"before approval", 0, nil},
		{"before merge", 1, []string{"approve"}},
		{"before queue", 2, []string{"approve", "merge"}},
		{"before enabling auto-merge", 3, []string{"approve", "merge", "queue"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := prtest.PR(1)
			var writes []string
			transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch {
				case req.Method == http.MethodGet:
					if len(writes) >= tc.changed {
						return githubtest.JSONResponse(req, http.StatusOK, retarget), nil
					}
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						githubtest.ReviewComparison,
					), nil
				case strings.HasSuffix(req.URL.Path, "/reviews"):
					writes = append(writes, "approve")
					return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
				case strings.HasSuffix(req.URL.Path, "/merge"):
					writes = append(writes, "merge")
					return githubtest.JSONResponse(req, http.StatusMethodNotAllowed, "{}"), nil
				default:
					request := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
					if strings.HasPrefix(request.Query, "query") {
						return githubtest.JSONResponse(
							req,
							http.StatusOK,
							`{"data":{"nodes":[]}}`,
						), nil
					}
					writes = append(writes, "queue")
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						`{"errors":[{"message":"queue unavailable"}]}`,
					), nil
				}
			})
			actions := actiontest.Runner(t, transport)
			var err error
			actions.GQL, err = api.NewGraphQLClient(githubtest.ClientOptions(transport))
			require.NoError(t, err)
			m := diffTestModel(pr)
			m.cacheDiffForTest(m.diffKey, "reviewed")
			_, approval, err := approveAndMerge(actions, pr, m.reviewedRevision())
			require.ErrorIs(t, err, action.ErrReviewChanged)
			if tc.changed == 0 {
				require.ErrorIs(t, approval.err, action.ErrReviewChanged)
			} else {
				require.NoError(t, approval.err)
			}
			require.Equal(t, tc.writes, writes)
		})
	}
}

func TestDiffReviewRechecksPatchOnBaseAdvance(t *testing.T) {
	const displayed = "+original"
	for _, tc := range []struct {
		name    string
		current string
	}{
		{"unchanged patch", displayed},
		{"changed patch", "+different"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := prtest.PR(1)
			m := diffTestModel(pr)
			cached := diffFetchedMsg{
				key: m.diffKey, headSHA: "reviewed", base: reviewTestBase(), diff: displayed,
				patchDigest: search.HashString(displayed),
			}
			m.diffCache = map[github.PRKey]diffFetchedMsg{m.diffKey: cached}
			m.diff = displayed
			written := false
			actions := actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						`{"head":{"sha":"reviewed"},"base":{"sha":"newer","ref":"main"}}`,
					), nil
				}
				written = true
				return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
			})
			reads := 0
			actions.DiffClient = actiontest.Runner(
				t,
				func(req *http.Request) (*http.Response, error) {
					reads++
					return githubtest.JSONResponse(req, http.StatusOK, tc.current), nil
				},
			).REST
			err := m.reviewedRevision().approve(actions, pr).err
			require.Equal(t, 1, reads)
			if tc.current == displayed {
				require.NoError(t, err)
				require.True(t, written)
			} else {
				require.ErrorIs(t, err, action.ErrReviewChanged)
				require.False(t, written)
			}
		})
	}
}

func TestDetailReviewChecksBaseRef(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		approve bool
	}{
		{"same target", githubtest.ReviewComparison, true},
		{"advanced target", `{"head":{"sha":"reviewed"},"base":{"sha":"newer","ref":"main"}}`, true},
		{"different target", `{"head":{"sha":"reviewed"},"base":{"sha":"parent","ref":"release"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := prtest.PR(1)
			m := listTUIModel(pr)
			m.view, m.detailKey = tuiViewDetail, github.MakePRKey(pr)
			m.detail = action.PRDetail{HeadSHA: "reviewed", BaseRef: "main"}
			written := false
			actions := actiontest.Runner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					return githubtest.JSONResponse(req, http.StatusOK, tc.current), nil
				}
				written = true
				return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
			})
			err := m.reviewedRevision().approve(actions, pr).err
			if tc.approve {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, action.ErrReviewChanged)
			}
			require.Equal(t, tc.approve, written)
		})
	}
}

func TestDirectReopenSupersedesPendingClose(t *testing.T) {
	old := prtest.PR(1)
	m := approvalTestModel("", old)
	key := github.MakePRKey(old)
	m.applyActionState(key, tuiActionClosed)
	m, _ = updateModel(t, m, refreshResultMsg{items: []render.PRRowModel{{PR: old}}})
	require.Equal(t, constant.ValueClosed, m.prForKey(key).State)
	m, _ = updateModel(
		t,
		m,
		changedPRsMsg{
			events: event.Changes{key: event.ScopeStatus},
			items:  []render.PRRowModel{{PR: old}},
		},
	)
	require.Equal(t, constant.ValueOpen, m.prForKey(key).State)
	stale := old
	stale.State = constant.ValueClosed
	m, _ = updateModel(t, m, refreshResultMsg{items: []render.PRRowModel{{PR: stale}}})
	require.Equal(t, constant.ValueOpen, m.prForKey(key).State)
}

func reviewTestBase() action.DiffBase {
	return action.DiffBase{Ref: "main", SHA: "parent"}
}
